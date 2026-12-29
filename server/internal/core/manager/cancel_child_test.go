package manager

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/proto"
)

const toolsBase = "http://127.0.0.1:4680/api/v1/mcp"

// caller is the agent as it calls Calin's tools.
func (a *puppetAgent) caller() core.AgentRef {
	return core.AgentRef{SessionID: a.params.SessionID, AgentID: a.params.AgentID}
}

func (a *puppetAgent) sessionID() string { return a.params.SessionID }

// teamLead is the agent of a root session ("start") with a repo to write in, its first turn running:
// children are dispatched from it.
func teamLead(t *testing.T) (*fixture, *puppetAgent) {
	t.Helper()
	f := newFixture(t)
	f.m.SetToolEndpoint(toolsBase)
	f.createIn("start", attach(f.register(t.TempDir(), "api")))
	return f, f.agent()
}

// childOf is the agent of a child dispatched by parent, in that role unless it is empty.
func (f *fixture) childOf(parent *puppetAgent, title, role string) *puppetAgent {
	f.t.Helper()
	spec := ChildSpec{}
	if role != "" {
		spec.Role = &role
	}
	dispatched, err := f.m.AgentDispatch(f.ctx, parent.caller(), title, "Do the thing.", nil, spec)
	check(f.t, err)
	child := f.agent()
	equal(f.t, child.sessionID(), dispatched.Session.ID)
	f.events(child.sessionID(), 0, isLabel("agent_spawned"))
	return child
}

func (f *fixture) wantAllAt(status proto.SessionStatus, of ...*puppetAgent) {
	f.t.Helper()
	for _, agent := range of {
		equal(f.t, f.get(agent.sessionID()).Session.Status, status)
	}
}

// caughtUp waits until the session's driver has done all it was told so far.
func (f *fixture) caughtUp(id string) {
	f.t.Helper()
	check(f.t, f.m.tell(f.ctx, id, func(*driver) error { return nil }))
}

func (f *fixture) sentBy(agent *puppetAgent) int {
	f.t.Helper()
	return len(bodiesOf[*proto.EventMessageSent](f.log(agent.sessionID())))
}

func (f *fixture) cancelChild(parent, child *puppetAgent) error {
	return f.m.AgentCancelChild(f.ctx, parent.caller(), child.sessionID())
}

func planAndShip(ship proto.StepState) []proto.Step {
	return []proto.Step{{Title: "Plan", State: proto.StepStateDone}, {Title: "Ship", State: ship}}
}

func (f *fixture) endTurnOf(agent *puppetAgent) {
	f.t.Helper()
	after := f.get(agent.sessionID()).Session.HeadSeq
	agent.emit(f.t, agents.TurnEnded{})
	f.until(agent.sessionID(), after, proto.SessionStatusReview)
}

func TestALeadCancelsItsBusyChildWhichReportsOnceAndNeverStartsAgain(t *testing.T) {
	f, root := teamLead(t)
	child := f.childOf(root, "Busy", "")
	outcome, err := f.m.AgentSendMessage(f.ctx, root.caller(), child.sessionID(), "Also do this.", false)
	check(t, err)
	equal(t, outcome, NoteOutcome{State: NoteDelivered})
	f.events(child.sessionID(), 0, isLabel("message_received:note"))

	cancelling := async(func() error { return f.cancelChild(root, child) })
	child.obeyStop(t)
	check(t, finish(t, cancelling))
	f.wantAllAt(proto.SessionStatusCancelled, child)
	root.emit(t, agents.TurnEnded{})
	handed, ok := root.input(t).(agents.UserMessage)
	if !ok || !strings.HasPrefix(string(handed), "[Calin] Report from child session \"Busy\" (cancelled)") {
		t.Fatalf("not a report: %q", handed)
	}
	equal(t, f.sentBy(child), 1)

	head := f.get(child.sessionID()).Session.HeadSeq
	outcome, err = f.m.AgentSendMessage(f.ctx, root.caller(), child.sessionID(), "Still there?", false)
	check(t, err)
	equal(t, outcome, NoteOutcome{State: NoteUnread, Status: proto.SessionStatusCancelled})
	f.events(child.sessionID(), head, isLabel("message_received:note"))
	f.caughtUp(child.sessionID())
	f.wantAllAt(proto.SessionStatusCancelled, child)
	child.wantNoInput(t)
	f.wantNoStart()

	refused(t, f.cancelChild(root, child), core.Conflict, "the session is cancelled")
	check(t, f.m.AgentSetSteps(f.ctx, root.caller(), planAndShip(proto.StepStateDone)))
}

func TestOnlyTheAgentThatDispatchedAChildMayCancelIt(t *testing.T) {
	f, root := teamLead(t)
	planner := f.childOf(root, "Plan", "planner")
	coder := f.childOf(planner, "Code", "coder")
	sibling := f.childOf(root, "Other", "coder")
	_, stranger := f.puppet("elsewhere")
	f.events(stranger.sessionID(), 0, isLabel("agent_spawned"))

	refuse := func(by core.AgentRef, target string, kind core.ErrorKind) string {
		t.Helper()
		err := f.m.AgentCancelChild(f.ctx, by, target)
		refused(t, err, kind, "")
		return err.Error()
	}
	refuse(root.caller(), root.sessionID(), core.Conflict)
	refuse(planner.caller(), root.sessionID(), core.Conflict)
	refuse(coder.caller(), planner.sessionID(), core.Conflict)
	refuse(planner.caller(), sibling.sessionID(), core.Conflict)
	// Another task's child is not one the caller may even know of.
	refuse(stranger.caller(), planner.sessionID(), core.Missing)
	refuse(core.AgentRef{SessionID: root.sessionID(), AgentID: "01STALEAGENT"}, planner.sessionID(), core.Conflict)
	grandchild := refuse(root.caller(), coder.sessionID(), core.Conflict)
	wantParts(t, grandchild, fmt.Sprintf(`"Plan" (session %s)`, planner.sessionID()))

	unknown := refuse(root.caller(), "01NOSUCHSESSION", core.Missing)
	wantParts(t, unknown,
		planner.sessionID()+` ("Plan", running)`,
		sibling.sessionID()+` ("Other", running)`,
	)
	wantNoParts(t, unknown, coder.sessionID())
	f.wantAllAt(proto.SessionStatusRunning, root, planner, coder, sibling, stranger)
}

func TestAChildThatAlreadyFinishedIsNotCancelled(t *testing.T) {
	f, root := teamLead(t)
	child := f.childOf(root, "Quick", "")
	f.endTurnOf(child)
	refused(t, f.cancelChild(root, child), core.Conflict, `"Quick" already came to rest (review) and reported: there is nothing to cancel`)
	f.wantAllAt(proto.SessionStatusReview, child)
	child.wantNoInput(t)
}

func TestCancellingAChildCancelsItsChildrenAtWorkAndOnlyItReports(t *testing.T) {
	f, root := teamLead(t)
	planner := f.childOf(root, "Plan", "planner")
	first := f.childOf(planner, "First", "coder")
	second := f.childOf(planner, "Second", "coder")

	cancelling := async(func() error { return f.cancelChild(planner, first) })
	first.obeyStop(t)
	check(t, finish(t, cancelling))
	f.wantAllAt(proto.SessionStatusCancelled, first)
	f.events(planner.sessionID(), 0, isLabel("message_received:report"))

	cancelling = async(func() error { return f.cancelChild(root, planner) })
	planner.obeyStop(t)
	second.obeyStop(t)
	check(t, finish(t, cancelling))
	f.wantAllAt(proto.SessionStatusCancelled, planner, second)
	equal(t, f.sentBy(second), 0)
	f.events(root.sessionID(), 0, isLabel("message_received:report"))
	f.caughtUp(root.sessionID())
	received := bodiesOf[*proto.EventMessageReceived](f.log(root.sessionID()))
	reports := slices.DeleteFunc(received, func(one *proto.EventMessageReceived) bool {
		return one.Message.FromSessionID != planner.sessionID()
	})
	equal(t, len(reports), 1)
	check(t, f.m.AgentSetSteps(f.ctx, root.caller(), planAndShip(proto.StepStateDone)))
}

func TestTheLeadCannotMarkEveryStepDoneWhileASessionOfItsTeamIsAtWork(t *testing.T) {
	f, root := teamLead(t)
	planner := f.childOf(root, "Plan", "planner")
	coder := f.childOf(planner, "Code", "coder")
	f.endTurnOf(planner)

	early := f.m.AgentSetSteps(f.ctx, root.caller(), planAndShip(proto.StepStateDone))
	refused(t, early, core.Conflict, "")
	wantParts(t, early.Error(), coder.sessionID()+` ("Code", running`, planner.sessionID(), "send_message")
	equal(t, len(f.get(root.sessionID()).Steps), 0)
	check(t, f.m.AgentSetSteps(f.ctx, root.caller(), planAndShip(proto.StepStateRunning)))

	f.endTurnOf(coder)
	// Its report starts a turn of the planner's.
	planner.input(t)
	f.endTurnOf(planner)
	check(t, f.m.AgentSetSteps(f.ctx, root.caller(), planAndShip(proto.StepStateDone)))
}
