package manager

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"calin/internal/core"
	"calin/internal/core/repos"
	"calin/internal/proto"
)

const apiYAML = "repos:\n  # The API.\n  api:\n    setup: \"echo first\"\n  web: {}\n"

func (f *tree) commandRepo() (string, string) {
	f.t.Helper()
	home := gitRepo(f.t, f.t.TempDir(), "home")
	writeFile(f.t, home, repos.HomeFilePath, apiYAML)
	commitAll(f.t, home, "repos")
	f.configure(proto.Settings{HomeRepo: &home})
	repo, err := f.m.repoNamed("api")
	check(f.t, err)
	return filepath.Join(home, repos.HomeFilePath), repo.ID
}

func deliveryText(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	check(t, err)
	return string(data)
}

func apiFrom(t *testing.T, list []proto.Repo) proto.Repo {
	t.Helper()
	for _, repo := range list {
		if repo.Name == "api" {
			return repo
		}
	}
	t.Fatal("missing api")
	return proto.Repo{}
}

func TestEditCommandsPreservesCommentsAndAppliesAtOnce(t *testing.T) {
	f := newTree(t)
	path, id := f.commandRepo()
	saved, err := f.m.SetRepoSettings(f.ctx, id, proto.RepoSettings{Setup: new("bun install"), Checks: &[]string{"bun test", " "}, Clean: new("rm -rf node_modules")})
	check(t, err)
	api := apiFrom(t, saved.Repos)
	equal(t, *api.Setup, "bun install")
	equal(t, api.Checks, []string{"bun test"})
	equal(t, *api.Clean, "rm -rf node_modules")
	equal(t, saved.Status.ReposFileUncommitted, true)
	contains(t, deliveryText(t, path), "  # The API.\n  api:\n")
	cleared, err := f.m.SetRepoSettings(f.ctx, id, proto.RepoSettings{Clean: new(" "), Checks: &[]string{}})
	check(t, err)
	equal(t, *apiFrom(t, cleared.Repos).Setup, "bun install")
	equal(t, len(apiFrom(t, cleared.Repos).Checks), 0)
	equal(t, apiFrom(t, cleared.Repos).Clean, (*string)(nil))
	equal(t, strings.Contains(deliveryText(t, path), "clean"), false)
}

func TestUndeclaredCommandsRefused(t *testing.T) {
	f := newTree(t)
	_, err := f.m.SetRepoSettings(f.ctx, apiFrom(t, f.m.ListRepos()).ID, proto.RepoSettings{})
	refused(t, err, core.Conflict, "api is not declared in the home repo's .calin/repos.yaml, so Calin has no entry to edit: add it there first")
	_, err = f.m.SetRepoSettings(f.ctx, "nope", proto.RepoSettings{})
	refused(t, err, core.Missing, "no repo nope")
}

func TestProposalsForDifferentReposKeepTheSameKey(t *testing.T) {
	f := newTree(t)
	f.commandRepo()
	for _, repo := range []string{"api", "web"} {
		edits := []repos.Edit{{Key: proto.RepoCommandKeySetup, Values: []string{"make deps"}}}
		check(t, f.m.AgentProposeRepoCommands(f.ctx, f.root.ref, repo, edits, "dependencies changed"))
	}
	proposals, err := f.m.RepoProposals()
	check(t, err)
	equal(t, len(proposals), 2)
	equal(t, proposals[0].RepoName, "api")
	equal(t, proposals[1].RepoName, "web")
}

func TestProposeAndDecideRepoCommands(t *testing.T) {
	f := newTree(t)
	path, id := f.commandRepo()
	before := f.head(f.root.id)
	clean := repos.Edit{Key: proto.RepoCommandKeyClean, Values: []string{"rm -rf dist"}}
	check(t, f.m.AgentProposeRepoCommands(f.ctx, f.root.ref, "api", []repos.Edit{clean}, "the build writes dist/"))
	clean.Values = []string{"rm -rf dist .cache"}
	edits := []repos.Edit{clean, {Key: proto.RepoCommandKeySetup, Values: []string{"make deps"}}}
	check(t, f.m.AgentProposeRepoCommands(f.ctx, f.root.ref, "api", edits, " the Makefile changed "))
	equal(t, deliveryText(t, path), apiYAML)
	proposals, err := f.m.RepoProposals()
	check(t, err)
	equal(t, len(proposals), 2)
	for i, p := range proposals {
		equal(t, p.Key, edits[i].Key)
		equal(t, p.Value, edits[i].Values)
		equal(t, p.Reason, "the Makefile changed")
		equal(t, p.SessionID, f.root.id)
		equal(t, p.RepoID, id)
	}
	events := f.log(f.root.id)[before:]
	wantLabels(t, events, "repo_commands_proposed", "repo_commands_proposed")
	equal(t, events[1].AgentID, &f.root.ref.AgentID)
	equal(t, events[1].Body, &proto.EventRepoCommandsProposed{RepoName: "api", Keys: []proto.RepoCommandKey{edits[0].Key, edits[1].Key}, Reason: "the Makefile changed"})
	saved, err := f.m.AcceptRepoProposal(f.ctx, proposals[0].ID)
	check(t, err)
	api := apiFrom(t, saved.Repos)
	equal(t, *api.Clean, "rm -rf dist .cache")
	equal(t, *api.Setup, "echo first")
	check(t, f.m.RejectRepoProposal(proposals[1].ID))
	left, err := f.m.RepoProposals()
	check(t, err)
	equal(t, len(left), 0)
	_, err = f.m.AcceptRepoProposal(f.ctx, proposals[0].ID)
	refused(t, err, core.Missing, "no proposal "+proposals[0].ID+": it was decided or replaced already")
}

func TestUnwritableProposalsRefused(t *testing.T) {
	f := newTree(t)
	edits := []repos.Edit{{Key: proto.RepoCommandKeyClean, Values: []string{"make clean"}}}
	propose := func(name, why string) error { return f.m.AgentProposeRepoCommands(f.ctx, f.root.ref, name, edits, why) }
	refused(t, propose("api", "why"), core.Conflict, "")
	f.commandRepo()
	refused(t, propose("nope", "why"), core.Missing, "")
	refused(t, propose("api", " "), core.Invalid, "")
	edits[0].Values = []string{"a\nb"}
	refused(t, propose("api", "why"), core.Invalid, "")
	edits = nil
	refused(t, propose("api", "why"), core.Invalid, "")
	writeFile(t, f.m.store.Home().SessionDir(f.root.id), "imported.json", "{}")
	edits = []repos.Edit{{Key: proto.RepoCommandKeyClean, Values: []string{"make clean"}}}
	refused(t, propose("api", "why"), core.Conflict, refusedImported)
	equal(t, exists(f.m.store.Home().RepoProposalsPath()), false)
	left, err := f.m.RepoProposals()
	check(t, err)
	equal(t, len(left), 0)
}

// declaredClone is a home repo that declares api, whose clone has the branches main and dev on
// origin, main its default.
func declaredClone(t *testing.T, entry string) (*fixture, string, proto.Repo) {
	t.Helper()
	f, repo, origin := onFeature(t)
	runGit(t, origin, "branch", "dev")
	runGit(t, repo.Path, "fetch", "-q", "origin")
	home := gitRepo(t, t.TempDir(), "home")
	writeFile(t, home, repos.HomeFilePath, "repos:\n  api:\n"+entry)
	commitAll(t, home, "repos")
	_, err := f.m.UpdateSettings(f.ctx, proto.Settings{HomeRepo: &home})
	check(t, err)
	return f, home, apiFrom(t, f.m.ListRepos())
}

func TestSavingBranchesWritesOnceAndMovesTheDefault(t *testing.T) {
	f, home, api := declaredClone(t, "    setup: make\n")
	equal(t, api.DeclaredDefaultBranch, (*string)(nil))
	equal(t, *api.DefaultBranch, "main")
	saved, err := f.m.SetRepoSettings(f.ctx, api.ID, proto.RepoSettings{DefaultBranch: new("dev"), DevBranch: new("dev"), ProdBranch: new("main"), Setup: new("make all")})
	check(t, err)
	api = apiFrom(t, saved.Repos)
	equal(t, *api.DefaultBranch, "dev")
	equal(t, *api.DeclaredDefaultBranch, "dev")
	equal(t, *api.DevBranch, "dev")
	equal(t, *api.ProdBranch, "main")
	equal(t, *api.Setup, "make all")
	equal(t, runGit(t, api.Path, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"), "origin/dev")
	equal(t, deliveryText(t, filepath.Join(home, repos.HomeFilePath)), "repos:\n  api:\n    setup: \"make all\"\n    default_branch: dev\n    dev_branch: dev\n    prod_branch: main\n")
	f.wantBase(attach(api), runGit(t, api.Path, "rev-parse", "origin/dev"))
}

func TestABranchOriginLacksIsRefusedAndNothingIsWritten(t *testing.T) {
	f, home, api := declaredClone(t, "    setup: make\n")
	path := filepath.Join(home, repos.HomeFilePath)
	before := deliveryText(t, path)
	_, err := f.m.SetRepoSettings(f.ctx, api.ID, proto.RepoSettings{ProdBranch: new("live"), Setup: new("other")})
	refusedSaying(t, err, core.Missing, `"live" on origin`)
	_, err = f.m.SetRepoSettings(f.ctx, api.ID, proto.RepoSettings{DevBranch: new("a b")})
	refused(t, err, core.Invalid, `"a b" is not a valid branch name`)
	equal(t, deliveryText(t, path), before)
}

func TestADeclaredDefaultIsChangedInReposYAMLOnly(t *testing.T) {
	f, _, api := declaredClone(t, "    default_branch: dev\n")
	equal(t, *api.DefaultBranch, "dev")
	_, err := f.m.SetDefaultBranch(f.ctx, api.ID, "main")
	refusedSaying(t, err, core.Conflict, "repos.yaml")
	_, err = f.m.RefreshDefaultBranch(f.ctx, api.ID)
	refusedSaying(t, err, core.Conflict, "repos.yaml")
	saved, err := f.m.SetRepoSettings(f.ctx, api.ID, proto.RepoSettings{DefaultBranch: new(""), ProdBranch: new("main")})
	check(t, err)
	equal(t, *apiFrom(t, saved.Repos).DefaultBranch, "dev")
	_, err = f.m.RefreshDefaultBranch(f.ctx, api.ID)
	check(t, err)
	equal(t, *apiFrom(t, f.m.ListRepos()).DefaultBranch, "main")
}

func TestAcceptingAProposalKeepsTheBranches(t *testing.T) {
	f, home, api := declaredClone(t, "    prod_branch: main\n")
	_, err := f.m.writeEntry(f.ctx, api.ID, []repos.Edit{{Key: proto.RepoCommandKeySetup, Values: []string{"make"}}}, repos.Branches{})
	check(t, err)
	equal(t, deliveryText(t, filepath.Join(home, repos.HomeFilePath)), "repos:\n  api:\n    prod_branch: main\n    setup: make\n")
}

func TestAnAgentIsToldTheBranchesOfItsRepos(t *testing.T) {
	f, _, api := declaredClone(t, "    default_branch: dev\n    prod_branch: main\n")
	wanted := request("start", "puppet")
	wanted.Repos = []proto.AttachRepoRequest{attach(api)}
	f.create(wanted)
	agent := f.agent()
	wantIn(t, *agent.params.SystemPrompt, "- api (write, primary) at "+agent.params.Cwd+" (pull requests target `dev`; production `main`)\n")
}

func TestRegisteringACloneAppliesItsDeclaredDefault(t *testing.T) {
	f, home, _ := declaredClone(t, "    default_branch: dev\n  web:\n    default_branch: dev\n")
	parent := filepath.Dir(home)
	origin := gitRepo(t, parent, "upstream")
	runGit(t, origin, "branch", "dev")
	runGit(t, parent, "clone", "-q", origin, "web")
	clone := filepath.Join(parent, "web")
	web, err := f.m.RegisterRepo(f.ctx, proto.RegisterRepoRequest{Path: clone})
	check(t, err)
	equal(t, *web.DefaultBranch, "dev")
	equal(t, runGit(t, clone, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"), "origin/dev")
}

func TestASaveKeepsWhatChangedInTheFileMeanwhile(t *testing.T) {
	f, home, api := declaredClone(t, "    setup: make\n")
	pulled := "repos:\n  api:\n    setup: make\n    prod_branch: main\n    checks: [make test]\n"
	writeFile(t, home, repos.HomeFilePath, pulled)
	_, err := f.m.SetRepoSettings(f.ctx, api.ID, proto.RepoSettings{Setup: new("make all")})
	check(t, err)
	equal(t, deliveryText(t, filepath.Join(home, repos.HomeFilePath)), strings.Replace(pulled, "setup: make\n", "setup: \"make all\"\n", 1))
}
