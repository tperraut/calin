package manager

import (
	"context"
	"log/slog"

	"calin/internal/git"
	"calin/internal/proto"
)

// mayMerge tells whether a finished call may have merged a pull request. A failed one may:
// `gh pr merge --delete-branch` can fail on the local branch once GitHub has merged.
func (m *Manager) mayMerge(item *proto.Item) bool {
	tool, ok := item.Content.(*proto.ContentTool)
	return ok && tool.ToolKind == proto.ToolKindExecute && item.Status != proto.ItemStatusDeclined &&
		!m.registry.DryRun() && git.MergesPullRequest(orEmpty(toolText(tool, "command")))
}

func (m *Manager) mergeEnded(sessionID string) {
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
			if !m.readRepoInTurn(ctx, id) {
				return
			}
		}
	}
}

// readRepoInTurn reads the repo's pull requests once one of GitHub's slots is free; false when
// GitHub may not be asked.
func (m *Manager) readRepoInTurn(ctx context.Context, repoID string) bool {
	release, err := m.githubSlot(ctx)
	if err != nil {
		return false
	}
	defer release()
	if m.budget.paused() {
		return false
	}
	m.watchRepo(ctx, repoID, git.AllPullRequests, nil)
	return true
}
