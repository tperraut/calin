package manager

import (
	"cmp"
	"maps"

	"calin/internal/agents"
	"calin/internal/core/briefing"
	"calin/internal/proto"
)

// handOn hands an input to the lead: into the turn that runs when its agent takes input mid-turn,
// else in a turn of its own. One that has to wait is queued, with what it waits for on record.
func (d *driver) handOn(next *input) error {
	d.inbox.add(next)
	if until, waits := d.inputWait(); waits {
		return d.noteWait(next, until)
	}
	if d.turn.running {
		// Into the turn that runs, behind what it already holds.
		return d.handWaiting()
	}
	return d.runPending()
}

// inputWait is what an input has to wait for now, if anything.
func (d *driver) inputWait() (proto.InputWait, bool) {
	switch {
	case d.preparation != nil:
		return proto.InputWaitPreparing, true
	case d.parked != nil:
		return proto.InputWaitSlot, true
	case d.workflow.holdsLead():
		return proto.InputWaitWorkflow, true
	case d.turn.running && !d.turnTakesInput():
		return proto.InputWaitTurnEnd, true
	default:
		return "", false
	}
}

func (d *driver) turnTakesInput() bool {
	return d.agent.takesInput && !d.modelChangePending() && !d.turn.interrupted &&
		d.overload.pending == nil && d.turn.limitHit == nil && !d.compaction.running()
}

// defersInput is true while no turn may start on an input: one runs, or the input waits.
func (d *driver) defersInput() bool {
	_, waits := d.inputWait()
	return d.turn.running || waits
}

// noteWait records that an input held by Calin waits; `input_handed` ends it.
func (d *driver) noteWait(one *input, until proto.InputWait) error {
	return d.recordWait(one, wait{until: until})
}

func (d *driver) recordWait(one *input, w wait) error {
	for _, id := range one.ids {
		queued := &proto.EventInputQueued{InputID: id, Until: w.until}
		if w.written {
			queued.Written = new(true)
		}
		if _, err := d.append(byCalin(queued, &id)); err != nil {
			return err
		}
	}
	one.wait = &w
	return nil
}

// notePending puts on record what each input Calin holds waits for now, when that is news.
func (d *driver) notePending(until proto.InputWait) error {
	for _, waiting := range d.inbox.waiting() {
		if waiting.wait != nil && *waiting.wait == (wait{until: until}) {
			continue
		}
		if err := d.noteWait(waiting, until); err != nil {
			return err
		}
	}
	return nil
}

// leadCallsTool is true while a tool call of the lead's own runs (not a subagent's).
func (d *driver) leadCallsTool() bool {
	for item := range maps.Values(d.turn.items) {
		if item.tool != nil && samePtr(item.agentID, d.leadID()) {
			return true
		}
	}
	return false
}

// handMidTurn writes an input to the agent whose turn runs: it reads it at its next step, in this
// turn. Until then it is on record as written and waiting for that.
func (d *driver) handMidTurn(next *input) error {
	if err := d.recordWait(next, wait{until: proto.InputWaitNextStep, written: true}); err != nil {
		return err
	}
	next.text = d.withNotes(next.text)
	return d.sendToAgent(next, next.text)
}

// handWaiting hands what waits to the agent whose turn runs, when it takes input mid-turn and
// nothing else holds it: written while a tool call of the agent's own runs, it is read when that
// call returns, the agent's next step. Until one runs Calin holds it, so that the user can still
// take a message back; written after the call returned, it would be read only at the call after
// (the "Messages" semantics in `internal/proto/api.go`).
func (d *driver) handWaiting() error {
	// Not for an agent being stopped either: its handle is gone already.
	if !d.handsMidTurn() || d.agent.handle == nil {
		return nil
	}
	if !d.leadCallsTool() {
		return d.notePending(proto.InputWaitNextStep)
	}
	for d.handsMidTurn() {
		next := d.inbox.first(inputWaiting)
		if next == nil {
			return nil
		}
		if err := d.handMidTurn(next); err != nil {
			return err
		}
	}
	return nil
}

func (d *driver) handsMidTurn() bool {
	_, waits := d.inputWait()
	return d.turn.running && d.agent.takesInput && !waits
}

// words are what the turn on an input starts with: a lead that took over is told of that first.
func (d *driver) words(next *input) string { return d.introduction + cmp.Or(next.again, next.text) }

// sendToAgent writes an input to the running agent, in those words. An agent that is gone fails the
// session.
func (d *driver) sendToAgent(next *input, words string) error {
	if d.agent.handle == nil || d.agent.handle.Send(agents.UserMessage(words)) != nil {
		return d.fail(agentGone)
	}
	return d.handed(next)
}

// handed follows an input written to the agent. One that takes input mid-turn says when it read it
// (inputTaken); any other has it with its turn.
func (d *driver) handed(one *input) error {
	d.inbox.write(one)
	if d.agent.takesInput {
		return nil
	}
	return d.read(one)
}

// inputTaken follows the agent's reading of the oldest text it was handed: what it does next
// answers that input.
func (d *driver) inputTaken() error {
	taken := d.inbox.first(inputWritten)
	if taken == nil {
		return nil
	}
	d.turn.cause = &taken.cause
	return d.read(taken)
}

// read has the agent have read an input, which ends its wait when one is on record.
func (d *driver) read(one *input) error {
	one.state = inputRead
	d.introduction = ""
	if one.wait == nil {
		return nil
	}
	one.wait = nil
	for _, id := range one.ids {
		if _, err := d.append(d.byLead(&proto.EventInputHanded{InputID: id}, &id)); err != nil {
			return err
		}
	}
	return nil
}

// runPending starts a turn on the message that waited longest, if one waits. A new message goes before
// the turn that is held, unless others wait behind that one: then all run in their order.
func (d *driver) runPending() error {
	waiting := d.inbox.waiting()
	if len(waiting) == 0 {
		return nil
	}
	next := waiting[0]
	if held := d.inbox.first(inputHeld); held != nil && len(waiting) > 1 {
		return d.runHeldFirst(held)
	}
	if d.lead == nil {
		// No agent ever saw the prompt (the session failed before one started), so the message
		// alone would have no context.
		next.text = d.initialPrompt() + "\n\n" + next.text
	}
	return d.launch(next, nil)
}

// runHeldFirst runs the held turn before the messages that wait, the newest of which is not on record as waiting yet.
func (d *driver) runHeldFirst(held *input) error {
	if err := d.nameCause(held); err != nil {
		return err
	}
	if err := d.launch(held, nil); err != nil {
		return err
	}
	until, waits := d.inputWait()
	for _, behind := range d.inbox.waiting() {
		if waits && behind != held && behind.wait == nil {
			if err := d.noteWait(behind, until); err != nil {
				return err
			}
		}
	}
	return nil
}

// initialPrompt is what the first turn starts with.
func (d *driver) initialPrompt() string {
	if d.setup.Dispatch != nil {
		return briefing.DispatchText(d.parentTitle(), d.prompt)
	}
	return d.task()
}

// task is what the session asks of its agent: the prompt the user wrote, then what only the agent
// is handed (the issue it starts from).
func (d *driver) task() string {
	return d.withAttachments(briefing.WithContext(d.prompt, d.setup.Context), d.setup.Attachments)
}

// withAttachments is text followed by where the agent finds the files sent with it.
func (d *driver) withAttachments(text string, attachments []proto.Attachment) string {
	files := make([]briefing.File, len(attachments))
	for i, file := range attachments {
		files[i] = briefing.File{Path: d.m.attachments.Path(d.id, file), Attachment: file}
	}
	return briefing.WithAttachments(text, files)
}

// parentTitle is the title of the session that dispatched this one; empty when none did.
func (d *driver) parentTitle() string {
	if d.setup.Dispatch == nil {
		return ""
	}
	detail, err := d.m.store.Session(d.ctx, d.setup.Dispatch.ParentSessionID)
	if err != nil {
		return ""
	}
	return detail.Session.Title
}
