package git

import (
	"testing"
	"time"

	"calin/internal/text"
)

const (
	deliveredBranch = "calin/feature-abc123"

	shortLimit = 400 * time.Millisecond
)

type delivery struct {
	t                       *testing.T
	sandbox                 sandbox
	remote, clone, worktree string
}

func newDelivery(t *testing.T) delivery {
	t.Helper()
	s := newSandbox(t)
	remote, clone := s.cloned()
	worktree := s.path("session/clone")
	must(CreateWorktree(t.Context(), clone, worktree, deliveredBranch, nil))(t)
	return delivery{t, s, remote, clone, worktree}
}

func (d delivery) commit(file string) string {
	d.t.Helper()
	write(d.t, d.worktree, file, file+"\n")
	return commitAll(d.t, d.worktree, "add "+file)
}

func (d delivery) push() {
	d.t.Helper()
	git(d.t, d.worktree, "push", "-q", "origin", deliveredBranch)
}

func TestPullRequestsBranchIsFetchedOnceAndNeverForced(t *testing.T) {
	t.Parallel()
	d := newDelivery(t)
	tip := d.commit("a.txt")
	d.push()
	other := d.sandbox.clone(d.remote, "other")
	fetch := func(remote, branch string) error {
		return FetchBranch(t.Context(), other, remote, branch, ampleLimit)
	}
	check(t, fetch("origin", deliveredBranch))
	const local = "refs/heads/" + deliveredBranch
	equal(t, git(t, other, "rev-parse", local), tip)
	git(t, other, "branch", "-f", deliveredBranch, "HEAD")
	before := git(t, other, "rev-parse", local)
	check(t, fetch("origin", deliveredBranch))
	equal(t, git(t, other, "rev-parse", local), before)
	fails[*NotFoundError](t, fetch("nope", deliveredBranch))
	isTrue(t, fetch("origin", "-x") != nil)
	fails[*ConflictError](t, fetch("origin", "main"))
}

func TestTheDefaultBranchIsKnownWithoutTheRemotesHead(t *testing.T) {
	t.Parallel()
	d := newDelivery(t)
	for range 2 {
		equal(t, must(DefaultBranch(t.Context(), d.worktree, "origin"))(t), "main")
		_, _ = tryGit(d.clone, "remote", "set-head", "origin", "--delete")
	}
}

func TestAMissingRemoteAndAnOddNameAreRefused(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo := newSandbox(t).repo("repo")
	isTrue(t, !must(HasRemote(ctx, repo, "origin"))(t))
	isTrue(t, !must(HasRemote(ctx, repo, "--upload-pack=x"))(t))
	contains(t, fails[*NotFoundError](t, FetchBranch(ctx, repo, "origin", deliveredBranch, ampleLimit)).What, "origin")

	d := newDelivery(t)
	isTrue(t, must(HasRemote(ctx, d.worktree, "origin"))(t))
	for _, odd := range []string{"", "-f", "+calin/x", "a:b"} {
		err := fails[*CommandError](t, FetchBranch(ctx, d.clone, "origin", odd, ampleLimit), odd)
		equal(t, *err, CommandError{"git check-ref-format", text.Quote(odd) + " is not a valid branch name"})
	}
	git(t, d.clone, "config", "remote.-f.url", d.remote)
	isTrue(t, !must(HasRemote(ctx, d.worktree, "-f"))(t))
	equal(t, fails[*NotFoundError](t, FetchBranch(ctx, d.clone, "-f", "topic", ampleLimit)).What, "remote -f")
	git(t, d.worktree, "checkout", "-q", "--detach")
	equal(t, must(CurrentBranch(ctx, d.worktree))(t), "")
}

func TestFetchFromARemoteThatNeverAnswersIsKilledAtTheLimit(t *testing.T) {
	t.Parallel()
	d := newDelivery(t)
	silent := newHanging(t, d.sandbox.path("silent-upload-pack"))
	git(t, d.clone, "config", "remote.origin.uploadpack", silent.path)

	started := time.Now()
	err := fails[*CommandError](t, FetchBranch(t.Context(), d.clone, "origin", "topic", shortLimit))
	isTrue(t, time.Since(started) < 3*time.Second, time.Since(started))
	contains(t, err.Command, "git fetch")
	equal(t, err.Stderr, "timed out after 400 ms")
	silent.expectGone(t)
}
