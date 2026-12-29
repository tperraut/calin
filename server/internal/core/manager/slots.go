package manager

import (
	"calin/internal/proto"
	"calin/internal/workflow"
)

// reservation keeps repos registered until they are attached. Whoever holds one releases it, once
// or more.
type reservation func()

func (r reservation) release() {
	if r != nil {
		r()
	}
}

// parked is a session that waits for a queue slot, and what it does with one.
type parked struct {
	granted <-chan struct{}
	then    resumption
}

func (p *parked) out() <-chan struct{} {
	if p == nil {
		return nil
	}
	return p.granted
}

// resumption is what a session goes on with once it holds a slot.
//
//sumtype:decl
type resumption interface{ resumption() }

// resumeLaunch is a turn on this input, after making the session's repos ready.
type resumeLaunch struct {
	input input
	repos reservation
	// was is the session's status before it joined the queue: what it goes back to when the user
	// takes the input back.
	was proto.SessionStatus
}

// resumeTurn is the turn in progress, which the session may now be said to run; or, when that turn
// has ended meanwhile, the inputs that waited behind it.
type resumeTurn struct{}

// resumeAction is a node of the workflow run that is work.
type resumeAction struct{ action workflow.Action }

func (resumeLaunch) resumption() {}
func (resumeTurn) resumption()   {}
func (resumeAction) resumption() {}

// takeSlot is true when the session may be `preparing` or `running`: it holds a queue slot, or took
// a free one just now. A child session always may: the queue is for root sessions.
func (d *driver) takeSlot() bool {
	return d.setup.Dispatch != nil || d.m.queue.tryAcquire(d.id)
}

// leaveQueue gives the session's slot back, or its place in the queue with what waited for one.
func (d *driver) leaveQueue() {
	if d.parked != nil {
		if waiting, ok := d.parked.then.(resumeLaunch); ok {
			waiting.repos.release()
		}
		d.parked = nil
	}
	if d.setup.Dispatch == nil {
		d.m.queue.leave(d.id)
	}
}

// park joins the queue: the session is `queued` until a slot is free, then goes on with then.
func (d *driver) park(then resumption) error {
	d.parked = &parked{granted: d.m.queue.acquire(d.id), then: then}
	if d.status == proto.SessionStatusQueued {
		return nil
	}
	return d.setStatus(proto.SessionStatusQueued, new(waitingForSlot))
}

// waitForSlot parks a turn on an input until a slot is free; the input waits for that. It takes
// over the reservation.
func (d *driver) waitForSlot(next input, repos reservation) error {
	was := d.status
	// Not for the prompt of a session that starts queued: that is the session's own state, not a
	// message held back.
	if d.lead != nil {
		if err := d.noteWait(next.eventID, proto.InputWaitSlot); err != nil {
			repos.release()
			return err
		}
	}
	return d.park(resumeLaunch{input: next, repos: repos, was: was})
}

// onGranted goes on with what waited for a slot, which the session holds now.
func (d *driver) onGranted() error {
	waited := d.parked
	d.parked = nil
	switch then := waited.then.(type) {
	case resumeLaunch:
		return d.launch(then.input, then.repos)
	case resumeAction:
		return d.begin(then.action)
	case resumeTurn:
	}
	switch {
	case d.turn.running:
		if err := d.resumeStatus(); err != nil {
			return err
		}
		d.forwardHeld()
		return d.handWaiting()
	case len(d.inbox.pending) == 0 || d.workflow.holdsLead():
		return d.rest()
	default:
		return d.runPending()
	}
}

// forwardHeld hands the agent the decisions that waited for a slot with the session.
func (d *driver) forwardHeld() {
	held := d.held
	d.held = nil
	for _, one := range held {
		d.forwardDecision(one.request, one.decision, one.message)
	}
}
