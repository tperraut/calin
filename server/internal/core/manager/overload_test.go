package manager

import (
	"context"
	"slices"
	"strings"
	"testing"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/proto"
)

// catalogPuppet is a puppet whose runner lists its models.
type catalogPuppet struct{ puppet }

func (p catalogPuppet) Discover(ctx context.Context) agents.Discovery {
	if p.id == "mock" {
		return agents.MockRunner{}.Discover(ctx)
	}
	return agents.Discovery{SignedIn: new(true), Models: []proto.ModelInfo{
		{ID: "b", Label: "b"}, {ID: "a", Label: "a", Default: true}, {ID: "c", Label: "c"},
	}}
}

// overloadable is a server with three runners that list their models, and the agent of a first
// session on codex; its lead runs on model, or on the runner's own when it is empty.
type overloadable struct {
	*fixture
	root  *puppetAgent
	clock *core.ManualClock
}

func startOverloadable(t *testing.T, model string) *overloadable {
	t.Helper()
	clock := core.NewManualClock(limitsT0)
	starts := make(chan *puppetAgent, 100)
	with := options{noPuppets: true, config: func(c *Config) { c.Clock = clock }}
	for _, id := range []string{"codex", "mock", "custom"} {
		with.runners = append(with.runners, catalogPuppet{puppet{id: id, midTurn: id == "mock", starts: starts}})
	}
	f := start(t, t.TempDir(), with)
	f.starts = starts
	return &overloadable{fixture: f, root: f.leadOn("publish once", "codex", model), clock: clock}
}

// leadOn is the agent of a new session on that runner and model.
func (f *fixture) leadOn(prompt, runner, model string) *puppetAgent {
	f.t.Helper()
	wanted := request(prompt, runner)
	if model != "" {
		wanted.Model = &model
	}
	f.create(wanted)
	return f.agent()
}

// child is the agent of a new child of the root's agent.
func (o *overloadable) child(title, brief string) *puppetAgent {
	o.t.Helper()
	o.dispatches(title, brief, ChildSpec{})
	return o.agent()
}

// dispatches gives the model a new child of the root's agent runs on.
func (o *overloadable) dispatches(title, brief string, spec ChildSpec) *string {
	o.t.Helper()
	dispatched, err := o.m.AgentDispatch(o.ctx, o.root.ref(), title, brief, nil, spec)
	check(o.t, err)
	return dispatched.Session.SelectedModel
}

// inConversation says which conversation the agent is in, and on which model.
func (a *puppetAgent) inConversation(t *testing.T) {
	t.Helper()
	model := a.params.Model
	if model == nil {
		model = new("a")
	}
	a.emit(t, agents.NativeSession{ID: "thread", Model: model})
}

// overloadedTwice has the agent retry twice in a row, after which Calin interrupts it.
func (a *puppetAgent) overloadedTwice(t *testing.T) {
	t.Helper()
	a.inConversation(t)
	a.emit(t, agents.Overloaded, agents.Overloaded)
	a.wantInput(t, agents.Interrupt{})
}

// switched ends the agent's turn and gives the one that goes on with its conversation on model.
func (f *fixture) switched(agent *puppetAgent, model string) *puppetAgent {
	f.t.Helper()
	agent.emit(f.t, agents.TurnEnded{})
	agent.obeyStop(f.t)
	next := f.agent()
	equal(f.t, next.ref(), agent.ref())
	equal(f.t, next.params.Resume, new("thread"))
	equal(f.t, next.params.Model, &model)
	return next
}

// endsTurn returns once the lead rests.
func (f *fixture) endsTurn(agent *puppetAgent) {
	f.t.Helper()
	id := agent.params.SessionID
	after := f.get(id).Session.HeadSeq
	agent.emit(f.t, agents.TurnEnded{})
	f.events(id, after, isLabel("agent_status:idle"))
}

func (f *fixture) notices(agent *puppetAgent) []string {
	f.t.Helper()
	return calinSaid(f.log(agent.params.SessionID))
}

func wantPrompt(t *testing.T, agent *puppetAgent, with, without string) {
	t.Helper()
	if prompt := agent.params.Prompt; !strings.Contains(prompt, with) || strings.Contains(prompt, without) {
		t.Fatalf("not with %q and without %q: %q", with, without, prompt)
	}
}

func TestRecoveryUsesTheCatalogOfTheRunnerThatReportedOverload(t *testing.T) {
	o := startOverloadable(t, "")
	agent := o.leadOn("publish once", "custom", "a")
	agent.overloadedTwice(t)
	next := o.switched(agent, "b")
	wantSome(t, o.notices(next), "Custom model `b`")
}

func TestMockOverloadRecoversWithItsOwnCatalogAndCooldown(t *testing.T) {
	o := startOverloadable(t, "mock-1")
	mock := o.leadOn("publish once", "mock", "mock-1")
	mock.emit(t, agents.InputTaken{})
	mock.overloadedTwice(t)
	next := o.switched(mock, "mock-2")
	equal(t, next.params.Prompt, mock.params.Prompt)
	notices := o.notices(next)
	wantCount(t, notices, "Mock model `mock-1` is overloaded. Mock is retrying.", 2)
	wantSome(t, notices, "Continuing on Mock model `mock-2`")
	wantCount(t, notices, "Codex", 0)
	for _, on := range []struct{ runner, model string }{{"mock", "mock-2"}, {"codex", "mock-1"}} {
		equal(t, o.dispatches("worker", "work", ChildSpec{Runner: &on.runner, Model: new("mock-1")}), &on.model)
	}
	dispatches := o.notices(o.root)
	equal(t, len(dispatches), 1)
	wantSome(t, dispatches, "Skipping Mock model `mock-1`")
}

func TestProgressAndUnrelatedRetriesBreakTheOverloadStreak(t *testing.T) {
	o := startOverloadable(t, "")
	o.root.inConversation(t)
	o.root.emit(t, agents.Overloaded)
	o.root.saysText(t, "m", "in progress")
	o.root.emit(t, agents.Overloaded, agents.RetryOther, agents.Overloaded)
	o.endsTurn(o.root)
	o.root.wantNoInput(t)
	notices := o.notices(o.root)
	equal(t, len(notices), 4)
	wantCount(t, notices, "overload", 3)
	events := o.log(o.root.params.SessionID)
	equal(t, len(bodiesOf[*proto.EventLimits](events))+len(bodiesOf[*proto.EventModelChanged](events)), 0)
}

func TestChildContinuesOnceOnThePreferredModelAndKeepsQueuedInput(t *testing.T) {
	o := startOverloadable(t, "a")
	o.configure(proto.Settings{Fallback: proto.Fallback{Enabled: true, Order: []proto.RunnerModel{
		pairOf("mock", "b"), pairOf("codex", "missing"), pairOf("codex", "c"),
	}}})
	settings := o.m.Settings()
	child := o.child("worker", "publish once")
	id := child.params.SessionID
	child.saysText(t, "m", "already published")
	o.send(id, "first")
	child.overloadedTwice(t)
	o.send(id, "second")
	next := o.switched(child, "c")
	wantPrompt(t, next, "Continue", "publish once")
	for _, text := range []string{"first", "second"} {
		next.emit(t, agents.TurnEnded{})
		next.wantInput(t, agents.UserMessage(text))
	}
	equal(t, o.m.Settings(), settings)
	equal(t, o.get(id).Session.SelectedModel, new("c"))
	equal(t, len(bodiesOf[*proto.EventMessageReceived](o.log(o.root.params.SessionID))), 0)
}

func TestDispatchSkipsAnOverloadedModelUntilExpiry(t *testing.T) {
	for _, model := range []string{"", "a"} {
		o := startOverloadable(t, model)
		child := o.child("worker", "work")
		child.overloadedTwice(t)
		running := o.switched(child, "b")
		equal(t, running.params.Prompt, child.params.Prompt)
		o.clock.Advance(599_999)
		for _, requested := range []*string{nil, new("a")} {
			equal(t, o.dispatches("another", "work", ChildSpec{Model: requested}), new("b"))
		}
		o.clock.Advance(1)
		equal(t, o.dispatches("fresh", "work", ChildSpec{}), o.root.params.Model)
	}
}

func TestRecoveryKeepsAnUnansweredFollowUpAndNeverReplaysAToolCall(t *testing.T) {
	o := startOverloadable(t, "a")
	o.root.saysText(t, "m", "published")
	o.send(o.root.params.SessionID, "deploy once")
	o.root.emit(t, agents.TurnEnded{})
	o.root.wantInput(t, agents.UserMessage("deploy once"))
	o.root.overloadedTwice(t)
	second := o.switched(o.root, "b")
	equal(t, second.params.Prompt, "deploy once")
	second.emit(t, callStarted("deploy"))
	second.overloadedTwice(t)
	wantPrompt(t, o.switched(second, "c"), "Continue", "deploy once")
}

func TestTerminalOverloadSwitchesWithoutARetryOrInterrupt(t *testing.T) {
	o := startOverloadable(t, "a")
	o.root.inConversation(t)
	o.send(o.root.params.SessionID, "queued")
	o.root.emit(t, agents.OverloadFailed)
	next := o.switched(o.root, "b")
	equal(t, next.params.Prompt, o.root.params.Prompt)
	next.emit(t, agents.TurnEnded{})
	next.wantInput(t, agents.UserMessage("queued"))
	notices := o.notices(o.root)
	wantCount(t, notices, "Continuing on", 1)
	wantCount(t, notices, "retrying", 0)
}

func TestRecoveryNeverCyclesEvenWhenTheFirstModelBecomesAvailableAgain(t *testing.T) {
	o := startOverloadable(t, "c")
	o.root.overloadedTwice(t)
	second := o.switched(o.root, "a")
	o.clock.Advance(600_000)
	second.inConversation(t)
	second.emit(t, agents.Overloaded, agents.OverloadFailed)
	last := o.switched(second, "b")
	equal(t, last.params.Prompt, o.root.params.Prompt)
	last.inConversation(t)
	last.emit(t, agents.Overloaded, agents.Overloaded)
	o.endsTurn(last)
	last.wantNoInput(t)
	wantSome(t, o.notices(last), "No other Codex model")
}

func TestRecoveryRechecksOtherSessionsBeforeResumingAndRefusesExhaustedDispatch(t *testing.T) {
	o := startOverloadable(t, "a")
	other := o.leadOn("another task", "codex", "b")
	o.root.overloadedTwice(t)
	other.overloadedTwice(t)
	last := o.switched(o.root, "c")
	last.inConversation(t)
	last.emit(t, agents.Overloaded, agents.Overloaded)
	o.endsTurn(last)
	last.wantNoInput(t)
	_, err := o.m.AgentDispatch(o.ctx, other.ref(), "worker", "work", nil, ChildSpec{})
	refused(t, err, core.Conflict, "No other Codex model is available.")
	other.emit(t, agents.TurnEnded{})
	other.wantInput(t, agents.UserMessage(other.params.Prompt))
}

func TestAUserModelChoiceOrADifferentRetryDoesNotDropTheInterruptedTurn(t *testing.T) {
	for _, choice := range []string{"", "c"} {
		o := startOverloadable(t, "")
		o.root.overloadedTwice(t)
		on := "b"
		if choice != "" {
			on = choice
			check(t, o.m.SetModel(o.ctx, o.root.params.SessionID, &choice))
		} else {
			o.root.emit(t, agents.RetryOther)
		}
		equal(t, o.switched(o.root, on).params.Prompt, o.root.params.Prompt)
	}
}

func TestTerminalOverloadResumesOnTheModelChosenBetweenRetries(t *testing.T) {
	o := startOverloadable(t, "a")
	id := o.root.params.SessionID
	o.root.inConversation(t)
	o.root.emit(t, agents.Overloaded)
	o.events(id, 0, func(event *proto.Event) bool {
		return countWith(calinSaid([]*proto.Event{event}), "is retrying") > 0
	})
	check(t, o.m.SetModel(o.ctx, id, new("c")))
	o.root.emit(t, agents.Overloaded, agents.OverloadFailed)
	next := o.switched(o.root, "c")
	equal(t, next.params.Prompt, o.root.params.Prompt)
	wantCount(t, o.notices(o.root), "Skipping", 1)
}

func TestASuccessfulRetryWinsTheInterruptRace(t *testing.T) {
	o := startOverloadable(t, "")
	o.root.overloadedTwice(t)
	o.root.emit(t, agents.RetryFinished)
	o.endsTurn(o.root)
	o.until(o.root.params.SessionID, 0, proto.SessionStatusReview)
	o.root.wantNoInput(t)
	o.wantNoStart()
}

func TestACleanExitInsteadOfTurnEndKeepsTheContinuationAheadOfTheQueue(t *testing.T) {
	o := startOverloadable(t, "a")
	o.root.overloadedTwice(t)
	o.send(o.root.params.SessionID, "queued")
	o.root.emit(t, agents.Exited{})
	next := o.agent()
	equal(t, next.params.Model, new("b"))
	equal(t, next.params.Resume, new("thread"))
	next.emit(t, agents.TurnEnded{})
	next.wantInput(t, agents.UserMessage("queued"))
}

func TestMissingNativeConversationNeverReplaysATask(t *testing.T) {
	o := startOverloadable(t, "a")
	o.root.emit(t, agents.Overloaded, agents.Overloaded)
	o.endsTurn(o.root)
	o.root.wantNoInput(t)
	o.wantNoStart()
	wantSome(t, o.notices(o.root), "no conversation")
}

func TestParentCancellationPreventsARetryingChildFromSwitchingModels(t *testing.T) {
	o := startOverloadable(t, "a")
	child := o.child("worker", "work")
	child.overloadedTwice(t)
	id := child.params.SessionID
	cancelling := async(func() error { return o.m.AgentCancelChild(o.ctx, o.root.ref(), id) })
	child.obeyStop(t)
	check(t, finish(t, cancelling))
	ended := o.get(id).Session
	equal(t, ended.Status, proto.SessionStatusCancelled)
	equal(t, ended.SelectedModel, new("a"))
	o.wantNoStart()
}

func TestUserInterruptOrStopDuringRecoveryCancelsTheSwitch(t *testing.T) {
	for _, stop := range []bool{false, true} {
		o := startOverloadable(t, "")
		id := o.root.params.SessionID
		o.root.overloadedTwice(t)
		if stop {
			stopping := async(func() error { return o.m.Stop(o.ctx, id) })
			o.root.obeyStop(t)
			check(t, finish(t, stopping))
		} else {
			check(t, o.m.Interrupt(o.ctx, id))
			o.endsTurn(o.root)
			o.root.wantNoInput(t)
		}
		o.wantNoStart()
		equal(t, o.get(id).Session.SelectedModel, (*string)(nil))
	}
}

func TestListedModelsCarryTheOutputPriceOfTheirOwnRunner(t *testing.T) {
	o := startOverloadable(t, "")
	prices := func(runner string) map[string]*float64 {
		t.Helper()
		all := o.m.Runners(o.ctx)
		at := slices.IndexFunc(all, func(one proto.RunnerInfo) bool { return one.ID == runner })
		equal(t, []string{all[at].Models[0].ID, all[at].Models[1].ID, all[at].Models[2].ID}, []string{"b", "a", "c"})
		priced := map[string]*float64{}
		for _, model := range all[at].Models {
			priced[model.ID] = model.OutputPrice
		}
		return priced
	}
	none := map[string]*float64{"b": nil, "a": nil, "c": nil}
	equal(t, prices("codex"), none)
	catalog := `{"openai":{"models":{"a":{"cost":{"input":2,"output":8}}}},
		"anthropic":{"models":{"b":{"cost":{"input":4,"output":20}}}}}`
	check(t, o.m.Store().SetModelPrices(o.ctx, []byte(catalog)))
	equal(t, prices("custom"), none)
	equal(t, prices("codex"), map[string]*float64{"b": nil, "a": new(8.0), "c": nil})
}

func TestOnlyARequestOfTheLeadBreaksTheOverloadStreak(t *testing.T) {
	o := startOverloadable(t, "")
	o.root.inConversation(t)
	o.root.emit(t, agents.Overloaded, askFor("p1", ""), agents.Overloaded, subagentAsks("p2"), agents.Overloaded)
	o.root.wantInput(t, decided("p1", proto.PermissionDecisionAllow, nil))
	o.root.wantInput(t, decided("p2", proto.PermissionDecisionAllow, nil))
	o.root.wantInput(t, agents.Interrupt{})
}
