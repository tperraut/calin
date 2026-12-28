package git

import (
	"context"
	"strings"

	"calin/internal/text"
)

// BranchState is a session's branch in a clone, as a clean-up plan needs it (workspace spec,
// section 2, "Cleaning up merged work").
type BranchState struct {
	// LocalTip is the commit the branch points at; nil when there is no such branch.
	LocalTip *string

	// RemoteTip is the commit `<remote>/<branch>` pointed at when it was last fetched or pushed;
	// nil when the clone knows of no such branch there.
	RemoteTip *string

	// Default is true for the branch pull requests go to ([DefaultBranch]).
	Default bool

	// CheckedOut is every work tree on the branch, the clone's own included.
	CheckedOut []string

	// OwnCommits counts the commits of the branch since its start; nil without a start or a tip.
	OwnCommits *uint32

	// InTarget is true when the tip is an ancestor of the target (`<remote>/<target>` when the
	// clone has it, else the local branch); nil when neither exists.
	InTarget *bool

	// RemoteAhead is true when `<remote>/<branch>` has commits the local branch does not:
	// deleting it there would lose them.
	RemoteAhead bool
}

// StateOfBranch reads the state of branch of clone, which started at start and is measured
// against the branch target. Nothing is fetched. A name that cannot be a branch (an option, a
// refspec) is a branch that does not exist.
func StateOfBranch(ctx context.Context, clone, remote, branch string, start, target *string) (BranchState, error) {
	dir, err := workDir(clone)
	if err != nil {
		return BranchState{}, err
	}
	ref, err := localRef(branch)
	if err != nil {
		return BranchState{}, nil
	}
	tip, err := resolveCommit(ctx, dir, ref)
	if err != nil || tip == "" {
		return BranchState{}, err
	}
	state := BranchState{LocalTip: &tip}
	for _, read := range []func() error{
		func() error { return state.readRemote(ctx, dir, remote, branch) },
		func() error { return state.readWorktrees(ctx, dir, ref) },
		func() error { return state.countOwn(ctx, dir, start) },
		func() error { return state.compareWith(ctx, dir, remote, target) },
	} {
		if err := read(); err != nil {
			return BranchState{}, err
		}
	}
	defaultBranch, err := DefaultBranch(ctx, dir, remote)
	state.Default = defaultBranch == branch
	return state, err
}

func (s *BranchState) readRemote(ctx context.Context, dir, remote, branch string) error {
	tip, err := remoteTip(ctx, dir, remote, branch)
	if err != nil || tip == "" {
		return err
	}
	s.RemoteTip = &tip
	held, err := isAncestor(ctx, dir, tip, *s.LocalTip)
	s.RemoteAhead = !held
	return err
}

func (s *BranchState) readWorktrees(ctx context.Context, dir, ref string) error {
	worktrees, err := listWorktrees(ctx, dir)
	for _, worktree := range worktrees {
		if !worktree.prunable && worktree.ref == ref {
			s.CheckedOut = append(s.CheckedOut, worktree.path)
		}
	}
	return err
}

func (s *BranchState) countOwn(ctx context.Context, dir string, start *string) error {
	if start == nil {
		return nil
	}
	from, err := resolveCommit(ctx, dir, *start)
	if err != nil || from == "" {
		return err
	}
	own, err := countCommits(ctx, dir, from+".."+*s.LocalTip)
	s.OwnCommits = &own
	return err
}

func (s *BranchState) compareWith(ctx context.Context, dir, remote string, target *string) error {
	if target == nil {
		return nil
	}
	commit, err := targetCommit(ctx, dir, remote, *target)
	if err != nil || commit == "" {
		return err
	}
	in, err := isAncestor(ctx, dir, *s.LocalTip, commit)
	s.InTarget = &in
	return err
}

// remoteTip is the commit `<remote>/<branch>` is at, as the clone knows it.
func remoteTip(ctx context.Context, dir, remote, branch string) (string, error) {
	known, err := HasRemote(ctx, dir, remote)
	if err != nil || !known {
		return "", err
	}
	return resolveCommit(ctx, dir, trackingRef(remote, branch))
}

// CommitsAfter is how many commits of branch here and of `<remote>/<branch>` are not in head (a
// pull request's last commit, a full id). Nil when head is not a commit id or not a commit this
// clone has: then nothing is known.
func CommitsAfter(ctx context.Context, clone, remote, branch, head string) (*uint32, error) {
	dir, err := workDir(clone)
	if err != nil {
		return nil, err
	}
	ref, err := localRef(branch)
	if err != nil || !isCommitID(head) {
		return nil, nil
	}
	if known, err := resolveCommit(ctx, dir, head); err != nil || known == "" {
		return nil, err
	}
	var tips []string
	here, err := resolveCommit(ctx, dir, ref)
	if err != nil {
		return nil, err
	}
	there, err := remoteTip(ctx, dir, remote, branch)
	if err != nil {
		return nil, err
	}
	for _, tip := range []string{here, there} {
		if tip != "" {
			tips = append(tips, tip)
		}
	}
	if len(tips) == 0 {
		return new(uint32(0)), nil
	}
	// Full commit ids only: nothing here can be read as an option.
	out, err := readGit(dir, "rev-list", "--count").arg(tips...).arg("--not", head).text(ctx)
	if err != nil {
		return nil, err
	}
	after, err := parseCount(out, "git rev-list --count")
	if err != nil {
		return nil, err
	}
	return &after, nil
}

// InDefault is true when branch is the default branch, or when its tip (`<remote>/<branch>`, else
// the local one) is in the default branch (`<remote>/<default>`, else the local one). False when
// either is unknown.
func InDefault(ctx context.Context, clone, remote, branch string) (bool, error) {
	dir, err := workDir(clone)
	if err != nil {
		return false, err
	}
	defaultBranch, err := DefaultBranch(ctx, dir, remote)
	if err != nil || defaultBranch == "" || defaultBranch == branch {
		return err == nil && defaultBranch != "", err
	}
	tip, err := targetCommit(ctx, dir, remote, branch)
	if err != nil || tip == "" {
		return false, err
	}
	into, err := targetCommit(ctx, dir, remote, defaultBranch)
	if err != nil || into == "" {
		return false, err
	}
	return isAncestor(ctx, dir, tip, into)
}

// CommitInBranch is true when the commit (a full id) is in branch of clone; nil when there is no
// such branch.
func CommitInBranch(ctx context.Context, clone, commit, branch string) (*bool, error) {
	dir, err := workDir(clone)
	if err != nil {
		return nil, err
	}
	if err := requireCommitID(commit); err != nil {
		return nil, err
	}
	ref, err := localRef(branch)
	if err != nil {
		return nil, nil
	}
	tip, err := resolveCommit(ctx, dir, ref)
	if err != nil || tip == "" {
		return nil, err
	}
	in, err := isAncestor(ctx, dir, commit, tip)
	if err != nil {
		return nil, err
	}
	return &in, nil
}

// isAncestor takes two full commit ids.
func isAncestor(ctx context.Context, dir, commit, of string) (bool, error) {
	_, is, err := readGit(dir, "merge-base", "--is-ancestor", commit, of).probe(ctx)
	return is, err
}

// isCommitID is true for a full commit id, which git cannot read as an option or a revision
// expression.
func isCommitID(commit string) bool {
	return (len(commit) == 40 || len(commit) == 64) && strings.Trim(commit, "0123456789abcdefABCDEF") == ""
}

func requireCommitID(commit string) error {
	if !isCommitID(commit) {
		return conflict("%s is not a commit id", text.Quote(commit))
	}
	return nil
}
