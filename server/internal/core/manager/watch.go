package manager

import (
	"context"
	"log/slog"
	"maps"
	"slices"
	"time"

	"calin/internal/core/store"
	"calin/internal/git"
	"calin/internal/proto"
)

func (m *Manager) seenPulls(id string) []proto.WorkPullRequest {
	pulls, _ := m.knownPulls(id)
	return pulls
}

func (m *Manager) knownPulls(id string) ([]proto.WorkPullRequest, bool) {
	if m.registry.DryRun() {
		repo, err := m.issueRepo(id)
		if err != nil {
			return nil, true
		}
		return m.samplePulls(*repo), true
	}
	return m.board.repo(id).latestPulls()
}

// watchSilent has the store announce the sessions whose agent fell silent.
func (m *Manager) watchSilent() {
	m.background.start(func(ctx context.Context) {
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Minute):
			}
			if err := m.store.AnnounceSilent(ctx); err != nil && ctx.Err() == nil {
				slog.Warn("could not look for silent agents", "err", err)
			}
		}
	})
}

// startGitHubPoll looks at GitHub on one timer: first what could not be read when a turn ended, then
// the rest of GitHub's state, repo by repo (GitHub work spec, section 4).
func (m *Manager) startGitHubPoll() {
	if m.registry.DryRun() || m.config.PullRequestPoll == 0 {
		return
	}
	m.background.start(func(ctx context.Context) {
		for ctx.Err() == nil {
			m.wakeOpened()
			m.watchWork(ctx)
			select {
			case <-ctx.Done():
				return
			case <-time.After(m.config.PullRequestPoll):
			}
		}
	})
}

func (m *Manager) watchWork(ctx context.Context) {
	interval := m.refreshInterval()
	if interval == 0 || m.budget.paused() {
		return
	}
	interval = max(interval, m.budget.stretched())
	linked, err := m.linkedRepos(ctx)
	if err != nil {
		slog.Warn("could not read the links to watch", "err", err)
		return
	}
	watched := m.board.watched(linked)
	for _, id := range slices.Sorted(maps.Keys(watched)) {
		if ctx.Err() != nil || m.budget.paused() {
			return
		}
		r := m.board.repo(id)
		if r.pullsDue(watched[id], interval) {
			m.watchRepo(ctx, id, watched[id], nil)
		}
		if r.runsDue(interval) {
			if a, err := m.askedOne(ctx, id); err == nil {
				_, _ = m.repoRuns(ctx, a, true)
			}
		}
	}
	m.projectAutoMove(ctx)
}

func (m *Manager) watchRepo(ctx context.Context, id string, states git.PullRequestStates, after *uint32) {
	a, err := m.askedOne(ctx, id)
	if err == nil {
		before := m.budget.reads.Load()
		_, err = m.repoPulls(ctx, a, states, true, after)
		m.settleLimit(ctx, before)
	}
	if err != nil {
		slog.Debug("could not read the repo's pull requests", "repo", id, "err", err)
	}
}

func (m *Manager) linkedRepos(ctx context.Context) (map[string]bool, error) {
	links, err := m.Links(ctx, store.LinkFilter{Kind: new(proto.WorkKindPullRequest)})
	if err != nil {
		return nil, err
	}
	sessions, err := m.List(ctx)
	if err != nil {
		return nil, err
	}
	byID := map[string]*proto.Session{}
	for i := range sessions {
		byID[sessions[i].ID] = &sessions[i]
	}
	watched := map[string]bool{}
	for _, link := range links {
		s := byID[link.SessionID]
		if watched[link.RepoID] || s == nil || m.refuseImported(s.ID) != nil {
			continue
		}
		over := s.Status == proto.SessionStatusDone || s.Status == proto.SessionStatusFailed || s.Status == proto.SessionStatusCancelled
		if !s.Archived && !over || m.linkStillOpen(link) {
			watched[link.RepoID] = true
		}
	}
	return watched, nil
}

func (m *Manager) linkStillOpen(link proto.WorkLink) bool {
	r := m.board.repo(link.RepoID)
	r.mu.Lock()
	defer r.mu.Unlock()
	p, seen := r.latest[link.Number]
	return !seen || p.State.IsOpen()
}
