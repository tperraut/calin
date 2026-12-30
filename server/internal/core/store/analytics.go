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
	resets   uint64
	// counts holds the compaction events by action.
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

func (u *usageReader) activity(p *period) (map[string]*taskActivity, error) {
	agents, sessions := make(map[member]bool), make(map[string]*taskActivity)
	for _, s := range p.rows {
		if sessions[s.sessionID] == nil {
			sessions[s.sessionID] = &taskActivity{counts: make(map[string]uint64)}
		}
		if !agents[s.member] {
			agents[s.member] = true
			sessions[s.sessionID].resets += p.resets[s.member]
		}
	}
	var failed error
	err := u.db.query(`SELECT session_id, agent_id, kind, value, secondary FROM usage_observations 
         WHERE ts >= ?1 AND ts < ?2`, func(r *row) bool {
		of := member{sessionID: r.text(0)}
		activity := sessions[of.sessionID]
		if activity == nil {
			return true
		}
		if !r.isNull(1) {
			of.agentID = r.text(1)
			if of.agentID, failed = u.lead(of); failed != nil || !agents[of] {
				return failed == nil
			}
		}
		activity.record(r.text(2), r.optionalUnsigned(3), r.optionalUnsigned(4))
		return true
	}, integer(p.from), integer(p.to))
	if err = cmp.Or(failed, err); err != nil {
		return nil, err
	}
	err = u.db.query(`SELECT session_id, MAX(status = 'failed'), COALESCE(SUM(status <> 'failed' AND 
         (SELECT p.status FROM session_states p WHERE p.session_id = s.session_id 
          AND p.seq < s.seq ORDER BY p.seq DESC LIMIT 1) IN ('review', 'failed', 'done', 'cancelled')), 0) 
         FROM session_states s WHERE ts >= ?1 AND ts < ?2 
         AND status IN ('failed', 'running', 'queued', 'preparing') GROUP BY session_id`, func(r *row) bool {
		if activity := sessions[r.text(0)]; activity != nil {
			activity.failed = r.boolean(1)
			activity.resumes = r.unsigned(2)
		}
		return true
	}, integer(p.from), integer(p.to))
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
		m.CounterResets += did.resets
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
func (u *usageReader) analyse(p *period) (proto.TaskMetrics, []proto.TaskUsage, error) {
	if len(p.rows) == 0 {
		return proto.TaskMetrics{}, nil, nil
	}
	activity, err := u.activity(p)
	if err != nil {
		return proto.TaskMetrics{}, nil, err
	}
	type root struct {
		title    string
		duration *float64
	}
	roots := make(map[string]root)
	err = u.db.query(`SELECT root.id, root.title, (SELECT CASE WHEN s.status IN ('review','failed','cancelled') 
         AND s.ts >= root.created_at THEN s.ts - root.created_at END 
         FROM session_states s WHERE s.session_id = root.id AND s.ts < ?1 AND `+lastWorked("l.ts < ?1")+`) 
         FROM sessions root WHERE root.id = root.root_session_id`, func(r *row) bool {
		roots[r.text(0)] = root{r.text(1), r.optionalDouble(2)}
		return true
	}, integer(p.to))
	if err != nil {
		return proto.TaskMetrics{}, nil, err
	}
	type ranked struct {
		totals proto.UsageTotals
		usage  proto.TaskUsage
	}
	var tasks []ranked
	var tokens, durations, costs []float64
	for _, group := range groupBy(p.rows, func(s *spending) string { return s.root }) {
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
	summary := taskMetrics(p.rows, activity)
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
