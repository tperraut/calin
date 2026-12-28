package store

import (
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	"calin/internal/core"
	"calin/internal/proto"
)

// testZone is five hours behind UTC: a day here starts at 05:00 UTC.
var testZone = time.FixedZone("test", -5*60*60)

const (
	usageFrom = "2026-11-10T00:00:00"
	usageTo   = "2026-11-13T00:00:00"
)

// local is a local time of testZone, in Unix milliseconds.
func local(text string) int64 {
	return must(time.ParseInLocation("2006-01-02T15:04:05", text, testZone)).UnixMilli()
}

func spawnedOn(agentID, sessionID, runner string, model *string) proto.EventBody {
	a := agent(agentID, sessionID)
	a.Runner, a.Model = runner, model
	return spawned(a)
}

func usageRepo(sessionID, repoID string, primary bool) proto.EventBody {
	return attached(proto.SessionRepo{
		ID: sessionID + "-" + repoID, SessionID: sessionID, RepoID: repoID, Name: repoID + "-name",
		Mode: proto.RepoModeWrite, Path: "/work/" + repoID, Branch: new("calin/x"), BaseRef: new("abc"), Primary: primary,
	})
}

func reported(costUSD float64, tokensIn, tokensOut uint64) proto.EventBody {
	return &proto.EventUsage{CostUSD: costUSD, TokensIn: tokensIn, TokensOut: tokensOut}
}

func usageQuery(from, to string, by proto.UsageBy) *UsageQuery {
	return &UsageQuery{From: local(from), To: local(to), By: by, Zone: testZone}
}

func filteredQuery(filter, value string) *UsageQuery {
	query := usageQuery(usageFrom, usageTo, proto.UsageByDay)
	list := []string{value}
	switch filter {
	case "repo":
		query.Filter.Repos = list
	case "runner":
		query.Filter.Runners = list
	case "model":
		query.Filter.Models = list
	default:
		query.Filter.Roles = list
	}
	return query
}

func usageRow(key, label string, costUSD float64, tokensIn, tokensOut uint64, sessions uint32) proto.UsageRow {
	return proto.UsageRow{Key: key, Label: label, Totals: proto.UsageTotals{
		CostUSD: costUSD, TokensIn: tokensIn, TokensOut: tokensOut, Sessions: sessions,
	}}
}

func usageOf(s *Store, query *UsageQuery) *proto.Usage { return must(s.Usage(ctx, query)) }

func currentUsage(s *Store, query *UsageQuery) proto.TaskMetrics {
	return usageOf(s, query).Analytics.Current
}

func testRange(by proto.UsageBy) *UsageQuery { return usageQuery(usageFrom, usageTo, by) }

// closedSessions creates one session per prompt and closes the store, for their logs to be
// written by hand.
func closedSessions(t *testing.T, prompts ...string) (s *Store, ids []string) {
	t.Helper()
	s = open(t, t.TempDir())
	for _, prompt := range prompts {
		ids = append(ids, create(s, prompt).ID)
	}
	check(t, s.Close())
	return s, ids
}

// spentStore holds three root sessions and a child: a on repo `api`, its child b on `web`, c
// without a repo, and one that spent long before the range.
func spentStore(t *testing.T) (s *Store, a, c string) {
	t.Helper()
	s = open(t, t.TempDir())
	planner := newSession("a")
	planner.Role = new("planner")
	a = must(s.CreateSession(ctx, planner)).ID
	child := dispatched(a, "title of b", "a1", "b1", "m1")
	child.Role = new("coder")
	b := must(s.CreateSession(ctx, child)).ID
	c, d := create(s, "c").ID, create(s, "d").ID
	check(t, s.Close())

	start := local("2026-11-10T08:00:00")
	writeLog(t, s, a,
		line{start, "", spawnedOn("a1", a, "claude", new("opus"))},
		line{start, "", usageRepo(a, "api", true)},
		line{start, "", usageRepo(a, "docs", false)},
		// Late on the 10th here, already the 11th in UTC.
		line{local("2026-11-10T23:30:00"), "a1", reported(1.0, 100, 10)},
		line{local("2026-11-11T00:30:00"), "a1", reported(1.5, 150, 15)},
		// Nothing new: no usage.
		line{local("2026-11-11T01:00:00"), "a1", reported(1.5, 150, 15)},
		// The process started over without resuming: from zero again.
		line{local("2026-11-11T10:00:00"), "a1", reported(0.25, 20, 2)},
		line{local("2026-11-11T11:00:00"), "a1", reported(0.375, 30, 3)},
		// One total went down: a restart too, never negative usage.
		line{local("2026-11-12T09:00:00"), "a1", reported(0.5, 25, 4)})
	writeLog(t, s, b,
		line{start, "", spawnedOn("b1", b, "claude", new("sonnet"))},
		line{start, "", usageRepo(b, "web", true)},
		line{local("2026-11-12T12:00:00"), "b1", reported(2.0, 200, 20)})
	writeLog(t, s, c,
		line{start, "", spawnedOn("c1", c, "mock", nil)},
		line{local("2026-11-12T13:00:00"), "c1", reported(0.25, 40, 4)},
		// At the end of the range, which it does not include.
		line{local("2026-11-13T00:00:00"), "c1", reported(0.75, 80, 8)})
	writeLog(t, s, d,
		line{local("2026-10-01T08:00:00"), "", spawnedOn("d1", d, "claude", new("opus"))},
		line{local("2026-10-01T09:00:00"), "d1", reported(9.0, 900, 90)})
	return open(t, s.home.Root()), a, c
}

func TestADeltaIsWhatTheTotalsGrewByAndADecreaseIsARestart(t *testing.T) {
	for _, c := range []struct{ before, now, want counters }{
		{counters{1.0, 100, 10}, counters{1.5, 150, 15}, counters{0.5, 50, 5}},
		{counters{1.0, 100, 10}, counters{1.0, 100, 10}, counters{0, 0, 0}},
		// From zero: everything is new.
		{counters{0, 0, 0}, counters{0.25, 20, 2}, counters{0.25, 20, 2}},
		// Any total that went down means the process started over.
		{counters{1.5, 150, 15}, counters{0.25, 20, 2}, counters{0.25, 20, 2}},
		{counters{0.375, 30, 3}, counters{0.5, 25, 4}, counters{0.5, 25, 4}},
		{counters{0.375, 30, 3}, counters{0.5, 31, 2}, counters{0.5, 31, 2}},
		{counters{0.375, 30, 3}, counters{0.25, 31, 4}, counters{0.25, 31, 4}},
		// A cost rounded a hair below is not a restart.
		{counters{0.3, 10, 1}, counters{0.3 - 1e-12, 12, 1}, counters{0, 2, 0}},
	} {
		if got := c.now.since(c.before); got != c.want {
			t.Errorf("%v after %v adds %v, want %v", c.now, c.before, got, c.want)
		}
	}
}

func TestSessionAndAgentShowTheSameLifetimeSpendAsTheReportAfterRestarts(t *testing.T) {
	s, a, _ := spentStore(t)
	detail := detailOf(s, a)
	report := must(s.SessionUsage(ctx, filteredQuery("role", "planner"), a))
	same(t, report.Totals, proto.UsageTotals{CostUSD: 2.375, TokensIn: 205, TokensOut: 22, Sessions: 1})
	lead := detail.Agents[0]
	same(t, []any{lead.CostUSD, lead.TokensIn, lead.TokensOut}, []any{2.375, 205, 22})
	same(t, detail.Session.Usage, proto.SessionUsage{CostUSD: 2.375, Tokens: 227})
}

func TestAnalyticsCountsDistinctRootsAndPreservesFilterAndPeriodBoundaries(t *testing.T) {
	s, a, _ := spentStore(t)
	analytics := usageOf(s, testRange(proto.UsageByDay)).Analytics
	current := analytics.Current
	same(t, []uint64{current.Tasks, current.Sessions, current.TokensIn, current.CounterResets}, []uint64{2, 3, 445, 2})
	same(t, current.MedianTokens, 245.5)
	if current.CostUSD != nil || current.CacheRead != nil || current.ContextPeak != nil {
		t.Errorf("known: %s", wire(current))
	}
	if len(analytics.Tasks) != 2 {
		t.Fatalf("%d tasks", len(analytics.Tasks))
	}
	task := analytics.Tasks[slices.IndexFunc(analytics.Tasks, func(task proto.TaskUsage) bool { return task.ID == a })]
	same(t, []uint64{task.Metrics.TokensIn, task.Metrics.Sessions}, []uint64{405, 2})

	filtered := usageOf(s, filteredQuery("role", "coder")).Analytics
	same(t, []uint64{filtered.Current.Sessions, filtered.Current.TokensIn}, []uint64{1, 200})
	same(t, filtered.Current.MedianCostUSD, 2.0)
	same(t, filtered.Tasks[0].ID, a)
	previous := usageOf(s, usageQuery("2026-11-11T00:00:00", usageTo, proto.UsageByDay)).Analytics.Previous
	same(t, []any{previous.TokensIn, previous.MedianTokens}, []any{100, 110.0})
}

func TestCodexEstimatesFollowModelAndCacheDeltasWithoutSpendingTheBudget(t *testing.T) {
	s, ids := closedSessions(t, "task")
	id, at := ids[0], local(usageFrom)
	usage := func(n uint64) proto.EventBody {
		return &proto.EventUsage{
			TokensIn: 100_000 * n, TokensOut: 10_000 * n, CacheRead: new(50_000 * n), CacheWrite: new(10_000 * n),
		}
	}
	writeLog(t, s, id,
		line{at, "", spawnedOn("a", id, "codex", new("first"))},
		line{at, "a", usage(1)},
		line{at + 1, "a", &proto.EventAgentSession{NativeSessionID: "resume", Model: new("second")}},
		line{at + 2, "a", usage(1)},
		line{at + 3, "a", usage(2)})
	s = open(t, s.home.Root())
	bySession := testRange(proto.UsageBySession)
	if unpriced := currentUsage(s, bySession); unpriced.CostUSD != nil || unpriced.TokensIn != 200_000 {
		t.Errorf("unpriced: %s", wire(unpriced))
	}
	teamCost := func() float64 { return must(s.Team(ctx, id, DisplayCost))[0].CostUSD }
	check(t, s.SetModelPrices(ctx, []byte(`{"openai":{"models":{
        "first":{"cost":{"input":2,"cache_read":1,"cache_write":3,"output":9}}
    }}}`)))
	same(t, teamCost(), 0.0)
	check(t, s.SetModelPrices(ctx, []byte(`{"openai":{"models":{
        "first":{"cost":{"input":2,"cache_read":1,"cache_write":3,"output":9}},
        "second":{"cost":{"input":4,"cache_read":2,"cache_write":6,"output":18}}
    }}}`)))
	wantKind(t, s.SetModelPrices(ctx, []byte("{}")), core.Invalid)
	wantKind(t, s.SetModelPrices(ctx, []byte("{")), core.Encoding)
	same(t, currentUsage(s, bySession).CostUSD, 0.75)
	same(t, must(s.SessionUsage(ctx, bySession, id)).Totals.CostUSD, 0.75)
	same(t, teamCost(), 0.75)
	same(t, must(s.TreeUsage(ctx, id)), proto.SessionUsage{Tokens: 220_000})
	same(t, must(s.Team(ctx, id, ReportedCost))[0].CostUSD, 0.0)
}

func TestEstimatesRequirePositiveBaseRatesButAllowFreeCacheTokens(t *testing.T) {
	s := open(t, t.TempDir())
	for _, c := range []struct {
		input, output, read, write int
		valid                      bool
	}{{0, 1, 1, 1, false}, {1, 0, 1, 1, false}, {1, 1, -1, 1, false}, {1, 1, 1, -1, false}, {1, 1, 0, 0, true}} {
		catalog := fmt.Sprintf(`{"openai":{"models":{"base":{"cost":{"input":%d,"output":%d,"cache_read":%d,"cache_write":%d}}}}}`,
			c.input, c.output, c.read, c.write)
		if err := s.SetModelPrices(ctx, []byte(catalog)); (err == nil) != c.valid {
			t.Errorf("%s: %v", catalog, err)
		}
	}
}

func TestEstimatesNeedRatesOnlyForTokensUsedAndNeverReplaceReportedCosts(t *testing.T) {
	s := open(t, t.TempDir())
	id := create(s, "task").ID
	check(t, s.SetModelPrices(ctx, []byte(`{"openai":{"models":{
        "base":{"cost":{"input":2,"output":8}},
        "invalid":{"cost":{"input":-1,"output":8}}
    }},"anthropic":{"models":{"opus":{"cost":{"input":4,"output":20}}}}}`)))
	for _, c := range []struct {
		agent, runner, model string
		cached               *uint64
		reported, want       float64
	}{
		{"uncached", "codex", "base", new(uint64(0)), 0, 1.0},
		{"read", "codex", "base", new(uint64(100)), 0, 0},
		{"missing", "codex", "base", nil, 0, 0},
		{"invalid", "codex", "invalid", new(uint64(0)), 0, 0},
		{"reported", "codex", "base", new(uint64(0)), 0.25, 0.25},
		{"other", "mock", "base", new(uint64(0)), 0, 0},
		{"claude", "claude", "opus", new(uint64(0)), 0, 0},
	} {
		add(s, id, "", spawnedOn(c.agent, id, c.runner, &c.model))
		add(s, id, c.agent, &proto.EventUsage{
			CostUSD: c.reported, TokensIn: 100_000, TokensOut: 100_000, CacheRead: c.cached,
		})
		everything := &UsageQuery{To: math.MaxInt64, By: proto.UsageBySession, Zone: testZone}
		for _, role := range must(s.SessionUsage(ctx, everything, id)).Roles {
			for _, agent := range role.Agents {
				if agent.AgentID == c.agent && agent.Totals.CostUSD != c.want {
					t.Errorf("%s cost %v, want %v", c.agent, agent.Totals.CostUSD, c.want)
				}
			}
		}
	}
}

func TestAnalyticsCountsCacheDeltasAndContextSamplesOnce(t *testing.T) {
	s, ids := closedSessions(t, "task")
	start := local(usageFrom)
	reading := func(n uint64) proto.EventBody {
		return &proto.EventUsage{
			CostUSD: float64(n), TokensIn: n * 100, TokensOut: n * 10, CacheRead: new(n * 70), CacheWrite: new(n * 5),
		}
	}
	context := func(used uint64) proto.EventBody {
		return &proto.EventContextUsage{UsedTokens: used, MaxTokens: 1000}
	}
	writeLog(t, s, ids[0],
		line{start, "", spawnedOn("a", ids[0], "claude", nil)},
		line{start, "a", reading(1)},
		line{start + 1, "a", context(400)},
		line{start + 2, "a", reading(1)},
		line{start + 3, "a", context(600)},
		line{start + 4, "a", reading(3)},
		line{start + 5, "a", context(math.MaxUint64)})
	s = open(t, s.home.Root())
	query := testRange(proto.UsageBySession)
	all := currentUsage(s, query)
	same(t, []*uint64{all.CacheRead, all.CacheWrite, all.UncachedInput, all.ContextPeak}, []uint64{210, 15, 75, 600})
	same(t, all.ContextMean, 500.0)
	query.From = start + 2
	later := currentUsage(s, query)
	same(t, []*uint64{later.CacheRead, later.CacheWrite, later.UncachedInput}, []uint64{140, 10, 50})
	same(t, later.ContextMean, 600.0)
}

func TestMixedProviderCostIsUnavailableWithoutHidingTokensOrKnownCosts(t *testing.T) {
	s, ids := closedSessions(t, "priced", "unpriced")
	start := local(usageFrom)
	for i, runner := range []string{"claude", "codex"} {
		cost := []float64{1.0, 0}[i]
		writeLog(t, s, ids[i],
			line{start - 2, "", spawnedOn("a", ids[i], runner, nil)},
			line{start - 1, "a", reported(cost, 50, 5)},
			line{start, "a", reported(cost*2, 110, 15)})
	}
	s = open(t, s.home.Root())
	analytics := usageOf(s, testRange(proto.UsageBySession)).Analytics
	if current := analytics.Current; current.CostUSD != nil || current.MedianCostUSD != nil {
		t.Errorf("a cost is known: %s", wire(current))
	}
	same(t, []any{analytics.Current.TokensIn, analytics.Current.MedianTokens, analytics.Previous.TokensIn}, []any{120, 70.0, 100})
	same(t, []*float64{analytics.Tasks[0].Metrics.CostUSD, analytics.Tasks[1].Metrics.CostUSD}, []*float64{new(1.0), nil})
	same(t, currentUsage(s, filteredQuery("runner", "claude")).CostUSD, 1.0)
}

func TestSavedToolMetricsPairOnlyByteCountsAndIncludeSubagentReads(t *testing.T) {
	s, ids := closedSessions(t, "task")
	id, at := ids[0], local(usageFrom)
	bounded := func(item, tool string, unit proto.SizeUnit, kind proto.OutputBoundKind, delivered uint64) line {
		return line{at, "b", &proto.EventToolOutputMeasured{
			ItemID: item, Tool: tool, ModelBytes: delivered, Bound: &proto.OutputBound{Kind: kind, Unit: unit, Full: 8000},
		}}
	}
	writeLog(t, s, id,
		line{at, "", spawnedOn("a", id, "claude", nil)},
		line{at, "", helper("b", id, "a", "lead")},
		line{at, "a", reported(0.25, 30, 2)},
		bounded("one", "Bash", proto.SizeUnitBytes, proto.OutputBoundKindSaved, 30),
		bounded("two", "mcp__test", proto.SizeUnitChars, proto.OutputBoundKindSaved, 80),
		bounded("three", "Read", proto.SizeUnitTokens, proto.OutputBoundKindRefused, 100),
		line{at, "b", &proto.EventToolOutputMeasured{ItemID: "four", Tool: "Read", ModelBytes: 90, ReadsBack: new("one")}})
	m := currentUsage(open(t, s.home.Root()), testRange(proto.UsageBySession))
	same(t, []*uint64{m.ToolBytesBefore, m.ToolBytesAfter, m.Retrievals}, []uint64{8000, 30, 1})
}

func TestCompactionReportsDistinguishDecisionsFromConfirmedOutcomes(t *testing.T) {
	s, ids := closedSessions(t, "task")
	at := local(usageFrom)
	lines := []line{
		{at, "", spawnedOn("a", ids[0], "claude", nil)}, {at, "a", reported(0.25, 30, 2)},
	}
	for _, action := range []proto.CompactionAction{
		"suggested", "deferred", "requested", "completed", "suggested", "declined", "suggested", "requested",
		"failed", "observed",
	} {
		lines = append(lines, line{at, "a", &proto.EventCompaction{Action: action}})
	}
	writeLog(t, s, ids[0], lines...)
	m := currentUsage(open(t, s.home.Root()), testRange(proto.UsageBySession))
	same(t, []uint64{
		m.Suggestions, m.Accepted, m.Deferred, m.Declined, m.Completed, m.FailedCompactions, m.Observed, m.FailedSessions,
	}, []uint64{3, 2, 1, 1, 1, 1, 1, 0})
}

func TestZeroResetAndReturnFromFailureAreIndependentEvents(t *testing.T) {
	s := open(t, t.TempDir())
	task := create(s, "task")
	check(t, s.Close())
	start := task.CreatedAt
	writeLog(t, s, task.ID,
		line{start, "", spawnedOn("a", task.ID, "claude", nil)},
		line{start, "a", reported(0.25, 30, 2)},
		at(start+1, proto.SessionStatusFailed),
		at(start+2, proto.SessionStatusQueued),
		at(start+3, proto.SessionStatusRunning),
		line{start + 4, "a", reported(0, 0, 0)},
		line{start + 5, "a", reported(0.5, 70, 5)},
		at(start+6, proto.SessionStatusReview))
	m := currentUsage(open(t, s.home.Root()),
		&UsageQuery{From: start, To: start + 7, By: proto.UsageBySession, Zone: testZone})
	same(t, []uint64{m.CounterResets, m.FailedSessions, m.Resumes, m.TokensIn}, []uint64{1, 1, 1, 100})
	same(t, []*float64{m.CostUSD, m.MedianDurationMS}, []*float64{nil, new(6.0)})
}

func TestUsageByDayHasEveryLocalDayOfTheRange(t *testing.T) {
	s, _, _ := spentStore(t)
	usage := usageOf(s, usageQuery(usageFrom, "2026-11-16T00:00:00", proto.UsageByDay))
	same(t, []any{usage.From, usage.By}, []any{local(usageFrom), proto.UsageByDay})
	same(t, usage.Rows, []proto.UsageRow{
		usageRow("2026-11-10", "2026-11-10", 1.0, 100, 10, 1),
		usageRow("2026-11-11", "2026-11-11", 0.875, 80, 8, 1),
		// The child's usage counts for its root, a.
		usageRow("2026-11-12", "2026-11-12", 2.75, 265, 28, 2),
		// The report of c at midnight on the 13th is inside this longer range.
		usageRow("2026-11-13", "2026-11-13", 0.5, 40, 4, 1),
		usageRow("2026-11-14", "2026-11-14", 0, 0, 0, 0),
		usageRow("2026-11-15", "2026-11-15", 0, 0, 0, 0),
	})
	// The end is not part of the range.
	usage = usageOf(s, testRange(proto.UsageByDay))
	if len(usage.Rows) != 3 {
		t.Errorf("%d days", len(usage.Rows))
	}
	same(t, usage.Totals, proto.UsageTotals{CostUSD: 4.625, TokensIn: 445, TokensOut: 46, Sessions: 2})
	// In UTC the same events fall on other days.
	utc := testRange(proto.UsageByDay)
	utc.Zone = time.UTC
	same(t, usageOf(s, utc).Rows, []proto.UsageRow{
		usageRow("2026-11-10", "2026-11-10", 0, 0, 0, 0),
		usageRow("2026-11-11", "2026-11-11", 1.875, 180, 18, 1),
		usageRow("2026-11-12", "2026-11-12", 2.75, 265, 28, 2),
		usageRow("2026-11-13", "2026-11-13", 0, 0, 0, 0),
	})
}

func TestUsageDaysFollowTheChangesOfTheClock(t *testing.T) {
	s, ids := closedSessions(t, "clocks")
	paris := must(time.LoadLocation("Europe/Paris"))
	utc := func(text string) int64 { return must(time.Parse(time.RFC3339, text)).UnixMilli() }
	// Midnight in Paris is 22:00 UTC before the change on 2026-10-25, and 23:00 UTC after it.
	writeLog(t, s, ids[0],
		line{utc("2026-10-24T21:59:00Z"), "a", reported(0, 1, 0)},
		line{utc("2026-10-24T22:00:00Z"), "a", reported(0, 3, 0)},
		line{utc("2026-10-25T22:59:00Z"), "a", reported(0, 7, 0)},
		line{utc("2026-10-25T23:00:00Z"), "a", reported(0, 15, 0)})
	usage := usageOf(open(t, s.home.Root()), &UsageQuery{
		From: utc("2026-10-23T22:00:00Z"), To: utc("2026-10-26T23:00:00Z"), By: proto.UsageByDay, Zone: paris,
	})
	same(t, usage.Rows, []proto.UsageRow{
		usageRow("2026-10-24", "2026-10-24", 0, 1, 0, 1), usageRow("2026-10-25", "2026-10-25", 0, 6, 0, 1),
		usageRow("2026-10-26", "2026-10-26", 0, 8, 0, 1),
	})
}

func TestUsageBySessionRepoRunnerAndModel(t *testing.T) {
	s, a, c := spentStore(t)
	for by, want := range map[proto.UsageBy][]proto.UsageRow{
		proto.UsageBySession: {
			usageRow(a, "title of a", 4.375, 405, 42, 1), usageRow(c, "title of c", 0.25, 40, 4, 1),
		},
		proto.UsageByRepo: {
			usageRow("api", "api-name", 2.375, 205, 22, 1), usageRow("web", "web-name", 2.0, 200, 20, 1),
			usageRow("", "No repo", 0.25, 40, 4, 1),
		},
		proto.UsageByRunner: {
			usageRow("claude", "claude", 4.375, 405, 42, 1), usageRow("mock", "mock", 0.25, 40, 4, 1),
		},
		proto.UsageByModel: {
			usageRow("opus", "opus", 2.375, 205, 22, 1), usageRow("sonnet", "sonnet", 2.0, 200, 20, 1),
			usageRow("", "Unknown model", 0.25, 40, 4, 1),
		},
	} {
		usage := usageOf(s, testRange(by))
		same(t, usage.Rows, want)
		// Totals do not depend on the breakdown.
		same(t, usage.Totals.CostUSD, 4.625)
	}
}

func TestUsageIsTheSameAfterAReindex(t *testing.T) {
	s, _, _ := spentStore(t)
	reports := func(s *Store) (all []*proto.Usage) {
		for _, by := range []proto.UsageBy{
			proto.UsageByDay, proto.UsageBySession, proto.UsageByRepo, proto.UsageByRunner, proto.UsageByModel,
			proto.UsageByRole,
		} {
			all = append(all, usageOf(s, testRange(by)))
		}
		return all
	}
	before := reports(s)
	same(t, reports(rebuilt(t, s)), before)
}

func numbered(count int) (prompts []string) {
	for n := range count {
		prompts = append(prompts, fmt.Sprintf("s%d", n))
	}
	return prompts
}

func TestBySessionListsThe200MostExpensiveRoots(t *testing.T) {
	s, ids := closedSessions(t, numbered(maxSessionRows+5)...)
	at := local("2026-11-11T12:00:00")
	for n, id := range ids {
		writeLog(t, s, id, line{at, "", spawnedOn("lead", id, "mock", nil)},
			line{at, "lead", reported(0.25*float64(n+1), 1, 1)})
	}
	usage := usageOf(open(t, s.home.Root()), testRange(proto.UsageBySession))
	// The cheapest five are left out of the rows, not of the totals.
	slices.Reverse(ids)
	var rows, tasks []string
	for i := range usage.Rows {
		rows = append(rows, usage.Rows[i].Key)
	}
	for i := range usage.Analytics.Tasks {
		tasks = append(tasks, usage.Analytics.Tasks[i].ID)
	}
	same(t, rows, ids[:maxSessionRows])
	same(t, tasks, rows)
	same(t, []int{int(usage.Totals.Sessions), int(usage.Analytics.Current.Tasks)}, []int{len(ids), len(ids)})
}

func TestAReportThatAddedNothingCountsForNothingAndACostTieGoesToTokens(t *testing.T) {
	s, ids := closedSessions(t, "idle", "in", "out", "paid", "busy")
	at := local("2026-11-11T12:00:00")
	// The first report of each agent: what it added is what it reports.
	for i, report := range []proto.EventBody{
		reported(0, 0, 0), reported(0, 1, 0), reported(0, 0, 1), reported(0.5, 0, 0), reported(0, 2, 0),
	} {
		writeLog(t, s, ids[i], line{at, "", spawnedOn("lead", ids[i], "mock", nil)}, line{at, "lead", report})
	}
	usage := usageOf(open(t, s.home.Root()), testRange(proto.UsageBySession))
	// The idle one reported, but nothing: it used nothing.
	same(t, usage.Totals, proto.UsageTotals{CostUSD: 0.5, TokensIn: 3, TokensOut: 1, Sessions: 4})
	same(t, usage.Rows, []proto.UsageRow{
		usageRow(ids[3], "title of paid", 0.5, 0, 0, 1),
		// The same cost: the most tokens first, then by id.
		usageRow(ids[4], "title of busy", 0, 2, 0, 1),
		usageRow(ids[1], "title of in", 0, 1, 0, 1),
		usageRow(ids[2], "title of out", 0, 0, 1, 1),
	})
}

func TestUsageOfAnAgentTheLogNeverAnnouncedIsAllNewOnTheSessionsRunner(t *testing.T) {
	s, ids := closedSessions(t, "ghost")
	writeLog(t, s, ids[0], line{local("2026-11-11T10:00:00"), "ghost", reported(0.5, 50, 5)})
	s = open(t, s.home.Root())
	same(t, usageOf(s, testRange(proto.UsageByRunner)).Rows, []proto.UsageRow{usageRow("mock", "mock", 0.5, 50, 5, 1)})
	same(t, usageOf(s, testRange(proto.UsageByModel)).Rows, []proto.UsageRow{usageRow("", "Unknown model", 0.5, 50, 5, 1)})
}

func TestAnAgentTheLogNeverAnnouncedIsCountedByWhatItsTotalsGrew(t *testing.T) {
	s, ids := closedSessions(t, "ghost")
	at := local("2026-11-11T10:00:00")
	writeLog(t, s, ids[0], line{at, "ghost", reported(0.5, 50, 5)}, line{at + 1000, "ghost", reported(0.75, 80, 8)})
	// Totals are cumulative per agent: the second report adds what grew.
	same(t, usageOf(open(t, s.home.Root()), testRange(proto.UsageByRunner)).Rows,
		[]proto.UsageRow{usageRow("mock", "mock", 0.75, 80, 8, 1)})
}

func TestTheDefaultRangeIncludesWhatWasSpentJustNow(t *testing.T) {
	s, _, _ := spentStore(t)
	// The moment the oldest session reported its usage.
	from, to, err := ResolveRange(nil, nil, local("2026-10-01T09:00:00"))
	check(t, err)
	usage := usageOf(s, &UsageQuery{From: from, To: to, By: proto.UsageByRunner, Zone: testZone})
	same(t, usage.Totals, proto.UsageTotals{CostUSD: 9, TokensIn: 900, TokensOut: 90, Sessions: 1})
}

func TestTheRangeDefaultsTo30DaysAndIsCutTo366(t *testing.T) {
	const day, now = int64(dayMS), int64(1_800_000_000_000)
	for _, c := range []struct {
		from, to         *int64
		wantFrom, wantTo int64
		refused          bool
	}{
		{nil, nil, now + 1 - 30*day, now + 1, false},
		{new(now - day), nil, now - day, now + 1, false},
		{nil, new(now - 10*day), now - 40*day, now - 10*day, false},
		// Longer than 366 days: cut at the start.
		{new(int64(1)), new(now), now - 366*day, now, false},
		// From 0 is "all": not cut.
		{new(int64(0)), new(now), 0, now, false},
		{new(now - 366*day), new(now), now - 366*day, now, false},
		// In the future is fine; backwards, empty or negative is not.
		{new(now), new(now + day), now, now + day, false},
		{new(now), new(now), 0, 0, true},
		{new(now), new(now - 1), 0, 0, true},
		{new(int64(-1)), nil, 0, 0, true},
		{nil, new(int64(math.MinInt64)), 0, 0, true},
		{new(int64(0)), new(int64(0)), 0, 0, true},
	} {
		from, to, err := ResolveRange(c.from, c.to, now)
		if core.IsKind(err, core.Invalid) != c.refused || from != c.wantFrom || to != c.wantTo {
			t.Errorf("%s: from %d to %d, %v", wire([]*int64{c.from, c.to}), from, to, err)
		}
	}
}

func TestTheIssueAndTheAutomationOfASessionSurviveAReindex(t *testing.T) {
	s := open(t, t.TempDir())
	asked := newSession("from an issue")
	asked.Issue = &proto.IssueRef{
		RepoID: "api", Number: 12, Title: "Login fails", URL: "https://github.com/acme/api/issues/12",
	}
	asked.Context, asked.AutomationID = new("the issue's text"), new("auto-1")
	created := must(s.CreateSession(ctx, asked))
	same(t, []any{created.Issue, created.AutomationID}, []any{asked.Issue, "auto-1"})
	s = rebuilt(t, s)
	session := detailOf(s, created.ID).Session
	same(t, []any{session.Issue, session.AutomationID}, []any{asked.Issue, "auto-1"})
	same(t, must(s.Setup(ctx, created.ID)).Context, "the issue's text")
	same(t, must(s.Sessions(ctx))[0], session)
}

func TestEachFilterAloneKeepsWhatMatchesAndNoneIsAValue(t *testing.T) {
	s, _, _ := spentStore(t)
	for _, c := range []struct {
		filter, value string
		want          float64
	}{
		{"runner", "claude", 4.375}, {"runner", "mock", 0.25}, {"repo", "web", 2.0}, {"repo", "~", 0.25},
		{"model", "opus", 2.375}, {"model", "~", 0.25}, {"role", "coder", 2.0}, {"role", "planner", 2.375},
		{"role", "~", 0.25}, {"role", "nobody", 0},
	} {
		if got := usageOf(s, filteredQuery(c.filter, c.value)).Totals.CostUSD; got != c.want {
			t.Errorf("%s=%s costs %v, want %v", c.filter, c.value, got, c.want)
		}
	}
}

func TestValuesOfAFilterAreAlternativesAndFiltersAreCombined(t *testing.T) {
	s, _, _ := spentStore(t)
	query := testRange(proto.UsageByDay)
	query.Filter.Runners = FilterValues("claude, mock,,")
	same(t, usageOf(s, query).Totals.CostUSD, 4.625)
	query.Filter.Roles = FilterValues("planner,~")
	same(t, usageOf(s, query).Totals.CostUSD, 2.625)
	query.Filter.Runners, query.Filter.Roles = FilterValues("mock"), FilterValues("planner")
	usage := usageOf(s, query)
	same(t, usage.Totals, proto.UsageTotals{})
	// What the filters offer does not shrink with them.
	same(t, usage.Options, proto.UsageOptions{
		Repos:   []proto.UsageOption{{Value: "api", Label: "api-name"}, {Value: "web", Label: "web-name"}, {Value: "~", Label: "No repo"}},
		Runners: []proto.UsageOption{{Value: "claude", Label: "claude"}, {Value: "mock", Label: "mock"}},
		Models:  []proto.UsageOption{{Value: "opus", Label: "opus"}, {Value: "sonnet", Label: "sonnet"}, {Value: "~", Label: "Unknown model"}},
		Roles:   []proto.UsageOption{{Value: "coder", Label: "coder"}, {Value: "planner", Label: "planner"}, {Value: "~", Label: "No role"}},
	})
}

func TestUsageByRoleAndTheSeriesOfAGrouping(t *testing.T) {
	s, _, _ := spentStore(t)
	usage := usageOf(s, testRange(proto.UsageByRole))
	same(t, usage.Rows, []proto.UsageRow{
		usageRow("planner", "planner", 2.375, 205, 22, 1), usageRow("coder", "coder", 2.0, 200, 20, 1),
		usageRow("", "No role", 0.25, 40, 4, 1),
	})
	group := func(key string, costUSD float64, tokensIn, tokensOut uint64) proto.UsageGroup {
		return proto.UsageGroup{Key: key, CostUSD: costUSD, TokensIn: tokensIn, TokensOut: tokensOut}
	}
	same(t, usage.Series, proto.UsageSeries{
		Bucket: proto.UsageBucketDay,
		Keys: []proto.UsageSeriesKey{
			{Key: "planner", Label: "planner"}, {Key: "coder", Label: "coder"}, {Key: "", Label: "No role"},
		},
		Points: []proto.UsagePoint{
			{Date: "2026-11-10", Groups: []proto.UsageGroup{group("planner", 1.0, 100, 10)}},
			{Date: "2026-11-11", Groups: []proto.UsageGroup{group("planner", 0.875, 80, 8)}},
			{Date: "2026-11-12", Groups: []proto.UsageGroup{
				group("planner", 0.5, 25, 4), group("coder", 2.0, 200, 20), group("", 0.25, 40, 4),
			}},
		},
	})
	// By day: one group, the plain bars.
	series := usageOf(s, testRange(proto.UsageByDay)).Series
	same(t, series.Keys, []proto.UsageSeriesKey{{Key: "all", Label: "All"}})
	same(t, series.Points[2].Groups[0].CostUSD, 2.75)
}

func TestTheSeriesNamesTheSixBiggestGroupsAndAddsUpTheRest(t *testing.T) {
	s, ids := closedSessions(t, numbered(8)...)
	at := local("2026-11-11T12:00:00")
	for n, id := range ids {
		writeLog(t, s, id, line{at, "", spawnedOn("lead", id, "mock", nil)},
			line{at, "lead", reported(0.25*float64(n+1), 10, 1)})
	}
	usage := usageOf(open(t, s.home.Root()), testRange(proto.UsageBySession))
	series := usage.Series
	if len(series.Keys) != 7 {
		t.Fatalf("%d keys", len(series.Keys))
	}
	same(t, series.Keys[0], proto.UsageSeriesKey{Key: ids[7], Label: "title of s7"})
	same(t, series.Keys[6], proto.UsageSeriesKey{Key: "~other", Label: "Other", Other: true})
	day := series.Points[1]
	if day.Date != "2026-11-11" || len(day.Groups) != 7 {
		t.Fatalf("got %s", wire(day))
	}
	same(t, day.Groups[6], proto.UsageGroup{Key: "~other", CostUSD: 0.75, TokensIn: 20, TokensOut: 2})
	// Nothing is lost: the groups add up to the total.
	sum := 0.0
	for _, group := range day.Groups {
		sum += group.CostUSD
	}
	same(t, sum, usage.Totals.CostUSD)
}

func TestThePreviousPeriodHasTheSameLengthAndAllHasNone(t *testing.T) {
	s, _, _ := spentStore(t)
	query := usageQuery("2026-11-11T00:00:00", usageTo, proto.UsageByDay)
	usage := usageOf(s, query)
	same(t, usage.Totals.CostUSD, 3.625)
	// The 9th and 10th: only the first report of a.
	same(t, usage.Previous, usageRow("", "", 1.0, 100, 10, 1).Totals)
	query.Filter.Runners = []string{"mock"}
	same(t, usageOf(s, query).Previous, proto.UsageTotals{})

	all := testRange(proto.UsageByDay)
	all.From = 0
	usage = usageOf(s, all)
	if usage.Previous != nil || usage.Analytics.Previous != nil {
		t.Error("all has a previous period")
	}
	// From the first record, not from 1970 and not cut to a year.
	same(t, []any{usage.From, usage.Totals.CostUSD, len(usage.Rows)}, []any{local("2026-10-01T09:00:00"), 13.625, 43})
}

func TestALongRangeIsByWeekAndALongerOneByMonth(t *testing.T) {
	s, _, _ := spentStore(t)
	costAt := func(usage *proto.Usage, key string) float64 {
		t.Helper()
		i := slices.IndexFunc(usage.Rows, func(row proto.UsageRow) bool { return row.Key == key })
		if i < 0 {
			t.Fatalf("no row %s", key)
		}
		return usage.Rows[i].Totals.CostUSD
	}
	weekly := usageOf(s, usageQuery("2026-07-01T00:00:00", usageTo, proto.UsageByDay))
	// Weeks start on Monday: the 28th of September and the 9th of November.
	same(t, []any{weekly.Series.Bucket, weekly.Rows[0].Key, costAt(weekly, "2026-09-28"), costAt(weekly, "2026-11-09")},
		[]any{proto.UsageBucketWeek, "2026-06-29", 9.0, 4.625})
	monthly := usageOf(s, usageQuery("2025-09-01T00:00:00", usageTo, proto.UsageByDay))
	same(t, []any{monthly.Series.Bucket, len(monthly.Rows), costAt(monthly, "2026-10-01"), costAt(monthly, "2026-11-01")},
		[]any{proto.UsageBucketMonth, 15, 9.0, 4.625})
}

func TestOneTasksUseByRoleAndAgentWithTheSameFilters(t *testing.T) {
	s, a, c := spentStore(t)
	query := testRange(proto.UsageByDay)
	detail := must(s.SessionUsage(ctx, query, a))
	same(t, []any{detail.Title, detail.Totals.CostUSD, len(detail.Roles)}, []any{"title of a", 4.375, 2})
	same(t, []any{detail.Roles[0].Role, detail.Roles[0].Totals.CostUSD}, []any{"planner", 2.375})
	coder := detail.Roles[1]
	coder.Agents[0].SessionID = ""
	same(t, coder, proto.UsageRole{
		Role: "coder", Totals: usageRow("", "", 2.0, 200, 20, 1).Totals,
		Agents: []proto.UsageAgent{{
			AgentID: "b1", SessionTitle: "title of b", AgentRole: "lead", Runner: "claude", Model: new("sonnet"),
			Totals: usageRow("", "", 2.0, 200, 20, 1).Totals,
		}},
	})
	// A filter narrows the detail too.
	narrowed := must(s.SessionUsage(ctx, filteredQuery("role", "coder"), a))
	same(t, []any{len(narrowed.Roles), narrowed.Totals.CostUSD}, []any{1, 2.0})
	// A task with no role at all.
	same(t, must(s.SessionUsage(ctx, query, c)).Roles[0].Role, "")
	// Not a session, or not a root.
	for _, id := range []string{"nobody", childOf(s, a)} {
		_, err := s.SessionUsage(ctx, query, id)
		wantKind(t, err, core.NotFound)
	}
}

func childOf(s *Store, root string) string {
	return must(s.Team(ctx, root, DisplayCost))[1].SessionID
}

func TestAProviderTheCatalogBreaksKeepsItsLastPricesAndSparesTheOther(t *testing.T) {
	s := open(t, t.TempDir())
	models := func(output int) string {
		return fmt.Sprintf(`{"models":{"m":{"cost":{"input":1,"output":%d}}}}`, output)
	}
	set := func(catalog string, accepted bool) {
		t.Helper()
		if err := s.SetModelPrices(ctx, []byte(catalog)); (err == nil) != accepted {
			t.Errorf("%s: %v", catalog, err)
		}
	}
	wantPrices := func(codex, claude float64) {
		t.Helper()
		prices := must(s.OutputPrices(ctx))
		if got := prices[RunnerModel{"codex", "m"}]; got != codex {
			t.Errorf("codex costs %v, want %v", got, codex)
		}
		if got := prices[RunnerModel{"claude", "m"}]; got != claude {
			t.Errorf("claude costs %v, want %v", got, claude)
		}
	}
	for _, broken := range []string{"{}", "null", "[]", `{"models":7}`} {
		set(fmt.Sprintf(`{"openai":%s,"anthropic":%s}`, models(8), broken), true)
	}
	wantPrices(8, 0)
	set(fmt.Sprintf(`{"anthropic":%s}`, models(20)), false)
	wantPrices(8, 20)
	set(fmt.Sprintf(`{"openai":%s}`, models(9)), true)
	wantPrices(9, 20)
}
