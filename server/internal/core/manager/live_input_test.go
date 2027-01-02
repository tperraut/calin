package manager

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"calin/internal/agents"
	"calin/internal/proto"
)

// Input for a lead whose turn runs: for an agent that takes it mid-turn, held by Calin until a tool
// call of the agent's own runs and written then; queued with what it waits for otherwise. An
// interrupt runs what waits, and an interrupt the agent ignores restarts it.

// workingOn is a new session whose agent works on that item of its first turn.
func (f *fixture) workingOn(runner string, item proto.Item) (string, *puppetAgent) {
	f.t.Helper()
	id := f.session("first", runner)
	agent := f.agent()
	if runner == livePuppet {
		agent.emit(f.t, agents.InputTaken{})
	}
	agent.event(f.t, &proto.EventItemStarted{Item: item})
	f.events(id, 0, isLabel("item_started"))
	return id, agent
}

// callingTurn is a turn whose agent reads what it is written when its tool call returns.
func (f *fixture) callingTurn() (string, *puppetAgent) {
	f.t.Helper()
	return f.workingOn(livePuppet, runningCall("t1"))
}

// writingTurn is a turn whose agent reads nothing before its next tool call returns.
func (f *fixture) writingTurn() (string, *puppetAgent) {
	f.t.Helper()
	return f.workingOn(livePuppet, textItem("i1"))
}

func runningCall(id string) proto.Item {
	return toolItem(id, proto.ToolKindExecute, proto.ItemStatusRunning)
}

func callStarted(id string) agents.Event {
	return agents.Event{Body: &proto.EventItemStarted{Item: runningCall(id)}}
}

func isStarted(itemID string) func(*proto.Event) bool {
	return func(event *proto.Event) bool {
		body, ok := event.Body.(*proto.EventItemStarted)
		return ok && body.Item.ID == itemID
	}
}

func closedItem(events []*proto.Event, itemID string) *proto.Item {
	for _, body := range bodiesOf[*proto.EventItemCompleted](events) {
		if body.Item.ID == itemID {
			return &body.Item
		}
	}
	return nil
}

func TestAMessageWhileAToolCallRunsGoesAtOnceToAnAgentThatTakesIt(t *testing.T) {
	f := newFixture(t)
	id, agent := f.callingTurn()
	f.send(id, "second")
	// Written at once: the agent reads it when the call returns.
	agent.wantInput(t, agents.UserMessage("second"))
	// Read at the agent's next step, in the same turn.
	agent.emit(t, agents.InputTaken{}, startItem("i2"), agents.TurnEnded{})

	events := f.until(id, 0, proto.SessionStatusReview)
	wantLabels(t, events,
		"session_status:queued",
		"user_message:first",
		"session_status:running",
		"agent_spawned",
		"item_started",
		"user_message:second",
		"input_queued:nextstep:written",
		"input_handed",
		// One turn: no rest in between.
		"item_started",
		"agent_status:idle",
		"session_status:review",
	)
	message := events[5].ID
	equal(t, events[6].Body, proto.EventBody(&proto.EventInputQueued{InputID: message, Until: proto.InputWaitNextStep, Written: new(true)}))
	equal(t, events[7].Body, proto.EventBody(&proto.EventInputHanded{InputID: message}))
	equal(t, events[7].AgentID, new(leadIn(t, events)))
	// What the agent does once it read the message answers it.
	for _, event := range events[6:9] {
		equal(t, event.ParentID, &message)
	}
	// Written once.
	agent.wantNoInput(t)
}

func TestAPendingModelChangeHoldsInputEvenDuringALiveToolCall(t *testing.T) {
	f := newFixture(t)
	id, agent := f.callingTurn()
	check(t, f.m.SetModel(f.ctx, id, new("sonnet")))
	f.send(id, "second")
	agent.wantNoInput(t)
	agent.emit(t, agents.TurnEnded{})
	agent.obeyStop(t)
	second := f.agent()
	equal(t, second.params.Model, new("sonnet"))
	equal(t, second.params.Prompt, "second")
	second.emit(t, agents.InputTaken{}, agents.TurnEnded{})
	inputs := slices.DeleteFunc(labels(f.until(id, 0, proto.SessionStatusReview)), func(label string) bool {
		return !strings.HasPrefix(label, "input_")
	})
	equal(t, inputs, []string{"input_queued:turnend", "input_handed"})
}

func TestRestoringTheRunningModelReleasesAHeldMessageToTheLiveToolCall(t *testing.T) {
	f := newFixture(t)
	id, agent := f.writingTurn()
	f.send(id, "second")
	check(t, f.m.SetModel(f.ctx, id, new("sonnet")))
	agent.emit(t, callStarted("t1"), startItem("i2"))
	f.events(id, 0, isStarted("i2"))
	agent.wantNoInput(t)
	check(t, f.m.SetModel(f.ctx, id, nil))
	agent.wantInput(t, agents.UserMessage("second"))
}

func TestAMessageTheTurnEndedBeforeReadingRunsInATurnOfItsOwnWithNoRest(t *testing.T) {
	f := newFixture(t)
	id, agent := f.callingTurn()
	f.send(id, "second")
	agent.wantInput(t, agents.UserMessage("second"))
	// The turn ends before the agent read it: the agent reads it in a turn it starts by itself, and
	// nothing is written to it again.
	agent.emit(t, agents.TurnEnded{}, agents.InputTaken{}, startItem("i2"), agents.TurnEnded{})

	events := f.until(id, 0, proto.SessionStatusReview)
	wantLabels(t, events[4:],
		"item_started",
		"user_message:second",
		"input_queued:nextstep:written",
		// One turn ends and the message's begins: the session stays running.
		"agent_status:idle",
		"agent_status:running",
		"input_handed",
		"item_started",
		"agent_status:idle",
		"session_status:review",
	)
	equal(t, events[8].ParentID, &events[5].ID)
	equal(t, events[10].ParentID, &events[5].ID)
	agent.wantNoInput(t)
}

// mergingCLI is the part of Claude Code that reads messages written during a turn that ends before
// it reads them: it takes them all in one turn of its own, and echoes each one that has a `uuid`,
// else the turn as one (fixtures/claude/2.1.352/merged-messages and merged-messages-without-ids).
const mergingCLI = `#!/bin/sh
next() { while IFS= read -r line; do case "$line" in *'"type":"user"'*) return ;; esac; done; exit 1; }
echo_read() { echo '{"type":"user","isReplay":true}'; }
echo '{"type":"system","subtype":"init","session_id":"s"}'
next; echo_read
echo '{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Bash","input":{}}]}}'
known=0
for message in second third fourth; do
  next
  case "$line" in *'"uuid":"'*) known=$((known + 1)) ;; esac
done
echo '{"type":"result","subtype":"success"}'
[ "$known" -gt 0 ] || known=1
while [ "$known" -gt 0 ]; do echo_read; known=$((known - 1)); done
echo '{"type":"assistant","message":{"content":[{"type":"text","text":"Read all three."}]}}'
echo '{"type":"result","subtype":"success"}'
cat > /dev/null
`

func TestMessagesTheAgentReadsTogetherAfterItsTurnLeaveItAtRest(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "claude")
	check(t, os.WriteFile(bin, []byte(mergingCLI), 0o700))
	f := start(t, t.TempDir(), options{runners: []agents.Runner{agents.ClaudeRunner{Bin: bin}}})
	id := f.session("first", agents.ClaudeID)
	f.events(id, 0, isStarted("t1"))
	for _, text := range []string{"second", "third", "fourth"} {
		f.send(id, text)
	}
	events := f.until(id, 0, proto.SessionStatusReview)
	handed := slices.DeleteFunc(labels(events), func(label string) bool { return label != "input_handed" })
	equal(t, len(handed), 3)
}

func TestAMessageWhileTheAgentWritesWaitsInCalinUntilAToolCallOfItsOwnRuns(t *testing.T) {
	f := newFixture(t)
	id, agent := f.writingTurn()
	f.send(id, "second")
	// Nothing reads it before the agent's next tool call returns: Calin holds it until one runs, so
	// that it can still be taken back.
	agent.wantNoInput(t)
	agent.emit(t, callStarted("t1"))
	agent.wantInput(t, agents.UserMessage("second"))
	agent.emit(t, agents.InputTaken{}, startItem("i2"), agents.TurnEnded{})

	events := f.until(id, 0, proto.SessionStatusReview)
	wantLabels(t, events[4:],
		"item_started",
		"user_message:second",
		"input_queued:nextstep",
		"item_started",
		"input_queued:nextstep:written",
		"input_handed",
		"item_started",
		"agent_status:idle",
		"session_status:review",
	)
	agent.wantNoInput(t)
}

func TestMessagesStillHeldWhenTheTurnEndsStartTheNextTurnInOrder(t *testing.T) {
	f := newFixture(t)
	id, agent := f.writingTurn()
	f.send(id, "second")
	f.send(id, "third")
	agent.wantNoInput(t)
	agent.emit(t, agents.TurnEnded{})
	// The oldest starts the next turn; the next one waits for that turn's first tool call, as it
	// would have in the turn before.
	agent.wantInput(t, agents.UserMessage("second"))
	agent.emit(t, agents.InputTaken{})
	f.events(id, 0, isLabel("input_handed"))
	agent.wantNoInput(t)
	agent.emit(t, callStarted("t2"))
	agent.wantInput(t, agents.UserMessage("third"))
	agent.emit(t, agents.InputTaken{}, agents.TurnEnded{})

	events := f.until(id, 0, proto.SessionStatusReview)
	wantLabels(t, events[4:],
		"item_started",
		"user_message:second",
		"input_queued:nextstep",
		"user_message:third",
		"input_queued:nextstep",
		"agent_status:idle",
		"agent_status:running",
		"input_handed",
		"item_started",
		"input_queued:nextstep:written",
		"input_handed",
		"agent_status:idle",
		"session_status:review",
	)
	agent.wantNoInput(t)
}

func TestAnInterruptKeepsAHeldMessageOutOfTheEndingTurnForTheNextOne(t *testing.T) {
	f := newFixture(t)
	id, agent := f.writingTurn()
	f.send(id, "second")
	check(t, f.m.Interrupt(f.ctx, id))
	agent.wantInput(t, agents.Interrupt{})
	// A call that starts while the turn ends gets nothing.
	agent.emit(t, callStarted("t1"), agents.TurnEnded{})
	agent.wantInput(t, agents.UserMessage("second"))
	agent.emit(t, agents.InputTaken{}, agents.TurnEnded{})

	events := f.until(id, 0, proto.SessionStatusReview)
	if slices.Contains(labels(events), "input_queued:nextstep:written") {
		t.Fatal(labels(events))
	}
	wantLabels(t, events[len(events)-5:],
		"agent_status:idle",
		"agent_status:running",
		"input_handed",
		"agent_status:idle",
		"session_status:review",
	)
}

func TestAMessageForAnAgentThatCannotTakeItMidTurnIsQueuedUntilTheTurnEnds(t *testing.T) {
	f := newFixture(t)
	id, agent := f.workingOn("puppet", textItem("i1"))
	f.send(id, "second")
	agent.wantNoInput(t)
	agent.emit(t, agents.TurnEnded{})
	agent.wantInput(t, agents.UserMessage("second"))
	agent.emit(t, agents.TurnEnded{})
	events := f.until(id, 0, proto.SessionStatusReview)
	wantLabels(t, events[4:],
		"item_started",
		"user_message:second",
		"input_queued:turnend",
		"agent_status:idle",
		"agent_status:running",
		// Handed over with the next turn's start.
		"input_handed",
		"agent_status:idle",
		"session_status:review",
	)
}

func TestAMessageDuringAnInterruptedTurnWaitsForItsEndThenRunsAtOnce(t *testing.T) {
	f := newFixture(t)
	id, agent := f.callingTurn()
	check(t, f.m.Interrupt(f.ctx, id))
	agent.wantInput(t, agents.Interrupt{})
	// The turn is on its way out: the message is not written into it.
	f.send(id, "after")
	agent.wantNoInput(t)
	agent.emit(t, agents.TurnEnded{})
	agent.wantInput(t, agents.UserMessage("after"))
	agent.emit(t, agents.InputTaken{}, agents.TurnEnded{})
	events := f.until(id, 0, proto.SessionStatusReview)
	wantLabels(t, events[4:],
		"item_started",
		"user_message:after",
		"input_queued:turnend",
		"agent_status:idle",
		"agent_status:running",
		"input_handed",
		"agent_status:idle",
		"session_status:review",
	)
}

// impatient is a server whose interrupted turns get little time to end.
func impatient(t *testing.T) *fixture {
	return start(t, t.TempDir(), options{config: func(c *Config) { c.InterruptGrace = 200 * time.Millisecond }})
}

func TestAnInterruptTheAgentIgnoresRestartsItOnItsConversationWithWhatWaits(t *testing.T) {
	f := impatient(t)
	id, agent := f.puppet("first")
	agent.emit(t, agents.NativeSession{ID: "conversation-1"}, callStarted("t1"))
	f.events(id, 0, isLabel("item_started"))
	f.send(id, "after")
	check(t, f.m.Interrupt(f.ctx, id))
	agent.wantInput(t, agents.Interrupt{})
	// The agent never ends its turn: after the grace it is stopped...
	agent.obeyStop(t)
	// ...and started again on its conversation, with what waited.
	again := f.agent()
	equal(t, again.params.Resume, new("conversation-1"))
	equal(t, again.params.Prompt, "after")
	again.emit(t, agents.TurnEnded{})

	events := f.until(id, 0, proto.SessionStatusReview)
	closed := closedItem(events, "t1")
	if closed == nil {
		t.Fatalf("the open tool call is not closed in the log: %q", labels(events))
	}
	equal(t, closed.Status, proto.ItemStatusFailed)
	wantLabels(t, events[len(events)-5:],
		"agent_status:done",
		"agent_status:running",
		"input_handed",
		"agent_status:idle",
		"session_status:review",
	)
	if !anyLabel(events, func(label string) bool {
		return strings.HasPrefix(label, "error:") && strings.Contains(label, "did not end its turn")
	}) {
		t.Fatal(labels(events))
	}
}

func TestAnIgnoredInterruptWithNothingWaitingLeavesTheSessionInReview(t *testing.T) {
	f := impatient(t)
	id, agent := f.workingOn("puppet", textItem("i1"))
	check(t, f.m.Interrupt(f.ctx, id))
	agent.wantInput(t, agents.Interrupt{})
	// Gone without a word: the stop's grace runs out.
	agent.wantInput(t, agents.Stop{})
	agent.vanish()
	events := f.until(id, 0, proto.SessionStatusReview)
	if closedItem(events, "i1") == nil {
		t.Fatal(labels(events))
	}
	equal(t, f.get(id).Session.Status, proto.SessionStatusReview)
}

func TestAMessageDuringAMockTurnIsAnsweredInThatTurn(t *testing.T) {
	f := start(t, t.TempDir(), options{noPuppets: true, mockDelay: 20 * time.Millisecond})
	id := f.session("first", "")
	f.events(id, 0, isLabel("item_started"))
	f.send(id, "mind the docs")
	events := f.until(id, 0, proto.SessionStatusReview)
	all := labels(events)
	idle := slices.DeleteFunc(slices.Clone(all), func(label string) bool { return label != "agent_status:idle" })
	equal(t, len(idle), 1)
	handed := slices.Index(all, "input_handed")
	if handed < 0 {
		t.Fatalf("the message was not handed over: %q", all)
	}
	if !slices.ContainsFunc(bodiesOf[*proto.EventItemCompleted](events[handed:]), func(body *proto.EventItemCompleted) bool {
		text, ok := body.Item.Content.(*proto.ContentText)
		return ok && strings.Contains(text.Text, "mind the docs")
	}) {
		t.Fatalf("the message is not answered: %q", all)
	}
}
