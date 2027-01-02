package manager

import (
	"calin/internal/agents"
	"calin/internal/core/store"
	"calin/internal/proto"
	"fmt"
	"slices"
)

const (
	agentGone = "the agent is no longer running"
	// unheededInterrupt is said in the transcript when an interrupted turn did not end in time.
	unheededInterrupt = "The agent did not end its turn after the interrupt: Calin stopped it and started it again on its conversation."
)

// beginTurn starts a turn on an input, starting the agent first if it is not running.
func (d *driver) beginTurn(next *input) error {
	next.state = inputWaiting
	// A session that waits on the user stays `waiting` through the turn.
	if !d.waitsOnUser() && !d.takeSlot() {
		return d.waitForSlot(next, nil)
	}
	if err := d.releaseHeld(); err != nil {
		return err
	}
	d.turn.cause = &next.cause
	text, err := d.idleReturn(next.text)
	if err != nil {
		return err
	}
	d.turn.interrupted = false
	if err := d.resumeStatus(); err != nil {
		return err
	}
	// What the agent is handed, which may say more than the user wrote.
	next.text = d.withNotes(text)
	if d.restartNeeded() {
		if err := d.stopAgent(); err != nil {
			return err
		}
		if err := d.dropAgent(); err != nil {
			return err
		}
	}
	d.followChanges()
	if len(next.ids) > 1 {
		// The turn is on record as the answer to one of them: the log is to say which others it has.
		if err := d.recordWait(next, wait{until: proto.InputWaitNextStep, written: true}); err != nil {
			return err
		}
	}
	if d.agent.handle == nil {
		return d.startAgent(next)
	}
	if d.agent.handle.Send(agents.UserMessage(d.words(next))) != nil {
		return d.fail(agentGone)
	}
	if _, err := d.setAgentStatus(proto.AgentStatusRunning); err != nil {
		return err
	}
	d.turn.running = true
	return d.turnHanded(next)
}

// releaseHeld is for a turn that starts while another is held: the held one runs next, with all the
// agent read since it was cut short.
func (d *driver) releaseHeld() error {
	held := d.inbox.holdRead()
	if held == nil {
		return nil
	}
	held.state = inputWaiting
	if err := d.nameCause(held); err != nil {
		return err
	}
	until := proto.InputWaitTurnEnd
	if runner := d.sessionRunner(); runner != nil && runner.TakesInputMidTurn() {
		until = proto.InputWaitNextStep
	}
	return d.noteWait(held, until)
}

// followChanges takes what the repos hold now as not this turn's doing: neither what was there when
// the agent starts, nor what the user changed in a terminal or another editor since its last turn.
func (d *driver) followChanges() {
	tracker := d.m.trackers.fresh(d.id)
	defer tracker.mu.Unlock()
	tracker.baseline(d.ctx, d.id, d.repos)
}

// turnHanded follows the input the turn that just began was handed; what else waits follows it into the
// turn when the agent takes that.
func (d *driver) turnHanded(next *input) error {
	if err := d.handed(next); err != nil {
		return err
	}
	return d.handWaiting()
}

func orEmpty(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}

func (d *driver) modelChangePending() bool { return !samePtr(d.agent.model, d.setup.Model) }

func (d *driver) restartNeeded() bool {
	return d.agent.handle != nil &&
		(d.modelChangePending() || !samePtr(d.agent.effort, d.setup.Effort))
}

func (d *driver) turnEnded() error {
	if !d.turn.running {
		// One the agent began by itself, on what it was written.
		d.inbox.turnOver()
		return nil
	}
	if err := d.endRequests(); err != nil {
		return err
	}
	if model, moves, err := d.overloadBoundary(); err != nil {
		return err
	} else if moves {
		return d.continueOn(model)
	}
	// Asked to stop, it stops: running out on the way changes nothing.
	if d.turn.limitHit == nil || d.turn.interrupted {
		d.inbox.turnOver()
	}
	if compacting, err := d.compactionBoundary(); err != nil || compacting {
		return err
	}
	d.clearTurnActivity()
	interrupted := d.turn.interrupted
	d.turn.interrupted = false
	if d.lead != nil {
		d.lead.lastTurnInterrupted = interrupted
	}
	hit := d.turn.limitHit
	d.turn.limitHit = nil
	if hit != nil && !interrupted {
		return d.ranOut(hit)
	}
	d.captureLead(interrupted)
	return d.afterTurn()
}

// afterTurn goes on with what waits now, after an interrupted turn too.
func (d *driver) afterTurn() error {
	// The turn ended before the agent read what it was sent last: the agent reads it in a turn it
	// starts by itself (`Runner`, "Input during a turn"). Nothing is sent again.
	if unread := d.inbox.first(inputWritten); unread != nil {
		return d.turnBoundary(unread.cause)
	}
	next := d.inbox.first(inputWaiting)
	if next == nil {
		return d.restAfterTurn()
	}
	// The next turn follows at once when the session may run. One that may not waits for a slot,
	// with what it was handed.
	if !d.nextTurnRuns() {
		return d.holdNextTurn()
	}
	return d.nextTurn(next)
}

// nextTurnRuns is true when a turn on what waits may begin now: the session waits on the user (and
// stays `waiting`), runs already, or takes a free slot.
func (d *driver) nextTurnRuns() bool {
	return d.waitsOnUser() ||
		(d.parked == nil && (d.status == proto.SessionStatusRunning || d.takeSlot()))
}

// endLeadTurn makes the lead idle, and puts the changes of the turn it ended on record.
func (d *driver) endLeadTurn() error {
	ended, err := d.setAgentStatus(proto.AgentStatusIdle)
	if err != nil {
		return err
	}
	tracker := d.m.trackers.find(d.id)
	if tracker == nil {
		return nil
	}
	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	return d.reportUnreported(tracker, ended)
}

func (d *driver) restAfterTurn() error {
	d.turn.running = false
	if err := d.endLeadTurn(); err != nil {
		return err
	}
	return d.rest()
}

// holdNextTurn ends the turn and waits for a slot with what is to follow it.
func (d *driver) holdNextTurn() error {
	d.turn.running = false
	if err := d.endLeadTurn(); err != nil || d.parked != nil {
		return err
	}
	return d.park(resumeTurn{})
}

// nextTurn begins the next turn on an input, which the agent is handed.
func (d *driver) nextTurn(next *input) error {
	if d.restartNeeded() {
		d.turn.running = false
		if err := d.endLeadTurn(); err != nil {
			return err
		}
		return d.beginTurn(next)
	}
	if err := d.turnBoundary(next.cause); err != nil {
		return err
	}
	next.text = d.withNotes(next.text)
	if err := d.sendToAgent(next, d.words(next)); err != nil {
		return err
	}
	return d.handWaiting()
}

// turnBoundary ends one turn and begins the next, caused by cause: the log has no event for the end
// of a turn but the agent's status.
func (d *driver) turnBoundary(cause string) error {
	if err := d.endLeadTurn(); err != nil {
		return err
	}
	d.turn.cause = &cause
	if _, err := d.setAgentStatus(proto.AgentStatusRunning); err != nil {
		return err
	}
	return d.resumeStatus()
}

// reportUnreported appends a `file_changed` for each change the turn made that no tool call
// reported, caused by ended, the event that ended the turn. The shell does not say which subagent
// ran a command: they are the lead's. The tracker is held while appending, so that a save in
// between is not lost.
func (d *driver) reportUnreported(tracker *tracker, ended *string) error {
	if ended == nil {
		ended = d.turn.cause
	}
	for _, found := range tracker.endTurn(d.ctx, d.id, d.repos) {
		listed := found.changes[:min(len(found.changes), maxChangesPerTurn)]
		for _, change := range listed {
			changed := &proto.EventFileChanged{SessionRepoID: &found.repo.ID, Path: change.path, Op: change.op}
			if _, err := d.append(d.byLead(changed, ended)); err != nil {
				return err
			}
		}
		if more := len(found.changes) - len(listed); more > 0 {
			if _, err := d.append(d.byLead(tooManyChanges(more, found.repo.Name), ended)); err != nil {
				return err
			}
		}
	}
	return nil
}

// rest is for an agent that has nothing left to do for now: the session is in `review` and, when it
// is a child, reports. A session with a question open keeps waiting for its answer instead.
func (d *driver) rest() error {
	if d.question != nil {
		return d.waitForUser(store.WaitingForAnswer)
	}
	if d.workflow.isRunning() {
		// The lead resting ends its node, not the session.
		d.leadRested()
		return nil
	}
	if atRest(d.status) {
		return nil
	}
	return d.settle(proto.SessionStatusReview, nil, !d.status.IsSettled(), ending{how: endedRested})
}

// waitsOnUser is true while the user owes the session an answer.
func (d *driver) waitsOnUser() bool {
	return d.question != nil || slices.ContainsFunc(d.requests, (*openRequest).isOpen)
}

// waitForUser makes the session wait for the user, unless it already does.
func (d *driver) waitForUser(reason string) error {
	if d.status == proto.SessionStatusWaiting {
		return nil
	}
	return d.setStatus(proto.SessionStatusWaiting, &reason)
}

// resumeStatus moves a session whose turn goes on to `running`, unless it still waits on the user:
// it is `waiting` while a request or a question is open. Running takes a slot; without one the
// session is `queued` until there is one.
func (d *driver) resumeStatus() error {
	if d.waitsOnUser() || d.status == proto.SessionStatusRunning {
		return nil
	}
	if !d.takeSlot() {
		return d.park(resumeTurn{})
	}
	return d.setStatus(proto.SessionStatusRunning, nil)
}

func (d *driver) resumeIfWaiting() error {
	if d.status != proto.SessionStatusWaiting {
		return nil
	}
	return d.resumeStatus()
}

// forgetTurn forgets the turn in progress: nothing of it runs any more.
func (d *driver) forgetTurn() {
	d.overload = overloadState{}
	d.turn.running = false
	d.turn.interrupted = false
	d.clearTurnActivity()
}

func (d *driver) clearTurnActivity() {
	d.disarmUnheeded()
	clear(d.turn.items)
}

func tooManyChanges(more int, repo string) *proto.EventError {
	return &proto.EventError{Message: fmt.Sprintf("%d more files changed in %s during this turn than are listed one by one; the Changes view shows them all.", more, repo)}
}
