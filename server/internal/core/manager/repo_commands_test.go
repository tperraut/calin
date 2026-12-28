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
	saved, err := f.m.SetRepoCommands(f.ctx, id, proto.RepoCommands{Setup: new("bun install"), Checks: []string{"bun test", " "}, Clean: new("rm -rf node_modules")})
	check(t, err)
	api := apiFrom(t, saved.Repos)
	equal(t, *api.Setup, "bun install")
	equal(t, api.Checks, []string{"bun test"})
	equal(t, *api.Clean, "rm -rf node_modules")
	equal(t, saved.Status.ReposFileUncommitted, true)
	contains(t, deliveryText(t, path), "  # The API.\n  api:\n")
	cleared, err := f.m.SetRepoCommands(f.ctx, id, proto.RepoCommands{Setup: new("bun install")})
	check(t, err)
	equal(t, apiFrom(t, cleared.Repos).Clean, (*string)(nil))
	equal(t, strings.Contains(deliveryText(t, path), "clean"), false)
}

func TestUndeclaredCommandsRefused(t *testing.T) {
	f := newTree(t)
	_, err := f.m.SetRepoCommands(f.ctx, apiFrom(t, f.m.ListRepos()).ID, proto.RepoCommands{})
	refused(t, err, core.Conflict, "api is not declared in the home repo's .calin/repos.yaml, so it has no commands to set: add it there first")
	_, err = f.m.SetRepoCommands(f.ctx, "nope", proto.RepoCommands{})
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
