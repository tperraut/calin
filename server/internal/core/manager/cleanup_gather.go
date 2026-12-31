package manager

import (
	"cmp"
	"context"
	"log/slog"
	"slices"

	"calin/internal/core"
	"calin/internal/core/workspace"
	"calin/internal/files"
	"calin/internal/git"
	"calin/internal/proto"
)

type cleanupRead struct {
	session      workspace.Session
	repo         proto.SessionRepo
	index        int
	facts        workspace.Facts
	parentBranch string
	pulls        []proto.WorkPullRequest
	shared       bool
}

type repoBranch struct{ repo, branch string }
type sessionClone struct{ session, repo string }
type knownPullsOf func(string) ([]proto.WorkPullRequest, bool)

// cleanupSessions are all sessions, the oldest first, and which of them a scope covers.
type cleanupSessions struct {
	all  []proto.Session
	rule workspace.Scope
	// root is the task the scope is about; empty for all of them.
	root string
	// archived tells it of each task, by the id of its root.
	archived map[string]bool
}

func (c *cleanupSessions) covers(s *proto.Session) bool {
	return !isImport(s) && (c.root == "" || s.RootSessionID == c.root)
}

func (m *Manager) sessionsIn(ctx context.Context, scope proto.CleanupScope) (*cleanupSessions, error) {
	sessions, err := m.List(ctx)
	if err != nil {
		return nil, err
	}
	in := &cleanupSessions{all: sessions, rule: workspace.Unused, archived: map[string]bool{}}
	if task, ok := scope.(*proto.CleanupScopeTask); ok {
		detail, err := m.Get(ctx, task.SessionID)
		if err != nil {
			return nil, err
		}
		in.rule, in.root = workspace.Task, detail.Session.RootSessionID
	}
	slices.SortStableFunc(sessions, func(a, b proto.Session) int { return cmp.Compare(a.CreatedAt, b.CreatedAt) })
	for _, s := range sessions {
		if s.ParentSessionID == nil {
			in.archived[s.ID] = s.Archived
		}
	}
	return in, nil
}

func (m *Manager) gather(ctx context.Context, scope proto.CleanupScope, known knownPullsOf) (cleanupBatch, error) {
	in, err := m.sessionsIn(ctx, scope)
	if err != nil {
		return nil, err
	}
	survey := cleanupSurvey{uses: map[repoBranch][]string{}, imported: map[string]bool{}, paths: map[string]int{}}
	depths := map[string]int{}
	for index, s := range in.all {
		session, err := m.Files(ctx, s.ID)
		if err != nil {
			return nil, err
		}
		if s.ParentSessionID != nil {
			depths[s.ID] = depths[*s.ParentSessionID] + 1
		}
		facts := workspace.Facts{Scope: in.rule, Archived: in.archived[s.RootSessionID]}
		if status := session.Detail.Session.Status; !status.IsSettled() {
			facts.Busy = new(string(status))
		}
		survey.add(session, facts, in.covers(&s), index, depths[s.ID])
	}
	return survey.inspect(ctx, m, known, len(in.all))
}

type cleanupSurvey struct {
	uses     map[repoBranch][]string
	imported map[string]bool
	paths    map[string]int
	levels   [][]cleanupRead
}

func (survey *cleanupSurvey) add(session workspace.Session, facts workspace.Facts, candidate bool, index, depth int) {
	s := session.Detail.Session
	imported := isImport(&s)
	for _, repo := range session.Detail.Repos {
		survey.paths[repo.Path]++
		if repo.Branch == nil {
			continue
		}
		if imported {
			survey.imported[*repo.Branch] = true
		}
		if imported || !facts.Archived {
			key := repoBranch{repo.RepoID, *repo.Branch}
			survey.uses[key] = append(survey.uses[key], s.RootSessionID)
		}
		if !candidate || repo.Mode != proto.RepoModeWrite {
			continue
		}
		for len(survey.levels) <= depth {
			survey.levels = append(survey.levels, nil)
		}
		survey.levels[depth] = append(survey.levels[depth], cleanupRead{index: index, session: session, repo: repo, facts: facts})
	}
}

func (survey *cleanupSurvey) inspect(ctx context.Context, m *Manager, known knownPullsOf, count int) (cleanupBatch, error) {
	type listedPulls struct {
		pulls []proto.WorkPullRequest
		known bool
	}
	listed := map[string]listedPulls{}
	merged := map[sessionClone]string{}
	groups := make([]cleanupBatch, count)
	for _, level := range survey.levels {
		for i := range level {
			read := &level[i]
			s, r := read.session.Detail.Session, read.repo
			read.shared = survey.paths[r.Path] > 1
			var err error
			if read.facts.UsedByActive, err = survey.used(ctx, m, s.RootSessionID, r); err != nil {
				return nil, err
			}
			if s.ParentSessionID != nil {
				read.parentBranch = merged[sessionClone{*s.ParentSessionID, r.RepoID}]
			}
			if _, ok := listed[r.RepoID]; !ok && workspace.SkipReason(read.facts.Scope, read.facts.Busy, read.facts.Archived) == "" {
				pulls, ok := known(r.RepoID)
				listed[r.RepoID] = listedPulls{pulls, ok}
			}
			read.pulls = listed[r.RepoID].pulls
			read.facts.Remote.PullsKnown = listed[r.RepoID].known
		}
		entries, err := readWorktrees(m, level, func(read cleanupRead) (cleanupEntry, error) {
			entry := read.gather(ctx, m.registry.DryRun())
			return entry, ctx.Err()
		})
		if err != nil {
			return nil, err
		}
		for i, entry := range entries {
			item := entry.item
			if item.Merged != nil {
				merged[sessionClone{item.SessionID, item.RepoID}] = item.Branch
			}
			index := level[i].index
			groups[index] = append(groups[index], entry)
		}
	}
	return slices.Concat(groups...), nil
}

func (survey *cleanupSurvey) used(ctx context.Context, m *Manager, root string, repo proto.SessionRepo) (bool, error) {
	if slices.ContainsFunc(survey.uses[repoBranch{repo.RepoID, *repo.Branch}], func(id string) bool { return id != root }) {
		return true, nil
	}
	clone := m.repos.Get(repo.RepoID)
	if clone == nil || !survey.imported[*repo.Branch] {
		return false, nil
	}
	err := m.refuseHeld(ctx, clone, repo.Mode, *repo.Branch)
	if core.IsKind(err, core.Conflict) {
		return true, nil
	}
	return false, err
}

func (r cleanupRead) gather(ctx context.Context, dry bool) cleanupEntry {
	s, repo := r.session.Detail.Session, r.repo
	item := proto.CleanupItem{SessionID: s.ID, SessionTitle: s.Title, SessionRepoID: repo.ID, RepoID: repo.RepoID, RepoName: repo.Name, Branch: *repo.Branch}
	entry := cleanupEntry{item: item, archived: r.facts.Archived}
	clone := r.session.ClonePath(repo.RepoID)
	if clone == nil {
		entry.skip = "no longer a registered repo"
		return entry
	}
	if entry.skip = workspace.SkipReason(r.facts.Scope, r.facts.Busy, r.facts.Archived); entry.skip != "" {
		return entry
	}
	if r.shared {
		entry.skip = "another session uses this folder"
		return entry
	}
	if err := r.inspect(ctx, *clone, &entry, dry); err != nil {
		slog.Warn("could not read a branch to clean up", "session", s.ID, "repo", repo.Name, "err", err)
		entry.skip = "git could not read it"
	}
	return entry
}

func (r cleanupRead) inspect(ctx context.Context, clone string, entry *cleanupEntry, dry bool) error {
	repo := r.repo
	branch := *repo.Branch
	var target *string
	if ref := r.session.Reference(ctx, repo); ref != nil {
		target = ref.Target
	}
	status, err := git.StatusOfWorktree(ctx, clone, repo.Path, branch, repo.BaseRef)
	if err != nil {
		return err
	}
	state, err := git.StateOfBranch(ctx, clone, remote, branch, repo.BaseRef, target)
	if err != nil {
		return err
	}
	own, err := files.Canonicalize(repo.Path)
	if err != nil {
		own = repo.Path
	}
	f := r.facts
	f.CheckedOutElsewhere = slices.ContainsFunc(state.CheckedOut, func(path string) bool { return path != own })
	f.CalinBranch = git.IsSessionBranch(branch, entry.item.SessionID)
	f.Worktree, f.Uncommitted, f.Stray = status.Exists, status.Uncommitted, status.Stray
	f.BranchExists, f.DefaultBranch = state.LocalTip != nil, state.Default
	f.Remote.Exists, f.Remote.Ahead = state.RemoteTip != nil, state.RemoteAhead
	if err := r.checkDelivery(ctx, clone, state, target, &f); err != nil {
		return err
	}
	if status.Exists {
		entry.item.OtherBranch, err = otherBranch(ctx, clone, repo.Path, branch, r.pulls)
		if err != nil {
			return err
		}
		entry.item.Ignored = status.Ignored
	}
	entry.apply(workspace.DecideCleanup(f), state, dry)
	return nil
}

func (r cleanupRead) checkDelivery(ctx context.Context, clone string, state git.BranchState, target *string, f *workspace.Facts) error {
	branch := *r.repo.Branch
	var err error
	f.BaseOfOpenPull = slices.ContainsFunc(r.pulls, func(p proto.WorkPullRequest) bool {
		return orEmpty(p.Base) == branch && p.State.IsOpen()
	})
	f.Delivery, err = deliveryOf(ctx, clone, branch, r.pulls)
	if err != nil {
		return err
	}
	f.Target, f.InTarget, f.OwnCommits = target, state.InTarget, state.OwnCommits
	if target != nil {
		f.TargetMerged, err = git.InDefault(ctx, clone, remote, *target)
		if err != nil {
			return err
		}
	}
	return r.checkParent(ctx, clone, state.LocalTip, f)
}

func (r cleanupRead) checkParent(ctx context.Context, clone string, tip *string, f *workspace.Facts) error {
	if tip != nil && r.parentBranch != "" && f.OpenPull == nil && f.ClosedPull == nil && f.MergedPull == nil {
		in, err := git.CommitInBranch(ctx, clone, *tip, r.parentBranch)
		if err != nil {
			return err
		}
		f.InMergedParent = in != nil && *in
	}
	return nil
}

func (entry *cleanupEntry) apply(verdict workspace.Cleanup, state git.BranchState, dry bool) {
	entry.skip = verdict.Skip
	item := &entry.item
	item.Worktree, item.Merged = verdict.Worktree, verdict.Merged
	item.Uncommitted, item.UnsavedCommits = verdict.Unsaved.Uncommitted, verdict.Unsaved.Commits
	if verdict.BranchKept != "" {
		item.BranchKept = &verdict.BranchKept
	}
	if verdict.RemoteKept != "" {
		item.RemoteKept = &verdict.RemoteKept
	}
	if item.Merged != nil {
		item.LocalTip = state.LocalTip
		if !dry && item.RemoteKept == nil {
			item.RemoteTip = state.RemoteTip
		}
	}
}
