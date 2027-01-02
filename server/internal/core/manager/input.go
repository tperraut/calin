package manager

import (
	"maps"
	"slices"

	"calin/internal/agents"
	"calin/internal/core/briefing"
	"calin/internal/proto"
)

// input is one for the lead agent: a user message, or what Calin delivers (a report, a note, an
// answer).
type input struct {
	// text is what the agent is handed.
	text string
	// eventID is the event that recorded the input: the cause of the turn it starts.
	eventID string
}

// wait is what an input waits for, as its last `input_queued` says.
type wait struct {
	until proto.InputWait
	// written is true once the agent was written it: only its reading is awaited.
	written bool
}

// inbox is what the lead was not handed yet.
type inbox struct {
	pending []input
	// sent is what an agent that takes input mid-turn was handed and has not read yet, oldest first.
	sent []input
	// waited are the inputs with an `input_queued` on record and no `input_handed` yet. One of a
	// driver that is gone is not here.
	waited map[string]wait
	// notes are what to tell the agent with the next input it is handed. The transcript keeps the
	// user's own text: notes only exist on that path.
	notes []string
}

func (b *inbox) next() (input, bool) {
	if len(b.pending) == 0 {
		return input{}, false
	}
	next := b.pending[0]
	b.pending = b.pending[1:]
	return next, true
}

// handOn hands an input to the lead: into the turn that runs when its agent takes input mid-turn,
// else in a turn of its own. One that has to wait is queued, with what it waits for on record.
func (d *driver) handOn(next input) error {
	if until, waits := d.inputWait(); waits {
		if err := d.noteWait(next.eventID, until); err != nil {
			return err
		}
		d.inbox.pending = append(d.inbox.pending, next)
		return nil
	}
	d.inbox.pending = append(d.inbox.pending, next)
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
func (d *driver) noteWait(inputID string, until proto.InputWait) error {
	return d.recordWait(inputID, wait{until: until})
}

func (d *driver) recordWait(inputID string, w wait) error {
	queued := &proto.EventInputQueued{InputID: inputID, Until: w.until}
	if w.written {
		queued.Written = new(true)
	}
	if _, err := d.append(byCalin(queued, &inputID)); err != nil {
		return err
	}
	d.inbox.waited[inputID] = w
	return nil
}

// notePending puts on record what each input Calin holds waits for now, when that is news.
func (d *driver) notePending(until proto.InputWait) error {
	held := wait{until: until}
	for _, waiting := range slices.Clone(d.inbox.pending) {
		if known, noted := d.inbox.waited[waiting.eventID]; noted && known == held {
			continue
		}
		if err := d.recordWait(waiting.eventID, held); err != nil {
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
func (d *driver) handMidTurn(next input) error {
	if err := d.recordWait(next.eventID, wait{until: proto.InputWaitNextStep, written: true}); err != nil {
		return err
	}
	next.text = d.withNotes(next.text)
	return d.sendToAgent(next)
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
		next, found := d.inbox.next()
		if !found {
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

// sendToAgent writes an input to the running agent. An agent that is gone fails the session.
func (d *driver) sendToAgent(next input) error {
	if d.agent.handle == nil || d.agent.handle.Send(agents.UserMessage(next.text)) != nil {
		return d.fail(agentGone)
	}
	return d.handed(next)
}

// handed follows an input written to the agent. One that takes input mid-turn says when it read it
// (inputTaken); any other has it with its turn.
func (d *driver) handed(written input) error {
	if d.agent.takesInput {
		d.inbox.sent = append(d.inbox.sent, written)
		return nil
	}
	return d.inputHanded(written.eventID)
}

// inputTaken follows the agent's reading of the oldest text it was handed: what it does next
// answers that input.
func (d *driver) inputTaken() error {
	if len(d.inbox.sent) == 0 {
		return nil
	}
	taken := d.inbox.sent[0]
	d.inbox.sent = d.inbox.sent[1:]
	d.turn.cause = &taken.eventID
	d.noteRead(taken)
	return d.inputHanded(taken.eventID)
}

// noteRead adds an input to the turn that runs or is held: one that runs out of the allowance is handed
// over with all the agent read.
func (d *driver) noteRead(taken input) {
	if taken.eventID == d.turn.opening {
		return
	}
	switch {
	case d.paused != nil:
		d.paused.text += "\n\n" + taken.text
	case d.turn.text != nil:
		d.turn.text = new(*d.turn.text + "\n\n" + taken.text)
	}
}

// inputHanded ends the wait of an input, when one is on record.
func (d *driver) inputHanded(inputID string) error {
	if _, waited := d.inbox.waited[inputID]; !waited {
		return nil
	}
	delete(d.inbox.waited, inputID)
	_, err := d.append(d.byLead(&proto.EventInputHanded{InputID: inputID}, &inputID))
	return err
}

// dropPending drops the inputs that wait: nothing hands them any more, so a user message among them
// can still be taken back.
func (d *driver) dropPending() {
	for _, dropped := range d.inbox.pending {
		delete(d.inbox.waited, dropped.eventID)
	}
	d.inbox.pending = nil
}

// runPending starts a turn on the message that waited longest, if one waits.
func (d *driver) runPending() error {
	// The front of the queue is the newest message, unless an interrupt held earlier ones back:
	// those run first.
	next, found := d.inbox.next()
	if !found {
		return nil
	}
	if d.lead == nil {
		// No agent ever saw the prompt (the session failed before one started), so the message
		// alone would have no context.
		next.text = d.initialPrompt() + "\n\n" + next.text
	}
	return d.launch(next, nil)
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
