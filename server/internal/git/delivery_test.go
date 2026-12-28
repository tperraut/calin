package git

import (
	"testing"
	"time"
)

const (
	deliveredBranch = "calin/feature-abc123"

	// shortLimit is what a test gives a command that is meant to hang.
	shortLimit = 400 * time.Millisecond
)

// delivery is a bare repository, a clone of it, and a worktree of the clone on [deliveredBranch].
type delivery struct {
	t                       *testing.T
	sandbox                 sandbox
	remote, clone, worktree string
}

func newDelivery(t *testing.T) delivery {
	t.Helper()
	s := newSandbox(t)
	git(t, s.root, "clone", "-q", "--bare", s.repo("seed"), "remote.git")
	remote := s.path("remote.git")
	clone := s.clone(remote, "clone")
	worktree := s.path("session/clone")
	must(CreateWorktree(t.Context(), clone, worktree, deliveredBranch, nil))(t)
	return delivery{t, s, remote, clone, worktree}
}

// commit commits a new file in the worktree.
func (d delivery) commit(file string) string {
	d.t.Helper()
	write(d.t, d.worktree, file, file+"\n")
	return commitAll(d.t, d.worktree, "add "+file)
}

func (d delivery) push(remote, branch string, limit time.Duration) error {
	return PushBranch(d.t.Context(), d.worktree, remote, branch, limit)
}

// remoteTip is "" for a branch the remote does not have.
func (d delivery) remoteTip(branch string) string {
	tip, _ := tryGit(d.remote, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch)
	return tip
}

func (d delivery) hasUnpushed() bool {
	d.t.Helper()
	return must(HasUnpushedCommits(d.t.Context(), d.worktree, "origin", deliveredBranch))(d.t)
}

func TestBranchIsPushedToTheRemoteAndTracksIt(t *testing.T) {
	t.Parallel()
	d := newDelivery(t)
	base := git(t, d.worktree, "rev-parse", "HEAD")
	isTrue(t, must(HasRemote(t.Context(), d.worktree, "origin"))(t))
	isTrue(t, d.hasUnpushed())
	first := d.commit("a.txt")

	check(t, d.push("origin", deliveredBranch, ampleLimit))
	equal(t, d.remoteTip(deliveredBranch), first)
	equal(t, d.remoteTip("main"), base)
	equal(t, git(t, d.worktree, "rev-parse", "--abbrev-ref", "@{upstream}"), "origin/"+deliveredBranch)
	isTrue(t, !d.hasUnpushed())

	// A second push carries the next commit; one with nothing new is fine.
	latest := d.commit("b.txt")
	isTrue(t, d.hasUnpushed())
	check(t, d.push("origin", deliveredBranch, ampleLimit))
	check(t, d.push("origin", deliveredBranch, ampleLimit))
	equal(t, d.remoteTip(deliveredBranch), latest)

	// A file URL works like a path.
	git(t, d.worktree, "remote", "add", "mirror", "file://"+d.remote)
	check(t, d.push("mirror", deliveredBranch, ampleLimit))
}

func TestPullRequestsBranchIsFetchedOnceAndNeverForced(t *testing.T) {
	t.Parallel()
	d := newDelivery(t)
	tip := d.commit("a.txt")
	check(t, d.push("origin", deliveredBranch, ampleLimit))
	// Another clone of the same remote, as on a machine that never had the branch.
	other := d.sandbox.clone(d.remote, "other")
	fetch := func(remote, branch string) error {
		return FetchBranch(t.Context(), other, remote, branch, ampleLimit)
	}
	check(t, fetch("origin", deliveredBranch))
	const local = "refs/heads/" + deliveredBranch
	equal(t, git(t, other, "rev-parse", local), tip)
	// A local branch that exists is left alone, whatever the remote has.
	git(t, other, "branch", "-f", deliveredBranch, "HEAD")
	before := git(t, other, "rev-parse", local)
	check(t, fetch("origin", deliveredBranch))
	equal(t, git(t, other, "rev-parse", local), before)
	fails[*NotFoundError](t, fetch("nope", deliveredBranch))
	isTrue(t, fetch("origin", "-x") != nil)
	fails[*ConflictError](t, fetch("origin", "main"))
}

func TestTheDefaultBranchIsNeverPushed(t *testing.T) {
	t.Parallel()
	d := newDelivery(t)
	isDefault := func() {
		t.Helper()
		equal(t, must(DefaultBranch(t.Context(), d.worktree, "origin"))(t), "main")
	}
	isDefault()
	write(t, d.clone, "a.txt", "a\n")
	commitAll(t, d.clone, "on main")
	before := d.remoteTip("main")
	err := PushBranch(t.Context(), d.clone, "origin", "main", ampleLimit)
	contains(t, fails[*ConflictError](t, err).Why, "default branch")
	equal(t, d.remoteTip("main"), before)

	// Without the remote's `HEAD`, the clone's own branch is the default, seen from a worktree too.
	git(t, d.clone, "remote", "set-head", "origin", "--delete")
	isDefault()
	fails[*ConflictError](t, d.push("origin", "main", ampleLimit))
	equal(t, d.remoteTip("main"), before)
	// The session's branch still goes through.
	check(t, d.push("origin", deliveredBranch, ampleLimit))
	isTrue(t, d.remoteTip(deliveredBranch) != "")
}

func TestPushTheRemoteRejectsIsAnErrorAndChangesNothingThere(t *testing.T) {
	t.Parallel()
	d := newDelivery(t)
	d.commit("a.txt")
	check(t, d.push("origin", deliveredBranch, ampleLimit))

	// Someone else pushes to the same branch.
	other := d.sandbox.clone(d.remote, "other")
	git(t, other, "switch", "-q", deliveredBranch)
	write(t, other, "theirs.txt", "theirs\n")
	theirs := commitAll(t, other, "theirs")
	git(t, other, "push", "-q", "origin", deliveredBranch)

	ours := d.commit("b.txt")
	contains(t, fails[*CommandError](t, d.push("origin", deliveredBranch, ampleLimit)).Stderr, "rejected")
	equal(t, d.remoteTip(deliveredBranch), theirs)
	// Nothing was rewritten locally either.
	equal(t, git(t, d.worktree, "rev-parse", "HEAD"), ours)
}

func TestMissingRemoteOrBranchIsNotFound(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo := newSandbox(t).repo("repo")
	git(t, repo, "switch", "-q", "-c", deliveredBranch)
	isTrue(t, !must(HasRemote(ctx, repo, "origin"))(t))
	isTrue(t, !must(HasRemote(ctx, repo, "--upload-pack=x"))(t))
	contains(t, fails[*NotFoundError](t, PushBranch(ctx, repo, "origin", deliveredBranch, ampleLimit)).What, "origin")

	d := newDelivery(t)
	fails[*NotFoundError](t, d.push("origin", "calin/never-made", ampleLimit))
	fails[*NotFoundError](t, d.push("upstream", deliveredBranch, ampleLimit))
	for _, odd := range []string{"", "-f", "+calin/x", "a:b"} {
		fails[*CommandError](t, d.push("origin", odd, ampleLimit), odd)
	}
	equal(t, d.remoteTip(deliveredBranch), "")
	// Git keeps a remote of any name, even one `git push` would read as an option: `-f` is force.
	// Such a name is no remote here.
	git(t, d.clone, "config", "remote.-f.url", d.remote)
	d.commit("a.txt")
	isTrue(t, !must(HasRemote(ctx, d.worktree, "-f"))(t))
	equal(t, fails[*NotFoundError](t, d.push("-f", deliveredBranch, ampleLimit)).What, "remote -f")
	equal(t, d.remoteTip(deliveredBranch), "")
	// A detached worktree has no branch to speak of.
	git(t, d.worktree, "checkout", "-q", "--detach")
	equal(t, must(CurrentBranch(ctx, d.worktree))(t), "")
}

func TestPushToARemoteThatNeverAnswersIsKilledAtTheLimit(t *testing.T) {
	t.Parallel()
	d := newDelivery(t)
	d.commit("a.txt")
	// The local transport runs this in place of `git-receive-pack`.
	silent := newHanging(t, d.sandbox.path("silent-receive-pack"))
	git(t, d.clone, "config", "remote.origin.receivepack", silent.path)

	started := time.Now()
	err := fails[*CommandError](t, d.push("origin", deliveredBranch, shortLimit))
	isTrue(t, time.Since(started) < 3*time.Second, time.Since(started))
	contains(t, err.Command, "git push")
	equal(t, err.Stderr, "timed out after 400 ms")
	silent.expectGone(t)
	equal(t, d.remoteTip(deliveredBranch), "")
}
