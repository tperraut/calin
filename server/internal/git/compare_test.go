package git

import "testing"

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

func (c comparedSession) land(file string) string {
	c.t.Helper()
	return land(c.t, c.clone, file)
}

func land(t *testing.T, clone, file string) string {
	t.Helper()
	write(t, clone, file, "landed\n")
	commit := commitAll(t, clone, "landed")
	git(t, clone, "update-ref", "refs/remotes/origin/main", commit)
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
	git(t, c.wt, "merge", "-q", "--no-edit", "main")

	base := c.base("main")
	isTrue(t, base != c.started)
	equal(t, changedNames(t, c.wt, base), []string{"mine.txt"})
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
	equal(t, changedNames(t, c.wt, c.base("main")), []string{"README.md", "staged.txt", "untracked.txt"})
}

func TestTheRemoteTrackingBranchWinsOverTheLocalOne(t *testing.T) {
	t.Parallel()
	c := newComparedSession(t)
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
	for _, target := range []string{"nope", "--output=/tmp/x", "-x", "", "a b", "a:b", "+main", "main\nx"} {
		equal(t, c.base(target), "", target)
	}
	git(t, c.wt, "checkout", "-q", "--detach")
	equal(t, c.base("main"), "")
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

// checkedOutElsewhere is a clone on another branch, with `origin/main` one commit ahead of the
// `main` it was cloned at. ahead is that newer commit.
func checkedOutElsewhere(t *testing.T) (clone, ahead string) {
	t.Helper()
	_, clone = newSandbox(t).cloned()
	ahead = land(t, clone, "theirs.txt")
	git(t, clone, "reset", "-q", "--hard", "HEAD~1")
	git(t, clone, "checkout", "-q", "-b", "feature")
	write(t, clone, "feature.txt", "f\n")
	commitAll(t, clone, "feature work")
	return clone, ahead
}

func taskStart(t *testing.T, clone string) string {
	t.Helper()
	return must(TaskStartPoint(t.Context(), clone, "origin", "calin/new"))(t)
}

func TestTaskStartsAtTheRemoteTipOfTheDefaultBranchWhateverIsCheckedOut(t *testing.T) {
	t.Parallel()
	clone, ahead := checkedOutElsewhere(t)
	equal(t, taskStart(t, clone), ahead)
}

func TestTaskStartsAtTheLocalTipOnlyWhenItHoldsTheRemoteOne(t *testing.T) {
	t.Parallel()
	clone, ahead := checkedOutElsewhere(t)
	git(t, clone, "checkout", "-q", "main")
	write(t, clone, "mine.txt", "m\n")
	commitAll(t, clone, "diverged")
	equal(t, taskStart(t, clone), ahead)

	git(t, clone, "reset", "-q", "--hard", ahead)
	write(t, clone, "mine.txt", "m\n")
	unpushed := commitAll(t, clone, "unpushed")
	git(t, clone, "checkout", "-q", "feature")
	equal(t, taskStart(t, clone), unpushed)
}

func TestCloneWithNoRemoteNamesNoStart(t *testing.T) {
	t.Parallel()
	equal(t, taskStart(t, newSandbox(t).repo("repo")), "")
}

func TestDivergedCheckoutIsNotTakenForTheDefaultBranch(t *testing.T) {
	t.Parallel()
	_, clone := newSandbox(t).cloned()
	git(t, clone, "checkout", "-q", "-b", "feature")
	write(t, clone, "pushed.txt", "p\n")
	commitAll(t, clone, "pushed")
	git(t, clone, "push", "-q", "origin", "feature")
	git(t, clone, "reset", "-q", "--hard", "HEAD~1")
	write(t, clone, "local.txt", "l\n")
	commitAll(t, clone, "only here")
	git(t, clone, "remote", "set-head", "origin", "--delete")
	equal(t, taskStart(t, clone), "")
}

func TestDefaultBranchWithNoCommitHereIsNoStart(t *testing.T) {
	t.Parallel()
	_, clone := newSandbox(t).cloned()
	git(t, clone, "checkout", "-q", "-b", "feature")
	git(t, clone, "branch", "-q", "-D", "main")
	git(t, clone, "update-ref", "-d", "refs/remotes/origin/main")
	equal(t, taskStart(t, clone), "")
}

func TestBranchMadeBeforeKeepsItsCommitWhenTheBaseChanged(t *testing.T) {
	t.Parallel()
	clone, ahead := checkedOutElsewhere(t)
	git(t, clone, "branch", "calin/new", "HEAD")
	made := git(t, clone, "rev-parse", "calin/new")
	isTrue(t, made != ahead)
	equal(t, taskStart(t, clone), made)
}
