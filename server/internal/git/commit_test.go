package git

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

func (d delivery) commitAll(message string, limit time.Duration) (string, error) {
	return CommitAll(d.t.Context(), d.worktree, message, limit)
}

func (d delivery) head() string {
	d.t.Helper()
	return git(d.t, d.worktree, "rev-parse", "HEAD")
}

// hook writes a hook of the clone, which its worktrees share.
func (d delivery) hook(name, script string) {
	d.t.Helper()
	mkdir(d.t, d.clone+"/.git/hooks")
	writeExecutable(d.t, d.clone+"/.git/hooks/"+name, script)
}

func TestDirtyWorkIsCommittedOnTheCheckedOutBranch(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	d := newDelivery(t)
	base := d.head()
	isTrue(t, !must(IsDirty(ctx, d.worktree))(t))
	write(t, d.worktree, "src/new.rs", "fn new() {}\n")
	write(t, d.worktree, "README.md", "# changed\n")
	git(t, d.worktree, "add", "README.md")
	isTrue(t, must(IsDirty(ctx, d.worktree))(t))

	const message = "Add the thing\n\nCalin-Session: 01ABC\n"
	commit := must(d.commitAll(message, ampleLimit))(t)
	equal(t, d.head(), commit)
	equal(t, git(t, d.worktree, "rev-parse", "HEAD^"), base)
	equal(t, git(t, d.worktree, "log", "-1", "--format=%B"), strings.TrimSpace(message))
	equal(t, git(t, d.worktree, "log", "-1", "--format=%an <%ae>"), "Calin Test <test@calin.invalid>")
	equal(t, git(t, d.worktree, "show", "--name-only", "--format=", "HEAD"), "README.md\nsrc/new.rs")
	isTrue(t, !must(IsDirty(ctx, d.worktree))(t))
	equal(t, must(CommitsAhead(ctx, d.worktree, base, deliveredBranch))(t), 1)
	equal(t, must(CurrentBranch(ctx, d.worktree))(t), deliveredBranch)
	// The clone's own branch did not move.
	equal(t, git(t, d.clone, "rev-parse", "main"), base)
}

func TestCleanTreeAndOneWithOnlyIgnoredFilesHaveNothingToCommit(t *testing.T) {
	t.Parallel()
	d := newDelivery(t)
	equal(t, must(d.commitAll("nothing", ampleLimit))(t), "")

	write(t, d.worktree, ".gitignore", "target/\n*.log\n")
	head := commitAll(t, d.worktree, "ignore build output")
	write(t, d.worktree, "target/debug/app", "binary")
	write(t, d.worktree, "run.log", "noise\n")
	isTrue(t, !must(IsDirty(t.Context(), d.worktree))(t))
	equal(t, must(d.commitAll("nothing", ampleLimit))(t), "")
	equal(t, d.head(), head)
	isTrue(t, exists(d.worktree, "run.log"))

	// A blank message is refused before anything is staged.
	write(t, d.worktree, "a.txt", "a\n")
	fails[*ConflictError](t, second(d.commitAll(" \n", ampleLimit)))
	equal(t, git(t, d.worktree, "diff", "--cached", "--name-only"), "")
}

func TestCommitInADirectoryThatIsNotARepositorySaysSo(t *testing.T) {
	t.Parallel()
	plain := newSandbox(t).dir("plain")
	write(t, plain, "a.txt", "a\n")
	fails[*NotARepositoryError](t, second(CommitAll(t.Context(), plain, "add a", ampleLimit)))
}

func TestFileGitCannotReadFailsTheCommitWithGitsWords(t *testing.T) {
	t.Parallel()
	d := newDelivery(t)
	head := d.head()
	write(t, d.worktree, "secret.txt", "s\n")
	check(t, os.Chmod(d.worktree+"/secret.txt", 0))
	err := fails[*CommandError](t, second(d.commitAll("add the secret", ampleLimit)))
	equal(t, err.Command, "git add --all")
	contains(t, err.Stderr, "Permission denied")
	equal(t, d.head(), head)
}

func TestWithoutAnIdentityTheCommitIsRefusedAndSaysHowToSetOne(t *testing.T) {
	d := newDelivery(t)
	head := d.head()
	write(t, d.worktree, "a.txt", "a\n")
	for _, name := range []string{
		"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL", "EMAIL",
	} {
		// Setenv puts the value back when the test ends.
		t.Setenv(name, "")
		check(t, os.Unsetenv(name))
	}
	why := fails[*ConflictError](t, second(d.commitAll("no author", ampleLimit))).Why
	contains(t, why, "user.name")
	contains(t, why, "user.email")
	equal(t, d.head(), head)
	// Nothing to commit needs no identity.
	git(t, d.worktree, "reset", "-q")
	remove(t, d.worktree, "a.txt")
	equal(t, must(d.commitAll("clean", ampleLimit))(t), "")
}

func TestHookThatReadsItsInputFindsNoneAndDoesNotHoldTheCommit(t *testing.T) {
	t.Parallel()
	d := newDelivery(t)
	// `cat` ends at once on a closed input; the commit goes through.
	d.hook("pre-commit", "#!/bin/sh\ncat\n")
	write(t, d.worktree, "a.txt", "a\n")
	started := time.Now()
	isTrue(t, must(d.commitAll("with cat", ampleLimit))(t) != "")

	// One that needs an answer gets none, and fails at once.
	d.hook("pre-commit", "#!/bin/sh\nread answer || { echo nobody answered >&2; exit 1; }\n")
	write(t, d.worktree, "b.txt", "b\n")
	err := fails[*CommandError](t, second(d.commitAll("asks", ampleLimit)))
	isTrue(t, time.Since(started) < 10*time.Second, time.Since(started))
	contains(t, err.Stderr, "nobody answered")
	// The message is the user's text: errors do not repeat it.
	equal(t, err.Command, "git -c user.useConfigOnly=true commit --quiet --message=<message>")
}

func TestCommitWhoseHookHangsIsKilledWithTheHookAtTheLimit(t *testing.T) {
	t.Parallel()
	d := newDelivery(t)
	head := d.head()
	mkdir(t, d.clone+"/.git/hooks")
	hook := newHanging(t, d.clone+"/.git/hooks/pre-commit")
	write(t, d.worktree, "a.txt", "a\n")
	started := time.Now()
	// More than the 400 ms of a push: `git add` and the identity checks come out of it too.
	err := fails[*CommandError](t, second(d.commitAll("hangs", 1500*time.Millisecond)))
	isTrue(t, time.Since(started) < 5*time.Second, time.Since(started))
	contains(t, err.Command, "commit")
	equal(t, err.Stderr, "timed out after 1500 ms")
	hook.expectGone(t)
	equal(t, d.head(), head)
}

func TestCancelledCommitIsKilledWithItsHook(t *testing.T) {
	t.Parallel()
	d := newDelivery(t)
	head := d.head()
	mkdir(t, d.clone+"/.git/hooks")
	hook := newHanging(t, d.clone+"/.git/hooks/pre-commit")
	write(t, d.worktree, "a.txt", "a\n")
	ctx, cancel := cancelOnce(t, hook)
	defer cancel()
	_, err := CommitAll(ctx, d.worktree, "hangs", ampleLimit)
	equal(t, fails[*IOError](t, err).Err, context.Canceled)
	hook.expectGone(t)
	equal(t, d.head(), head)
}

func TestCommitFileCommitsThatFileOnly(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo := newSandbox(t).repo("home")
	write(t, repo, "other.txt", "staged\n")
	git(t, repo, "add", "other.txt")
	const file = ".calin/workflows/x.yaml"
	write(t, repo, file, "version: 1\n")
	id := must(CommitFile(ctx, repo, file, "feat(workflows): add x", ampleLimit))(t)
	equal(t, git(t, repo, "show", "--name-only", "--format=", id), file)
	// The other file is still staged, not committed.
	equal(t, git(t, repo, "diff", "--cached", "--name-only"), "other.txt")
	equal(t, must(CommitFile(ctx, repo, file, "again", ampleLimit))(t), "")
	isTrue(t, second(CommitFile(ctx, repo, "../outside", "x", ampleLimit)) != nil)
}

func TestCommitFileMakesTheFirstCommitOfANewRepository(t *testing.T) {
	t.Parallel()
	repo := newSandbox(t).dir("fresh")
	check(t, InitRepository(t.Context(), repo))
	write(t, repo, ".calin/repos.yaml", "repos:\n")
	write(t, repo, "README.md", "left alone\n")
	id := must(CommitFile(t.Context(), repo, ".calin/repos.yaml", "chore(home): add repos", ampleLimit))(t)
	equal(t, git(t, repo, "show", "--name-only", "--format=", id), ".calin/repos.yaml")
}
