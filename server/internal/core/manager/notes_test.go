package manager

import (
	"testing"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/proto"
)

// note sends one of from's agent, and says what became of it.
func (f *fixture) note(from *played, to, text string) NoteOutcome {
	f.t.Helper()
	outcome, err := f.m.AgentSendMessage(f.ctx, from.ref, to, text, false)
	check(f.t, err)
	return outcome
}

func (f *fixture) noteRefused(from *played, to, text string, kind core.ErrorKind, parts ...string) {
	f.t.Helper()
	_, err := f.m.AgentSendMessage(f.ctx, from.ref, to, text, false)
	refusedSaying(f.t, err, kind, parts...)
}

func TestNotesGoToTheParentToAChildAndToTheUser(t *testing.T) {
	f := newTree(t)
	root := f.root
	child, other := f.dispatch("Write the docs"), f.dispatch("Other")

	// Down: to a child that is busy, so it waits for the child's turn to end.
	before := f.head(child.id)
	equal(t, f.note(root, child.id, "Use tabs.\nNot spaces."), NoteOutcome{State: NoteDelivered})
	got := receivedIn(f.untilLabel(child.id, before, "message_received:note"))[0]
	sent := sentIn(f.log(root.id))
	last := sent[len(sent)-1]
	equal(t, got.message, last.message)
	equal(t, got.message, proto.AgentMessage{
		ID: got.message.ID, Kind: proto.MessageKindNote, Body: "Use tabs.\nNot spaces.", TS: got.message.TS,
		FromSessionID: root.id, FromAgentID: &root.ref.AgentID, ToSessionID: child.id, ToAgentID: &child.ref.AgentID,
	})
	equal(t, last.event.AgentID, &root.ref.AgentID)
	equal(t, got.event.ParentID, &last.event.ID)
	child.wantNoInput(t)
	child.emit(t, agents.TurnEnded{})
	equal(t, child.message(), "[Calin] Note from the session that dispatched you (\"start\")\n\nUse tabs.\nNot spaces.")

	// Up: from the child to the agent that dispatched it, which is busy too.
	before = f.head(root.id)
	equal(t, f.note(child, "parent", "Half way."), NoteOutcome{State: NoteDelivered})
	got = receivedIn(f.untilLabel(root.id, before, "message_received:note"))[0]
	equal(t, got.message.FromSessionID, child.id)
	equal(t, got.message.ToAgentID, &root.ref.AgentID)
	root.wantNoInput(t)
	root.emit(t, agents.TurnEnded{})
	equal(t, root.message(), "[Calin] Note from child session \"Write the docs\" (id "+child.id+")\n\nHalf way.")

	f.wantNotesForTheUser(child)
	f.wantRecipientsRefused(child, other)

	// A note to a session that is over is recorded, and the sender is told.
	f.stopObeyed(other.id, other)
	before = f.head(other.id)
	equal(t, f.note(root, other.id, "too late"), NoteOutcome{NoteUnread, proto.SessionStatusCancelled})
	wantLabels(t, f.untilLabel(other.id, before, "message_received:note"), "message_received:note")
	eventually(t, "the driver that got the note is done", func() bool { return !f.m.hasDriver(other.id) })
	equal(t, f.head(other.id), before+1)
	f.wantStatus(other.id, proto.SessionStatusCancelled)
	f.wantNoStart()
}

// wantNotesForTheUser checks that a note to the user is on record where the user reads, and that
// nobody is handed anything.
func (f *tree) wantNotesForTheUser(child *played) {
	t, root := f.t, f.root
	t.Helper()
	before := len(f.log(root.id))
	equal(t, f.note(root, "user", "FYI: the docs are in progress."), NoteOutcome{State: NoteShown})
	tail := f.log(root.id)[before:]
	wantLabels(t, tail, "message_sent:note", "message_received:note")
	sent, got := sentIn(tail)[0], receivedIn(tail)[0]
	equal(t, got.message, sent.message)
	equal(t, got.message.ToSessionID, root.id)
	equal(t, got.message.ToAgentID, (*string)(nil))
	equal(t, sent.event.AgentID, &root.ref.AgentID)
	equal(t, got.event.AgentID, (*string)(nil))
	equal(t, got.event.ParentID, &sent.event.ID)
	root.wantNoInput(t)
	child.wantNoInput(t)

	// A child's note to the user is on record in the child.
	before = len(f.log(child.id))
	equal(t, f.note(child, "user", "hello"), NoteOutcome{State: NoteShown})
	wantLabels(t, f.log(child.id)[before:], "message_sent:note", "message_received:note")
}

// wantRecipientsRefused checks that nobody outside the team can be written to.
func (f *tree) wantRecipientsRefused(child, other *played) {
	f.t.Helper()
	root := f.root
	f.noteRefused(root, "parent", "hi", core.Missing, "has no parent")
	f.noteRefused(root, unknownID, "hi", core.Missing, "is not `parent`, `user` or the id of a session of your team",
		child.id+` ("Write the docs")`, other.id+` ("Other")`)
	// Not itself: its team is everyone else.
	f.noteRefused(child, child.id, "hi", core.Missing, root.id+` ("start")`, other.id+` ("Other")`)
	f.noteRefused(root, "user", " ", core.Invalid)
	f.noteRefused(root, " ", "hi", core.Invalid)
}

func TestSiblingsWriteToEachOtherAndAskQuestions(t *testing.T) {
	f := newTree(t)
	root := f.root
	a, b := f.dispatch("Part A"), f.dispatch("Part B")

	// A question from one sibling to the other, by id.
	before := f.head(b.id)
	outcome, err := f.m.AgentSendMessage(f.ctx, a.ref, b.id, "Which port?", true)
	check(t, err)
	equal(t, outcome, NoteOutcome{State: NoteDelivered})
	got := receivedIn(f.untilLabel(b.id, before, "message_received:question"))[0].message
	equal(t, got.Kind, proto.MessageKindQuestion)
	equal(t, got.ToAgentID, &b.ref.AgentID)
	b.emit(t, agents.TurnEnded{})
	equal(t, b.message(), "[Calin] Question from \"Part A\" (session "+a.id+") of your team. Answer it with send_message to `"+a.id+"`.\n\nWhich port?")
	// The answer, as a note back, and a note to the root by its id.
	equal(t, f.note(b, a.id, "4680."), NoteOutcome{State: NoteDelivered})
	f.untilLabel(a.id, 0, "message_received:note")
	a.emit(t, agents.TurnEnded{})
	equal(t, a.message(), "[Calin] Note from \"Part B\" (session "+b.id+") of your team\n\n4680.")
	equal(t, f.note(a, root.id, "Done soon."), NoteOutcome{State: NoteDelivered})
	f.untilLabel(root.id, 0, "message_received:note")
	root.emit(t, agents.TurnEnded{})
	endsWith(t, root.message(), "of your team\n\nDone soon.")
	// Questions to the user go through ask_user.
	_, err = f.m.AgentSendMessage(f.ctx, a.ref, "user", "Why?", true)
	refused(t, err, core.Invalid, "")

	// The graph has the question as its own edge, and counts per agent.
	graph := f.graph(root.id)
	nodeA, nodeB := nodeByID(t, graph, "agent:"+a.ref.AgentID), nodeByID(t, graph, "agent:"+b.ref.AgentID)
	var questions []proto.GraphEdge
	for _, edge := range graph.Edges {
		if edge.Kind == proto.EdgeKindQuestion {
			questions = append(questions, edge)
		}
	}
	equal(t, len(questions), 1)
	equal(t, []string{questions[0].From, questions[0].To}, []string{nodeA.ID, nodeB.ID})
	equal(t, questions[0].Label, new("Which port?"))
	// A: its brief, the question, the answer and its note to the root.
	equal(t, nodeA.MessageCount, new(uint32(4)))
	equal(t, nodeA.ToolCallCount, new(uint32(0)))
	equal(t, nodeByID(t, graph, "agent:"+root.ref.AgentID).MessageCount, new(uint32(3)))
}
