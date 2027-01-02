package manager

import (
	"slices"

	"calin/internal/proto"
)

// restoreInputs reads back what a session that waits on a limit owes its agent, once a restart lost
// the driver that had it: the turn that was cut short, and the messages that wait behind it.
func (d *driver) restoreInputs() error {
	events, err := d.m.backlog(d.ctx, d.id)
	if err == nil {
		d.replayInputs(events)
	}
	return err
}

func (d *driver) replayInputs(events []*proto.Event) {
	first := slices.IndexFunc(events, isFirstInput)
	for at, event := range events {
		switch said, isMessage := event.Body.(*proto.EventUserMessage); {
		case at == first:
			d.inbox.add(newInput(d.initialPrompt(), event.ID))
		case isMessage:
			d.inbox.add(newInput(d.withAttachments(said.Text, said.Attachments), event.ID))
		case d.startsLead(event):
			d.inbox.replayTurn(orEmpty(event.ParentID))
		default:
			d.inbox.replay(event.Body)
		}
	}
	d.inbox.restored()
}

// startsLead is true for the event a turn of the lead begins with, caused by what the turn answers.
func (d *driver) startsLead(event *proto.Event) bool {
	if status, ok := event.Body.(*proto.EventAgentStatus); ok {
		return status.Status == proto.AgentStatusRunning && d.isLeads(event)
	}
	spawned, ok := event.Body.(*proto.EventAgentSpawned)
	return ok && spawned.Agent.Role == leadRole
}

// replayTurn begins a turn on that input: the one before is over, but for what was said to wait again.
func (b *inbox) replayTurn(cause string) {
	opening := b.byID(cause)
	if opening != nil {
		opening.state = inputWaiting
	}
	b.turnOver()
	if opening != nil {
		opening.state = inputRead
	}
}

// replay follows what the log says became of the inputs.
func (b *inbox) replay(body proto.EventBody) {
	if queued, ok := body.(*proto.EventInputQueued); ok {
		if one := b.byID(queued.InputID); one != nil {
			one.state = inputWaiting
			one.wait = &wait{until: queued.Until, written: queued.Written != nil && *queued.Written}
		}
	}
	if handed, ok := body.(*proto.EventInputHanded); ok {
		if one := b.byID(handed.InputID); one != nil {
			one.state, one.wait = inputRead, nil
		}
	}
	if withdrawn, ok := body.(*proto.EventInputWithdrawn); ok {
		if one := b.byID(withdrawn.InputID); one != nil {
			b.remove(one)
		}
	}
	// A session that is over or at rest owes nothing, whatever an older version left said to wait.
	if moved, ok := body.(*proto.EventSessionStatus); ok && moved.Status.IsSettled() {
		b.clear()
	}
}

// restored keeps of every message of the log what is still owed.
func (b *inbox) restored() {
	b.inputs = slices.DeleteFunc(b.inputs, func(one *input) bool { return one.state == inputWaiting && one.wait == nil })
	if b.holdRead() == nil {
		// The agent began that turn by itself.
		b.hold([]*input{{text: goOn}})
	}
}
