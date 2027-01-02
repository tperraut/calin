package manager

import (
	"context"
	"slices"

	"calin/internal/core/store"
	"calin/internal/proto"
)

// WithdrawMessage takes back the user's message while it still waits in Calin, and stages its files
// again for the message box (the "Messages" semantics in `internal/proto/api.go`).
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
	one := d.inbox.byID(inputID)
	launch, isParked := d.parkedLaunch(one)
	switch {
	// Never said to wait: the agent's at once, or the prompt a queued session starts on, which is
	// the session's own state.
	case message.handed || !message.queued:
		return proto.WithdrawnMessage{}, alreadyTaken()
	case one != nil && len(one.ids) > 1:
		// Joined with the others the agent read in a turn that was cut short.
		return proto.WithdrawnMessage{}, alreadyTaken()
	case isParked:
		err = d.withdrawParked(inputID, launch.was)
	case one != nil && (one.state != inputWaiting || d.preparation != nil && d.preparation.input == one):
		// Written to the agent, or on its way into a turn: it is the agent's.
		return proto.WithdrawnMessage{}, alreadyTaken()
	case one != nil:
		err = d.withdrawPending(inputID, one)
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

func (d *driver) withdrawPending(inputID string, one *input) error {
	d.inbox.remove(one)
	if err := d.withdrawn(inputID); err != nil {
		return err
	}
	return d.restIfNothingWaits()
}

func (d *driver) withdrawParked(inputID string, was proto.SessionStatus) error {
	d.leaveQueue()
	if err := d.withdrawn(inputID); err != nil {
		return err
	}
	switch {
	case was == proto.SessionStatusWaiting && d.inbox.first(inputHeld) != nil:
		if err := d.setStatus(was, new(store.WaitingForReset)); err != nil {
			return err
		}
		return d.rearm()
	case d.inbox.first(inputWaiting) != nil:
		if err := d.runPending(); err != nil {
			return err
		}
		// The next one may wait for a slot too: taken back, it leaves the session as this one found it.
		if next, waits := d.parkedLaunch(d.inbox.first(inputWaiting)); waits {
			next.was = was
			d.parked.then = next
		}
		return nil
	case was == proto.SessionStatusWaiting:
		// It waited on a limit with the turn that was taken back: nothing is left to go on with.
		return d.rest()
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
func (d *driver) parkedLaunch(one *input) (resumeLaunch, bool) {
	if d.parked == nil || one == nil {
		return resumeLaunch{}, false
	}
	launch, ok := d.parked.then.(resumeLaunch)
	return launch, ok && launch.input == one
}

// restIfNothingWaits lets a session that waited for a slot only to run what was taken back rest
// instead.
func (d *driver) restIfNothingWaits() error {
	if d.turn.running || d.inbox.first(inputWaiting) != nil || d.parked == nil {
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
