package manager

import (
	"context"
	"errors"
	"log/slog"
	"slices"

	"calin/internal/core/store"
	"calin/internal/proto"
)

// This file makes sessions `done` (workspace spec, section 10).

// taskPull is a pull request linked to a task or to a session below it.
type taskPull struct {
	item proto.WorkRef
	// seen is what GitHub last said of it; nil until it was read.
	seen *proto.WorkPullRequest
}

func (p *taskPull) isMerged() bool {
	return p.seen != nil && p.seen.State == proto.PullRequestStateMerged
}

func (p *taskPull) mayBeOpen() bool { return p.seen == nil || p.seen.State.IsOpen() }

// mergedBefore is true when the pull request was merged when its task was last `done`: it is on
// record, or GitHub says so.
func (p *taskPull) mergedBefore(last *store.LastDone) bool {
	if last == nil {
		return false
	}
	return last.Merged != nil && slices.Contains(*last.Merged, p.item) ||
		p.isMerged() && p.seen.MergedAt != nil && *p.seen.MergedAt <= last.At
}

func (m *Manager) taskPulls(links *pullLinks, sessionID string) []taskPull {
	seen := m.seenPullsByRepo()
	var pulls []taskPull
	for _, one := range links.of(sessionID) {
		item := proto.WorkRef{RepoID: one.link.RepoID, Kind: one.link.Kind, Number: one.link.Number}
		if one.link.Origin == proto.LinkOriginImpact ||
			slices.ContainsFunc(pulls, func(p taskPull) bool { return p.item == item }) {
			continue
		}
		pull := taskPull{item: item}
		listed := seen(item.RepoID)
		if at := slices.IndexFunc(listed, func(p proto.WorkPullRequest) bool { return p.Number == item.Number }); at >= 0 {
			pull.seen = &listed[at]
		}
		pulls = append(pulls, pull)
	}
	return pulls
}

// isDelivered is the rule that makes a task `done` by itself, as far as the store and GitHub know.
func (m *Manager) isDelivered(ctx context.Context, links *pullLinks, task *proto.Session) (bool, error) {
	if !mayBeDelivered(task) {
		return false, nil
	}
	pulls := m.taskPulls(links, task.ID)
	if slices.ContainsFunc(pulls, func(p taskPull) bool { return p.mayBeOpen() }) {
		return false, nil
	}
	last, err := m.store.LastDone(ctx, task.ID)
	if err != nil {
		return false, err
	}
	if !slices.ContainsFunc(pulls, func(p taskPull) bool { return p.isMerged() && !p.mergedBefore(last) }) {
		return false, nil
	}
	detail, err := m.Get(ctx, task.ID)
	return err == nil && !slices.ContainsFunc(detail.Steps, hasWorkLeft), err
}

func mayBeDelivered(task *proto.Session) bool {
	return task.ParentSessionID == nil && !task.Archived && task.Imported == nil &&
		task.Status == proto.SessionStatusReview &&
		task.Attention != nil && *task.Attention == proto.AttentionReview
}

func hasWorkLeft(step proto.TaskStep) bool {
	return step.State != proto.StepStateDone || slices.ContainsFunc(step.Todos, func(todo proto.TaskTodo) bool {
		switch todo := todo.(type) {
		case *proto.TaskTodoAgent:
			return !todo.Done
		case *proto.TaskTodoManual:
			return !todo.Done
		}
		return false
	})
}

// watchDelivered looks at a task each time it or its team changes, and at every task when a repo's
// pull requests do. The task's driver has the last word.
func (m *Manager) watchDelivered() {
	m.background.start(func(ctx context.Context) {
		for {
			_, live, err := m.store.SubscribeSessions(ctx)
			if err != nil {
				return
			}
			m.finishDelivered(ctx, "")
			err = m.followDelivered(ctx, live)
			live.Close()
			if _, lagged := errors.AsType[*store.LaggedError](err); !lagged {
				return
			}
		}
	})
}

func (m *Manager) followDelivered(ctx context.Context, live *store.Live[store.Feed]) error {
	for {
		changed, err := live.Next(ctx)
		if err != nil {
			return err
		}
		if changed.Session == nil {
			m.finishDelivered(ctx, "")
		} else if mayBeDelivered(changed.Session) {
			m.finishDelivered(ctx, changed.Session.ID)
		}
	}
}

// finishDelivered asks the driver of that task, or of every task when it is empty, to make it `done`
// if its work was merged.
func (m *Manager) finishDelivered(ctx context.Context, taskID string) {
	links, err := m.readPullLinks(ctx)
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		slog.Warn("could not look for tasks whose work was merged", "err", err)
		return
	}
	for _, task := range links.sessions {
		if taskID != "" && task.ID != taskID {
			continue
		}
		delivered, err := m.isDelivered(ctx, links, &task)
		if err != nil {
			slog.Warn("could not tell whether the task's work was merged", "session", task.ID, "err", err)
		}
		if delivered {
			_ = m.notify(task.ID, "could not make the task done", (*driver).finishDelivered)
		}
	}
}

func (d *driver) finishDelivered() error {
	d.deliveryOwed = d.status == proto.SessionStatusReview && !d.isIdle()
	if d.status != proto.SessionStatusReview || d.deliveryOwed {
		return nil
	}
	for {
		links, err := d.m.readPullLinks(d.ctx)
		if err != nil {
			return err
		}
		task := links.session(d.id)
		// Only after reading: a report counts from before its child is seen at rest. Its arrival has the
		// task looked at again.
		if task == nil || d.m.messages.any(d.id) {
			return nil
		}
		if delivered, err := d.m.isDelivered(d.ctx, links, task); err != nil || !delivered {
			return err
		}
		done := &proto.EventSessionStatus{Status: proto.SessionStatusDone}
		if err := d.recordDone(links, done, false, store.EventDraft{Team: links.team(d.id)}); !errors.Is(err, store.ErrTeamMoved) {
			return err
		}
	}
}

// moveDone moves the session to or from `done`. When it was archived, a pull request GitHub was not
// asked about yet counts as merged.
func (d *driver) moveDone(move *proto.EventSessionStatus, archived bool, cause *string) error {
	links, err := d.m.readPullLinks(d.ctx)
	if err != nil {
		return err
	}
	return d.recordDone(links, move, archived, store.EventDraft{ParentID: cause})
}

// recordDone completes the draft with the move, and with what counts as merged from it on.
func (d *driver) recordDone(links *pullLinks, move *proto.EventSessionStatus, archived bool, draft store.EventDraft) error {
	merged, err := d.m.countedMerged(d.ctx, links, d.id, archived)
	if err != nil {
		return err
	}
	move.Merged, draft.Body = &merged, move
	_, err = d.append(draft)
	return err
}

func (m *Manager) countedMerged(ctx context.Context, links *pullLinks, sessionID string, archived bool) ([]proto.WorkRef, error) {
	last, err := m.store.LastDone(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	merged := []proto.WorkRef{}
	if last != nil && last.Merged != nil {
		merged = append(merged, *last.Merged...)
	}
	for _, pull := range m.taskPulls(links, sessionID) {
		counts := pull.isMerged() || archived && pull.seen == nil
		if counts && !slices.Contains(merged, pull.item) {
			merged = append(merged, pull.item)
		}
	}
	return merged, nil
}

func (d *driver) releaseIfOver() error {
	if !d.releaseOwed && !d.belowArchived || !d.isIdle() {
		return nil
	}
	if !d.releaseOwed && d.agent.handle != nil {
		// It may have been unarchived meanwhile.
		if err := d.readBelowArchived(); err != nil || !d.belowArchived {
			return err
		}
	}
	return d.releaseAgent()
}

// releaseAgent ends the process of an agent at rest. The next turn starts it again on its
// conversation.
func (d *driver) releaseAgent() error {
	d.releaseOwed = false
	if d.agent.handle == nil {
		return nil
	}
	if err := d.stopAgent(); err != nil {
		return err
	}
	if err := d.dropAgent(); err != nil {
		return err
	}
	return d.closeAgents(&heldTracker{}, proto.AgentStatusStopped, proto.AgentStatusDone)
}

// finishArchived makes `done` the archived sessions of logs written before archiving did so. The
// event is about the session's last one, so that no list changes its order.
func (m *Manager) finishArchived(ctx context.Context) error {
	links, err := m.readPullLinks(ctx)
	if err != nil {
		return err
	}
	for _, session := range links.sessions {
		if !session.Archived || session.Status == proto.SessionStatusDone || !session.Status.IsSettled() ||
			m.refuseImported(session.ID) != nil {
			continue
		}
		merged, err := m.countedMerged(ctx, links, session.ID, true)
		if err == nil {
			done := byCalin(&proto.EventSessionStatus{Status: proto.SessionStatusDone, Merged: &merged}, nil)
			done.TS = session.UpdatedAt
			_, err = m.store.Append(ctx, session.ID, done)
		}
		if err != nil {
			slog.Error("could not make the archived session done", "session", session.ID, "err", err)
		}
	}
	return nil
}
