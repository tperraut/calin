package manager

import (
	"context"
	"log/slog"

	"calin/internal/git"
	"calin/internal/proto"
)

// mergeEnded reads the task's pull requests again when a call that merges one ends. A failed call
// counts: `gh pr merge --delete-branch` can fail on the local branch once GitHub has merged.
func (m *Manager) mergeEnded(sessionID string, item *proto.Item) {
	tool, ok := item.Content.(*proto.ContentTool)
	if !ok || tool.ToolKind != proto.ToolKindExecute || m.registry.DryRun() || !git.MergesPullRequest(orEmpty(toolText(tool, "command"))) {
		return
	}
	m.background.start(func(ctx context.Context) { m.readTaskPulls(ctx, sessionID) })
}

func (m *Manager) readTaskPulls(ctx context.Context, sessionID string) {
	links, err := m.readPullLinks(ctx)
	if err != nil {
		slog.Warn("could not read the links of a task that merged", "session", sessionID, "err", err)
		return
	}
	session := links.session(sessionID)
	if session == nil {
		return
	}
	read := map[string]bool{}
	for _, one := range links.of(session.RootSessionID) {
		if id := one.link.RepoID; !read[id] && m.linkStillOpen(one.link) {
			read[id] = true
			m.watchRepo(ctx, id, git.AllPullRequests, nil)
		}
	}
}
