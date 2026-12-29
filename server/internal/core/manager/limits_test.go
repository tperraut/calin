package manager

import (
	"context"
	"errors"
	"math"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/core/store"
	"calin/internal/proto"
)

// Plan limits and usage, as the manager records and serves them (integrations spec, section 1).

const (
	limitsT0   int64 = 1_800_000_000_000
	limitsHour int64 = 3_600_000
	fiveMin    int64 = 5 * 60 * 1000
)

// onFakeTime runs a test on fake time, which passes once everything in it waits: a real process would
// not be seen to work.
func onFakeTime(t *testing.T, test func(t *testing.T)) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		inParallel.Store(t, true)
		test(t)
	})
}

func fiveHour(used float64, refused bool) proto.LimitWindow {
	return proto.LimitWindow{Name: "five_hour", Used: used, ResetsAt: new(limitsT0 + limitsHour), Refused: refused}
}

func TestLimitsAreLoggedAtMostOnceAMinuteUnlessTheyMove(t *testing.T) {
	clock := core.NewManualClock(limitsT0)
	f := start(t, t.TempDir(), options{config: func(c *Config) { c.Clock, c.Automations = clock, false }})
	id, agent := f.puppet("work")
	// Each report is followed by a marker, and the clock moves only once the driver has passed it:
	// the driver reads the clock when it handles a report.
	var seen uint64
	report := func(used float64, refused bool) {
		t.Helper()
		agent.emit(t, agents.Limits{fiveHour(used, refused)}, agents.Event{Body: &proto.EventPlanUpdated{}})
		events := f.events(id, seen, isLabel("plan_updated"))
		seen = events[len(events)-1].Seq
	}
	// Logged: the first.
	report(0.40, false)
	clock.Advance(1_000)
	// Not logged: half a point, within the minute.
	report(0.405, false)
	clock.Advance(1_000)
	// Logged: two points.
	report(0.42, false)
	clock.Advance(1_000)
	// Logged: refusing now.
	report(0.42, true)
	clock.Advance(30_000)
	// Not logged: nothing moved within the minute.
	report(0.42, true)
	clock.Advance(30_000)
	// Logged: a minute since the last one.
	report(0.42, true)
	agent.emit(t, agents.TurnEnded{})

	events := f.until(id, 0, proto.SessionStatusReview)
	lead := f.get(id).Agents[0].ID
	var logged []proto.LimitWindow
	for _, event := range events {
		if body, ok := event.Body.(*proto.EventLimits); ok {
			// The agent's, caused by the input of its turn.
			equal(t, event.AgentID, &lead)
			equal(t, event.ParentID, &events[1].ID)
			equal(t, len(body.Windows), 1)
			logged = append(logged, body.Windows[0])
		}
	}
	equal(t, logged, []proto.LimitWindow{fiveHour(0.40, false), fiveHour(0.42, false), fiveHour(0.42, true), fiveHour(0.42, true)})
	// The newest report, logged or not, is what the runner's limits are.
	equal(t, f.m.Limits(), []proto.RunnerLimits{{
		Runner: "puppet", Windows: []proto.LimitWindow{fiveHour(0.42, true)}, ReportedAt: limitsT0 + 63_000,
	}})
}

func (f *fixture) usageBy(by proto.UsageBy) *proto.Usage {
	f.t.Helper()
	usage, err := f.m.Usage(f.ctx, nil, nil, by, store.UsageFilter{})
	check(f.t, err)
	return usage
}

func TestADryRunReportsUsageAndLimits(t *testing.T) {
	f := start(t, t.TempDir(), options{dryRun: true, config: func(c *Config) { c.TimeZone = time.UTC }})
	// Known from the start, before any agent ran: the mock answers like a CLI.
	eventually(t, "the mock's limits are known", func() bool { return len(f.m.Limits()) > 0 })
	equal(t, f.m.Limits()[0].Runner, "mock")
	for _, prompt := range []string{"one", "two"} {
		f.until(f.session(prompt, ""), 0, proto.SessionStatusReview)
	}
	usage := f.usageBy(proto.UsageByDay)
	equal(t, usage.Totals.Sessions, uint32(2))
	equal(t, []uint64{usage.Totals.TokensIn, usage.Totals.TokensOut}, []uint64{2400, 700})
	if math.Abs(usage.Totals.CostUSD-0.025) >= 1e-9 {
		t.Fatal(usage.Totals.CostUSD)
	}
	equal(t, usage.To-usage.From, 30*24*limitsHour)
	// Thirty days back from now touch 31 dates, unless now is midnight.
	if days := len(usage.Rows); days != 30 && days != 31 {
		t.Fatal(days)
	}
	equal(t, usage.Rows[len(usage.Rows)-1].Totals.Sessions, uint32(2))
	byRunner := f.usageBy(proto.UsageByRunner)
	equal(t, len(byRunner.Rows), 1)
	equal(t, byRunner.Rows[0].Key, "mock")

	limits := f.m.Limits()
	equal(t, len(limits), 1)
	equal(t, limits[0].Runner, "mock")
	equal(t, limits[0].Windows[0].Name, "five_hour")

	_, err := f.m.Usage(f.ctx, new(int64(10)), new(int64(5)), proto.UsageByDay, store.UsageFilter{})
	refused(t, err, core.Invalid, "")
}

// reporter is a runner whose CLI reports limits with no agent: each question takes the next
// scripted answer (the last one repeats) and waits for the gate, when there is one.
type reporter struct {
	bare
	answers []limitAnswer
	asked   atomic.Int32
	gate    chan struct{}
}

type limitAnswer struct {
	windows agents.Limits
	err     error
}

func (*reporter) ID() string { return "reporter" }

func (r *reporter) LimitsNow(ctx context.Context) (agents.Limits, error) {
	nth := int(r.asked.Add(1)) - 1
	if r.gate != nil {
		select {
		case <-r.gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	answer := r.answers[min(nth, len(r.answers)-1)]
	return answer.windows, answer.err
}

func reportsUsed(used float64, refused bool) limitAnswer {
	return limitAnswer{windows: agents.Limits{fiveHour(used, refused)}}
}

func reportsNothing() limitAnswer { return limitAnswer{err: errors.New("signed out")} }

// askedLimits is a manager whose one real runner answers as scripted, started at limitsT0. It lives
// on fake time.
type askedLimits struct {
	*fixture
	clock    *core.ManualClock
	reporter *reporter
}

func askLimits(t *testing.T, gate chan struct{}, answers ...limitAnswer) *askedLimits {
	t.Helper()
	a := &askedLimits{clock: core.NewManualClock(limitsT0), reporter: &reporter{answers: answers, gate: gate}}
	a.fixture = start(t, t.TempDir(), options{
		noPuppets: true,
		runners:   []agents.Runner{a.reporter},
		config:    func(c *Config) { c.Clock, c.Automations = a.clock, false },
	})
	synctest.Wait()
	return a
}

// wantQuestions checks how many were put once all that was started is done or waits.
func (a *askedLimits) wantQuestions(want int32) {
	a.t.Helper()
	synctest.Wait()
	equal(a.t, a.reporter.asked.Load(), want)
}

func (a *askedLimits) wantBoard(got []proto.RunnerLimits, window proto.LimitWindow, reportedAt int64) {
	a.t.Helper()
	equal(a.t, got, []proto.RunnerLimits{{Runner: "reporter", Windows: []proto.LimitWindow{window}, ReportedAt: reportedAt}})
}

func TestTheBoardIsFilledAtStartWithWhatTheCLISaysAndNoSessionIsInvolved(t *testing.T) {
	onFakeTime(t, func(t *testing.T) {
		a := askLimits(t, nil, reportsUsed(0.3, false))
		a.wantBoard(a.m.Limits(), fiveHour(0.3, false), limitsT0)
		a.wantQuestions(1)
		sessions, err := a.m.List(a.ctx)
		check(t, err)
		equal(t, len(sessions), 0)
	})
}

func TestAReportOlderThanFiveMinutesIsRefreshedInTheBackground(t *testing.T) {
	onFakeTime(t, func(t *testing.T) {
		a := askLimits(t, nil, reportsUsed(0.3, false), reportsUsed(0.5, false))
		a.clock.Advance(fiveMin - 1)
		a.m.Limits()
		a.m.Limits()
		// Not yet stale.
		a.wantQuestions(1)
		a.clock.Advance(1)
		// The request that finds it stale is answered with what is known.
		a.reporter.gate = make(chan struct{})
		a.wantBoard(a.m.Limits(), fiveHour(0.3, false), limitsT0)
		close(a.reporter.gate)
		a.wantQuestions(2)
		a.wantBoard(a.m.Limits(), fiveHour(0.5, false), limitsT0+fiveMin)
		a.wantQuestions(2)
	})
}

func TestOneQuestionRunsAtATimeAndASlowAnswerNeverBlocksTheRequest(t *testing.T) {
	onFakeTime(t, func(t *testing.T) {
		gate := make(chan struct{})
		a := askLimits(t, gate, reportsUsed(0.3, false))
		a.wantQuestions(1)
		// Waiting for its answer for ten minutes: nothing else is asked, the request returns.
		a.clock.Advance(2 * fiveMin)
		equal(t, len(a.m.Limits()), 0)
		equal(t, len(a.m.Limits()), 0)
		a.wantQuestions(1)
		gate <- struct{}{}
		synctest.Wait()
		a.wantBoard(a.m.Limits(), fiveHour(0.3, false), limitsT0+2*fiveMin)
		a.wantQuestions(1)
	})
}

func TestAFailedQuestionChangesNothingAndIsAskedAgainAfterFiveMinutes(t *testing.T) {
	onFakeTime(t, func(t *testing.T) {
		a := askLimits(t, nil, reportsUsed(0.3, false), reportsNothing())
		a.clock.Advance(fiveMin)
		a.m.Limits()
		a.wantQuestions(2)
		a.wantBoard(a.m.Limits(), fiveHour(0.3, false), limitsT0)
		a.clock.Advance(fiveMin - 1)
		a.m.Limits()
		a.wantQuestions(2)
		a.clock.Advance(1)
		a.m.Limits()
		a.wantQuestions(3)
	})
}

func TestAFreshAnswerClearsAStaleRefusalAndALockedOneRefuses(t *testing.T) {
	onFakeTime(t, func(t *testing.T) {
		a := askLimits(t, nil, reportsUsed(0.3, false), reportsUsed(0.3, false), reportsUsed(1, true))
		board := &a.m.limits
		// An agent was refused a minute ago; the CLI, asked later, says the window is open.
		a.clock.Advance(60_000)
		board.Refuse("reporter", new("five_hour"), new(limitsT0+limitsHour), limitsT0+60_000)
		if board.Refusing("reporter", limitsT0+60_000) == nil {
			t.Fatal("a refused window refuses")
		}
		a.clock.Advance(fiveMin)
		a.m.Limits()
		a.wantQuestions(2)
		a.wantBoard(a.m.Limits(), fiveHour(0.3, false), limitsT0+fiveMin+60_000)
		equal(t, board.Refusing("reporter", limitsT0+fiveMin+60_000), (*proto.LimitWindow)(nil))
		// Locked now: refusing, with the reset the CLI gave.
		a.clock.Advance(fiveMin)
		a.m.Limits()
		a.wantQuestions(3)
		equal(t, board.Refusing("reporter", limitsT0+2*fiveMin+60_000), new(fiveHour(1, true)))
	})
}

func TestOnlyRealRunnersThatCanReportAreAskedAndTheMockOnlyInDryRun(t *testing.T) {
	onFakeTime(t, func(t *testing.T) {
		// Outside dry run the registry holds the mock too: it has no plan to show.
		f := newFixture(t)
		synctest.Wait()
		equal(t, len(f.m.Limits()), 0)
	})
}

func TestAForcedReadAsksThoughTheReportIsRecentAndReturnsTheNewBoard(t *testing.T) {
	onFakeTime(t, func(t *testing.T) {
		a := askLimits(t, nil, reportsUsed(0.3, false), reportsUsed(0.5, false))
		// Fresh for the background rule: a plain read asks nothing.
		a.clock.Advance(1_000)
		a.m.Limits()
		a.wantQuestions(1)
		a.wantBoard(a.m.LimitsFresh(a.ctx), fiveHour(0.5, false), limitsT0+1_000)
		a.wantQuestions(2)
	})
}

func TestAForcedReadWaitsForARunningQuestionAndNeverRunsTwoAtOnce(t *testing.T) {
	onFakeTime(t, func(t *testing.T) {
		gate := make(chan struct{})
		a := askLimits(t, gate, reportsUsed(0.3, false))
		a.wantQuestions(1)
		// The start's question is waiting for its gate; the forced read waits for it.
		forced := make(chan []proto.RunnerLimits, 1)
		go func() { forced <- a.m.LimitsFresh(a.ctx) }()
		a.wantQuestions(1)
		equal(t, len(forced), 0)
		gate <- struct{}{}
		a.wantBoard(<-forced, fiveHour(0.3, false), limitsT0)
		// The one question served both.
		a.wantQuestions(1)
	})
}

func TestAForcedReadIsRefusedWithinTenSecondsOfTheLastForcedOne(t *testing.T) {
	onFakeTime(t, func(t *testing.T) {
		a := askLimits(t, nil, reportsUsed(0.3, false))
		a.m.LimitsFresh(a.ctx)
		a.wantQuestions(2)
		// Held button: the board as it is, no question.
		a.clock.Advance(9_999)
		a.wantBoard(a.m.LimitsFresh(a.ctx), fiveHour(0.3, false), limitsT0)
		a.wantQuestions(2)
		a.clock.Advance(1)
		a.m.LimitsFresh(a.ctx)
		a.wantQuestions(3)
	})
}

func TestAFailedForcedQuestionKeepsTheOldNumbers(t *testing.T) {
	onFakeTime(t, func(t *testing.T) {
		a := askLimits(t, nil, reportsUsed(0.3, false), reportsNothing())
		a.wantBoard(a.m.LimitsFresh(a.ctx), fiveHour(0.3, false), limitsT0)
		a.wantQuestions(2)
	})
}

func TestAForcedReadInADryRunIsAnsweredByTheMockAtOnce(t *testing.T) {
	f := start(t, t.TempDir(), options{dryRun: true})
	board := f.m.LimitsFresh(f.ctx)
	equal(t, board[0].Runner, "mock")
	equal(t, board[0].Windows[0].Name, "five_hour")
}
