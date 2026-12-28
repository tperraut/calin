package manager

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"

	"calin/internal/core/workspace"
	"calin/internal/git"
	"calin/internal/proto"
)

// worktreeReads is how many sessions' worktrees are looked at together, whoever asks.
const worktreeReads = 4

// Worktrees lists every worktree Calin created that is still on disk, newest session first
// (workspace spec, section 2).
func (m *Manager) Worktrees(ctx context.Context) ([]proto.WorktreeInfo, error) {
	sessions, err := m.List(ctx)
	if err != nil {
		return nil, err
	}
	found, err := readWorktrees(m, sessions, func(session proto.Session) ([]proto.WorktreeInfo, error) {
		return m.worktreesOf(ctx, session.ID)
	})
	return slices.Concat(found...), err
}

// readWorktrees runs read on each of them, within the limit all callers share, and gives the
// results in their order, or the first error.
func readWorktrees[Of, T any](m *Manager, each []Of, read func(Of) (T, error)) ([]T, error) {
	found := make([]T, len(each))
	failed := make([]error, len(each))
	var reads sync.WaitGroup
	for at, one := range each {
		m.worktreeSlots <- struct{}{}
		reads.Go(func() {
			defer func() { <-m.worktreeSlots }()
			found[at], failed[at] = read(one)
		})
	}
	reads.Wait()
	for _, err := range failed {
		if err != nil {
			return nil, err
		}
	}
	return found, nil
}

func (m *Manager) worktreesOf(ctx context.Context, sessionID string) ([]proto.WorktreeInfo, error) {
	detail, err := m.Get(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	var found []proto.WorktreeInfo
	for _, repo := range detail.Repos {
		if info := m.worktreeInfo(ctx, detail, &repo); info != nil {
			found = append(found, *info)
		}
	}
	return found, nil
}

// worktreeInfo is one repo of a session as the clean-up page lists it; nil without a worktree on
// disk.
func (m *Manager) worktreeInfo(ctx context.Context, detail *proto.SessionDetail, repo *proto.SessionRepo) *proto.WorktreeInfo {
	registered := m.repos.Get(repo.RepoID)
	if repo.Branch == nil || repo.Mode != proto.RepoModeWrite || registered == nil {
		return nil
	}
	status, err := git.SummaryOfWorktree(ctx, registered.Path, repo.Path, *repo.Branch, repo.BaseRef)
	if err != nil {
		slog.Warn("could not look at a worktree", "session", detail.Session.ID, "repo", repo.Name, "err", err)
		return nil
	}
	if status == nil {
		return nil
	}
	return &proto.WorktreeInfo{
		SessionID:     detail.Session.ID,
		SessionTitle:  detail.Session.Title,
		SessionStatus: detail.Session.Status,
		LastActivity:  detail.Session.UpdatedAt,
		SessionRepoID: repo.ID,
		RepoID:        repo.RepoID,
		RepoName:      repo.Name,
		Branch:        *repo.Branch,
		Path:          repo.Path,
		SizeBytes:     m.worktreeSize(repo.Path),
		Uncommitted:   status.Uncommitted,
		Unpushed:      status.Unpushed,
		Upstream:      status.Upstream,
		PullRequests:  pullRequestsOf(detail, repo, m.seenPulls(repo.RepoID)),
	}
}

// worktreeSize is a worktree's size as last measured; nil while it is unknown. It never waits for a
// walk: one is started in the background when none is fresh.
func (m *Manager) worktreeSize(path string) *uint64 {
	known := m.sizes.Lookup(path, time.Now())
	if known.State == workspace.Measure {
		m.background.start(func(ctx context.Context) {
			var bytes *uint64
			if size, whole := git.SizeWithin(ctx, path, workspace.WalkLimit); whole {
				bytes = &size
			}
			m.sizes.Record(path, bytes, time.Now())
		})
	}
	return known.Bytes
}

// pullRequestsOf are the pull requests of one repo of a session, from the links projection
// (github-work spec, section 1): those it opened, then those only linked, each once, their state
// from seen (the watcher's last read).
func pullRequestsOf(detail *proto.SessionDetail, repo *proto.SessionRepo, seen []proto.WorkPullRequest) []proto.PullRequest {
	found := []proto.PullRequest{}
	for _, pull := range detail.PullRequests {
		if pull.SessionRepoID == repo.ID {
			found = append(found, refreshed(pull, seen))
		}
	}
	for _, link := range detail.Links {
		if link.Kind != proto.WorkKindPullRequest || link.RepoID != repo.RepoID ||
			slices.ContainsFunc(found, func(pull proto.PullRequest) bool { return pull.Number == link.Number }) {
			continue
		}
		found = append(found, linkedPullRequest(&link, repo.ID, seen))
	}
	return found
}

// linkedPullRequest is a pull request linked to a session that the session did not open: its state
// as GitHub last told the watcher, or open with nothing known (so the worktree is never taken as
// safe to delete on a guess).
func linkedPullRequest(link *proto.WorkLink, sessionRepoID string, seen []proto.WorkPullRequest) proto.PullRequest {
	pull := proto.PullRequest{
		SessionRepoID: sessionRepoID,
		Number:        link.Number,
		URL:           link.URL,
		Title:         link.Title,
		State:         proto.PullRequestStateOpen,
		Checks:        proto.CheckStateNone,
		Review:        proto.ReviewStateNone,
		UpdatedAt:     link.LinkedAt,
	}
	if at := slices.IndexFunc(seen, func(now proto.WorkPullRequest) bool { return now.Number == link.Number }); at >= 0 {
		now := seen[at]
		pull.Title, pull.State, pull.Checks, pull.Review, pull.UpdatedAt = now.Title, now.State, now.Checks, now.Review, now.UpdatedAt
	}
	return pull
}

// RemoveWorktrees removes the worktrees asked for, each on its own: one refusal does not stop the
// others (workspace spec, section 2).
func (m *Manager) RemoveWorktrees(ctx context.Context, request proto.RemoveWorktreesRequest) (proto.RemoveWorktreesResult, error) {
	result := proto.RemoveWorktreesResult{Removed: []proto.WorktreeRef{}, Refused: []proto.WorktreeRefusal{}}
	discard := workspace.Unsaved{}
	if request.DiscardUnsaved {
		discard = workspace.AnyUnsaved
	}
	for _, worktree := range request.Worktrees {
		if err := m.removeWorktree(ctx, worktree, discard); err != nil {
			reason := reasonOf(err, "remove a worktree")
			result.Refused = append(result.Refused, proto.WorktreeRefusal{Worktree: worktree, Reason: reason})
			continue
		}
		result.Removed = append(result.Removed, worktree)
	}
	if !request.DeleteAttachments {
		return result, nil
	}
	var sessions []string
	for _, worktree := range result.Removed {
		sessions = append(sessions, worktree.SessionID)
	}
	slices.Sort(sessions)
	for _, sessionID := range slices.Compact(sessions) {
		// The worktrees are gone either way: say what was removed.
		if err := m.deleteAllAttachments(ctx, sessionID); err != nil {
			slog.Error("could not delete the attachments", "session", sessionID, "err", err)
		}
	}
	return result, nil
}

func (m *Manager) removeWorktree(ctx context.Context, worktree proto.WorktreeRef, discard workspace.Unsaved) error {
	if _, err := m.Get(ctx, worktree.SessionID); err != nil {
		return err
	}
	return m.tell(ctx, worktree.SessionID, func(d *driver) error {
		return d.removeWorktree(worktree.SessionRepoID, discard, false)
	})
}

// reasonOf is what the user reads of work that failed: a refusal's own words, else "internal error"
// and a log line.
func reasonOf(err error, what string) string {
	if isRefusal(err) {
		return err.Error()
	}
	slog.Error("could not "+what, "err", err)
	return "internal error"
}

// RestoreWorktree puts a deleted worktree back on its branch.
func (m *Manager) RestoreWorktree(ctx context.Context, sessionID, sessionRepoID string) (proto.SessionRepo, error) {
	if _, err := m.Get(ctx, sessionID); err != nil {
		return proto.SessionRepo{}, err
	}
	return ask(ctx, m, sessionID, func(d *driver) (proto.SessionRepo, error) {
		return d.restoreWorktree(sessionRepoID, false)
	})
}

// retrying are the sessions whose setup is running again.
type retrying struct {
	mu       sync.Mutex
	sessions map[string]bool
}

// start is false when a setup of the session is already running again. Otherwise the caller owes
// end.
func (r *retrying) start(sessionID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sessions[sessionID] {
		return false
	}
	if r.sessions == nil {
		r.sessions = map[string]bool{}
	}
	r.sessions[sessionID] = true
	return true
}

func (r *retrying) end(sessionID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.sessions, sessionID)
}

// RerunSetup runs a repo's setup command again in the session's worktree of it. It is refused while
// the session's agent works (the session would wait on it, Stop included) and while another Retry
// of the session is on its way (workspace spec, section 2).
func (m *Manager) RerunSetup(ctx context.Context, sessionID, sessionRepoID string) error {
	detail, err := m.Get(ctx, sessionID)
	if err != nil {
		return err
	}
	if !detail.Session.Status.IsSettled() {
		return conflict("the session is at work: retry the setup once its turn ended")
	}
	if !m.retrying.start(sessionID) {
		return conflict("a setup of this session is already running again")
	}
	defer m.retrying.end(sessionID)
	return m.tell(ctx, sessionID, func(d *driver) error { return d.rerunSetup(sessionRepoID) })
}
