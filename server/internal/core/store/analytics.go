package store

import (
	"cmp"
	"slices"
	"strings"

	"calin/internal/proto"
)

// taskActivity is what one session did in a range besides spending.
type taskActivity struct {
	contexts []uint64
	failed   bool
	resumes  uint64
	// counts holds the compaction events by action, and the counter resets.
	counts map[string]uint64
	// measured is set once a tool output was: retrievals is then known, even when 0.
	measured   bool
	retrievals uint64
	saved      bool
	// before and after are the bytes of saved tool outputs, whole and as delivered.
	before, after uint64
}

func (a *taskActivity) record(kind string, first, second *uint64) {
	switch kind {
	case "context":
		if first != nil {
			a.contexts = append(a.contexts, *first)
		}
	case "tool_output", "tool_readback":
		a.measured = true
		if kind == "tool_readback" {
			a.retrievals++
		}
		if first != nil && second != nil {
			a.saved = true
			a.before += *first
			a.after += *second
		}
	default:
		a.counts[kind]++
	}
}

func readActivity(db *database, rows []*spending, from, to int64) (map[string]*taskActivity, error) {
	type member struct{ sessionID, agentID string }
	agents, sessions := make(map[member]bool), make(map[string]*taskActivity)
	for _, s := range rows {
		agents[member{s.sessionID, s.agentID}] = true
		if sessions[s.sessionID] == nil {
			sessions[s.sessionID] = &taskActivity{counts: make(map[string]uint64)}
		}
	}
	err := db.query(`SELECT o.session_id, COALESCE(a.parent_agent_id, o.agent_id), o.kind, o.value, o.secondary 
         FROM usage_observations o LEFT JOIN agents a ON a.id = o.agent_id AND a.session_id = o.session_id 
         WHERE o.ts >= ?1 AND o.ts < ?2 
         UNION ALL SELECT session_id, agent_id, 'counter_reset', NULL, NULL FROM usage 
         WHERE ts >= ?1 AND ts < ?2 AND counter_reset = 1`, func(r *row) bool {
		session := r.text(0)
		activity := sessions[session]
		if activity != nil && (r.isNull(1) || agents[member{session, r.text(1)}]) {
			activity.record(r.text(2), r.optionalUnsigned(3), r.optionalUnsigned(4))
		}
		return true
	}, integer(from), integer(to))
	if err != nil {
		return nil, err
	}
	err = db.query(`SELECT s.session_id, s.status, 
         (SELECT p.status FROM session_states p WHERE p.session_id = s.session_id 
          AND p.seq < s.seq ORDER BY p.seq DESC LIMIT 1) 
         FROM session_states s WHERE s.ts >= ?1 AND s.ts < ?2 
         AND s.status IN ('failed', 'running', 'queued', 'preparing')`, func(r *row) bool {
		activity := sessions[r.text(0)]
		if activity == nil {
			return true
		}
		if r.text(1) == "failed" {
			activity.failed = true
		} else if !r.isNull(2) && slices.Contains([]string{"review", "failed", "done", "cancelled"}, r.text(2)) {
			activity.resumes++
		}
		return true
	}, integer(from), integer(to))
	return sessions, err
}

func median(values []float64) *float64 {
	if len(values) == 0 {
		return nil
	}
	slices.Sort(values)
	middle := len(values) / 2
	found := values[middle]
	if len(values)%2 == 0 {
		found = (values[middle-1] + found) / 2
	}
	return &found
}

// cacheTokens adds up one kind of cache use; nil when a row that read tokens does not say.
func cacheTokens(rows []*spending, field func(*spending) *uint64) *uint64 {
	var sum *uint64
	for _, s := range rows {
		if s.tokensIn == 0 {
			continue
		}
		tokens := field(s)
		if tokens == nil {
			return nil
		}
		if sum == nil {
			sum = new(uint64)
		}
		*sum += *tokens
	}
	return sum
}

func taskMetrics(rows []*spending, activity map[string]*taskActivity) proto.TaskMetrics {
	totals := totalsOf(rows)
	m := proto.TaskMetrics{
		Tasks: uint64(totals.Sessions), TokensIn: totals.TokensIn, TokensOut: totals.TokensOut,
		CacheRead:  cacheTokens(rows, func(s *spending) *uint64 { return s.cacheRead }),
		CacheWrite: cacheTokens(rows, func(s *spending) *uint64 { return s.cacheWrite }),
	}
	if m.CacheRead != nil && m.CacheWrite != nil && *m.CacheRead <= m.TokensIn && *m.CacheWrite <= m.TokensIn-*m.CacheRead {
		m.UncachedInput = new(m.TokensIn - *m.CacheRead - *m.CacheWrite)
	}
	var contexts, samples uint64
	sessions := make(map[string]bool)
	priced := len(rows) > 0
	for _, s := range rows {
		priced = priced && s.costUSD > 0
		if sessions[s.sessionID] {
			continue
		}
		sessions[s.sessionID] = true
		did := activity[s.sessionID]
		for _, used := range did.contexts {
			contexts += used
			samples++
			if m.ContextPeak == nil || used > *m.ContextPeak {
				m.ContextPeak = new(used)
			}
		}
		if did.failed {
			m.FailedSessions++
		}
		m.Resumes += did.resumes
		m.CounterResets += did.counts["counter_reset"]
		m.Suggestions += did.counts["suggested"]
		m.Accepted += did.counts["requested"]
		m.Declined += did.counts["declined"]
		m.Deferred += did.counts["deferred"]
		m.Completed += did.counts["completed"]
		m.FailedCompactions += did.counts["failed"]
		m.Observed += did.counts["observed"]
		if did.measured {
			m.Retrievals = added(m.Retrievals, did.retrievals)
		}
		if did.saved {
			m.ToolBytesBefore = added(m.ToolBytesBefore, did.before)
			m.ToolBytesAfter = added(m.ToolBytesAfter, did.after)
		}
	}
	m.Sessions = uint64(len(sessions))
	if samples > 0 {
		m.ContextMean = new(float64(contexts) / float64(samples))
	}
	if priced && m.CounterResets == 0 {
		m.CostUSD = &totals.CostUSD
	}
	return m
}

func added(sum *uint64, n uint64) *uint64 {
	if sum != nil {
		n += *sum
	}
	return &n
}

// analyse gives the metrics of a period and of each of its tasks, the most expensive first.
func analyse(db *database, rows []*spending, from, to int64) (proto.TaskMetrics, []proto.TaskUsage, error) {
	if len(rows) == 0 {
		return proto.TaskMetrics{}, nil, nil
	}
	activity, err := readActivity(db, rows, from, to)
	if err != nil {
		return proto.TaskMetrics{}, nil, err
	}
	type root struct {
		title    string
		duration *float64
	}
	roots := make(map[string]root)
	err = db.query(`SELECT s.id, s.title, (SELECT CASE WHEN last.status IN ('review','done','failed','cancelled') 
         AND last.ts >= s.created_at THEN last.ts - s.created_at END 
         FROM session_states last WHERE last.session_id = s.id AND last.ts < ?1 
         ORDER BY last.seq DESC LIMIT 1) FROM sessions s WHERE s.id = s.root_session_id`, func(r *row) bool {
		roots[r.text(0)] = root{r.text(1), r.optionalDouble(2)}
		return true
	}, integer(to))
	if err != nil {
		return proto.TaskMetrics{}, nil, err
	}
	type ranked struct {
		totals proto.UsageTotals
		usage  proto.TaskUsage
	}
	var tasks []ranked
	var tokens, durations, costs []float64
	for _, group := range groupBy(rows, func(s *spending) string { return s.root }) {
		metrics := taskMetrics(group.rows, activity)
		metrics.MedianTokens = new(float64(metrics.TokensIn + metrics.TokensOut))
		tokens = append(tokens, *metrics.MedianTokens)
		if metrics.MedianCostUSD = metrics.CostUSD; metrics.CostUSD != nil {
			costs = append(costs, *metrics.CostUSD)
		}
		title := group.key
		if root, ok := roots[group.key]; ok {
			title = root.title
			if metrics.MedianDurationMS = root.duration; root.duration != nil {
				durations = append(durations, *root.duration)
			}
		}
		tasks = append(tasks, ranked{totalsOf(group.rows), proto.TaskUsage{ID: group.key, Title: title, Metrics: metrics}})
	}
	summary := taskMetrics(rows, activity)
	summary.MedianTokens, summary.MedianDurationMS = median(tokens), median(durations)
	if summary.CostUSD != nil {
		summary.MedianCostUSD = median(costs)
	}
	slices.SortFunc(tasks, func(a, b ranked) int {
		return cmp.Or(byCost(&a.totals, &b.totals), strings.Compare(a.usage.ID, b.usage.ID))
	})
	usages := make([]proto.TaskUsage, min(len(tasks), maxSessionRows))
	for i := range usages {
		usages[i] = tasks[i].usage
	}
	return summary, usages, nil
}
