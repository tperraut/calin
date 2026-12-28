package manager

import (
	"os"
	"path/filepath"
	"testing"

	"calin/internal/core"
	"calin/internal/git"
	"calin/internal/proto"
)

func onFeature(t *testing.T) (*fixture, proto.Repo, string) {
	t.Helper()
	f := newFixture(t)
	parent := t.TempDir()
	origin := gitRepo(t, parent, "upstream")
	runGit(t, parent, "clone", "-q", origin, "api")
	clone := filepath.Join(parent, "api")
	runGit(t, clone, "config", "user.name", "Calin Test")
	runGit(t, clone, "config", "user.email", "test@calin.invalid")
	runGit(t, clone, "checkout", "-qb", "feature")
	commitFile(t, clone, "feature.txt", "feature")
	repo, err := f.m.RegisterRepo(f.ctx, proto.RegisterRepoRequest{Path: clone})
	check(t, err)
	return f, repo, origin
}

func (f *fixture) wantBase(attach proto.AttachRepoRequest, tip string) {
	f.t.Helper()
	wanted := request("start", "puppet")
	wanted.Repos = []proto.AttachRepoRequest{attach}
	id := f.create(wanted).Session.ID
	f.agent()
	task := f.get(id).Repos[0]
	equal(f.t, runGit(f.t, task.Path, "rev-parse", "HEAD"), tip)
	equal(f.t, task.BaseRef, &tip)
}

func TestDefaultBranchOverridesCheckoutExceptLive(t *testing.T) {
	f, repo, _ := onFeature(t)
	f.wantBase(attach(repo), runGit(t, repo.Path, "rev-parse", "origin/main"))
	f.wantBase(attachIn(repo, proto.RepoModeLive), runGit(t, repo.Path, "rev-parse", "feature"))
}

func TestDefaultBranchKeepsLocalCommits(t *testing.T) {
	f, repo, _ := onFeature(t)
	runGit(t, repo.Path, "checkout", "-q", "main")
	tip := commitFile(t, repo.Path, "unpushed.txt", "unpushed")
	runGit(t, repo.Path, "checkout", "-q", "feature")
	f.wantBase(attach(repo), tip)
}

func TestNoRemoteStartsFromCheckout(t *testing.T) {
	f := newFixture(t)
	repo := f.register(t.TempDir(), "local")
	runGit(t, repo.Path, "checkout", "-qb", "feature")
	f.wantBase(attach(repo), commitFile(t, repo.Path, "feature.txt", "feature"))
	runGit(t, repo.Path, "checkout", "-q", "--detach")
	f.wantBase(attach(repo), commitFile(t, repo.Path, "detached.txt", "detached"))
}

func TestDivergedCheckoutWithoutDefaultKeepsCommits(t *testing.T) {
	f, repo, _ := onFeature(t)
	runGit(t, repo.Path, "update-ref", "refs/remotes/origin/feature", "HEAD")
	runGit(t, repo.Path, "checkout", "-qB", "feature", "main")
	local := commitFile(t, repo.Path, "local.txt", "local")
	runGit(t, repo.Path, "remote", "set-head", "origin", "--delete")
	f.wantBase(attach(repo), local)
}

func retryAfterDefaultChange(t *testing.T, worktree bool) {
	t.Helper()
	f, repo, _ := onFeature(t)
	runGit(t, repo.Path, "update-ref", "refs/remotes/origin/old", "main")
	runGit(t, repo.Path, "checkout", "-q", "main")
	started := commitFile(t, repo.Path, "newer.txt", "newer")
	runGit(t, repo.Path, "update-ref", "refs/remotes/origin/main", started)
	writeFile(t, repo.Path, ".worktrees", "")
	wanted := request("start", "puppet")
	wanted.Repos = []proto.AttachRepoRequest{attach(repo)}
	session := f.create(wanted).Session
	f.until(session.ID, 0, proto.SessionStatusFailed)
	equal(t, len(f.get(session.ID).Repos), 0)
	check(t, os.Remove(filepath.Join(repo.Path, ".worktrees")))
	branch := git.SessionBranchName(session.Title, session.ID)
	if worktree {
		_, err := git.CreateWorktree(f.ctx, repo.Path, worktreeIn(t, repo, session.Title, session.ID), branch, &started)
		check(t, err)
	} else {
		runGit(t, repo.Path, "branch", branch, started)
	}
	_, err := f.m.SetDefaultBranch(f.ctx, repo.ID, "old")
	check(t, err)
	check(t, f.m.ResumeOn(f.ctx, session.ID, proto.ResumeRequest{Runner: new("puppet")}))
	f.agent()
	task := f.get(session.ID).Repos[0]
	equal(t, runGit(t, task.Path, "rev-parse", "HEAD"), started)
	equal(t, task.BaseRef, &started)
}

func TestRetryKeepsWorktreeStart(t *testing.T) { retryAfterDefaultChange(t, true) }
func TestRetryKeepsBranchStart(t *testing.T)   { retryAfterDefaultChange(t, false) }

func TestRefreshDefaultFollowsRemoteAndChoiceSurvivesRestart(t *testing.T) {
	f, repo, origin := onFeature(t)
	runGit(t, origin, "checkout", "-qb", "next")
	tip := commitFile(t, origin, "next.txt", "next")
	branches, err := f.m.RepoBranches(f.ctx, repo.ID)
	check(t, err)
	equal(t, branches, []string{"main"})
	list, err := f.m.RefreshDefaultBranch(f.ctx, repo.ID)
	check(t, err)
	equal(t, list, f.m.ListRepos())
	equal(t, *list[0].DefaultBranch, "next")
	f.wantBase(attach(repo), tip)
	list, err = f.m.SetDefaultBranch(f.ctx, repo.ID, "main")
	check(t, err)
	equal(t, *list[0].DefaultBranch, "main")
	next := f.restart(options{})
	equal(t, *next.m.ListRepos()[0].DefaultBranch, "main")
	list, err = next.m.RefreshDefaultBranch(next.ctx, repo.ID)
	check(t, err)
	equal(t, *list[0].DefaultBranch, "next")
}

func TestInvalidDefaultBranchAndDryRun(t *testing.T) {
	f, repo, _ := onFeature(t)
	local := f.register(t.TempDir(), "local")
	_, err := f.m.SetDefaultBranch(f.ctx, repo.ID, "feature")
	refusedSaying(t, err, core.Missing, `"feature" on origin`)
	_, err = f.m.RefreshDefaultBranch(f.ctx, local.ID)
	refusedSaying(t, err, core.Conflict, "no remote")
	_, err = f.m.SetDefaultBranch(f.ctx, local.ID, "main")
	refusedSaying(t, err, core.Conflict, "no remote")
	_, err = f.m.RefreshDefaultBranch(f.ctx, "nope")
	refused(t, err, core.Missing, "")
	runGit(t, repo.Path, "remote", "set-url", "origin", "/nonexistent/calin/remote")
	dry := start(t, t.TempDir(), options{dryRun: true})
	api, err := dry.m.RegisterRepo(dry.ctx, proto.RegisterRepoRequest{Path: repo.Path})
	check(t, err)
	list, err := dry.m.RefreshDefaultBranch(dry.ctx, api.ID)
	check(t, err)
	equal(t, *list[0].DefaultBranch, "main")
}
