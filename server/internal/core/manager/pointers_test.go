package manager

import (
	"context"
	"errors"
	"testing"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/core/store"
	"calin/internal/proto"
)

// What a caller hands over by pointer is its own again once the call returned: these tests change
// it then.

func (f *fixture) subscribe(id string) *store.Subscription {
	f.t.Helper()
	sub, err := f.m.store.Subscribe(f.ctx, id, f.headOf(id))
	check(f.t, err)
	f.t.Cleanup(sub.Live.Close)
	return sub
}

func TestADenialIsSentAndShownAsItWasGiven(t *testing.T) {
	f := queueOf(t, 1)
	id, agent := f.createRunning("a")
	agent.emit(t, askFor("p1", ""))
	f.until(id, 0, nowWaiting)
	// It takes the slot: the decision waits for it.
	_, other := f.createRunning("b")
	sub := f.subscribe(id)
	why := "do not write"
	check(t, f.m.ResolvePermission(f.ctx, id, "p1", proto.PermissionDecisionDeny, &why))
	why = "ok to write"
	live, err := sub.Live.Next(f.ctx)
	check(t, err)
	equal(t, live.Body, resolvedAs("p1", proto.PermissionDecisionDeny, proto.DecisionSourceUser, new("do not write")))
	f.settleTurn(other)
	agent.wantInput(t, decided("p1", proto.PermissionDecisionDeny, new("do not write")))
}

func TestTheLeadRunsOnTheModelAndEffortOnRecord(t *testing.T) {
	f := newFixture(t)
	id, agent := f.puppet("first")
	f.settleTurn(agent)
	sub := f.subscribe(id)
	model, effort := "sonnet", proto.EffortHigh
	check(t, f.m.SetModel(f.ctx, id, &model))
	check(t, f.m.SetEffort(f.ctx, id, &effort))
	model, effort = "opus", proto.EffortLow
	for _, want := range []proto.EventBody{
		&proto.EventModelChanged{Model: new("sonnet")}, &proto.EventEffortChanged{Effort: new(proto.EffortHigh)},
	} {
		live, err := sub.Live.Next(f.ctx)
		check(t, err)
		equal(t, live.Body, want)
	}
	started := f.restartedOn(id, agent).params
	equal(t, started.Model, new("sonnet"))
	equal(t, started.Effort, new(proto.EffortHigh))
}

func TestTheStepsShownAreThoseDeclared(t *testing.T) {
	f := newFixture(t)
	id, agent := f.puppet("lead")
	sub := f.subscribe(id)
	todo := &proto.StepTodoManual{ID: "1", Text: "check it", Blocking: true}
	todos := []proto.StepTodo{todo}
	check(t, f.m.AgentSetSteps(f.ctx, agent.ref(), []proto.Step{{Title: "one", State: proto.StepStateRunning, Todos: todos}}))
	todo.Text = "no need"
	todos[0] = &proto.StepTodoAgent{ID: "2", Text: "other"}
	for {
		live, err := sub.Live.Next(f.ctx)
		check(t, err)
		if set, ok := live.Body.(*proto.EventStepsSet); ok {
			equal(t, set.Steps[0].Todos, []proto.StepTodo{&proto.StepTodoManual{ID: "1", Text: "check it", Blocking: true}})
			return
		}
	}
}

// givesUp makes a call whose caller leaves while the session's driver is busy, then lets the driver
// go on once change was made.
func (f *fixture) givesUp(id string, call func(context.Context) error, change func()) {
	f.t.Helper()
	busy, free := make(chan struct{}), make(chan struct{})
	held := async(func() error {
		return f.m.tell(f.ctx, id, func(*driver) error { close(busy); <-free; return nil })
	})
	<-busy
	ctx, cancel := context.WithCancel(f.ctx)
	calling := async(func() error { return call(ctx) })
	queued := func() (waits bool) {
		f.m.withDriver(id, func(h *driverHandle) { waits = !h.commands.isEmpty() })
		return waits
	}
	eventually(f.t, "the command waits for the driver", queued)
	cancel()
	if err := finish(f.t, calling); !errors.Is(err, context.Canceled) {
		f.t.Errorf("the caller got %v", err)
	}
	change()
	close(free)
	check(f.t, finish(f.t, held))
}

func TestACommandDoesWhatWasAskedAfterItsCallerGaveUp(t *testing.T) {
	s := startOnAPI(t, proto.PermissionModeAutonomous)
	web := s.repo("web")
	mode := proto.RepoModeRead
	s.givesUp(s.id, func(ctx context.Context) error {
		_, err := s.m.AttachRepo(ctx, s.id, proto.AttachRepoRequest{RepoID: web.ID, Mode: &mode})
		return err
	}, func() { mode = proto.RepoModeLive })
	attached := s.events(s.id, 0, isLabel("repo_attached:web"))
	equal(t, attached[len(attached)-1].Body.(*proto.EventRepoAttached).Repo.Mode, proto.RepoModeRead)

	lead := core.AgentRef{SessionID: s.id, AgentID: s.agent.params.AgentID}
	repos, effort := []string{"api"}, proto.EffortHigh
	s.givesUp(s.id, func(ctx context.Context) error {
		_, err := s.m.AgentDispatch(ctx, lead, "Child", "Do it.", repos, ChildSpec{Effort: &effort})
		return err
	}, func() { repos[0], effort = "web", proto.EffortLow })
	child := s.fixture.agent()
	equal(t, child.params.Effort, new(proto.EffortHigh))
	equal(t, s.get(child.params.SessionID).Repos[0].Name, "api")
	child.emit(t, agents.TurnEnded{})
}
