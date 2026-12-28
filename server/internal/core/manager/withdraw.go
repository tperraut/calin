package manager

import (
	"context"
	"slices"

	"calin/internal/proto"
)

// WithdrawMessage takes back the user's message while it still waits in Calin, and stages its files
// again for the message box (the "Messages" semantics in `calin-proto/src/api.rs`).
func (m *Manager) WithdrawMessage(ctx context.Context, sessionID, inputID string) (proto.WithdrawnMessage, error) {
	if _, err := m.Get(ctx, sessionID); err != nil {
		return proto.WithdrawnMessage{}, err
	}
	withdrawn, err := ask(ctx, m, sessionID, func(d *driver) (proto.WithdrawnMessage, error) { return d.withdraw(inputID) })
	if err != nil {
		return proto.WithdrawnMessage{}, err
	}
	withdrawn.Attachments = m.attachments.GiveBack(sessionID, withdrawn.Attachments)
	return withdrawn, nil
}

// userMessage is a `user_message` as the log has it, for taking it back.
type userMessage struct {
	text        string
	attachments []proto.Attachment
	// queued is true when an `input_queued` follows it: it did not go to the agent at once.
	queued    bool
	handed    bool
	withdrawn bool
}

// withdraw is decided here, where inputs are handed, so that a message is never both handed and
// taken back.
func (d *driver) withdraw(inputID string) (proto.WithdrawnMessage, error) {
	message, err := d.userMessage(inputID)
	if err != nil {
		return proto.WithdrawnMessage{}, err
	}
	if message.withdrawn {
		return proto.WithdrawnMessage{}, conflict("this message was already taken back")
	}
	_, waits := d.inbox.waited[inputID]
	at := slices.IndexFunc(d.inbox.pending, func(waiting input) bool { return waiting.eventID == inputID })
	launch, isParked := d.parkedLaunch(inputID)
	switch {
	// Never said to wait: the agent's at once, or the prompt a queued session starts on, which is
	// the session's own state.
	case message.handed || !message.queued:
		return proto.WithdrawnMessage{}, alreadyTaken()
	case at >= 0:
		err = d.withdrawPending(inputID, at)
	case isParked:
		err = d.withdrawParked(inputID, launch.was)
	case waits:
		// Written to the agent, or on its way into a turn: it is the agent's.
		return proto.WithdrawnMessage{}, alreadyTaken()
	default:
		// Waited for a driver a restart, a stop or a failure dropped: nothing will hand it any more.
		err = d.withdrawn(inputID)
	}
	if err != nil {
		return proto.WithdrawnMessage{}, err
	}
	return proto.WithdrawnMessage{Text: message.text, Attachments: message.attachments}, nil
}

func alreadyTaken() error {
	return conflict("the agent already has this message, so it can no longer be taken back")
}

func (d *driver) withdrawPending(inputID string, at int) error {
	d.inbox.pending = slices.Delete(d.inbox.pending, at, at+1)
	delete(d.inbox.waited, inputID)
	if err := d.withdrawn(inputID); err != nil {
		return err
	}
	return d.restIfNothingWaits()
}

func (d *driver) withdrawParked(inputID string, was proto.SessionStatus) error {
	delete(d.inbox.waited, inputID)
	d.leaveQueue()
	if err := d.withdrawn(inputID); err != nil {
		return err
	}
	switch {
	case len(d.inbox.pending) > 0:
		return d.runPending()
	case d.status != was:
		return d.setStatus(was, nil)
	default:
		return nil
	}
}

func (d *driver) withdrawn(inputID string) error {
	_, err := d.append(byCalin(&proto.EventInputWithdrawn{InputID: inputID}, &inputID))
	return err
}

// parkedLaunch is the turn on that input, when that is what the session waits for a slot with.
func (d *driver) parkedLaunch(inputID string) (resumeLaunch, bool) {
	if d.parked == nil {
		return resumeLaunch{}, false
	}
	launch, ok := d.parked.then.(resumeLaunch)
	return launch, ok && launch.input.eventID == inputID
}

// restIfNothingWaits lets a session that waited for a slot only to run what was taken back rest
// instead.
func (d *driver) restIfNothingWaits() error {
	if d.turn.running || len(d.inbox.pending) > 0 || d.parked == nil {
		return nil
	}
	if _, forTurn := d.parked.then.(resumeTurn); !forTurn {
		return nil
	}
	d.leaveQueue()
	return d.rest()
}

// userMessage is the user's message as the log has it: what was typed, and whether it waited, was
// handed or was taken back. Missing when no `user_message` of this session has that id.
func (d *driver) userMessage(inputID string) (*userMessage, error) {
	events, err := d.m.backlog(d.ctx, d.id)
	if err != nil {
		return nil, err
	}
	var found *userMessage
	for _, event := range events {
		if found == nil {
			if body, ok := event.Body.(*proto.EventUserMessage); ok && event.ID == inputID {
				found = &userMessage{text: body.Text, attachments: slices.Clone(body.Attachments)}
			}
			continue
		}
		found.follow(event.Body, inputID)
	}
	if found == nil {
		return nil, missing("this session has no message of the user's with id %s", inputID)
	}
	return found, nil
}

func (m *userMessage) follow(body proto.EventBody, inputID string) {
	if queued, ok := body.(*proto.EventInputQueued); ok && queued.InputID == inputID {
		m.queued = true
	}
	if handed, ok := body.(*proto.EventInputHanded); ok && handed.InputID == inputID {
		m.handed = true
	}
	if withdrawn, ok := body.(*proto.EventInputWithdrawn); ok && withdrawn.InputID == inputID {
		m.withdrawn = true
	}
}
