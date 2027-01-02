package manager

import (
	"context"
	"log/slog"

	"calin/internal/agents"
	"calin/internal/proto"
	"calin/internal/workflow"
)

// launchOrder is what a new session's driver starts with.
type launchOrder struct {
	// runner is the one that was resolved when the session was created.
	runner agents.Runner
	// repos keeps the session's repos registered until they are attached. The order owns it until the
	// session is launched.
	repos reservation
	// brief is set for a child session.
	brief *brief
	// workflow is the one the session runs, as it was when the session was created: a later edit of its
	// file changes nothing.
	workflow *workflow.Workflow
}

// brief is what a child was dispatched with, and the parent's event that sent it.
type brief struct {
	message proto.AgentMessage
	sentID  string
}

// start gives a new session its driver. It answers once the prompt is on record.
func (m *Manager) start(ctx context.Context, sessionID string, order launchOrder) (*proto.SessionDetail, error) {
	answer := newReply[*proto.SessionDetail]()
	err := m.post(sessionID, command{
		run: func(d *driver) bool {
			defer answer.drop()
			return d.start(order, answer)
		},
		drop: func() {
			order.repos.release()
			answer.drop()
		},
	})
	if err != nil {
		return nil, err
	}
	return answer.wait(ctx)
}

// start records the prompt, answers the caller, then goes on to the repos and the first turn
// without making the caller wait for either.
func (d *driver) start(order launchOrder, answer *reply[*proto.SessionDetail]) bool {
	d.runner, d.workflow.next = order.runner, order.workflow
	cause, detail, err := d.recordPrompt(order.brief)
	answer.send(detail, err)
	if err != nil {
		order.repos.release()
		slog.Error("could not record the new session", "session", d.id, "err", err)
		return false
	}
	return d.goesOn(d.launch(d.inbox.add(newInput(d.initialPrompt(), cause)), order.repos), "could not start the session")
}

func (d *driver) recordPrompt(brief *brief) (cause string, detail *proto.SessionDetail, err error) {
	// A session that has to wait says so from its first event on.
	var reason *string
	if !d.takeSlot() {
		reason = new(waitingForSlot)
	}
	if err := d.setStatus(proto.SessionStatusQueued, reason); err != nil {
		return "", nil, err
	}
	prompt := byCalin(&proto.EventUserMessage{Text: d.prompt, Attachments: d.setup.Attachments}, nil)
	if brief != nil {
		// A child's prompt is the brief it was dispatched with: it arrives as a message, caused by the
		// one its parent sent.
		prompt = byCalin(&proto.EventMessageReceived{Message: brief.message}, &brief.sentID)
	}
	message, err := d.append(prompt)
	if err != nil {
		return "", nil, err
	}
	detail, err = d.m.store.Session(d.ctx, d.id)
	return message.ID, detail, err
}
