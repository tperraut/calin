package git

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"

	"calin/internal/proto"
)

// change is an operation that must run to its end once it began. slow is the git command, or the
// `gh` one, during which its caller gives up.
type change struct {
	name string
	slow string
	run  func(ctx context.Context) error
	made func() bool
}

// slowGit puts a git in front of the real one that logs each call, and takes a while over the
// command named in the file `slow`.
func slowGit(t *testing.T) (dir string) {
	t.Helper()
	real := must(exec.LookPath("git"))(t)
	dir = newSandbox(t).root
	writeExecutable(t, dir+"/git", `#!/bin/sh
echo "$*" >> '`+dir+`/calls'
slow=$(cat '`+dir+`/slow' 2>/dev/null)
case " $* " in *" ${slow:-none} "*) touch '`+dir+`/started'; sleep 0.2 ;; esac
exec '`+real+`' "$@"
`)
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	return dir
}

func givenUpOnce(t *testing.T, file string) context.Context {
	t.Helper()
	return firstOf(cancelOnce(t, hanging{pidFile: file}))
}

func firstOf(ctx context.Context, _ context.CancelFunc) context.Context { return ctx }

func gitChanges(t *testing.T) []change {
	t.Helper()
	d := newDelivery(t)
	write(t, d.worktree, "a.txt", "a\n")
	fetched := newDelivery(t)
	git(t, fetched.remote, "branch", "topic", "main")
	pushed := newDelivery(t)
	pushed.commit("a.txt")
	m := newMerged(t)
	tip := m.push()
	m.removeWorktree()
	refreshed := newCloned(t)
	refreshed.moveDefault("next")
	set := newCloned(t)
	git(t, set.clone, "push", "-q", "origin", "main:dev")
	h := newHomes(t)
	h.commitLocally("local.txt", "l\n")
	h.publish("remote.txt", "r\n")
	write(t, h.home, "README.md", "my work\n")
	s := newSandbox(t)
	clone, plain := s.repo("clone"), s.dir("plain")
	removed, built, cleaned := s.repo("removed"), s.repo("built"), s.repo("cleaned")
	must(CreateWorktree(t.Context(), removed, s.path("gone"), "calin/x", nil))(t)
	write(t, s.path("gone"), "work.txt", "w")
	write(t, built, ".git/info/exclude", "dist/\ntarget/\n")
	write(t, built, "dist/a", "x")
	write(t, built, "target/a", "x")
	return []change{
		{"CommitAll", "add",
			func(ctx context.Context) error { return second(CommitAll(ctx, d.worktree, "work", ampleLimit)) },
			func() bool { return git(t, d.worktree, "log", "-1", "--format=%s") == "work" }},
		{"CommitFile", "commit", func(ctx context.Context) error {
			write(t, d.worktree, "b.txt", "b\n")
			return second(CommitFile(ctx, d.worktree, "b.txt", "one file", ampleLimit))
		}, func() bool { return git(t, d.worktree, "log", "-1", "--format=%s") == "one file" }},
		{"PushBranch", "push",
			func(ctx context.Context) error {
				return PushBranch(ctx, pushed.worktree, "origin", deliveredBranch, ampleLimit)
			},
			func() bool { return pushed.remoteTip(deliveredBranch) != "" }},
		{"FetchBranch", "fetch",
			func(ctx context.Context) error {
				return FetchBranch(ctx, fetched.clone, "origin", "topic", ampleLimit)
			},
			func() bool { return branchExists(fetched.clone, "topic") }},
		{"DeleteSessionBranch", "push", func(ctx context.Context) error {
			done, err := DeleteSessionBranch(ctx, BranchDeletion{m.clone, "origin", mergedBranch, tip, &tip}, ampleLimit)
			isTrue(t, err != nil || done.State == RemoteDeleted, done)
			return err
		}, func() bool { return !m.localExists() && !m.remoteExists() }},
		{"RefreshDefaultBranch", "fetch",
			func(ctx context.Context) error {
				return second(RefreshDefaultBranch(ctx, refreshed.clone, "origin", ampleLimit))
			},
			func() bool { return refreshed.current() == "next" }},
		{"SetDefaultBranch", "remote set-head",
			func(ctx context.Context) error { return SetDefaultBranch(ctx, set.clone, "origin", "dev") },
			func() bool { return set.current() == "dev" }},
		{"PullHome", "pull", func(ctx context.Context) error {
			if end := PullHome(ctx, h.home, ampleLimit); end.Kind != Pulled {
				return &IOError{end.Message, context.Canceled}
			}
			return nil
		}, func() bool {
			return exists(h.home, "remote.txt") && read(t, h.home, "README.md") == "my work\n" && h.stashes() == ""
		}},
		{"CreateWorktree", "worktree add",
			func(ctx context.Context) error {
				return second(CreateWorktree(ctx, clone, s.path("made"), "calin/made", nil))
			},
			func() bool { return exists(s.path("made/README.md")) }},
		{"RemoveWorktree", "worktree remove",
			func(ctx context.Context) error { return RemoveWorktree(ctx, removed, s.path("gone")) },
			func() bool {
				return !exists(s.path("gone")) && len(must(listWorktrees(t.Context(), removed))(t)) == 1
			}},
		{"CloneRepo", "clone",
			func(ctx context.Context) error { return second(CloneRepo(ctx, clone, s.path("cloned"))) },
			func() bool { return exists(s.path("cloned/README.md")) }},
		{"InitRepository", "init",
			func(ctx context.Context) error { return InitRepository(ctx, plain) },
			func() bool { return exists(plain, ".git/HEAD") }},
		{"PrepareWorktreesDir", "rev-parse",
			func(ctx context.Context) error { return PrepareWorktreesDir(ctx, clone) },
			func() bool { return must(tryGit(clone, "check-ignore", ".worktrees/x"))(t) != "" }},
		{"FreeBuildFolders", "ls-files",
			func(ctx context.Context) error { return second(FreeBuildFolders(ctx, built)) },
			func() bool { return !exists(built, "dist") && !exists(built, "target") }},
		{"RunClean", "status",
			func(ctx context.Context) error { return second(RunClean(ctx, cleaned, "rm README.md", ampleLimit)) },
			func() bool { return !exists(cleaned, "README.md") }},
	}
}

func TestGitOperationRunsToItsEndWhenItsCallerGivesUp(t *testing.T) {
	changes := gitChanges(t)
	dir := slowGit(t)
	for _, change := range changes {
		write(t, dir, "slow", change.slow)
		_ = os.Remove(dir + "/started")
		if err := change.run(givenUpOnce(t, dir+"/started")); err != nil {
			t.Errorf("%s: %v", change.name, err)
		}
		isTrue(t, exists(dir, "started"), change.name, "never ran", change.slow)
		isTrue(t, change.made(), change.name, "was left halfway")
	}
}

func TestGitOperationOfACallerThatGaveUpStartsNothing(t *testing.T) {
	changes := gitChanges(t)
	dir := slowGit(t)
	for _, change := range changes {
		err := change.run(cancelled(t))
		isTrue(t, errors.Is(err, context.Canceled), change.name, err)
		isTrue(t, !exists(dir, "calls"), change.name, "ran git")
		_ = os.Remove(dir + "/calls")
	}
}

func gitHubChanges(f fakeGitHub) []change {
	body := NewPullRequest{Base: "main", Head: "fix", Title: "Fix"}
	return []change{
		{"Comment", "issue-comment", func(ctx context.Context) error { return f.Comment(ctx, f.work, false, 1, "hi") }, nil},
		{"MarkReady", "pr-ready", func(ctx context.Context) error { return f.MarkReady(ctx, f.work, 1) }, nil},
		{"RequestReview", "pr-edit", func(ctx context.Context) error { return f.RequestReview(ctx, f.work, 1, "a") }, nil},
		{"SetIssueState", "issue-close", func(ctx context.Context) error {
			return f.SetIssueState(ctx, f.work, 1, proto.IssueStateClosed)
		}, nil},
		{"RerunFailed", "run-rerun", func(ctx context.Context) error { return f.RerunFailed(ctx, f.work, 1) }, nil},
		{"Merge", "pr-merge", func(ctx context.Context) error {
			return f.Merge(ctx, f.work, 1, proto.MergeMethodSquash, "abc")
		}, nil},
		{"CreatePullRequest", "pr-create", func(ctx context.Context) error {
			return second(f.CreatePullRequest(ctx, f.work, body))
		}, nil},
		{"EditBody", "pr-edit", func(ctx context.Context) error { return f.EditBody(ctx, f.work, 1, "body") }, nil},
		{"MoveItem", "project-item-edit", func(ctx context.Context) error { return f.MoveItem(ctx, "p", "f", "i", "o") }, nil},
		{"AddItem", "project-item-add", func(ctx context.Context) error { return f.AddItem(ctx, acmeProject, "u") }, nil},
	}
}

func TestGitHubOperationRunsToItsEndWhenItsCallerGivesUp(t *testing.T) {
	t.Parallel()
	f := newFakeClone(t)
	f.set("out-pr-create", "https://github.com/acme/api/pull/12\n")
	f.answer("pr-view", aPullRequest(nil))
	for _, change := range gitHubChanges(f) {
		_ = os.Remove(f.bin + "/env-" + change.slow)
		f.set("sleep-"+change.slow, "0.2")
		if err := change.run(givenUpOnce(t, f.bin+"/env-"+change.slow)); err != nil {
			t.Errorf("%s: %v", change.name, err)
		}
	}
}

func TestGitHubOperationOfACallerThatGaveUpStartsNothing(t *testing.T) {
	t.Parallel()
	f := newFakeClone(t)
	for _, change := range gitHubChanges(f) {
		err := change.run(cancelled(t))
		isTrue(t, errors.Is(err, context.Canceled), change.name, err)
	}
	equal(t, len(f.log()), 0)
}

func TestReadOnlyCommandStopsWithItsCaller(t *testing.T) {
	repo := newSandbox(t).repo("repo")
	dir := slowGit(t)
	write(t, dir, "slow", "rev-parse")
	started := time.Now()
	_, err := HeadCommit(givenUpOnce(t, dir+"/started"), repo)
	isTrue(t, errors.Is(err, context.Canceled), err, time.Since(started))
}
