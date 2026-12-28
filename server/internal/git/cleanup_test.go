package git

import (
	"strings"
	"testing"
)

const mergedBranch = "calin/fix-abc123"

type merged struct {
	t                       *testing.T
	sandbox                 sandbox
	origin, clone, worktree string
	start                   string
}

func newMerged(t *testing.T) merged {
	t.Helper()
	s := newSandbox(t)
	git(t, s.root, "clone", "-q", "--bare", s.repo("seed"), "origin.git")
	origin := s.path("origin.git")
	clone := s.clone(origin, "clone")
	worktree := s.path("clone/.worktrees/fix-abc123")
	made := must(CreateWorktree(t.Context(), clone, worktree, mergedBranch, nil))(t)
	write(t, worktree, "fix.txt", "fixed\n")
	commitAll(t, worktree, "the fix")
	return merged{t, s, origin, clone, worktree, made.BaseRef}
}

func (m merged) tip() string {
	m.t.Helper()
	return git(m.t, m.clone, "rev-parse", "refs/heads/"+mergedBranch)
}

func (m merged) push() string {
	m.t.Helper()
	check(m.t, PushBranch(m.t.Context(), m.worktree, "origin", mergedBranch, ampleLimit))
	return m.tip()
}

func (m merged) state(target *string) BranchState {
	m.t.Helper()
	return must(StateOfBranch(m.t.Context(), m.clone, "origin", mergedBranch, &m.start, target))(m.t)
}

func (m merged) localExists() bool  { return branchExists(m.clone, mergedBranch) }
func (m merged) remoteExists() bool { return branchExists(m.origin, mergedBranch) }

func (m merged) onOrigin(name string, commands ...[]string) {
	m.t.Helper()
	other := m.sandbox.clone(m.origin, name)
	for _, command := range commands {
		git(m.t, other, command...)
	}
	git(m.t, other, "push", "-q", "origin", "main")
	git(m.t, m.clone, "fetch", "-q", "origin")
}

func (m merged) mergeOnOrigin() {
	m.t.Helper()
	m.onOrigin("merger", []string{"merge", "-q", "--no-ff", "-m", "merge", "origin/" + mergedBranch})
}

func (m merged) squashOnOrigin() {
	m.t.Helper()
	m.onOrigin("squasher", []string{"merge", "-q", "--squash", "origin/" + mergedBranch},
		[]string{"commit", "-q", "-m", "squashed"})
}

func (m merged) pushFromElsewhere() string {
	m.t.Helper()
	other := m.sandbox.clone(m.origin, "elsewhere")
	git(m.t, other, "switch", "-q", mergedBranch)
	write(m.t, other, "theirs.txt", "theirs\n")
	theirs := commitAll(m.t, other, "theirs")
	git(m.t, other, "push", "-q", "origin", mergedBranch)
	return theirs
}

func (m merged) removeWorktree() {
	m.t.Helper()
	check(m.t, RemoveWorktree(m.t.Context(), m.clone, m.worktree))
}

func (m merged) deleteBranch(tip string, remoteTip *string) (RemoteDeletion, error) {
	return m.delete(BranchDeletion{m.clone, "origin", mergedBranch, tip, remoteTip})
}

func (m merged) delete(d BranchDeletion) (RemoteDeletion, error) {
	return DeleteSessionBranch(m.t.Context(), d, ampleLimit)
}

func refusedDeletion(t *testing.T, err error, why string) {
	t.Helper()
	contains(t, fails[*ConflictError](t, err).Why, why)
}

func TestBranchMergedIntoItsTargetIsInItAndASquashedOneIsNot(t *testing.T) {
	t.Parallel()
	m := newMerged(t)
	tip := m.push()
	equal(t, m.state(new("main")), BranchState{
		LocalTip: &tip, RemoteTip: &tip, CheckedOut: []string{m.worktree},
		OwnCommits: new(uint32(1)), InTarget: new(false),
	})
	m.mergeOnOrigin()
	equal(t, m.state(new("main")).InTarget, new(true))

	s := newMerged(t)
	s.push()
	s.squashOnOrigin()
	equal(t, s.state(new("main")).InTarget, new(false))
	for _, target := range []*string{new("nope"), nil, new("--all")} {
		equal(t, s.state(target).InTarget, nil)
	}
}

func TestBranchWithNoCommitOfItsOwnSaysSoAndAMissingOneHasNoTip(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	m := newMerged(t)
	const branch = "calin/empty-abc123"
	made := must(CreateWorktree(ctx, m.clone, m.sandbox.path("clone/.worktrees/empty-abc123"), branch, nil))(t)
	state := must(StateOfBranch(ctx, m.clone, "origin", branch, &made.BaseRef, new("main")))(t)
	equal(t, state.OwnCommits, new(uint32(0)))
	equal(t, state.RemoteTip, nil)
	equal(t, state.InTarget, new(true))

	for _, missing := range []string{"calin/never", "-x", "--all", "+x", "a:b", "a b", ""} {
		equal(t, must(StateOfBranch(ctx, m.clone, "origin", missing, &m.start, new("main")))(t), BranchState{}, missing)
	}
}

func TestCommitIsFoundInABranchThatHasIt(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	m := newMerged(t)
	for branch, want := range map[string]*bool{mergedBranch: new(true), "main": new(false), "calin/none": nil} {
		equal(t, must(CommitInBranch(ctx, m.clone, m.tip(), branch))(t), want, branch)
	}
	isTrue(t, second(CommitInBranch(ctx, m.clone, "--all", "main")) != nil)
}

func TestMergedBranchIsDeletedHereAndOnOriginOnceItsWorktreeIsGone(t *testing.T) {
	t.Parallel()
	m := newMerged(t)
	tip := m.push()
	m.mergeOnOrigin()
	refusedDeletion(t, second(m.deleteBranch(tip, &tip)), "checked out")
	isTrue(t, m.localExists() && m.remoteExists())

	m.removeWorktree()
	equal(t, must(m.deleteBranch(tip, &tip))(t), RemoteDeletion{State: RemoteDeleted})
	isTrue(t, !m.localExists() && !m.remoteExists())
	isTrue(t, !gitOK(m.clone, "rev-parse", "--verify", "--quiet", "refs/remotes/origin/"+mergedBranch))
	isTrue(t, !strings.Contains(git(t, m.clone, "config", "--list"), "branch."+mergedBranch+"."))
	isTrue(t, branchExists(m.origin, "main") && branchExists(m.clone, "main"))
	fails[*NotFoundError](t, second(m.deleteBranch(tip, nil)))
}

func TestSquashMergedBranchIsDeletedWhenTheCallerSaysItIsMerged(t *testing.T) {
	t.Parallel()
	m := newMerged(t)
	tip := m.push()
	m.squashOnOrigin()
	m.removeWorktree()
	equal(t, must(m.deleteBranch(tip, &tip))(t), RemoteDeletion{State: RemoteDeleted})
	isTrue(t, !m.localExists() && !m.remoteExists())
}

func TestTipThatMovedSinceThePlanDeletesNothing(t *testing.T) {
	t.Parallel()
	m := newMerged(t)
	planned := m.push()
	write(t, m.worktree, "late.txt", "late\n")
	moved := commitAll(t, m.worktree, "late")
	m.removeWorktree()
	refusedDeletion(t, second(m.deleteBranch(planned, &planned)), "moved")
	equal(t, m.tip(), moved)
	isTrue(t, m.remoteExists())

	s := newMerged(t)
	tip := s.push()
	theirs := s.pushFromElsewhere()
	git(t, s.clone, "fetch", "-q", "origin")
	s.removeWorktree()
	refusedDeletion(t, second(s.deleteBranch(tip, &tip)), "moved")
	isTrue(t, s.localExists())
	equal(t, git(t, s.origin, "rev-parse", mergedBranch), theirs)
}

func TestPushToTheRemoteBranchSinceKeepsItThereAndTheLocalOneStillGoes(t *testing.T) {
	t.Parallel()
	m := newMerged(t)
	tip := m.push()
	theirs := m.pushFromElsewhere()
	m.removeWorktree()

	done := must(m.deleteBranch(tip, &tip))(t)
	isTrue(t, done.State == RemoteRefused && done.Reason != "", done)
	isTrue(t, len([]rune(done.Reason)) <= RemoteMessageLimit, done)
	isTrue(t, !m.localExists())
	equal(t, git(t, m.origin, "rev-parse", mergedBranch), theirs)
}

func TestRemoteThatRefusesKeepsItsBranchAndSaysWhyInAFewWords(t *testing.T) {
	t.Parallel()
	m := newMerged(t)
	tip := m.push()
	mkdir(t, m.origin+"/hooks")
	writeExecutable(t, m.origin+"/hooks/pre-receive",
		"#!/bin/sh\necho 'protected branch "+strings.Repeat("x", 2000)+"' >&2\nexit 1\n")
	m.removeWorktree()
	done := must(m.deleteBranch(tip, &tip))(t)
	equal(t, done.State, RemoteRefused)
	contains(t, done.Reason, "protected branch")
	equal(t, len([]rune(done.Reason)), RemoteMessageLimit)
	isTrue(t, !m.localExists() && m.remoteExists())
}

func TestWithoutARemoteBranchOnlyTheLocalOneGoes(t *testing.T) {
	t.Parallel()
	m := newMerged(t)
	m.removeWorktree()
	equal(t, must(m.deleteBranch(m.tip(), nil))(t), RemoteDeletion{State: RemoteNotAsked})
	isTrue(t, !m.localExists())
	s := newMerged(t)
	tip := s.tip()
	s.removeWorktree()
	refusedDeletion(t, second(s.deleteBranch(tip, &tip)), "it is at nothing, not "+tip)
	isTrue(t, s.localExists())
}

func TestTheDefaultBranchAndABranchCheckedOutElsewhereAreNeverDeleted(t *testing.T) {
	t.Parallel()
	m := newMerged(t)
	main := git(t, m.clone, "rev-parse", "main")
	refusedDeletion(t, second(m.delete(BranchDeletion{m.clone, "origin", "main", main, &main})), "default branch")
	isTrue(t, branchExists(m.origin, "main"))

	tip := m.tip()
	m.removeWorktree()
	elsewhere := m.sandbox.path("elsewhere")
	git(t, m.clone, "worktree", "add", "-q", elsewhere, mergedBranch)
	refusedDeletion(t, second(m.deleteBranch(tip, nil)), "checked out at "+elsewhere)
	isTrue(t, m.localExists())
	git(t, m.clone, "worktree", "remove", "--force", elsewhere)
	git(t, m.clone, "switch", "-q", mergedBranch)
	refusedDeletion(t, second(m.deleteBranch(tip, nil)), "")
	isTrue(t, m.localExists())
}

func TestHostileNamesAndCommitsNeverReachGitAsOptions(t *testing.T) {
	t.Parallel()
	m := newMerged(t)
	tip := m.tip()
	m.removeWorktree()
	refuses := func(remote, branch, tip string, remoteTip *string) {
		t.Helper()
		err := second(m.delete(BranchDeletion{m.clone, remote, branch, tip, remoteTip}))
		isTrue(t, err != nil, remote, branch, tip, remoteTip)
	}
	for _, branch := range []string{"-d", "--delete", "+calin/x", "a:b", "a b", "x\ny", ""} {
		refuses("origin", branch, tip, nil)
	}
	for _, commit := range []string{"--all", "HEAD", "main", "-1", ""} {
		refuses("origin", mergedBranch, commit, nil)
		refuses("origin", mergedBranch, tip, &commit)
	}
	for _, remote := range []string{"-f", "--upload-pack=x", "nope"} {
		refuses(remote, mergedBranch, tip, &tip)
	}
	isTrue(t, m.localExists())
}

func TestCommitsAfterAPullRequestsHeadAreCountedHereAndOnOrigin(t *testing.T) {
	t.Parallel()
	m := newMerged(t)
	head := m.push()
	after := func(head string, want *uint32) {
		t.Helper()
		equal(t, must(CommitsAfter(t.Context(), m.clone, "origin", mergedBranch, head))(t), want, head)
	}
	after(head, new(uint32(0)))
	write(t, m.worktree, "late.txt", "late\n")
	commitAll(t, m.worktree, "late")
	after(head, new(uint32(1)))
	m.pushFromElsewhere()
	git(t, m.clone, "fetch", "-q", "origin")
	after(head, new(uint32(2)))
	after(strings.Repeat("1", 40), nil)
	after("--all", nil)
	after(git(t, m.clone, "rev-parse", "main"), new(uint32(3)))
}

func TestBaseBranchIsMergedOnlyWhenItIsInTheDefaultBranch(t *testing.T) {
	t.Parallel()
	m := newMerged(t)
	m.push()
	in := func(branch string, want bool) {
		t.Helper()
		equal(t, must(InDefault(t.Context(), m.clone, "origin", branch))(t), want, branch)
	}
	in("main", true)
	in(mergedBranch, false)
	m.mergeOnOrigin()
	in(mergedBranch, true)
	in("calin/none", false)
	in("--all", false)
}

func TestOriginAheadOfTheLocalBranchIsSaidAndKeptThere(t *testing.T) {
	t.Parallel()
	m := newMerged(t)
	tip := m.push()
	isTrue(t, !m.state(new("main")).RemoteAhead)
	theirs := m.pushFromElsewhere()
	git(t, m.clone, "fetch", "-q", "origin")
	state := m.state(new("main"))
	isTrue(t, state.RemoteAhead, state)
	equal(t, state.RemoteTip, &theirs)
	m.removeWorktree()
	equal(t, must(m.deleteBranch(tip, &theirs))(t),
		RemoteDeletion{RemoteRefused, "origin has commits this machine does not"})
	isTrue(t, !m.localExists())
	equal(t, git(t, m.origin, "rev-parse", mergedBranch), theirs)
}

func TestBranchThatMovesDuringThePushIsNotDeleted(t *testing.T) {
	t.Parallel()
	m := newMerged(t)
	tip := m.push()
	write(t, m.worktree, "later.txt", "later\n")
	later := commitAll(t, m.worktree, "later")
	m.removeWorktree()
	git(t, m.clone, "update-ref", "refs/heads/"+mergedBranch, tip)
	mkdir(t, m.clone+"/.git/hooks")
	writeExecutable(t, m.clone+"/.git/hooks/pre-push",
		"#!/bin/sh\nexec git update-ref refs/heads/"+mergedBranch+" "+later+"\n")
	refusedDeletion(t, second(m.deleteBranch(tip, &tip)), mergedBranch+" was not deleted")
	equal(t, m.tip(), later)
}

func TestUnknownRemoteOnlyMattersForABranchThatIsThere(t *testing.T) {
	t.Parallel()
	m := newMerged(t)
	tip := m.tip()
	m.removeWorktree()
	refusedDeletion(t, second(m.delete(BranchDeletion{m.clone, "nope", mergedBranch, tip, &tip})), "there is no remote nope")
	isTrue(t, m.localExists())
	equal(t, must(m.delete(BranchDeletion{m.clone, "nope", mergedBranch, tip, nil}))(t), RemoteDeletion{State: RemoteNotAsked})
	isTrue(t, !m.localExists())
}

func TestRemoteMessageIsCutOnlyWhenItReachesTheLimit(t *testing.T) {
	short := strings.Repeat("é", RemoteMessageLimit-1)
	equal(t, remoteMessage(short), short)
	equal(t, remoteMessage(short+"é"), short+"…")
}
