package manager

import (
	"context"
	"strings"

	"calin/internal/core"
	"calin/internal/core/briefing"
	"calin/internal/core/store"
	"calin/internal/proto"
)

// AgentAskUser puts a question of the agent's to the user and returns its id. The session waits;
// the answer is the agent's next input. Conflict while another question of the session is open,
// Invalid for a blank one.
func (m *Manager) AgentAskUser(ctx context.Context, agent core.AgentRef, question string, options []string) (string, error) {
	asked := proto.Question{Text: strings.TrimSpace(question), Options: []string{}}
	if asked.Text == "" {
		return "", invalid("the question must not be blank")
	}
	for _, option := range options {
		if option = strings.TrimSpace(option); option != "" {
			asked.Options = append(asked.Options, option)
		}
	}
	return ask(ctx, m, agent.SessionID, func(d *driver) (string, error) { return d.ask(agent.AgentID, asked) })
}

// AnswerQuestion answers a question an agent put to the user, with the note that goes with the
// decision at a workflow gate. A gate only takes `approve` or `reject`; the comment of any other
// question is dropped. Invalid for a blank answer, Missing when the session never asked such a
// question, Conflict when it was already answered.
func (m *Manager) AnswerQuestion(ctx context.Context, sessionID, questionID, answer string, comment *string) error {
	if _, err := m.Get(ctx, sessionID); err != nil {
		return err
	}
	answer = strings.TrimSpace(answer)
	if answer == "" {
		return invalid("the answer must not be blank")
	}
	comment = core.ClonePtr(comment)
	return m.tell(ctx, sessionID, func(d *driver) error { return d.answerQuestion(questionID, answer, comment) })
}

// ask puts the agent's question to the user (the "Questions" semantics in
// `internal/proto/api.go`).
func (d *driver) ask(agentID string, question proto.Question) (string, error) {
	if isClosed(d.status) {
		return "", closedError(d.status)
	}
	if d.question != nil {
		return "", conflict("a question to the user is already open, and a session has one at a time. End your turn: the answer arrives as your next message. Ask the next question after that.")
	}
	question.ID = d.m.ids.Next()
	asked, err := d.append(byAgent(&agentID, &proto.EventQuestionAsked{Question: question}, d.toolCause("ask_user")))
	if err != nil {
		return "", err
	}
	d.question = &store.OpenQuestion{SessionID: d.id, QuestionID: question.ID, AgentID: &agentID, EventID: asked.ID}
	return question.ID, d.waitForUser(store.WaitingForAnswer)
}

// takeQuestion takes the open question off the session. It is refused, with the question still
// open, when it is unknown, already answered, or a gate that cannot take the answer.
func (d *driver) takeQuestion(questionID, answer string) (*store.OpenQuestion, error) {
	if open := d.question; open != nil && open.QuestionID == questionID {
		// Refused before anything is on record: the gate stays open.
		if err := d.workflow.checkAnswer(questionID, answer); err != nil {
			return nil, err
		}
		d.question = nil
		return open, nil
	}
	_, asked, err := d.m.store.QuestionAnswered(d.ctx, d.id, questionID)
	switch {
	case err != nil:
		return nil, err
	case !asked:
		return nil, missing("unknown question %s", questionID)
	default:
		return nil, conflict("this question was already answered")
	}
}

// answerQuestion records the user's answer and hands it to the agent as its next input. The answer
// to a question of a workflow's own (a gate, an `ask` node) is that node's result instead; comment
// goes with a gate's.
func (d *driver) answerQuestion(questionID, answer string, comment *string) error {
	open, err := d.takeQuestion(questionID, answer)
	if err != nil {
		return err
	}
	given := &proto.EventQuestionAnswered{QuestionID: questionID, Answer: answer, By: proto.DecisionSourceUser}
	answered, err := d.append(byAgent(open.AgentID, given, &open.EventID))
	if err != nil {
		return err
	}
	if d.workflow.answered(questionID, answer, comment) {
		return nil
	}
	if err := d.handOn(newInput(briefing.AnswerText(answer), answered.ID)); err != nil {
		return err
	}
	// The agent has not ended its turn yet: it no longer waits on the user.
	if d.turn.running {
		return d.resumeIfWaiting()
	}
	return nil
}
