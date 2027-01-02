package manager

import (
	"slices"

	"calin/internal/proto"
)

// input is one for the lead agent: a user message, what Calin delivers (a report, a note, an answer),
// or what a turn that was cut short goes on with. The inbox is its one owner, from its arrival until
// its turn is over.
type input struct {
	// text is what the agent is handed.
	text string
	// again is what it is handed instead while its conversation has the text already.
	again string
	// cause is the event the turn answers.
	cause string
	// ids are the events that recorded it: several once a turn that was cut short joined them, none for
	// what nobody sent.
	ids   []string
	state inputState
	// wait is what its last `input_queued` says, until it is handed.
	wait *wait
}

// inputState is where an input is. It leaves the inbox when its turn is over, when the user takes it
// back, and when the session stops or fails.
type inputState int

const (
	// inputWaiting: Calin has it, for a turn or the next step of the one that runs.
	inputWaiting inputState = iota
	// inputWritten: the agent has it and has not read it.
	inputWritten
	// inputRead: the agent read it, and the turn is not over.
	inputRead
	// inputHeld: the allowance ran out on its turn, which runs again on the user's word or the timer's.
	// At most one is.
	inputHeld
)

// wait is what an input waits for, as its last `input_queued` says.
type wait struct {
	until proto.InputWait
	// written is true once the agent was written it: only its reading is awaited.
	written bool
}

// inbox is every input whose turn is not over: what the agent has first, in the order it was written,
// then what Calin has, in the order it runs.
type inbox struct {
	inputs []*input
	// notes are what to tell the agent with the next input it is handed. The transcript keeps the
	// user's own text: notes only exist on that path.
	notes []string
}

func newInput(text, eventID string) *input {
	return &input{text: text, cause: eventID, ids: []string{eventID}}
}

func (b *inbox) add(next *input) *input {
	b.inputs = append(b.inputs, next)
	return next
}

// first is the first input in that state, or nil.
func (b *inbox) first(state inputState) *input {
	for _, one := range b.inputs {
		if one.state == state {
			return one
		}
	}
	return nil
}

func (b *inbox) waiting() []*input {
	return slices.DeleteFunc(slices.Clone(b.inputs), func(one *input) bool { return one.state != inputWaiting })
}

func (b *inbox) byID(eventID string) *input {
	for _, one := range b.inputs {
		if slices.Contains(one.ids, eventID) {
			return one
		}
	}
	return nil
}

func (b *inbox) remove(gone ...*input) {
	b.inputs = slices.DeleteFunc(b.inputs, func(one *input) bool { return slices.Contains(gone, one) })
}

func (b *inbox) clear() { b.inputs = nil }

// write gives the input to the agent, behind what it has.
func (b *inbox) write(one *input) {
	b.remove(one)
	one.state = inputWritten
	b.inputs = slices.Insert(b.inputs, b.agents(), one)
}

func (b *inbox) agents() int {
	at := slices.IndexFunc(b.inputs, func(one *input) bool { return one.state == inputWaiting || one.state == inputHeld })
	if at < 0 {
		return len(b.inputs)
	}
	return at
}

// turn are the inputs the turn that runs is about: those the agent read, or the one it was opened with
// while the agent did not say that it read it.
func (b *inbox) turn() []*input {
	read := slices.DeleteFunc(slices.Clone(b.inputs), func(one *input) bool { return one.state != inputRead })
	if opening := b.first(inputWritten); len(read) == 0 && opening != nil {
		return []*input{opening}
	}
	return read
}

// turnOver is the end of a turn: what the agent read is done. What it did not read stays its own.
func (b *inbox) turnOver() {
	b.inputs = slices.DeleteFunc(b.inputs, func(one *input) bool { return one.state == inputRead })
}

// hold joins inputs to the held one, which runs again as one turn, and gives it.
func (b *inbox) hold(cut []*input) *input {
	held := b.first(inputHeld)
	if len(cut) == 0 {
		return held
	}
	if held == nil {
		held, cut = cut[0], cut[1:]
		b.remove(held)
		held.state = inputHeld
		b.inputs = slices.Insert(b.inputs, b.agents(), held)
	}
	// Whoever runs it may not know its text.
	held.again = ""
	for _, one := range cut {
		held.text += "\n\n" + one.text
		held.cause = one.cause
		held.ids = append(held.ids, one.ids...)
	}
	b.remove(cut...)
	return held
}

// holdRead is hold for what the agent read since the turn was cut short.
func (b *inbox) holdRead() *input {
	if read := b.turn(); len(read) > 0 && read[0].state == inputRead {
		return b.hold(read)
	}
	return b.first(inputHeld)
}

// agentGone takes back what an agent that is gone had: what it did not read waits again, and what it
// read in a turn that is not over is held.
func (b *inbox) agentGone() {
	b.holdRead()
	for _, one := range b.inputs {
		if one.state == inputWritten {
			one.state = inputWaiting
		}
	}
}
