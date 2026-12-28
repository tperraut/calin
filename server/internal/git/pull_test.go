package git

import (
	"context"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestMessageNeverCarriesTheCredentialsOfARemoteAddress(t *testing.T) {
	said := pullMessage("fatal: unable to access 'https://me:s3cret-token@example.com/me/home.git/': 403\n" +
		"remote: see ssh://git@example.com/me/home.git and mail me@example.com")
	// A user name alone is no secret, but it goes with the rest of the user info. An address that
	// is not a URL is left alone.
	equal(t, said, "fatal: unable to access 'https://example.com/me/home.git/': 403\n"+
		"remote: see ssh://example.com/me/home.git and mail me@example.com")
}

func TestLongMessageIsCutToAFewLines(t *testing.T) {
	said := pullMessage(strings.Repeat("line\n", 20))
	equal(t, len(lines(said)), pullMessageLines+1)
	isTrue(t, strings.HasSuffix(said, "…"))
	equal(t, utf8.RuneCountInString(pullMessage(strings.Repeat("é", 5000))), pullMessageChars+1)
}

// homes is a bare remote, the home repo cloned from it, and a second clone that plays another
// machine.
type homes struct {
	t           *testing.T
	sandbox     sandbox
	home, other string
}

func newHomes(t *testing.T) homes {
	t.Helper()
	s := newSandbox(t)
	remote := s.bare("remote.git")
	git(t, s.repo("seed"), "push", "-q", remote, "main")
	return homes{t, s, s.clone(remote, "home"), s.clone(remote, "other")}
}

// publish makes a commit on the other machine and pushes it.
func (h homes) publish(file, content string) string {
	h.t.Helper()
	write(h.t, h.other, file, content)
	id := commitAll(h.t, h.other, "remote: "+file)
	git(h.t, h.other, "push", "-q", "origin", "main")
	return id
}

func (h homes) commitLocally(file, content string) {
	h.t.Helper()
	write(h.t, h.home, file, content)
	commitAll(h.t, h.home, "local")
}

func (h homes) head() *string {
	h.t.Helper()
	return new(git(h.t, h.home, "rev-parse", "--short", "HEAD"))
}

func (h homes) pull() PullOutcome { return PullHome(h.t.Context(), h.home, ampleLimit) }

func (h homes) stashes() string {
	h.t.Helper()
	return git(h.t, h.home, "stash", "list", "--format=%gd")
}

func TestNothingNewIsUpToDate(t *testing.T) {
	t.Parallel()
	h := newHomes(t)
	equal(t, h.pull(), PullOutcome{Kind: UpToDate, Head: h.head()})
}

func TestNewRemoteCommitIsFastForwarded(t *testing.T) {
	t.Parallel()
	h := newHomes(t)
	before := h.head()
	tip := h.publish("workflows.yaml", "new\n")
	outcome := h.pull()
	equal(t, outcome, PullOutcome{Kind: Pulled, Head: h.head(), Moved: true})
	isTrue(t, *outcome.Head != *before && strings.HasPrefix(tip, *outcome.Head), outcome)
	equal(t, read(t, h.home, "workflows.yaml"), "new\n")
}

func TestUncommittedChangesDoNotBlockAndAreKept(t *testing.T) {
	t.Parallel()
	h := newHomes(t)
	write(t, h.home, "README.md", "# readme\nmine\n")
	write(t, h.home, "untracked.txt", "u\n")
	h.publish("other.txt", "theirs\n")
	equal(t, h.pull(), PullOutcome{Kind: Pulled, Head: h.head(), Moved: true})
	equal(t, read(t, h.home, "other.txt"), "theirs\n")
	equal(t, read(t, h.home, "README.md"), "# readme\nmine\n")
	equal(t, read(t, h.home, "untracked.txt"), "u\n")
	equal(t, h.stashes(), "")
}

func TestLocalCommitsAreReplayedOnTheRemoteOnes(t *testing.T) {
	t.Parallel()
	h := newHomes(t)
	h.commitLocally("local.txt", "l\n")
	h.publish("remote.txt", "r\n")
	equal(t, h.pull(), PullOutcome{Kind: Pulled, Head: h.head(), Moved: true})
	equal(t, read(t, h.home, "local.txt"), "l\n")
	equal(t, read(t, h.home, "remote.txt"), "r\n")
	// A rebase, not a merge: the history stays a line.
	equal(t, git(t, h.home, "log", "--merges", "--format=%h"), "")
	equal(t, git(t, h.home, "log", "--format=%s", "-3"), "local\nremote: remote.txt\ninitial")
}

func TestConflictingLocalCommitAbortsAndLeavesTheCheckoutAsItWas(t *testing.T) {
	t.Parallel()
	h := newHomes(t)
	h.commitLocally("README.md", "# local\n")
	write(t, h.home, "dirty.txt", "d\n")
	git(t, h.home, "add", "dirty.txt")
	before := h.head()
	h.publish("README.md", "# remote\n")
	outcome := h.pull()
	equal(t, outcome.Kind, PullConflict)
	contains(t, outcome.Message, "The rebase stopped and was aborted, so nothing changed here. ")
	contains(t, outcome.Message, "README.md")
	isTrue(t, !outcome.Moved)
	equal(t, outcome.Head, before)
	equal(t, read(t, h.home, "README.md"), "# local\n")
	// The staged change that was set aside came back too.
	equal(t, git(t, h.home, "status", "--short"), "A  dirty.txt")
	equal(t, h.stashes(), "")
	isTrue(t, !must(rebaseInProgress(t.Context(), h.home))(t))
}

func TestConflictingUncommittedChangeIsKeptInTheStashAndSaidSo(t *testing.T) {
	t.Parallel()
	h := newHomes(t)
	write(t, h.home, "README.md", "# mine\n")
	h.publish("README.md", "# theirs\n")
	outcome := h.pull()
	equal(t, outcome.Kind, PullConflict)
	contains(t, outcome.Message, "stash")
	// The pull itself went through.
	isTrue(t, outcome.Moved)
	equal(t, h.stashes(), "stash@{0}")
	equal(t, git(t, h.home, "show", "stash@{0}:README.md"), "# mine")

	// The next attempt leaves the unresolved files alone and says so.
	again := h.pull()
	equal(t, again.Kind, PullConflict)
	isTrue(t, !again.Moved)
	equal(t, h.stashes(), "stash@{0}")
}

func TestBranchWithoutAnUpstreamHasNothingToPull(t *testing.T) {
	t.Parallel()
	h := newHomes(t)
	git(t, h.home, "checkout", "-q", "-b", "lone")
	equal(t, h.pull(),
		PullOutcome{Kind: NothingToPull, Message: "the branch lone has no upstream branch", Head: h.head()})
}

func TestDetachedHeadHasNothingToPull(t *testing.T) {
	t.Parallel()
	h := newHomes(t)
	git(t, h.home, "checkout", "-q", "--detach")
	equal(t, h.pull(), PullOutcome{Kind: NothingToPull, Message: "HEAD is detached", Head: h.head()})
}

func TestWorkTheUserStartedIsLeftAlone(t *testing.T) {
	t.Parallel()
	h := newHomes(t)
	h.commitLocally("README.md", "# local\n")
	h.publish("README.md", "# remote\n")
	// A merge of the user's own that stopped on a conflict.
	isTrue(t, !gitOK(h.home, "pull", "--no-rebase", "--no-edit"))
	equal(t, h.pull(), PullOutcome{Kind: NothingToPull, Message: "a merge is in progress here", Head: h.head()})
	isTrue(t, must(gitPathExists(t.Context(), h.home, "MERGE_HEAD"))(t))
}

func TestFolderThatIsNotARepositoryHasNothingToPull(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	outcome := PullHome(t.Context(), s.dir("plain"), ampleLimit)
	equal(t, outcome.Kind, NothingToPull)
	isTrue(t, outcome.Head == nil && !outcome.Moved, outcome)
	equal(t, PullHome(t.Context(), s.path("missing"), ampleLimit).Kind, PullFailed)
}

func TestUnreachableRemoteFailsWithGitsWords(t *testing.T) {
	t.Parallel()
	h := newHomes(t)
	git(t, h.home, "remote", "set-url", "origin", h.sandbox.path("gone.git"))
	started := time.Now()
	outcome := h.pull()
	isTrue(t, time.Since(started) < 10*time.Second)
	equal(t, outcome.Kind, PullFailed)
	contains(t, outcome.Message, "gone.git")
	isTrue(t, !outcome.Moved)
	equal(t, outcome.Head, h.head())
}

func TestRemoteThatNeverAnswersIsCutOffAtTheLimit(t *testing.T) {
	t.Parallel()
	h := newHomes(t)
	silent := newHanging(t, h.sandbox.path("silent-upload-pack"))
	git(t, h.home, "config", "remote.origin.uploadpack", silent.path)
	started := time.Now()
	outcome := PullHome(t.Context(), h.home, 2*time.Second)
	isTrue(t, time.Since(started) < 10*time.Second)
	equal(t, outcome.Kind, PullFailed)
	contains(t, outcome.Message, "timed out after 2 seconds")
	silent.expectGone(t)
}

// Whoever asked for the pull may leave while a rebase is under way: it is still undone.
func TestRebaseOfACancelledPullIsAborted(t *testing.T) {
	t.Parallel()
	h := newHomes(t)
	h.commitLocally("local.txt", "l\n")
	before := h.head()
	h.publish("remote.txt", "r\n")
	mkdir(t, h.home+"/.git/hooks")
	// Runs for each commit the rebase replays.
	hook := newHanging(t, h.home+"/.git/hooks/prepare-commit-msg")
	git(t, h.home, "config", "rebase.forceRebase", "true")
	git(t, h.home, "config", "pull.rebase", "merges")
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	outcome := PullHome(ctx, h.home, ampleLimit)
	if !exists(hook.pidFile) {
		t.Fatalf("the rebase was not stopped halfway: %+v", outcome)
	}
	equal(t, outcome.Kind, PullFailed)
	contains(t, outcome.Message, "; the rebase was aborted")
	equal(t, h.head(), before)
	equal(t, git(t, h.home, "status", "--short", "--branch"), "## main...origin/main [ahead 1, behind 1]")
	isTrue(t, !must(rebaseInProgress(t.Context(), h.home))(t))
	hook.expectGone(t)
}
