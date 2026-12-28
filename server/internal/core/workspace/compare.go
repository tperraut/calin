package workspace

import (
	"context"
	"os"
	"slices"

	"calin/internal/core"
	"calin/internal/git"
	"calin/internal/proto"
)

const remote = "origin"

type Reference struct {
	Base        string
	Target      *string
	PullRequest *uint32
}
type comparison struct {
	started bool
	branch  *string
	number  *uint32
}

func targetOf(child bool, recorded *proto.PullRequest, branch string, listed []proto.WorkPullRequest) comparison {
	var result comparison
	if recorded != nil {
		result.number = &recorded.Number
		for _, p := range listed {
			if p.Number == recorded.Number {
				result.branch = p.Base
				return result
			}
		}
	}
	for _, p := range listed {
		if p.Branch != nil && *p.Branch == branch && (p.State == proto.PullRequestStateDraft || p.State == proto.PullRequestStateOpen) {
			if result.number == nil {
				result.number = &p.Number
			}
			result.branch = p.Base
			return result
		}
	}
	result.started = child && result.number == nil
	return result
}

// location is where the changes of a repo are read: its folder, or the clone by branch when the
// worktree is gone or belongs to the Rust server (Go server spec, section 4).
func (s Session) location(r proto.SessionRepo) (string, *string) {
	if r.Mode != proto.RepoModeWrite || r.Branch == nil {
		return r.Path, nil
	}
	if _, err := os.Stat(r.Path); err == nil && !s.imported() {
		return r.Path, nil
	}
	if s.ClonePath != nil {
		if dir := s.ClonePath(r.RepoID); dir != nil && *dir != "" {
			return *dir, r.Branch
		}
	}
	if s.imported() {
		return r.Path, r.Branch
	}
	return r.Path, nil
}
func (s Session) Reference(ctx context.Context, r proto.SessionRepo) *Reference {
	if r.BaseRef == nil {
		return nil
	}
	plain := &Reference{Base: *r.BaseRef}
	if r.Mode != proto.RepoModeWrite || r.Branch == nil {
		return plain
	}
	var recorded *proto.PullRequest
	for _, p := range s.Detail.PullRequests {
		if p.SessionRepoID == r.ID {
			recorded = &p
			break
		}
	}
	var pulls []proto.WorkPullRequest
	if s.SeenPulls != nil {
		pulls = s.SeenPulls(r.RepoID)
	}
	choice := targetOf(s.Detail.Session.ParentSessionID != nil, recorded, *r.Branch, pulls)
	if choice.started {
		return plain
	}
	dir, branch := s.location(r)
	has, err := git.HasRemote(ctx, dir, remote)
	if err != nil {
		return plain
	}
	if has {
		target := choice.branch
		if target == nil {
			name, err := git.DefaultBranch(ctx, dir, remote)
			if err != nil {
				return plain
			}
			if name != "" {
				target = &name
			}
		}
		if target != nil {
			ref, err := branchReference(ctx, dir, branch, *target)
			if err != nil {
				return plain
			}
			if ref != nil {
				plain = ref
			}
		}
	}
	plain.PullRequest = choice.number
	return plain
}
func branchReference(ctx context.Context, dir string, branch *string, target string) (*Reference, error) {
	tip := git.WorktreeHead
	if branch != nil {
		tip = git.BranchTip(*branch)
	}
	base, err := git.TargetMergeBase(ctx, dir, remote, target, tip)
	if err != nil || base == "" {
		return nil, err
	}
	return &Reference{Base: base, Target: &target}, nil
}
func requireWrite(r proto.SessionRepo) error {
	if r.Mode != proto.RepoModeWrite {
		return core.Errorf(core.Invalid, "Only write repos have comparison branches")
	}
	return nil
}
func (s Session) ComparisonBranches(ctx context.Context, id string) ([]string, error) {
	r, e := s.Repo(id)
	if e != nil {
		return nil, e
	}
	if e = requireWrite(r); e != nil {
		return nil, e
	}
	dir, _ := s.location(r)
	branches, e := git.ComparisonBranches(ctx, dir, remote)
	return branches, core.GitFailure(e)
}
func (s Session) comparison(ctx context.Context, r proto.SessionRepo, target *string) (*Reference, error) {
	if target == nil {
		return s.Reference(ctx, r), nil
	}
	if e := requireWrite(r); e != nil {
		return nil, e
	}
	dir, branch := s.location(r)
	choices, err := git.ComparisonBranches(ctx, dir, remote)
	if err != nil || !slices.Contains(choices, *target) {
		return nil, nil
	}
	ref, _ := branchReference(ctx, dir, branch, *target)
	return ref, nil
}
func (s Session) Changes(ctx context.Context, targets map[string]string) ([]proto.RepoChanges, error) {
	for id := range targets {
		if _, e := s.Repo(id); e != nil {
			return nil, e
		}
	}
	var result []proto.RepoChanges
	for _, r := range s.Detail.Repos {
		var override *string
		if name, ok := targets[r.ID]; ok {
			override = &name
		}
		ref, e := s.comparison(ctx, r, override)
		if e != nil {
			return nil, e
		}
		c := proto.RepoChanges{SessionRepoID: r.ID, Name: r.Name, Branch: r.Branch}
		if ref != nil {
			c.BaseRef, c.Target, c.PullRequest = &ref.Base, ref.Target, ref.PullRequest
		}
		dir, branch := s.location(r)
		if branch != nil {
			state, err := git.StateOfBranch(ctx, dir, remote, *branch, nil, nil)
			if err != nil {
				return nil, core.GitFailure(err)
			}
			c.BranchDeleted = state.LocalTip == nil
			if !c.BranchDeleted && ref != nil {
				c.Files, e = git.CommittedChanges(ctx, dir, ref.Base, *branch)
			}
		} else if ref != nil && r.Mode != proto.RepoModeRead {
			c.Files, e = git.Changes(ctx, dir, ref.Base)
		}
		if e != nil {
			return nil, core.GitFailure(e)
		}
		for _, f := range c.Files {
			c.Added += f.Added
			c.Removed += f.Removed
		}
		result = append(result, c)
	}
	return result, nil
}
func renamed(files []proto.ChangedFile, path string) *string {
	for _, file := range files {
		if file.Path == path {
			return file.OldPath
		}
	}
	return nil
}
func (s Session) FileDiff(ctx context.Context, id, path string, target *string) (proto.FileDiff, error) {
	var diff proto.FileDiff
	r, e := s.Repo(id)
	if e != nil {
		return diff, e
	}
	ref, e := s.comparison(ctx, r, target)
	if e != nil {
		return diff, e
	}
	if ref == nil {
		if target != nil {
			return diff, core.Errorf(core.Conflict, "Cannot compare %s against %s", r.Name, *target)
		}
		return diff, core.Errorf(core.Conflict, "%s has no commit to compare with", r.Name)
	}
	dir, branch := s.location(r)
	if branch != nil {
		files, e := git.CommittedChanges(ctx, dir, ref.Base, *branch)
		if e != nil {
			return diff, core.GitFailure(e)
		}
		diff, e = git.DiffCommittedFile(ctx, dir, ref.Base, *branch, path, renamed(files, path), MaxFileBytes)
		return diff, core.GitFailure(e)
	}
	if _, e := git.ResolvePath(dir, path); e != nil {
		return diff, core.GitFailure(e)
	}
	diff, e = git.DiffFile(ctx, dir, ref.Base, path, nil, MaxFileBytes)
	if e != nil || diff.Old != nil {
		return diff, core.GitFailure(e)
	}
	files, e := git.Changes(ctx, dir, ref.Base)
	if e != nil {
		return proto.FileDiff{}, core.GitFailure(e)
	}
	if old := renamed(files, diff.Path); old != nil {
		diff, e = git.DiffFile(ctx, dir, ref.Base, path, old, MaxFileBytes)
	}
	return diff, core.GitFailure(e)
}
