package manager

import (
	"math"
	"slices"
	"strings"
	"testing"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/proto"
)

func contextOf(used, limit uint64) agents.Event {
	return agents.Event{Body: &proto.EventContextUsage{
		UsedTokens: used, MaxTokens: limit, Categories: []proto.ContextCategory{}, Details: []proto.ContextDetail{},
	}}
}

func observedCompaction() agents.Event {
	return agents.Event{Body: &proto.EventCompaction{Action: proto.CompactionActionObserved}}
}

func (f *fixture) compactAbove(percent uint32) {
	f.t.Helper()
	f.configure(proto.Settings{CompactionThresholdPercent: &percent})
}

func (f *fixture) decide(by *played, target string, decision CompactionDecision) {
	f.t.Helper()
	check(f.t, f.m.AgentDecideCompaction(f.ctx, by.ref, target, decision))
}

func (f *fixture) decisionRefused(by *played, target string, decision CompactionDecision) {
	f.t.Helper()
	refused(f.t, f.m.AgentDecideCompaction(f.ctx, by.ref, target, decision), core.Conflict, "")
}

func (f *fixture) wantNoSuggestion(planner *played) {
	f.t.Helper()
	if notes := f.m.TakeCompactionSuggestions(planner.ref); len(notes) > 0 {
		f.t.Fatalf("suggested: %q", notes)
	}
}

// suggestAt makes the agent use that much of its context, above the threshold.
func (p *played) suggestAt(used, limit uint64) {
	p.f.t.Helper()
	p.emit(p.f.t, agents.CompactionAvailable(true), contextOf(used, limit))
	p.f.untilLabel(p.id, 0, "compaction:suggested")
}

// compactions are the labels of the session's compactions so far.
func (f *fixture) compactions(id string) []string {
	f.t.Helper()
	return slices.DeleteFunc(labels(f.log(id)), func(label string) bool { return !strings.HasPrefix(label, "compaction:") })
}

func TestCompactionIsSuggestedOncePerCrossingAndOnlyToTheRootPlanner(t *testing.T) {
	f := newTree(t)
	child := f.dispatch("write")
	child.emit(t, contextOf(80, 100), agents.CompactionAvailable(true))
	for _, usage := range [][2]uint64{{25, 100}, {99, 0}, {26, 100}, {27, 100}, {99, 0}, {0, 100}, {28, 100}} {
		child.emit(t, contextOf(usage[0], usage[1]))
	}
	child.endLastTurn()
	child.wantNoInput(t)
	f.untilLabel(f.root.id, 0, "message_received:report")
	f.root.wantNoInput(t)

	events := f.log(child.id)
	var suggested []*proto.Event
	for _, event := range events {
		if label(event) == "compaction:suggested" {
			suggested = append(suggested, event)
		}
	}
	equal(t, len(suggested), 1)
	equal(t, suggested[0].Body, proto.EventBody(&proto.EventCompaction{
		Action:  proto.CompactionActionSuggested,
		Context: &proto.CompactionContext{ThresholdPercent: 25, UsedTokens: 26, MaxTokens: 100},
	}))
	cause := events[suggested[0].Seq-2]
	usage := cause.Body.(*proto.EventContextUsage)
	equal(t, []uint64{usage.UsedTokens, usage.MaxTokens}, []uint64{26, 100})
	equal(t, suggested[0].ParentID, &cause.ID)
	f.wantNoSuggestion(child)

	f.root.endTurn()
	contains(t, f.root.message(), "decide_compaction", child.id)
	f.wantNoSuggestion(f.root)
}

func TestCompactionExpiresWhenTheCurrentThresholdNoLongerQualifies(t *testing.T) {
	f := newTree(t)
	root := f.root
	root.emit(t, agents.CompactionAvailable(true), contextOf(25, 100))
	f.untilLabel(root.id, 0, "context_usage")
	f.decisionRefused(root, root.id, CompactNow)
	root.suggestAt(40, 100)
	f.compactAbove(40)
	f.wantNoSuggestion(root)
	f.decisionRefused(root, root.id, CompactNow)
}

func TestCompactionRejectsAStoppedDescendantWithoutRestartingItsDriver(t *testing.T) {
	f := newTree(t)
	child := f.dispatch("write")
	child.suggestAt(40, 100)
	f.stopObeyed(child.id, child)
	f.wantNoSuggestion(f.root)
	eventually(t, "the stopped child's driver retired", func() bool { return !f.m.hasDriver(child.id) })
	err := f.m.AgentDecideCompaction(f.ctx, f.root.ref, child.id, CompactNow)
	refusedSaying(t, err, core.Conflict, "no longer active")
	equal(t, f.m.hasDriver(child.id), false)
}

func TestChoosingANewModelCancelsPendingCompaction(t *testing.T) {
	f := newTree(t)
	root := f.root
	root.suggestAt(40, 100)
	f.decide(root, root.id, CompactNow)
	check(t, f.m.SetModel(f.ctx, root.id, new("sonnet")))
	equal(t, slices.Contains(f.compactions(root.id), "compaction:failed"), true)
	root.emit(t, contextOf(50, 100))
	root.endLastTurn()
	root.wantNoInput(t)
	f.wantNoSuggestion(root)
}

func TestCompactionRechecksApprovalBeforeSendingToTheProvider(t *testing.T) {
	t.Parallel()
	estimated := contextOf(80, 100)
	estimated.Body.(*proto.EventContextUsage).Estimated = true
	for name, changed := range map[string]agents.Output{
		"a higher threshold":  nil,
		"an empty context":    contextOf(0, 100),
		"an unknown limit":    contextOf(80, 0),
		"below the threshold": contextOf(25, 100),
		"an estimate":         estimated,
		"no more support":     agents.CompactionAvailable(false),
		"another window":      contextOf(80, 200),
		"another model":       agents.NativeSession{ID: "another", Model: new("new-model")},
	} {
		t.Run(name, func(t *testing.T) {
			f := newTree(t)
			root := f.root
			root.suggestAt(30, 100)
			f.decide(root, root.id, CompactNow)
			if changed == nil {
				f.compactAbove(31)
			} else {
				root.emit(t, changed)
			}
			root.endLastTurn()
			root.wantNoInput(t)
			equal(t, slices.Contains(f.compactions(root.id), "compaction:failed"), true)
		})
	}
}

func TestCompactionDeferKeepsTheLatestContextWithoutRepeatingTheNote(t *testing.T) {
	f := newTree(t)
	root := f.root
	root.suggestAt(30, 100)
	f.decide(root, root.id, DeferCompaction)
	for _, used := range []uint64{40, 50, 60} {
		after := f.head(root.id)
		root.emit(t, contextOf(used, 100))
		f.untilLabel(root.id, after, "context_usage")
		f.wantNoSuggestion(root)
	}
	f.compactAbove(45)
	f.decide(root, root.id, CompactNow)
}

func TestCompactionWithdrawsStaleSuggestionsIfSupportDisappears(t *testing.T) {
	f := newTree(t)
	f.root.emit(t, agents.CompactionAvailable(true), contextOf(26, 100), agents.CompactionAvailable(false))
	f.root.endLastTurn()
	equal(t, f.compactions(f.root.id), []string{"compaction:suggested"})
	f.wantNoSuggestion(f.root)
}

func TestCompactionRequiresAPlannerEvenAtTheRoot(t *testing.T) {
	f := newFixture(t)
	f.m.SetToolEndpoint(toolsURL)
	wanted := request("review", "puppet")
	wanted.Role = new("reviewer")
	f.create(wanted)
	root := f.play()
	equal(t, f.m.IsRootPlanner(root.ref), false)
	root.emit(t, agents.CompactionAvailable(true), contextOf(30, 100))
	root.endLastTurn()
	f.wantNoSuggestion(root)
	f.decisionRefused(root, root.id, CompactNow)
}

func TestCompactionOfSelfWaitsForATurnBoundaryAndHoldsFollowingInput(t *testing.T) {
	f := newTree(t)
	root := f.root
	root.suggestAt(301, 1200)
	f.decide(root, root.id, DeferCompaction)
	f.decide(root, root.id, CompactNow)
	f.decisionRefused(root, root.id, CompactNow)
	root.wantNoInput(t)
	root.emit(t, agents.TurnEnded{})
	root.wantInput(t, agents.Compact{})
	f.send(root.id, "next")
	root.wantNoInput(t)
	root.emit(t, observedCompaction(), contextOf(100, 1200), agents.TurnEnded{})
	equal(t, root.message(), "next")
	root.emit(t, contextOf(302, 1200))
	root.endLastTurn()
	equal(t, f.compactions(root.id), []string{
		"compaction:suggested", "compaction:deferred", "compaction:requested", "compaction:completed", "compaction:suggested",
	})
}

func TestCompactionRespectsTeamAndPlannerBoundariesAndRearmsAfterADecline(t *testing.T) {
	f := newTree(t)
	planner := f.dispatchIn(f.root.ref, "Plan", "planner")
	coder := f.dispatchIn(planner.ref, "Code", "coder")
	f.compactAbove(50)
	f.session("unrelated", "puppet")
	other := f.play()
	coder.emit(t, agents.CompactionAvailable(true), contextOf(500, 1000), contextOf(math.MaxUint64/2+1, math.MaxUint64))
	first := labels(f.untilLabel(coder.id, 0, "compaction:suggested"))
	equal(t, len(slices.DeleteFunc(first, func(label string) bool { return label != "context_usage" })), 2)
	f.wantNoSuggestion(planner)
	for _, denied := range []*played{other, planner, coder} {
		f.decisionRefused(denied, coder.id, CompactNow)
	}

	f.decide(f.root, coder.id, DeclineCompaction)
	after := f.head(coder.id)
	coder.emit(t, contextOf(90, 100), contextOf(50, 100), contextOf(51, 100))
	wantLabels(t, f.untilLabel(coder.id, after, "compaction:suggested"),
		"context_usage", "context_usage", "context_usage", "compaction:suggested")
	coder.wantNoInput(t)
	f.decide(f.root, coder.id, CompactNow)
	coder.emit(t, agents.TurnEnded{})
	coder.wantInput(t, agents.Compact{})
}

func TestProviderCompactionSupersedesAnUnsentRequest(t *testing.T) {
	f := newTree(t)
	root := f.root
	root.suggestAt(40, 100)
	f.decide(root, root.id, CompactNow)
	root.emit(t, observedCompaction())
	root.endLastTurn()
	root.wantNoInput(t)
	equal(t, f.compactions(root.id), []string{
		"compaction:suggested", "compaction:requested", "compaction:failed", "compaction:observed",
	})
}

func TestCompactionRecordsOneOutcomeOnStopOrProcessExit(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]struct {
		started, confirmed bool
		outcome            string
	}{
		"stopped before it started": {false, false, "compaction:failed"},
		"exited unconfirmed":        {true, false, "compaction:failed"},
		"exited confirmed":          {true, true, "compaction:completed"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newTree(t)
			child := f.dispatch("write")
			child.suggestAt(40, 100)
			f.decide(f.root, child.id, CompactNow)
			if end.started {
				child.emit(t, agents.TurnEnded{})
				child.wantInput(t, agents.Compact{})
				if end.confirmed {
					child.emit(t, observedCompaction())
				}
				child.emit(t, agents.Exited{})
				f.until(child.id, 0, proto.SessionStatusReview)
			} else {
				f.stopObeyed(child.id, child)
			}
			equal(t, f.compactions(child.id), []string{"compaction:suggested", "compaction:requested", end.outcome})
		})
	}
}

func TestIdleCompactionRefusesAnInterruptAlreadyInTheDriverQueue(t *testing.T) {
	f := newTree(t)
	child := f.dispatch("write")
	child.suggestAt(40, 100)
	child.endLastTurn()
	f.decide(f.root, child.id, CompactNow)
	child.wantInput(t, agents.Compact{})
	refused(t, f.m.Interrupt(f.ctx, child.id), core.Conflict, "")
	refused(t, f.m.tell(f.ctx, child.id, (*driver).interrupt), core.Conflict, "")
	child.wantNoInput(t)
	child.emit(t, observedCompaction())
	child.endTurn()
	f.wantStatus(child.id, proto.SessionStatusReview)
}

func TestRestartClosesCompactionRequestsOnceInActiveAndIdleSessions(t *testing.T) {
	started := newTree(t)
	root, child := started.root, started.dispatch("write")
	child.suggestAt(40, 100)
	root.suggestAt(40, 100)
	child.endLastTurn()
	started.decide(root, child.id, CompactNow)
	started.decide(root, root.id, CompactNow)
	child.wantInput(t, agents.Compact{})
	f := started.fixture
	for range 2 {
		f = f.restart(options{})
		for _, id := range []string{root.id, child.id} {
			var requested, failed []*proto.Event
			for _, event := range f.log(id) {
				switch label(event) {
				case "compaction:requested":
					requested = append(requested, event)
				case "compaction:failed":
					failed = append(failed, event)
				}
			}
			equal(t, []int{len(requested), len(failed)}, []int{1, 1})
			equal(t, failed[0].ParentID, &requested[0].ID)
			equal(t, failed[0].AgentID, requested[0].AgentID)
		}
		idle := f.get(child.id)
		equal(t, idle.Session.Status, proto.SessionStatusReview)
		wantNoneRunning(t, idle)
	}
}

func TestCompactionOfIdleChildOnlyResumesForNewWork(t *testing.T) {
	f := newTree(t)
	child := f.dispatch("write")
	child.suggestAt(40, 100)
	child.endLastTurn()
	before := f.head(child.id)
	f.decide(f.root, child.id, CompactNow)
	child.wantInput(t, agents.Compact{})
	f.wantStatus(child.id, proto.SessionStatusReview)
	f.send(child.id, "next")
	child.wantNoInput(t)
	child.emit(t, observedCompaction(), agents.TurnEnded{})
	equal(t, child.message(), "next")
	after := labels(f.log(child.id)[before:])
	resumed := slices.Index(after, "session_status:running")
	equal(t, resumed >= 0, true)
	equal(t, slices.Contains(after[resumed+1:], "session_status:running"), false)
	equal(t, slices.Contains(after[:resumed], "compaction:completed"), true)
}

func TestCompactionLimitHoldsOnlyTheNextMessageAndNeverReplaysPreviousWork(t *testing.T) {
	f := newTree(t)
	f.root.suggestAt(40, 100)
	f.decide(f.root, f.root.id, CompactNow)
	f.root.emit(t, agents.TurnEnded{})
	f.root.limitWithPendingMessage()
}

func TestCompactionLimitOnIdleChildKeepsTheQueuedMessage(t *testing.T) {
	f := newTree(t)
	child := f.dispatch("write")
	child.suggestAt(40, 100)
	child.endLastTurn()
	f.decide(f.root, child.id, CompactNow)
	child.limitWithPendingMessage()
}

// limitWithPendingMessage runs out of the plan's allowance while the context is compacted.
func (p *played) limitWithPendingMessage() {
	t := p.f.t
	t.Helper()
	p.wantInput(t, agents.Compact{})
	p.f.send(p.id, "next")
	p.emit(t, agents.LimitReached{Window: new("five_hour")}, agents.TurnEnded{})
	events := p.f.until(p.id, 0, proto.SessionStatusWaiting)
	equal(t, slices.Contains(labels(events), "compaction:failed"), true)
	p.wantNoInput(t)
	check(t, p.f.m.Resume(p.f.ctx, p.id))
	equal(t, p.message(), "next")
}

func TestCompactionNeverResolvesAPermissionRequestOrBypassesADenial(t *testing.T) {
	f := newTreeIn(t, proto.PermissionModeAsk)
	root := f.root
	root.emit(t, agents.CompactionAvailable(true), contextOf(50, 100), askFor("bash", ""))
	f.waitingRequest(root.id, 0)
	f.decisionRefused(root, root.id, CompactNow)
	root.wantNoInput(t)
	check(t, f.m.ResolvePermission(f.ctx, root.id, "bash", proto.PermissionDecisionDeny, nil))
	root.wantInput(t, decided("bash", proto.PermissionDecisionDeny, nil))
	root.endLastTurn()
	root.wantNoInput(t)
}
