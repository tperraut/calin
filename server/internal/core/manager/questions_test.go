package manager

import (
	"strings"
	"testing"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/core/store"
	"calin/internal/proto"
)

// question puts one of the agent's to the user and gives its id.
func (f *fixture) question(from *played, text string, options ...string) string {
	f.t.Helper()
	id, err := f.m.AgentAskUser(f.ctx, from.ref, text, options)
	check(f.t, err)
	return id
}

func (f *fixture) answer(id, questionID, answer string) error {
	return f.m.AnswerQuestion(f.ctx, id, questionID, answer, nil)
}

func (f *fixture) openQuestions() []store.OpenQuestion {
	f.t.Helper()
	open, err := f.m.store.OpenQuestions(f.ctx, nil)
	check(f.t, err)
	return open
}

func TestAQuestionParksTheSessionUntilTheUserAnswers(t *testing.T) {
	f := newTree(t)
	root := f.root
	id, lead := root.id, root.ref.AgentID
	_, err := f.m.AgentAskUser(f.ctx, root.ref, " ", nil)
	refused(t, err, core.Invalid, "")
	before := f.head(id)
	questionID := f.question(root, "Which color?", "blue", " ", "red ")
	tail := f.log(id)[before:]
	wantLabels(t, tail, "question_asked:Which color?", "session_status:waiting")
	asked := tail[0]
	equal(t, asked.Body, proto.EventBody(&proto.EventQuestionAsked{
		Question: proto.Question{ID: questionID, Text: "Which color?", Options: []string{"blue", "red"}},
	}))
	equal(t, asked.AgentID, &lead)
	equal(t, tail[1].Body, proto.EventBody(&proto.EventSessionStatus{Status: proto.SessionStatusWaiting, Reason: new("question")}))
	// One at a time.
	_, err = f.m.AgentAskUser(f.ctx, root.ref, "And size?", nil)
	refusedSaying(t, err, core.Conflict, "already open")

	// The agent ends its turn; the session keeps waiting instead of going to review.
	root.endTurn()
	f.wantStatus(id, proto.SessionStatusWaiting)
	equal(t, f.head(id), before+3)
	root.wantNoInput(t)

	refused(t, f.answer(id, questionID, " \n"), core.Invalid, "")
	refused(t, f.answer(id, "nope", "blue"), core.Missing, "")
	refused(t, f.answer(unknownID, questionID, "blue"), core.NotFound, "")
	equal(t, f.head(id), before+3)

	check(t, f.answer(id, questionID, " blue "))
	equal(t, root.message(), "[Calin] The user answered: blue")
	tail = f.untilLabel(id, before+3, "agent_status:running")
	wantLabels(t, tail, "question_answered:blue:user", "session_status:running", "agent_status:running")
	// The answer is the asker's event, caused by the question, and it is what causes the next turn.
	// No user message is made up for it.
	equal(t, tail[0].AgentID, &lead)
	equal(t, tail[0].ParentID, &asked.ID)
	equal(t, tail[2].ParentID, &tail[0].ID)
	refused(t, f.answer(id, questionID, "red"), core.Conflict, "")
	root.endLastTurn()

	// A new question can be asked once the last one is answered.
	equal(t, f.question(root, "And size?") != questionID, true)
	type wait struct {
		title string
		ended bool
	}
	var waits []wait
	for _, span := range f.timeline(id).Lanes[0].Spans {
		if span.Kind == proto.SpanKindWaiting {
			waits = append(waits, wait{span.Title, span.End != nil})
		}
	}
	equal(t, waits, []wait{{"Waiting for an answer", true}, {"Waiting for an answer", false}})
}

func TestASessionWaitsWhileARequestOrAQuestionIsOpen(t *testing.T) {
	f := newTreeIn(t, proto.PermissionModeAsk)
	root := f.root
	id := root.id

	// A permission request first, then a question.
	root.emit(t, askFor("p1", ""))
	f.waitingRequest(id, 0)
	before := f.head(id)
	first := f.question(root, "One?")
	// Already waiting: asking does not say so again.
	equal(t, f.head(id), before+1)
	f.allow(id, "p1")
	root.wantInput(t, decided("p1", proto.PermissionDecisionAllow, nil))
	// The request is answered, the question is not.
	f.wantStatus(id, proto.SessionStatusWaiting)
	check(t, f.answer(id, first, "yes"))
	f.wantStatus(id, proto.SessionStatusRunning)
	// The agent has not ended its turn: the answer waits for that.
	root.wantNoInput(t)

	// A question first, then a permission request.
	second := f.question(root, "Two?")
	f.wantStatus(id, proto.SessionStatusWaiting)
	root.emit(t, askFor("p2", ""))
	f.untilLabel(id, before, "permission_requested:Bash")
	check(t, f.answer(id, second, "no"))
	f.wantStatus(id, proto.SessionStatusWaiting)
	check(t, f.m.ResolvePermission(f.ctx, id, "p2", proto.PermissionDecisionDeny, nil))
	f.wantStatus(id, proto.SessionStatusRunning)
	root.wantInput(t, decided("p2", proto.PermissionDecisionDeny, nil))
	var statuses []string
	for _, label := range labels(f.log(id)[2:]) {
		if status, found := strings.CutPrefix(label, "session_status:"); found {
			statuses = append(statuses, status)
		}
	}
	equal(t, statuses, []string{"preparing", "running", "waiting", "running", "waiting", "running"})

	// Both answers are handed over, each as a turn of its own.
	root.emit(t, agents.TurnEnded{})
	equal(t, root.message(), "[Calin] The user answered: yes")
	root.emit(t, agents.TurnEnded{})
	equal(t, root.message(), "[Calin] The user answered: no")
	root.endLastTurn()
}

func TestAQuestionNobodyAnsweredExpiresWhenTheSessionIsStopped(t *testing.T) {
	f := newTree(t)
	root := f.root
	question := f.question(root, "Well?")
	before := f.head(root.id)
	f.stopObeyed(root.id, root)
	events := f.log(root.id)
	tail := events[before:]
	wantLabels(t, tail, "question_answered::expired", "agent_status:stopped", "session_status:cancelled")
	equal(t, tail[0].Body, proto.EventBody(&proto.EventQuestionAnswered{QuestionID: question, By: proto.DecisionSourceExpired}))
	equal(t, tail[0].AgentID, &root.ref.AgentID)
	equal(t, tail[0].ParentID, &events[before-2].ID)
	refused(t, f.answer(root.id, question, "too late"), core.Conflict, "")
	equal(t, len(f.openQuestions()), 0)
}

func TestAQuestionNobodyAnsweredExpiresWhenTheSessionFails(t *testing.T) {
	f := newTree(t)
	root := f.root
	f.question(root, "Well?")
	before := f.head(root.id)
	root.emit(t, exitedWith("gone"))
	wantLabels(t, f.until(root.id, before, proto.SessionStatusFailed),
		"question_answered::expired", "error:gone", "agent_status:failed", "session_status:failed")
	equal(t, len(f.openQuestions()), 0)
}

func TestAQuestionOutlivesItsAgentAndTheAnswerStartsItAgain(t *testing.T) {
	f := newTree(t)
	root := f.root
	question := f.question(root, "Well?")
	root.endTurn()
	// The agent exits while the user thinks; the session still waits.
	before := f.head(root.id)
	root.emit(t, agents.Exited{})
	f.untilLabel(root.id, before, "agent_status:done")
	f.stepOver(root.id)
	f.wantStatus(root.id, proto.SessionStatusWaiting)
	equal(t, len(f.openQuestions()), 1)

	check(t, f.answer(root.id, question, "go on"))
	restarted := f.play()
	equal(t, restarted.ref, root.ref)
	equal(t, restarted.params.Prompt, "[Calin] The user answered: go on")
	f.until(root.id, before, proto.SessionStatusRunning)
}

func TestARestartExpiresTheQuestionOfASessionItCutShort(t *testing.T) {
	f := newFixture(t)
	f.session("crash", "puppet")
	root := f.play()
	question := f.question(root, "Well?")
	before := f.head(root.id)
	// The process dies while the question is on screen.
	f = f.restart(options{})
	rest := f.until(root.id, before, proto.SessionStatusFailed)
	wantLabels(t, rest, "question_answered::expired", "agent_status:failed", "session_status:failed")
	equal(t, rest[0].AgentID, &root.ref.AgentID)
	equal(t, len(f.openQuestions()), 0)
	refused(t, f.answer(root.id, question, "too late"), core.Conflict, "")
}
