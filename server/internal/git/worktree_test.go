package git

import (
	"os"
	"strings"
	"testing"

	"calin/internal/text"
)

func branchExists(repo, branch string) bool {
	return gitOK(repo, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch)
}

// createFails is the error of a worktree that must not be made.
func createFails(t *testing.T, repo, path, branch string, start *string) error {
	t.Helper()
	made, err := CreateWorktree(t.Context(), repo, path, branch, start)
	isTrue(t, err != nil, "made", made)
	return err
}

func TestCreatesAWorktreeOnANewBranch(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	repo, path := s.repo("repo"), s.path("sessions/s1/repo")
	head := git(t, repo, "rev-parse", "HEAD")

	const branch = "calin/first-abc123"
	equal(t, must(CreateWorktree(t.Context(), repo, path, branch, nil))(t),
		Worktree{Path: path, Branch: branch, BaseRef: head, Outcome: WorktreeCreated})

	equal(t, git(t, path, "symbolic-ref", "--short", "HEAD"), branch)
	equal(t, git(t, path, "rev-parse", "HEAD"), head)
	isTrue(t, exists(path, "README.md"))
	// The session's branch must not track anything by accident.
	isTrue(t, !gitOK(path, "rev-parse", "--verify", "--quiet", "@{upstream}"))
	// The clone itself is untouched.
	equal(t, git(t, repo, "symbolic-ref", "--short", "HEAD"), "main")
	equal(t, git(t, repo, "status", "--porcelain"), "")
}

func TestStartsFromAnExplicitStartPoint(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	repo, path := s.repo("repo"), s.path("wt")
	first := git(t, repo, "rev-parse", "HEAD")
	write(t, repo, "later.txt", "x\n")
	commitAll(t, repo, "later")
	git(t, repo, "tag", "v1", first)

	equal(t, must(CreateWorktree(t.Context(), repo, path, "calin/old", new("v1")))(t).BaseRef, first)
	isTrue(t, !exists(path, "later.txt"))
	for _, start := range []string{"nope", "--force"} {
		fails[*NotFoundError](t, createFails(t, repo, s.path("wt2"), "calin/x", &start), start)
	}
	isTrue(t, !branchExists(repo, "calin/x"))
}

func TestCreatingTwiceIsIdempotent(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	repo, path := s.repo("repo"), s.path("wt")
	want := must(CreateWorktree(t.Context(), repo, path, "calin/s", nil))(t)
	write(t, path, "wip.txt", "uncommitted\n")

	want.Outcome = WorktreeAlreadyPresent
	equal(t, must(CreateWorktree(t.Context(), repo, path, "calin/s", nil))(t), want)
	equal(t, read(t, path, "wip.txt"), "uncommitted\n")

	// The same path on another branch is a different request.
	fails[*ConflictError](t, createFails(t, repo, path, "calin/other", nil))
	isTrue(t, !branchExists(repo, "calin/other"))
}

func TestRemoveKeepsTheBranchAndResumeReattachesIt(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := newSandbox(t)
	repo, path := s.repo("repo"), s.path("wt")
	created := must(CreateWorktree(ctx, repo, path, "calin/s", nil))(t)
	write(t, path, "work.txt", "done\n")
	work := commitAll(t, path, "session work")
	write(t, path, "scratch.txt", "never committed\n")

	check(t, RemoveWorktree(ctx, repo, path))
	isTrue(t, !exists(path))
	equal(t, git(t, repo, "rev-parse", "calin/s"), work)
	// Removing again, or removing something that never existed, is fine.
	check(t, RemoveWorktree(ctx, repo, path))
	check(t, RemoveWorktree(ctx, repo, s.path("never")))

	// Meanwhile the clone moves on; the base stays where the branch forked.
	write(t, repo, "main.txt", "m\n")
	commitAll(t, repo, "main moves")

	resumed := must(CreateWorktree(ctx, repo, path, "calin/s", nil))(t)
	equal(t, resumed.Outcome, WorktreeResumed)
	equal(t, resumed.BaseRef, created.BaseRef)
	equal(t, git(t, path, "rev-parse", "HEAD"), work)
	equal(t, git(t, path, "symbolic-ref", "--short", "HEAD"), "calin/s")
	isTrue(t, exists(path, "work.txt") && !exists(path, "scratch.txt"))
}

func TestResumesAfterTheDirectoryWasDeletedByHand(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := newSandbox(t)
	repo, path, elsewhere := s.repo("repo"), s.path("wt"), s.path("wt-2")
	must(CreateWorktree(ctx, repo, path, "calin/s", nil))(t)
	// Git still has the registration; at the same path or another one.
	for _, gone := range []string{path, elsewhere} {
		check(t, os.RemoveAll(gone))
		equal(t, must(CreateWorktree(ctx, repo, elsewhere, "calin/s", nil))(t).Outcome, WorktreeResumed, gone)
	}
	// And removing a worktree whose directory is gone clears the registration.
	check(t, os.RemoveAll(elsewhere))
	check(t, RemoveWorktree(ctx, repo, elsewhere))
	isTrue(t, !strings.Contains(git(t, repo, "worktree", "list"), "wt-2"))
	isTrue(t, branchExists(repo, "calin/s"))
}

func TestDeletedWorktreeThatHoldsNeitherThePathNorTheBranchStaysRegistered(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := newSandbox(t)
	repo, gone, path := s.repo("repo"), s.path("gone"), s.path("wt")
	must(CreateWorktree(ctx, repo, gone, "calin/gone", nil))(t)
	check(t, os.RemoveAll(gone))
	for _, outcome := range []WorktreeOutcome{WorktreeCreated, WorktreeAlreadyPresent} {
		equal(t, must(CreateWorktree(ctx, repo, path, "calin/s", nil))(t).Outcome, outcome)
		listed := git(t, repo, "worktree", "list", "--porcelain")
		contains(t, listed, "refs/heads/calin/gone")
		contains(t, listed, "prunable")
	}
}

func TestTwoWorktreesOfOneCloneCoexist(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := newSandbox(t)
	repo, a, b := s.repo("repo"), s.path("a"), s.path("b")
	must(CreateWorktree(ctx, repo, a, "calin/a", nil))(t)
	must(CreateWorktree(ctx, repo, b, "calin/b", nil))(t)

	write(t, a, "a.txt", "a\n")
	commitAll(t, a, "in a")
	write(t, b, "b.txt", "b\n")
	isTrue(t, !exists(b, "a.txt"))
	equal(t, git(t, b, "symbolic-ref", "--short", "HEAD"), "calin/b")

	// A branch in use cannot be given to a second worktree.
	fails[*ConflictError](t, createFails(t, repo, s.path("c"), "calin/a", nil))
	fails[*ConflictError](t, createFails(t, repo, s.path("c"), "main", nil))

	check(t, RemoveWorktree(ctx, repo, a))
	isTrue(t, !exists(a) && exists(b, "b.txt"))
	isTrue(t, branchExists(repo, "calin/a"))
}

func TestRefusesToTakeOverOrDeleteWhatIsNotAWorktree(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := newSandbox(t)
	repo, occupied := s.repo("repo"), s.dir("occupied")
	write(t, occupied, "keep.txt", "keep\n")

	fails[*ConflictError](t, createFails(t, repo, occupied, "calin/s", nil))
	fails[*ConflictError](t, RemoveWorktree(ctx, repo, occupied))
	// A plain file at the path is in the way too.
	fails[*ConflictError](t, createFails(t, repo, occupied+"/keep.txt", "calin/s", nil))
	equal(t, read(t, occupied, "keep.txt"), "keep\n")
	isTrue(t, !branchExists(repo, "calin/s"))

	// The clone is never its own worktree, and is never removed.
	fails[*ConflictError](t, createFails(t, repo, repo, "main", nil))
	fails[*ConflictError](t, RemoveWorktree(ctx, repo, repo))
	isTrue(t, exists(repo, "README.md"))

	// An empty directory is free to use.
	must(CreateWorktree(ctx, repo, s.dir("empty"), "calin/s", nil))(t)
}

func TestRejectsBadInput(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	repo, path := s.repo("repo"), s.path("wt")
	for _, branch := range []string{"", "a..b", "-x", "with space", "x.lock"} {
		// Refused by the name check, before git is asked to add anything.
		equal(t, *fails[*CommandError](t, createFails(t, repo, path, branch, nil)), CommandError{
			"git check-ref-format refs/heads/" + branch, text.Quote(branch) + " is not a valid branch name",
		})
	}
	fails[*InvalidPathError](t, createFails(t, repo, "relative/wt", "calin/s", nil))
	isTrue(t, !exists(path))

	empty := s.dir("empty")
	git(t, empty, "init", "-q")
	fails[*ConflictError](t, createFails(t, empty, path, "calin/s", nil))
	fails[*NotARepositoryError](t, createFails(t, s.dir("plain"), path, "calin/s", nil))
}
