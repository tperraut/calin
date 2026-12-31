package manager

import (
	"context"
	"slices"

	"calin/internal/core/workspace"
	"calin/internal/proto"
)

// containersIn lists the containers a clean-up of that scope offers to remove.
func (m *Manager) containersIn(ctx context.Context, scope proto.CleanupScope) ([]proto.CleanupContainer, error) {
	in, err := m.sessionsIn(ctx, scope)
	if err != nil {
		return nil, err
	}
	var found []proto.CleanupContainer
	for _, c := range m.config.Containers.List(ctx) {
		s := in.session(c.Session)
		if s == nil || in.rule == workspace.Unused && !in.archived[s.RootSessionID] {
			continue
		}
		found = append(found, proto.CleanupContainer{
			ID: c.ID, Engine: c.Engine, Name: c.Name, Image: c.Image, Running: c.Running, AutoRemove: c.AutoRemove,
			SessionID: s.ID, SessionTitle: s.Title,
		})
	}
	return found, nil
}

// session is the one of that id, when the scope covers it.
func (c *cleanupSessions) session(id string) *proto.Session {
	at := slices.IndexFunc(c.all, func(s proto.Session) bool { return s.ID == id })
	if at < 0 || !c.covers(&c.all[at]) {
		return nil
	}
	return &c.all[at]
}

func (m *Manager) removeContainers(ctx context.Context, request proto.CleanupRequest) []proto.CleanupContainerOutcome {
	var outcomes []proto.CleanupContainerOutcome
	for _, asked := range request.Containers {
		outcome := proto.CleanupContainerOutcome{ID: asked.ID}
		if err := m.removeContainer(ctx, request.Scope, asked); err != nil {
			outcome.Refused = new(reasonOf(err, "remove a container"))
		}
		outcomes = append(outcomes, outcome)
	}
	return outcomes
}

// removeContainer works in the driver of the task's root, so that the task is not unarchived, and no
// agent of it started, between the last look at the container and its removal.
func (m *Manager) removeContainer(ctx context.Context, scope proto.CleanupScope, asked proto.CleanupContainerTarget) error {
	in, err := m.sessionsIn(ctx, scope)
	if err != nil {
		return err
	}
	session := in.session(asked.SessionID)
	if session == nil {
		return conflict("not part of this clean-up")
	}
	return m.tell(ctx, session.RootSessionID, func(d *driver) error {
		root, err := d.m.Get(d.ctx, d.id)
		if err != nil {
			return err
		}
		if !root.Session.Archived {
			return conflict("its task is not archived")
		}
		owner, err := d.m.Get(d.ctx, asked.SessionID)
		if err != nil {
			return err
		}
		if status := owner.Session.Status; !status.IsSettled() {
			return conflict("its session is %s", status)
		}
		now, err := d.m.config.Containers.Get(d.ctx, asked.Engine, asked.ID)
		if err != nil {
			return conflict("%s", err)
		}
		if now.Session != asked.SessionID {
			return conflict("its label no longer names this task")
		}
		if err := d.m.config.Containers.Remove(d.ctx, asked.Engine, asked.ID); err != nil {
			return conflict("%s", err)
		}
		return nil
	})
}
