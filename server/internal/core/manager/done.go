package manager

import (
	"context"
	"log/slog"
	"slices"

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

// becomeDone moves the session to `done`, and owes the release of its agent if that one is idle. For
// a session that is archived, a pull request GitHub was not asked about yet counts as merged.
func (d *driver) becomeDone(archived bool) error {
	d.releaseOwed = d.isIdle()
	return d.moveDone(&proto.EventSessionStatus{Status: proto.SessionStatusDone}, archived, nil)
}

// moveDone records a move to or from `done`, with what counts as merged from then on.
func (d *driver) moveDone(move *proto.EventSessionStatus, archived bool, cause *string) error {
	links, err := d.m.readPullLinks(d.ctx)
	if err != nil {
		return err
	}
	merged, err := d.m.countedMerged(d.ctx, links, d.id, archived)
	if err != nil {
		return err
	}
	move.Merged = &merged
	_, err = d.append(byCalin(move, cause))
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
