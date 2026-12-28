package manager

import (
	"slices"
	"testing"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/proto"
)

// queueOf is a manager that lets limit root sessions run at once.
func queueOf(t *testing.T, limit uint32) *fixture {
	f := newFixture(t)
	f.limitTo(limit)
	return f
}

func (f *fixture) limitTo(limit uint32) {
	f.t.Helper()
	stored, err := f.m.UpdateSettings(f.ctx, proto.Settings{MaxParallel: &limit})
	check(f.t, err)
	equal(f.t, stored.MaxParallel, &limit)
}

// createAsking is a new puppet session in `ask` mode, so that a test can make it wait on the user.
func (f *fixture) createAsking(prompt string) string {
	f.t.Helper()
	return f.create(requestIn(proto.PermissionModeAsk, prompt, "puppet")).Session.ID
}

// createRunning is a session that finds a slot, with its agent.
func (f *fixture) createRunning(prompt string) (string, *puppetAgent) {
	f.t.Helper()
	id := f.createAsking(prompt)
	return id, f.agentOf(id)
}

// agentOf is the next agent started, which must be that session's.
func (f *fixture) agentOf(id string) *puppetAgent {
	f.t.Helper()
	agent := f.agent()
	equal(f.t, agent.params.SessionID, id)
	return agent
}

// createQueued is a session that finds no slot, once it has its place in the queue.
func (f *fixture) createQueued(prompt string) string {
	f.t.Helper()
	id := f.createAsking(prompt)
	events := f.log(id)
	equal(f.t, events[0].Body, proto.EventBody(&proto.EventSessionStatus{Status: proto.SessionStatusQueued, Reason: new(waitingForSlot)}))
	wantLabels(f.t, events[1:], "user_message:"+prompt)
	f.inQueue(id)
	return id
}

// inQueue waits until the session is in the queue: its driver joins it after the prompt is on
// record, and only then can a freed slot be its own.
func (f *fixture) inQueue(id string) {
	f.t.Helper()
	eventually(f.t, "the session is in the queue", func() bool {
		q := f.m.queue
		q.mu.Lock()
		defer q.mu.Unlock()
		return slices.ContainsFunc(q.waiting, func(w waiter) bool { return w.sessionID == id })
	})
}

func (f *fixture) wantStatuses(ids []string, want ...proto.SessionStatus) {
	f.t.Helper()
	var got []proto.SessionStatus
	for _, id := range ids {
		got = append(got, f.get(id).Session.Status)
	}
	equal(f.t, got, want)
}

const (
	nowQueued    = proto.SessionStatusQueued
	nowRunning   = proto.SessionStatusRunning
	nowWaiting   = proto.SessionStatusWaiting
	nowReview    = proto.SessionStatusReview
	nowCancelled = proto.SessionStatusCancelled
)

func TestTheLimitHoldsAndAFreedSlotStartsTheOldestWaitingSession(t *testing.T) {
	f := queueOf(t, 2)
	a, agentA := f.createRunning("a")
	b, agentB := f.createRunning("b")
	c := f.createQueued("c")
	d := f.createQueued("d")
	e := f.createQueued("e")
	f.wantNoStart()
	all := []string{a, b, c, d, e}
	f.wantStatuses(all, nowRunning, nowRunning, nowQueued, nowQueued, nowQueued)

	// A session that reaches `review` holds no slot: the oldest one starts.
	f.settleTurn(agentA)
	agentC := f.agentOf(c)
	equal(t, agentC.params.Prompt, "c")
	f.wantNoStart()
	f.wantStatuses(all, nowReview, nowRunning, nowRunning, nowQueued, nowQueued)
	wantLabels(t, f.events(c, 0, isLabel("agent_spawned")), "session_status:queued", "user_message:c", "session_status:running", "agent_spawned")

	// Neither does one that waits on the user.
	agentB.emit(t, askFor("p1", ""))
	f.agentOf(d)
	f.wantStatuses(all, nowReview, nowWaiting, nowRunning, nowRunning, nowQueued)

	// Nor one that was stopped.
	stopping := async(func() error { return f.m.Stop(f.ctx, c) })
	agentC.obeyStop(t)
	check(t, finish(t, stopping))
	f.agentOf(e)
	f.wantStatuses(all, nowReview, nowWaiting, nowCancelled, nowRunning, nowRunning)
}

func TestAQueuedSessionCanBeStoppedAndNeverStarts(t *testing.T) {
	f := queueOf(t, 1)
	a, agentA := f.createRunning("a")
	b := f.createQueued("b")
	c := f.createQueued("c")

	check(t, f.m.Stop(f.ctx, b))
	wantLabels(t, f.log(b), "session_status:queued", "user_message:b", "session_status:cancelled")
	refused(t, f.m.Stop(f.ctx, b), core.Conflict, "")
	// There is no turn to interrupt in the queue.
	refused(t, f.m.Interrupt(f.ctx, c), core.Conflict, "")

	// The slot goes past the cancelled session to the next one.
	f.settleTurn(agentA)
	f.agentOf(c)
	f.wantNoStart()
	f.wantStatuses([]string{a, b, c}, nowReview, nowCancelled, nowRunning)
}

func TestRaisingTheLimitStartsWaitingSessionsAtOnceAndLoweringItStopsNone(t *testing.T) {
	f := queueOf(t, 1)
	a, agentA := f.createRunning("a")
	b := f.createQueued("b")
	c := f.createQueued("c")
	d := f.createQueued("d")

	f.limitTo(3)
	first, second := f.agent(), f.agent()
	started := []string{first.params.SessionID, second.params.SessionID}
	slices.Sort(started)
	equal(t, started, []string{b, c})
	f.wantNoStart()
	all := []string{a, b, c, d}
	f.wantStatuses(all, nowRunning, nowRunning, nowRunning, nowQueued)

	f.limitTo(1)
	f.wantStatuses(all, nowRunning, nowRunning, nowRunning, nowQueued)
	// Three run where one may: all of them must end before the next starts.
	f.settleTurn(agentA)
	f.settleTurn(first)
	// The slot of `first` is given back once its driver has gone on from the status.
	eventually(t, "the first two hold no slot", func() bool {
		return !f.m.queue.holds(a) && !f.m.queue.holds(first.params.SessionID)
	})
	equal(t, f.m.queue.holds(d), false)
	f.wantNoStart()
	f.settleTurn(second)
	f.agentOf(d)

	// Out of range is refused, and nothing changes.
	for _, limit := range []uint32{0, 65} {
		_, err := f.m.UpdateSettings(f.ctx, proto.Settings{MaxParallel: &limit})
		refused(t, err, core.Invalid, "")
	}
	equal(t, f.m.Settings().MaxParallel, new(uint32(1)))
}

func TestChildSessionsRunOutsideTheQueue(t *testing.T) {
	f := queueOf(t, 1)
	f.m.SetToolEndpoint("http://127.0.0.1:4680/api/v1/mcp")
	root, lead := f.createRunning("root")
	another := f.createQueued("another root")

	// The limit is reached, and the children start all the same.
	var children []*puppetAgent
	for _, title := range []string{"one", "two", "three"} {
		agent := core.AgentRef{SessionID: root, AgentID: lead.params.AgentID}
		dispatched, err := f.m.AgentDispatch(f.ctx, agent, title, "Do it.", nil, ChildSpec{})
		check(t, err)
		children = append(children, f.agentOf(dispatched.Session.ID))
		f.wantStatuses([]string{dispatched.Session.ID}, nowRunning)
	}
	f.wantStatuses([]string{root, another}, nowRunning, nowQueued)

	// A child that ends frees nothing for a root session.
	child := children[0]
	f.settleTurn(child)
	// Its report comes after it: what the child gives back, it has given back.
	f.events(root, 0, isLabel("message_received:report"))
	f.wantNoStart()
	f.wantStatuses([]string{another}, nowQueued)
}

func TestThePromptOfAQueuedSessionCannotBeTakenBackAndTheSessionStillStarts(t *testing.T) {
	f := queueOf(t, 1)
	a, agentA := f.createRunning("a")
	b := f.createQueued("b")
	prompt := f.log(b)[1].ID

	// The prompt is the session's own state, not a message held back.
	_, err := f.m.WithdrawMessage(f.ctx, b, prompt)
	refused(t, err, core.Conflict, "")
	wantLabels(t, f.log(b), "session_status:queued", "user_message:b")

	f.settleTurn(agentA)
	f.agentOf(b)
	f.wantStatuses([]string{a, b}, nowReview, nowRunning)
}

func TestAMessageWaitingForASlotTakenBackPutsTheSessionBackAsItWas(t *testing.T) {
	f := queueOf(t, 1)
	a, agentA := f.createRunning("a")
	f.settleTurn(agentA)
	b, agentB := f.createRunning("b")
	head := f.get(a).Session.HeadSeq
	f.send(a, "one more thing")
	message := f.until(a, head, nowQueued)[0].ID

	back, err := f.m.WithdrawMessage(f.ctx, a, message)
	check(t, err)
	equal(t, back.Text, "one more thing")
	wantLabels(t, f.until(a, head, nowReview),
		"user_message:one more thing",
		"input_queued:slot",
		"session_status:queued",
		"input_withdrawn",
		"session_status:review",
	)
	// Out of the queue: the slot `b` frees goes to nobody, and `a` gets nothing.
	f.settleTurn(agentB)
	eventually(t, "b holds no slot", func() bool { return !f.m.queue.holds(b) })
	equal(t, f.m.queue.holds(a), false)
	agentA.wantNoInput(t)
	f.wantNoStart()
	f.wantStatuses([]string{a, b}, nowReview, nowReview)
}

func TestASessionThatRunsAgainTakesASlotOrWaitsForOne(t *testing.T) {
	f := queueOf(t, 1)
	a, agentA := f.createRunning("a")
	f.settleTurn(agentA)
	b, agentB := f.createRunning("b")
	both := []string{a, b}

	// From `review`, with the slot taken: queued, and the agent is handed nothing until the session
	// may run.
	head := f.get(a).Session.HeadSeq
	f.send(a, "one more thing")
	events := f.until(a, head, nowQueued)
	wantLabels(t, events, "user_message:one more thing", "input_queued:slot", "session_status:queued")
	equal(t, events[2].Body, proto.EventBody(&proto.EventSessionStatus{Status: nowQueued, Reason: new(waitingForSlot)}))
	agentA.wantNoInput(t)

	// `b` waits on the user: its slot is `a`'s now.
	agentB.emit(t, askFor("p1", ""))
	agentA.wantInput(t, agents.UserMessage("one more thing"))
	f.wantStatuses(both, nowRunning, nowWaiting)

	// From `waiting`, with the slot taken: the answer is on record, the session is queued, and the
	// decision waits with it.
	head = f.get(b).Session.HeadSeq
	f.allow(b, "p1")
	wantLabels(t, f.until(b, head, nowQueued), "permission_resolved:allow:user", "session_status:queued")
	agentB.wantNoInput(t)
	refused(t, f.m.ResolvePermission(f.ctx, b, "p1", proto.PermissionDecisionAllow, nil), core.Conflict, "")

	f.settleTurn(agentA)
	agentB.wantInput(t, decided("p1", proto.PermissionDecisionAllow, nil))
	f.until(b, head, nowRunning)
	f.wantStatuses(both, nowReview, nowRunning)

	// A turn that waits for a slot can still be interrupted.
	head = f.get(b).Session.HeadSeq
	agentB.emit(t, askFor("p2", ""))
	f.until(b, head, nowWaiting)
	f.send(a, "and another")
	agentA.wantInput(t, agents.UserMessage("and another"))
	f.allow(b, "p2")
	f.wantStatuses([]string{b}, nowQueued)
	check(t, f.m.Interrupt(f.ctx, b))
	agentB.wantInput(t, agents.Interrupt{})
	f.settleTurn(agentB)
	f.wantStatuses(both, nowRunning, nowReview)
}

func TestATurnThatEndsWhileItsSessionWaitsForASlotHandsOnTheMessageWithOne(t *testing.T) {
	f := queueOf(t, 1)
	a, agentA := f.createRunning("a")
	// `a` waits on the user: its slot is free for `b`.
	agentA.emit(t, askFor("p1", ""))
	f.until(a, 0, nowWaiting)
	b, agentB := f.createRunning("b")
	both := []string{a, b}
	f.wantStatuses(both, nowWaiting, nowRunning)

	// A message for the turn in progress, then the answer it waited on: without a slot the session is
	// queued.
	f.send(a, "more")
	head := f.get(a).Session.HeadSeq
	f.allow(a, "p1")
	f.wantStatuses([]string{a}, nowQueued)
	// The turn ends meanwhile: the message waits with the session.
	agentA.emit(t, agents.TurnEnded{})
	f.events(a, head, isLabel("agent_status:idle"))
	agentA.wantNoInput(t)
	f.wantStatuses([]string{a}, nowQueued)

	// A free slot starts the next turn on it.
	f.settleTurn(agentB)
	agentA.wantInput(t, agents.UserMessage("more"))
	wantLabels(t, f.events(a, head, isLabel("agent_status:running")),
		"permission_resolved:allow:user",
		"session_status:queued",
		"agent_status:idle",
		"session_status:running",
		"agent_status:running",
	)
	f.wantStatuses(both, nowRunning, nowReview)
}

// crash ends the server with nothing more on record, where a clean exit lets a session's driver end
// before the one that waits for its slot.
func (f *fixture) crash() {
	f.t.Helper()
	f.closed = true
	check(f.t, f.m.store.Close())
	f.m.Shutdown()
}

func TestSessionsQueuedBeforeARestartAreFailedLikeTheOnesThatRan(t *testing.T) {
	f := queueOf(t, 1)
	a, _ := f.createRunning("a")
	b := f.createQueued("b")

	f.crash()

	// The limit is a setting: it is still 1. The queue is not resumed.
	f = f.restart(options{})
	equal(t, f.m.Settings().MaxParallel, new(uint32(1)))
	f.wantStatuses([]string{a, b}, proto.SessionStatusFailed, proto.SessionStatusFailed)
	f.wantNoStart()
	// Continuing one starts it, and its prompt goes with the message.
	f.send(b, "now")
	equal(t, f.agentOf(b).params.Prompt, "b\n\nnow")
}

// isGranted is whether a slot asked for was given; it does not wait.
func isGranted(granted <-chan struct{}) bool {
	select {
	case <-granted:
		return true
	default:
		return false
	}
}

func TestSlotsAreTakenUpToTheLimitAndGivenToTheOldestWaiter(t *testing.T) {
	q := newQueue(2)
	equal(t, q.available("01") && !q.holds("01"), true)
	equal(t, q.tryAcquire("01"), true)
	equal(t, isGranted(q.acquire("02")), true)
	equal(t, q.available("01") && !q.available("05"), true)
	// Holding one already is holding one.
	equal(t, q.tryAcquire("01"), true)
	equal(t, q.tryAcquire("05"), false)
	equal(t, q.holds("05"), false)

	// They join out of order and are served by age.
	fifth, third, fourth := q.acquire("05"), q.acquire("03"), q.acquire("04")
	q.leave("01")
	equal(t, isGranted(third), true)
	equal(t, isGranted(fourth) || isGranted(fifth), false)
	equal(t, q.holds("03") && !q.holds("01"), true)

	// One that gave up is passed over; leaving twice changes nothing.
	q.leave("04")
	q.leave("02")
	q.leave("02")
	equal(t, isGranted(fifth), true)
	equal(t, isGranted(fourth), false)
	equal(t, q.holds("05") && !q.holds("04"), true)
	equal(t, q.tryAcquire("06"), false)
}

func TestAHigherLimitStartsTheWaitingAtOnceAndALowerOneStopsNothing(t *testing.T) {
	q := newQueue(1)
	equal(t, q.tryAcquire("01"), true)
	second, third, fourth := q.acquire("02"), q.acquire("03"), q.acquire("04")
	q.setLimit(3)
	equal(t, isGranted(second) && isGranted(third), true)
	equal(t, isGranted(fourth), false)

	q.setLimit(1)
	equal(t, q.holds("01") && q.holds("02") && q.holds("03"), true)
	// Two must leave before the next one starts.
	q.leave("01")
	q.leave("02")
	equal(t, isGranted(fourth), false)
	q.leave("03")
	equal(t, isGranted(fourth), true)

	// Leaving the queue is not leaving a slot.
	fifth := q.acquire("05")
	q.leave("05")
	equal(t, isGranted(fifth), false)
	q.leave("04")
	equal(t, q.tryAcquire("06"), true)
}
