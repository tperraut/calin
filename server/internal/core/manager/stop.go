package manager

import (
	"context"
	"slices"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/proto"
)

// stopBy is who ends a session.
type stopBy int

const (
	stopByUser stopBy = iota
	// stopByAncestor is for a session above that is being stopped: nobody is left to report to.
	stopByAncestor
	// stopByParent is for the agent that dispatched it.
	stopByParent
)

// Interrupt asks the agent to end its current turn. The session returns to `review` when the agent
// has done so.
func (m *Manager) Interrupt(ctx context.Context, sessionID string) error {
	detail, err := m.Get(ctx, sessionID)
	if err != nil {
		return err
	}
	// A turn may be waiting for a slot; the driver knows whether one is.
	if status := detail.Session.Status; !hasTurn(status) && status != proto.SessionStatusQueued {
		return noTurn(status)
	}
	return m.tell(ctx, sessionID, (*driver).interrupt)
}

// Stop ends the session's agent and cancels the session, after doing the same to every session
// dispatched from it that is still at work.
func (m *Manager) Stop(ctx context.Context, sessionID string) error {
	detail, err := m.Get(ctx, sessionID)
	if err != nil {
		return err
	}
	if isClosed(detail.Session.Status) {
		return closedError(detail.Session.Status)
	}
	if err := m.refuseImported(sessionID); err != nil {
		return err
	}
	// Deepest first, so that no child is left running under a parent that is gone.
	if err := m.stopDescendants(ctx, sessionID); err != nil {
		return err
	}
	return m.stopOne(ctx, sessionID, stopByUser)
}

func (m *Manager) stopDescendants(ctx context.Context, sessionID string) error {
	below, err := m.descendants(ctx, sessionID)
	if err != nil {
		return err
	}
	for _, descendant := range slices.Backward(below) {
		if descendant.Status.IsSettled() {
			continue
		}
		// A conflict: it ended on its own meanwhile.
		if err := m.stopOne(ctx, descendant.ID, stopByAncestor); err != nil && !core.IsKind(err, core.Conflict) {
			return err
		}
	}
	return nil
}

func (m *Manager) stopOne(ctx context.Context, sessionID string, by stopBy) error {
	return m.tell(ctx, sessionID, func(d *driver) error { return d.stop(by) })
}

// descendants are the sessions dispatched from this one, directly or not: a parent before its
// children.
func (m *Manager) descendants(ctx context.Context, sessionID string) ([]proto.Session, error) {
	sessions, err := m.store.Sessions(ctx)
	return sessionsBelow(sessions, sessionID), err
}

// sessionsBelow is descendants among sessions listed newest first.
func sessionsBelow(sessions []proto.Session, sessionID string) []proto.Session {
	var found []proto.Session
	parents := []string{sessionID}
	for len(parents) > 0 {
		parent := parents[len(parents)-1]
		parents = parents[:len(parents)-1]
		// Oldest first, which is the order they were dispatched in.
		for _, session := range slices.Backward(sessions) {
			if samePtr(session.ParentSessionID, &parent) {
				parents = append(parents, session.ID)
				found = append(found, session)
			}
		}
	}
	return found
}

func (d *driver) interrupt() error {
	if !d.turn.running || d.status == proto.SessionStatusReview {
		return noTurn(d.status)
	}
	// An interrupted turn asks for nothing any more.
	if err := d.expirePermissions(); err != nil {
		return err
	}
	d.held = nil
	// The turn is about to end: a session without a slot does not join the queue for that, it stays
	// as it is until it rests.
	if d.parked == nil && !d.waitsOnUser() && d.takeSlot() {
		if err := d.resumeStatus(); err != nil {
			return err
		}
	}
	return d.askToEndTurn()
}

// askToEndTurn asks the agent to end its turn; what waits runs once it has, else the session rests.
// An agent that is gone fails the session, and one that does not end its turn in time is restarted.
func (d *driver) askToEndTurn() error {
	d.turn.interrupted = true
	return d.requestInterrupt()
}

func (d *driver) requestInterrupt() error {
	if d.turn.unheeded != nil && d.overload.pending != nil {
		return nil
	}
	if d.agent.handle == nil || d.agent.handle.Send(agents.Interrupt{}) != nil {
		return d.fail("the agent is no longer running")
	}
	d.armUnheeded()
	return nil
}

// restartUnheeding is for an agent that did not end the turn it was asked to end: it is stopped,
// what it left running is closed in the log, and it starts again on its conversation with what
// waits, the way a message after a stop starts it. Nothing waiting, the session rests.
func (d *driver) restartUnheeding() error {
	d.disarmUnheeded()
	if !d.turn.running || d.agent.handle == nil {
		return nil
	}
	for _, step := range []func() error{
		func() error { return d.recordError(unheededInterrupt) },
		d.stopAgent,
		d.closeTurnItems,
		d.agentExited,
	} {
		if err := step(); err != nil {
			return err
		}
	}
	return nil
}

// stop ends the agent and cancels the session. A child that had not come to rest since its last
// report tells its parent it was stopped, unless an ancestor is being stopped too.
func (d *driver) stop(by stopBy) error {
	if isClosed(d.status) {
		return closedError(d.status)
	}
	owesReport := !d.status.IsSettled()
	if by == stopByParent && !owesReport {
		return conflict("\"%s\" already came to rest (%s) and reported: there is nothing to cancel", d.title, d.status)
	}
	// The run ends with the session (workflows spec, section 6).
	if err := d.stopRun(); err != nil {
		return err
	}
	if err := d.stopWork(); err != nil {
		return err
	}
	followed := d.turnTracker()
	defer followed.release()
	if err := d.dropAgent(); err != nil {
		return err
	}
	d.forgetTurn()
	d.dropPending()
	// Before the session's last status: the changes belong to the turn.
	if err := d.closeAgents(&followed, proto.AgentStatusStopped, proto.AgentStatusStopped); err != nil {
		return err
	}
	return d.settle(proto.SessionStatusCancelled, nil, owesReport && by != stopByAncestor, ending{how: endedStopped})
}

// stopWork ends what the session has at work, keeping on record what each part still reports within
// the grace period.
func (d *driver) stopWork() error {
	// First: an agent waiting for a repo it asked for would otherwise hold up its own stop.
	d.abortAttaching()
	for _, step := range []func() error{
		d.stopPreparation,
		d.expirePermissions,
		d.expireQuestion,
		d.stopAgent,
	} {
		if err := step(); err != nil {
			return err
		}
	}
	return nil
}

// stopPreparation waits for the git command that already runs, which cannot be recalled, so its
// repo is on record and a later message can go on from there.
func (d *driver) stopPreparation() error {
	stopping := d.preparation
	if stopping == nil {
		return nil
	}
	d.preparation = nil
	defer stopping.leave()
	stopping.job.cancel()
	grace, cancel := context.WithTimeout(d.ctx, stopGrace)
	defer cancel()
	for {
		step, found := within(grace, stopping.job.results)
		if !found {
			return nil
		}
		switch step.(type) {
		case reposReady, repoFailed:
			return nil
		case repoReady, setupStarted, setupEnded:
			if err := d.recordPrepared(step, nil); err != nil {
				return err
			}
		}
	}
}

// fail records that the session cannot go on and fails it.
func (d *driver) fail(message string) error {
	// In a workflow run an agent that fails fails its node, and the run decides what becomes of the
	// session (workflows spec, section 3).
	if d.workflow.isRunning() {
		return d.leadLost(message)
	}
	owesReport := !d.status.IsSettled()
	followed := d.turnTracker()
	defer followed.release()
	if err := d.dropAgent(); err != nil {
		return err
	}
	d.abortAttaching()
	d.workflow.abort()
	if d.preparation != nil {
		d.preparation.leave()
		d.preparation = nil
	}
	d.forgetTurn()
	d.dropPending()
	for _, step := range []func() error{
		d.expirePermissions,
		d.expireQuestion,
		func() error { return d.recordError(message) },
		func() error { return d.closeAgents(&followed, proto.AgentStatusFailed, proto.AgentStatusFailed) },
	} {
		if err := step(); err != nil {
			return err
		}
	}
	if d.status == proto.SessionStatusDone {
		// What failed is background work the session was archived with.
		return nil
	}
	return d.settle(proto.SessionStatusFailed, &message, owesReport, ending{how: endedFailed, why: message})
}
