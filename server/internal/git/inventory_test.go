package git

import (
	"testing"
	"time"
)

func statusOf(t *testing.T, clone, path, branch string, base *string) WorktreeStatus {
	t.Helper()
	return must(StatusOfWorktree(t.Context(), clone, path, branch, base))(t)
}

func TestListingAMissingWorktreeRunsNoGit(t *testing.T) {
	s := newSandbox(t)
	clone, path := s.repo("api"), s.path("gone")
	calls := countGit(t)
	equal(t, must(SummaryOfWorktree(t.Context(), clone, path, "main", nil))(t), nil)
	equal(t, calls(), 0)
	isTrue(t, statusOf(t, clone, path, "main", nil).BranchExists)
	isTrue(t, calls() > 0, "calls are counted")
}

func TestListingAWorktreeOnlyReadsItsBranchAndUncommittedFiles(t *testing.T) {
	s := newSandbox(t)
	clone, path := s.repo("api"), s.path("work/api")
	tree := must(CreateWorktree(t.Context(), clone, path, "calin/fix", nil))(t)
	write(t, path, "new.txt", "a")
	commitAll(t, path, "one change")
	write(t, path, "new.txt", "b")
	calls := countGit(t)
	summary := must(SummaryOfWorktree(t.Context(), clone, path, "calin/fix", &tree.BaseRef))(t)
	equal(t, summary, &WorktreeSummary{BranchExists: true, Uncommitted: 1, Unpushed: 1})
	isTrue(t, calls() <= 5, calls(), "git calls")
}

func TestOneFileIsToldUncommittedWhateverElseIs(t *testing.T) {
	t.Parallel()
	repo := newSandbox(t).repo("home")
	const file = ".calin/repos.yaml"
	uncommitted := func(want bool) {
		t.Helper()
		equal(t, must(HasUncommitted(t.Context(), repo, file))(t), want)
	}
	uncommitted(false)
	write(t, repo, "other.txt", "x")
	uncommitted(false)
	write(t, repo, file, "repos:\n")
	uncommitted(true)
	commitAll(t, repo, "add")
	uncommitted(false)
	write(t, repo, file, "repos:\n  api: {}\n")
	uncommitted(true)
	isTrue(t, second(HasUncommitted(t.Context(), repo, "../x")) != nil)
}

// pushedClone is a clone whose `main` is on a bare `origin`.
func pushedClone(t *testing.T, s sandbox) string {
	t.Helper()
	clone := s.repo("api")
	git(t, clone, "remote", "add", "origin", s.bare("remote.git"))
	git(t, clone, "push", "-q", "origin", "main")
	return clone
}

func TestWorktreeIsCountedUntilItIsGoneAndItsBranchStays(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	clone, path := pushedClone(t, s), s.path("work/api")
	must(CreateWorktree(t.Context(), clone, path, "calin/fix", nil))(t)

	summary := WorktreeSummary{BranchExists: true}
	equal(t, statusOf(t, clone, path, "calin/fix", nil), WorktreeStatus{WorktreeSummary: summary, Exists: true})
	size, known := SizeWithin(t.Context(), path, ampleLimit)
	isTrue(t, known && size > 0, size, known)
	// A walk that may take no time at all says it does not know.
	_, known = SizeWithin(t.Context(), path, 0)
	isTrue(t, !known)

	write(t, path, "a.txt", "a\n")
	write(t, path, "b/c.txt", "c\n")
	equal(t, statusOf(t, clone, path, "calin/fix", nil).Uncommitted, 2)
	commitAll(t, path, "two files")
	write(t, path, "d.txt", "d\n")
	commitAll(t, path, "one more")
	summary.Unpushed = 2
	equal(t, statusOf(t, clone, path, "calin/fix", nil).WorktreeSummary, summary)

	git(t, path, "push", "-q", "origin", "calin/fix")
	write(t, path, "e.txt", "e\n")
	commitAll(t, path, "after the push")
	summary.Unpushed, summary.Upstream = 1, true
	equal(t, statusOf(t, clone, path, "calin/fix", nil).WorktreeSummary, summary)

	check(t, RemoveWorktree(t.Context(), clone, path))
	equal(t, statusOf(t, clone, path, "calin/fix", nil), WorktreeStatus{WorktreeSummary: summary})
	size, known = SizeWithin(t.Context(), path, ampleLimit)
	isTrue(t, known && size == 0, size, known)
	isTrue(t, !statusOf(t, clone, path, "calin/none", nil).BranchExists)
	isTrue(t, !statusOf(t, clone, path, "--all", nil).BranchExists)
}

func TestCommitsAnotherRemoteBranchHasArePushedThoughTheOwnBranchIsBehind(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	clone, path := pushedClone(t, s), s.path("work/api")
	tree := must(CreateWorktree(t.Context(), clone, path, "calin/fix", nil))(t)
	write(t, path, "a.txt", "a\n")
	commitAll(t, path, "pushed on its own branch")
	git(t, path, "push", "-q", "origin", "calin/fix")
	write(t, path, "b.txt", "b\n")
	commitAll(t, path, "merged through main")
	write(t, path, "c.txt", "c\n")
	commitAll(t, path, "on no remote")
	git(t, path, "push", "-q", "origin", "HEAD~1:refs/heads/main")
	git(t, clone, "fetch", "-q", "origin")

	status := statusOf(t, clone, path, "calin/fix", &tree.BaseRef)
	isTrue(t, status.Unpushed == 1 && status.Upstream, status)
	git(t, path, "push", "-q", "origin", "HEAD:refs/heads/other")
	git(t, clone, "fetch", "-q", "origin")
	status = statusOf(t, clone, path, "calin/fix", &tree.BaseRef)
	isTrue(t, status.Unpushed == 0 && status.Upstream, status)
}

func TestCommitsBeforeTheBaseNeverCountAsUnpushed(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	clone, path := s.repo("api"), s.path("work/api")
	write(t, clone, "local.txt", "on main only\n")
	commitAll(t, clone, "never pushed, before the session")
	tree := must(CreateWorktree(t.Context(), clone, path, "calin/fix", nil))(t)
	write(t, path, "a.txt", "a\n")
	commitAll(t, path, "the session's")
	status := statusOf(t, clone, path, "calin/fix", &tree.BaseRef)
	isTrue(t, status.Unpushed == 1 && !status.Upstream, status)
}

func TestStagedRenameIsOneUncommittedPath(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	clone, path := s.repo("api"), s.path("work/api")
	must(CreateWorktree(t.Context(), clone, path, "calin/fix", nil))(t)
	const old = "!! old.txt"
	write(t, path, old, "same content\nacross the rename\n")
	commitAll(t, path, "add")
	git(t, path, "mv", old, "new.txt")
	status := statusOf(t, clone, path, "calin/fix", nil)
	isTrue(t, status.Uncommitted == 1 && status.Ignored == 0, status)
	isTrue(t, must(HasUncommitted(t.Context(), path, old))(t))
	isTrue(t, must(HasUncommitted(t.Context(), path, "new.txt"))(t))
	write(t, path, "other.txt", "x\n")
	equal(t, statusOf(t, clone, path, "calin/fix", nil).Uncommitted, 2)
}

func TestCommitsOnlyTheWorktreesHeadHasAndIgnoredPathsAreCounted(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	clone, path := s.repo("api"), s.path("work/api")
	must(CreateWorktree(t.Context(), clone, path, "calin/fix", nil))(t)
	fresh := statusOf(t, clone, path, "calin/fix", nil)
	isTrue(t, fresh.Stray == 0 && fresh.Ignored == 0, fresh)
	// An ignored file (a `.env`) and a build folder, and a commit on a detached HEAD.
	write(t, path, ".gitignore", ".env\ntarget/\n")
	commitAll(t, path, "ignore")
	write(t, path, ".env", "SECRET=1\n")
	write(t, path, "target/app", "bin")
	git(t, path, "checkout", "-q", "--detach")
	write(t, path, "lost.txt", "lost\n")
	commitAll(t, path, "on no branch")
	status := statusOf(t, clone, path, "calin/fix", nil)
	isTrue(t, status.Stray == 1 && status.Ignored == 2, status)
	// On another branch of its own, its commits stay with that branch.
	git(t, path, "switch", "-q", "-c", "tp-own")
	equal(t, statusOf(t, clone, path, "calin/fix", nil).Stray, 0)
}

func TestTheChangesOfADeletedWorktreeAreReadFromItsBranch(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := newSandbox(t)
	clone, path := s.repo("api"), s.path("work/api")
	base := must(CreateWorktree(ctx, clone, path, "calin/x", nil))(t).BaseRef
	write(t, path, "README.md", "# readme\nmore\n")
	write(t, path, "new.txt", "new\n")
	commitAll(t, path, "work")
	write(t, path, "lost.txt", "never committed\n")
	check(t, RemoveWorktree(ctx, clone, path))

	files := must(CommittedChanges(ctx, clone, base, "calin/x"))(t)
	equal(t, len(files), 2)
	isTrue(t, files[0].Path == "README.md" && files[0].Added == 1 && files[0].Removed == 0, files)
	isTrue(t, files[1].Path == "new.txt" && files[1].Added == 1 && files[1].Removed == 0, files)
	diff := must(DiffCommittedFile(ctx, clone, base, "calin/x", "README.md", nil, 1024))(t)
	equal(t, diff.Old, new("# readme\n"))
	equal(t, diff.New, new("# readme\nmore\n"))
	fails[*NotFoundError](t, second(DiffCommittedFile(ctx, clone, base, "calin/x", "lost.txt", nil, 1024)))
	fails[*InvalidPathError](t, second(DiffCommittedFile(ctx, clone, base, "calin/x", "../x", nil, 1024)))
	fails[*NotFoundError](t, second(CommittedChanges(ctx, clone, base, "calin/gone")))
}

func TestCancelledWalkSaysItDoesNotKnow(t *testing.T) {
	t.Parallel()
	repo := newSandbox(t).repo("repo")
	_, known := SizeWithin(t.Context(), repo, -time.Second)
	isTrue(t, !known)
}
