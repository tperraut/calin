package git

import "testing"

// comparedSession is a clone on `main` with a session worktree, `origin/main` recorded where
// `main` is, as after a fetch.
type comparedSession struct {
	t         *testing.T
	sandbox   sandbox
	clone, wt string
	started   string
}

func newComparedSession(t *testing.T) comparedSession {
	t.Helper()
	s := newSandbox(t)
	repo := s.repo("repo")
	git(t, repo, "update-ref", "refs/remotes/origin/main", "main")
	wt := must(CreateWorktree(t.Context(), repo, s.path("wt"), "calin/s", nil))(t)
	return comparedSession{t, s, repo, wt.Path, wt.BaseRef}
}

// land makes a commit on `main` and on `origin/main`, as a merged pull request would.
func (c comparedSession) land(file string) string {
	c.t.Helper()
	write(c.t, c.clone, file, "landed\n")
	commit := commitAll(c.t, c.clone, "landed")
	git(c.t, c.clone, "update-ref", "refs/remotes/origin/main", commit)
	return commit
}

func (c comparedSession) base(target string) string {
	c.t.Helper()
	return must(TargetMergeBase(c.t.Context(), c.wt, "origin", target, WorktreeHead))(c.t)
}

func changedNames(t *testing.T, dir, base string) []string {
	t.Helper()
	var names []string
	for _, file := range must(Changes(t.Context(), dir, base))(t) {
		names = append(names, file.Path)
	}
	return names
}

func TestCommitsThatLandedOnTheTargetAfterTheStartAreNotChanges(t *testing.T) {
	t.Parallel()
	c := newComparedSession(t)
	write(t, c.wt, "mine.txt", "mine\n")
	commitAll(t, c.wt, "mine")
	c.land("theirs.txt")
	// The new commits are on the session's side of the old base only once merged.
	git(t, c.wt, "merge", "-q", "--no-edit", "main")

	base := c.base("main")
	isTrue(t, base != c.started)
	equal(t, changedNames(t, c.wt, base), []string{"mine.txt"})
	// Measured against the commit the session started from, the target's file shows too.
	equal(t, changedNames(t, c.wt, c.started), []string{"mine.txt", "theirs.txt"})
}

func TestSessionRebasedOntoTheTargetShowsOnlyItsOwnWork(t *testing.T) {
	t.Parallel()
	c := newComparedSession(t)
	write(t, c.wt, "mine.txt", "mine\n")
	commitAll(t, c.wt, "mine")
	c.land("theirs.txt")
	git(t, c.wt, "rebase", "-q", "main")
	equal(t, changedNames(t, c.wt, c.base("main")), []string{"mine.txt"})
	equal(t, changedNames(t, c.wt, c.started), []string{"mine.txt", "theirs.txt"})
}

func TestUncommittedWorkIsStillThereAgainstTheMergeBase(t *testing.T) {
	t.Parallel()
	c := newComparedSession(t)
	c.land("theirs.txt")
	write(t, c.wt, "staged.txt", "s\n")
	git(t, c.wt, "add", "staged.txt")
	write(t, c.wt, "README.md", "# edited\n")
	write(t, c.wt, "untracked.txt", "u\n")
	// `theirs.txt` is not in the worktree (not merged), so it is not a change of the session only
	// because the base is the merge base.
	equal(t, changedNames(t, c.wt, c.base("main")), []string{"README.md", "staged.txt", "untracked.txt"})
}

func TestTheRemoteTrackingBranchWinsOverTheLocalOne(t *testing.T) {
	t.Parallel()
	c := newComparedSession(t)
	// Only `origin/main` moved; local `main` was never updated.
	ahead := c.land("theirs.txt")
	git(t, c.clone, "reset", "-q", "--hard", c.started)
	git(t, c.wt, "merge", "-q", "--no-edit", ahead)
	equal(t, c.base("main"), ahead)
}

func TestTargetWithoutARemoteUsesTheLocalBranch(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	wt := must(CreateWorktree(t.Context(), s.repo("repo"), s.path("wt"), "calin/s", nil))(t)
	equal(t, must(TargetMergeBase(t.Context(), wt.Path, "origin", "main", WorktreeHead))(t), wt.BaseRef)
}

func TestNonDefaultTargetIsItsOwnBase(t *testing.T) {
	t.Parallel()
	c := newComparedSession(t)
	git(t, c.clone, "checkout", "-q", "-b", "dev")
	write(t, c.clone, "dev.txt", "d\n")
	dev := commitAll(t, c.clone, "dev work")
	git(t, c.clone, "update-ref", "refs/remotes/origin/dev", dev)
	git(t, c.clone, "checkout", "-q", "main")
	c.wt = must(CreateWorktree(t.Context(), c.clone, c.sandbox.path("wt2"), "calin/t", new("dev")))(t).Path
	write(t, c.wt, "mine.txt", "m\n")
	commitAll(t, c.wt, "mine")
	equal(t, c.base("dev"), dev)
	equal(t, changedNames(t, c.wt, dev), []string{"mine.txt"})
}

func TestDeletedWorktreeIsReadFromItsBranch(t *testing.T) {
	t.Parallel()
	c := newComparedSession(t)
	write(t, c.wt, "mine.txt", "m\n")
	commitAll(t, c.wt, "mine")
	c.land("theirs.txt")
	git(t, c.wt, "rebase", "-q", "main")
	base := must(TargetMergeBase(t.Context(), c.clone, "origin", "main", BranchTip("calin/s")))(t)
	equal(t, base, git(t, c.clone, "rev-parse", "main"))
}

func TestNothingToCompareWithIsNoBaseAndNotAnError(t *testing.T) {
	t.Parallel()
	c := newComparedSession(t)
	// A branch that exists nowhere, then names git would read as an option or that cannot be one.
	for _, target := range []string{"nope", "--output=/tmp/x", "-x", "", "a b", "a:b", "+main", "main\nx"} {
		equal(t, c.base(target), "", target)
	}
	git(t, c.wt, "checkout", "-q", "--detach")
	equal(t, c.base("main"), "")
	// A branch that does not exist, for a deleted worktree.
	equal(t, must(TargetMergeBase(t.Context(), c.clone, "origin", "main", BranchTip("calin/missing")))(t), "")
}

func TestComparisonBranchesAreTheLocalAndTheRemoteOnesOnce(t *testing.T) {
	t.Parallel()
	c := newComparedSession(t)
	git(t, c.clone, "update-ref", "refs/remotes/origin/theirs", "main")
	git(t, c.clone, "update-ref", "refs/remotes/other/not-origin", "main")
	git(t, c.clone, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	equal(t, must(ComparisonBranches(t.Context(), c.clone, "origin"))(t), []string{"calin/s", "main", "theirs"})
	equal(t, must(DefaultBranchTip(t.Context(), c.clone, "origin"))(t), c.started)
}
