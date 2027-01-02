package git

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

type cloned struct {
	t             *testing.T
	sandbox       sandbox
	remote, clone string
}

func newCloned(t *testing.T) cloned {
	t.Helper()
	s := newSandbox(t)
	remote, clone := s.cloned()
	return cloned{t, s, remote, clone}
}

func (c cloned) current() string {
	c.t.Helper()
	return must(DefaultBranch(c.t.Context(), c.clone, "origin"))(c.t)
}

func (c cloned) refresh(limit time.Duration) (string, error) {
	return RefreshDefaultBranch(c.t.Context(), c.clone, "origin", limit)
}

func (c cloned) set(branch string) error {
	return SetDefaultBranch(c.t.Context(), c.clone, "origin", branch)
}

func (c cloned) tracked(branch string) string {
	c.t.Helper()
	return git(c.t, c.clone, "rev-parse", "refs/remotes/origin/"+branch)
}

// moveDefault makes branch, with a commit of its own, the default of the remote.
func (c cloned) moveDefault(branch string) string {
	c.t.Helper()
	other := c.sandbox.clone(c.remote, "other")
	git(c.t, other, "checkout", "-q", "-b", branch)
	write(c.t, other, "new.txt", "n\n")
	tip := commitAll(c.t, other, "on the new default")
	git(c.t, other, "push", "-q", "origin", "HEAD")
	git(c.t, c.remote, "symbolic-ref", "HEAD", "refs/heads/"+branch)
	return tip
}

func (c cloned) advanceMain() string {
	c.t.Helper()
	tip := c.moveDefault("ahead")
	git(c.t, c.remote, "update-ref", "refs/heads/main", tip)
	git(c.t, c.remote, "symbolic-ref", "HEAD", "refs/heads/main")
	return tip
}

// localState is what a refresh must leave alone: the local branches, what is checked out, and the
// files.
func (c cloned) localState() [3]string {
	c.t.Helper()
	return [3]string{
		git(c.t, c.clone, "for-each-ref", "refs/heads", "refs/tags"),
		git(c.t, c.clone, "symbolic-ref", "HEAD"),
		git(c.t, c.clone, "status", "--porcelain"),
	}
}

func TestRefreshFollowsTheRemoteToABranchTheCloneNeverFetched(t *testing.T) {
	t.Parallel()
	c := newCloned(t)
	write(t, c.clone, "README.md", "# edited\n")
	before := c.localState()
	tip := c.moveDefault("release/next")
	equal(t, c.current(), "main")

	equal(t, must(c.refresh(ampleLimit))(t), "release/next")
	equal(t, c.current(), "release/next")
	equal(t, c.tracked("release/next"), tip)
	equal(t, c.localState(), before)
	equal(t, must(c.refresh(ampleLimit))(t), "release/next", "again, with nothing to change")
}

func TestRefreshIgnoresOtherPlacesTheCloneFetchesTheBranchTo(t *testing.T) {
	t.Parallel()
	c := newCloned(t)
	for _, place := range []string{"refs/heads/main", "refs/tags/kept"} {
		git(t, c.clone, "config", "--add", "remote.origin.fetch", "+refs/heads/main:"+place)
	}
	git(t, c.clone, "tag", "kept")
	write(t, c.clone, "mine.txt", "m\n")
	commitAll(t, c.clone, "unpushed")
	git(t, c.clone, "checkout", "-q", "-b", "feature")
	before := c.localState()
	tip := c.advanceMain()

	must(c.refresh(ampleLimit))(t)
	equal(t, c.localState(), before)
	equal(t, c.tracked("main"), tip)
}

func TestRefreshNeverWritesThroughATrackingRefThatNamesALocalBranch(t *testing.T) {
	t.Parallel()
	c := newCloned(t)
	git(t, c.clone, "symbolic-ref", "refs/remotes/origin/main", "refs/heads/main")
	before := c.localState()
	tip := c.advanceMain()

	must(c.refresh(ampleLimit))(t)
	equal(t, c.localState(), before)
	equal(t, c.tracked("main"), tip)
	equal(t, c.current(), "main")
}

func TestRefreshRecordsWhatItFetchedWhenTheRemoteMovesMeanwhile(t *testing.T) {
	t.Parallel()
	c := newCloned(t)
	tip := c.moveDefault("ahead")
	git(t, c.remote, "symbolic-ref", "HEAD", "refs/heads/main")
	asked, moving := c.sandbox.path("asked"), c.sandbox.path("moving")
	writeExecutable(t, moving, `#!/bin/sh
if [ -e '`+asked+`' ]; then
  git -C '`+c.remote+`' update-ref refs/heads/main `+tip+`
fi
touch '`+asked+`'
exec git-upload-pack "$@"
`)
	git(t, c.clone, "config", "remote.origin.uploadpack", moving)
	must(c.refresh(ampleLimit))(t)
	equal(t, c.tracked("main"), tip)
}

func TestRefreshFollowsADefaultBranchWhoseHistoryWasRewritten(t *testing.T) {
	t.Parallel()
	c := newCloned(t)
	before := c.localState()
	rewritten := git(t, c.remote, "commit-tree", "-m", "rewritten", "main^{tree}")
	git(t, c.remote, "update-ref", "refs/heads/main", rewritten)
	must(c.refresh(ampleLimit))(t)
	equal(t, c.tracked("main"), rewritten)
	equal(t, c.localState(), before)
}

func TestBranchWhoseNameStartsWithAPlusIsABranchLikeAnyOther(t *testing.T) {
	t.Parallel()
	c := newCloned(t)
	tip := c.moveDefault("+next")
	equal(t, must(c.refresh(ampleLimit))(t), "+next")
	equal(t, must(RemoteBranches(t.Context(), c.clone, "origin"))(t), []string{"+next", "main"})
	equal(t, must(TaskStartPoint(t.Context(), c.clone, "origin", "calin/s"))(t), tip)
	check(t, c.set("main"))
	check(t, c.set("+next"))
	equal(t, c.current(), "+next")
}

func TestRefreshReplacesAChoiceAndFindsAMissingHead(t *testing.T) {
	t.Parallel()
	c := newCloned(t)
	git(t, c.clone, "checkout", "-q", "-b", "dev")
	git(t, c.clone, "push", "-q", "origin", "dev")
	check(t, c.set("dev"))
	equal(t, c.current(), "dev")
	must(c.refresh(ampleLimit))(t)
	equal(t, c.current(), "main")

	git(t, c.clone, "remote", "set-head", "origin", "--delete")
	equal(t, c.current(), "dev")
	must(c.refresh(ampleLimit))(t)
	equal(t, c.current(), "main")
}

func TestEveryBranchOfferedCanBeSetAndNothingElse(t *testing.T) {
	t.Parallel()
	c := newCloned(t)
	git(t, c.clone, "push", "-q", "origin", "main:dev")
	git(t, c.clone, "branch", "only-here")
	offered := must(RemoteBranches(t.Context(), c.clone, "origin"))(t)
	equal(t, offered, []string{"dev", "main"})
	for _, branch := range offered {
		check(t, c.set(branch))
		equal(t, c.current(), branch)
	}
	for _, refused := range []string{
		"only-here", "nope", "HEAD", "", "--delete", "-d", "origin/dev", "refs/heads/dev", "dev\n", "../dev",
	} {
		fails[*NotFoundError](t, c.set(refused), refused)
	}
	equal(t, c.set("nope").Error(), `not found: branch "nope" on origin, as this clone last fetched it`)
	equal(t, c.current(), "main")
}

func TestCloneWithNoRemoteIsToldSo(t *testing.T) {
	t.Parallel()
	ctx, repo := t.Context(), newSandbox(t).repo("repo")
	for _, err := range []error{
		second(RefreshDefaultBranch(ctx, repo, "origin", ampleLimit)),
		SetDefaultBranch(ctx, repo, "origin", "main"),
		second(RemoteBranches(ctx, repo, "origin")),
	} {
		equal(t, fails[*ConflictError](t, err).Why,
			"this clone has no remote named origin, so its default branch is the one checked out")
	}
}

func TestRemoteThatNamesNoDefaultBranchChangesNothing(t *testing.T) {
	t.Parallel()
	c := newCloned(t)
	git(t, c.remote, "update-ref", "--no-deref", "HEAD", git(t, c.remote, "rev-parse", "HEAD"))
	equal(t, fails[*ConflictError](t, second(c.refresh(ampleLimit))).Why,
		"origin does not say which branch is its default")
	equal(t, c.current(), "main")

	check(t, os.RemoveAll(c.remote))
	fails[*CommandError](t, second(c.refresh(ampleLimit)))
	equal(t, c.current(), "main")
}

func TestRefreshOfARemoteThatNeverAnswersIsGivenUpAtTheLimit(t *testing.T) {
	t.Parallel()
	c := newCloned(t)
	stuck := newHanging(t, c.sandbox.path("stuck"))
	git(t, c.clone, "config", "remote.origin.uploadpack", stuck.path)
	started := time.Now()
	err := fails[*CommandError](t, second(c.refresh(shortLimit)))
	equal(t, err.Stderr, "timed out after 400 ms")
	contains(t, err.Command, "ls-remote")
	isTrue(t, time.Since(started) < 20*time.Second)
	stuck.expectGone(t)
	equal(t, c.current(), "main")
}

func TestHookThatNeverEndsIsGivenUpAtTheLimitWhileTheChoiceIsRecorded(t *testing.T) {
	t.Parallel()
	c := newCloned(t)
	mkdir(t, c.clone+"/.git/hooks")
	writeExecutable(t, c.clone+"/.git/hooks/reference-transaction",
		"#!/bin/sh\nif grep -q refs/remotes/origin/HEAD; then sleep 10; fi\n")
	started := time.Now()
	err := fails[*CommandError](t, second(c.refresh(3*time.Second)))
	equal(t, err.Stderr, "timed out after 3 seconds")
	isTrue(t, strings.Contains(err.Command, "set-head"), err.Command)
	isTrue(t, time.Since(started) < 8*time.Second, time.Since(started))
}

func TestSettingTheRecordedDefaultWritesNothing(t *testing.T) {
	t.Parallel()
	c := newCloned(t)
	check(t, c.set("main"))
	write(t, c.clone, ".git/refs/remotes/origin/HEAD.lock", "")
	check(t, c.set("main"))
	var missing *NotFoundError
	if err := c.set("gone"); !errors.As(err, &missing) {
		t.Errorf("got %v", err)
	}
}
