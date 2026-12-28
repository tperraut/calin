package manager

import (
	"slices"
	"testing"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/proto"
)

// Taking back a message that still waits (the "Messages" semantics in `calin-proto/src/api.rs`):
// never handed after that, `input_withdrawn` on record, the text as typed and its files given back;
// refused once the agent has it.

// userMessageID is the id of the user's message with that text in the session's log.
func (f *fixture) userMessageID(id, text string) string {
	f.t.Helper()
	events := f.log(id)
	at := slices.IndexFunc(events, isLabel("user_message:"+text))
	if at < 0 {
		f.t.Fatalf("no message %q in the log: %q", text, labels(events))
	}
	return events[at].ID
}

// takesBack withdraws a message sent without files.
func (f *fixture) takesBack(id, messageID, text string) {
	f.t.Helper()
	back, err := f.m.WithdrawMessage(f.ctx, id, messageID)
	check(f.t, err)
	equal(f.t, back, proto.WithdrawnMessage{Text: text})
}

func (f *fixture) refusesWithdrawal(id, messageID string, kind core.ErrorKind) {
	f.t.Helper()
	_, err := f.m.WithdrawMessage(f.ctx, id, messageID)
	refused(f.t, err, kind, "")
}

func TestAHeldMessageTakenBackNeverReachesTheAgent(t *testing.T) {
	f := newFixture(t)
	id, agent := f.writingTurn()
	f.send(id, "second")
	second := f.userMessageID(id, "second")
	f.takesBack(id, second, "second")
	// Once only.
	f.refusesWithdrawal(id, second, core.Conflict)
	// The agent's next step and the end of its turn find nothing to hand.
	agent.emit(t, callStarted("t1"), agents.TurnEnded{})

	events := f.until(id, 0, proto.SessionStatusReview)
	wantLabels(t, events[4:],
		"item_started",
		"user_message:second",
		"input_queued:nextstep",
		"input_withdrawn",
		"item_started",
		"agent_status:idle",
		"session_status:review",
	)
	// The message stays in the log; what follows names it.
	equal(t, events[5].ID, second)
	equal(t, events[7].Body, proto.EventBody(&proto.EventInputWithdrawn{InputID: second}))
	equal(t, events[7].ParentID, &second)
	agent.wantNoInput(t)
}

func TestAMessageTheAgentWasWrittenOrHasCannotBeTakenBack(t *testing.T) {
	f := newFixture(t)
	id, agent := f.callingTurn()
	// The prompt started the turn: it never waited.
	f.refusesWithdrawal(id, f.userMessageID(id, "first"), core.Conflict)
	// Written while a tool call runs: it is the agent's to read.
	f.send(id, "second")
	agent.wantInput(t, agents.UserMessage("second"))
	second := f.userMessageID(id, "second")
	f.refusesWithdrawal(id, second, core.Conflict)
	agent.emit(t, agents.InputTaken{})
	f.events(id, 0, isLabel("input_handed"))
	f.refusesWithdrawal(id, second, core.Conflict)
	if all := labels(f.log(id)); slices.Contains(all, "input_withdrawn") {
		t.Fatal(all)
	}
}

func TestOnlyAMessageOfTheUsersInTheSessionCanBeTakenBack(t *testing.T) {
	f := newFixture(t)
	id, _ := f.writingTurn()
	f.refusesWithdrawal(id, "unknown", core.Missing)
	// An event of the agent's is no message of the user's.
	events := f.log(id)
	started := events[slices.IndexFunc(events, isLabel("item_started"))]
	f.refusesWithdrawal(id, started.ID, core.Missing)
	// Nor is the user's message of another session.
	f.send(id, "second")
	second := f.userMessageID(id, "second")
	f.refusesWithdrawal(f.session("other", ""), second, core.Missing)
	f.refusesWithdrawal("no-such-session", second, core.NotFound)
}

func TestAMessageWaitingForTheTurnToEndTakenBackLeavesTheSessionToRest(t *testing.T) {
	f := newFixture(t)
	id, agent := f.workingOn("puppet", textItem("i1"))
	f.send(id, "second")
	f.takesBack(id, f.userMessageID(id, "second"), "second")
	agent.emit(t, agents.TurnEnded{})

	events := f.until(id, 0, proto.SessionStatusReview)
	wantLabels(t, events[4:],
		"item_started",
		"user_message:second",
		"input_queued:turnend",
		"input_withdrawn",
		"agent_status:idle",
		"session_status:review",
	)
	agent.wantNoInput(t)
}

func TestAHeldMessageAStopDroppedIsNeverHandedAndCanBeTakenBack(t *testing.T) {
	f := newFixture(t)
	id, agent := f.writingTurn()
	f.send(id, "second")
	stopping := async(func() error { return f.m.Stop(f.ctx, id) })
	agent.obeyStop(t)
	check(t, finish(t, stopping))

	f.takesBack(id, f.userMessageID(id, "second"), "second")
	// The next message continues the session with itself alone.
	f.send(id, "third")
	equal(t, f.agent().params.Prompt, "third")
}

func TestAHeldMessageARestartDroppedIsNeverHandedAndCanBeTakenBack(t *testing.T) {
	f := newFixture(t)
	id, _ := f.writingTurn()
	f.send(id, "second")
	second := f.userMessageID(id, "second")
	f = f.restart(options{})

	// Like every input that waited: the session failed with the restart, and nothing hands the
	// message any more.
	equal(t, f.get(id).Session.Status, proto.SessionStatusFailed)
	f.takesBack(id, second, "second")
	f.send(id, "after the restart")
	equal(t, f.agent().params.Prompt, "after the restart")
	events := f.log(id)
	for _, handed := range bodiesOf[*proto.EventInputHanded](events) {
		if handed.InputID == second {
			t.Fatal(labels(events))
		}
	}
}

func TestAMessageTakenBackStaysTakenBackAcrossARestart(t *testing.T) {
	f := newFixture(t)
	id, _ := f.writingTurn()
	f.send(id, "second")
	second := f.userMessageID(id, "second")
	f.takesBack(id, second, "second")
	f = f.restart(options{})

	f.refusesWithdrawal(id, second, core.Conflict)
	f.send(id, "after the restart")
	equal(t, f.agent().params.Prompt, "after the restart")
}
