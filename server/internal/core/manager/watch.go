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
	if m.registry.DryRun() {
		pulls, _ := m.knownPulls(m.background.ctx, id)
		return pulls
	}
	pulls, _ := m.board.repo(id).latestPulls()
	return pulls
}

func refreshed(pull proto.PullRequest, seen []proto.WorkPullRequest) proto.PullRequest {
	for _, p := range seen {
		if p.Number == pull.Number && p.URL == pull.URL && supersedes(p, pull.State, pull.UpdatedAt) {
			return observedPull(pull, p)
		}
	}
	return pull
}

func observedPull(pull proto.PullRequest, p proto.WorkPullRequest) proto.PullRequest {
	pull.Title, pull.State, pull.Checks, pull.Review, pull.UpdatedAt = p.Title, p.State, p.Checks, p.Review, p.UpdatedAt
	return pull
}

func (m *Manager) knownPulls(ctx context.Context, id string) ([]proto.WorkPullRequest, bool) {
	if m.registry.DryRun() {
		repo, err := m.issueRepo(id)
		if err != nil {
			return nil, true
		}
		pulls, _ := m.samplePulls(ctx, *repo)
		return pulls, true
	}
	return m.board.repo(id).latestPulls()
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
		pulls, readErr := m.repoPulls(ctx, a, states, true, after)
		m.settleLimit(ctx, before)
		err = readErr
		if err == nil && m.registry.DryRun() {
			err = m.observe(ctx, id, pulls.items)
		}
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
		if !s.Archived && !over || m.linkStillOpen(s, link) {
			watched[link.RepoID] = true
		}
	}
	return watched, nil
}

func (m *Manager) linkStillOpen(s *proto.Session, link proto.WorkLink) bool {
	for _, brief := range s.PullRequests {
		if orEmpty(brief.RepoID) == link.RepoID && brief.Number == link.Number {
			return brief.State.IsOpen()
		}
	}
	r := m.board.repo(link.RepoID)
	r.mu.Lock()
	defer r.mu.Unlock()
	p, seen := r.latest[link.Number]
	return !seen || p.State.IsOpen()
}

func (m *Manager) observe(ctx context.Context, id string, pulls []proto.WorkPullRequest) error {
	recorded, err := m.store.RecordedPullRequests(ctx, id)
	if err == nil {
		m.recordChanges(recorded, pulls)
	}
	return err
}

func (m *Manager) recordChanges(recorded []store.RecordedPullRequest, pulls []proto.WorkPullRequest) {
	bySession := map[string][]proto.PullRequest{}
	for _, one := range recorded {
		for _, p := range pulls {
			old := one.PullRequest
			if old.Number != p.Number || old.URL != p.URL {
				continue
			}
			if now := observedPull(old, p); !samePullRequest(old, now) {
				bySession[one.SessionID] = append(bySession[one.SessionID], now)
			}
			break
		}
	}
	for id, observed := range bySession {
		_ = m.notify(id, "could not record the pull requests", func(d *driver) error {
			return d.recordObserved(observed)
		})
	}
}
