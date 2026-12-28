package git

import (
	"strings"
	"testing"

	"calin/internal/proto"
)

func TestProjectIsNamedByOwnerAndNumberOrByItsURL(t *testing.T) {
	for _, name := range []string{
		"acme/3",
		"https://github.com/orgs/acme/projects/3/",
		"https://github.com/users/acme/projects/3",
	} {
		project, ok := ParseProjectRef(name)
		isTrue(t, ok && project == acmeProject, name, project)
	}
	for _, bad := range []string{
		"", "acme", "acme/0", "acme/x", "-x/3", "a b/3", "https://github.com/acme/3/x",
		"https://github.com/teams/acme/projects/3",
	} {
		_, ok := ParseProjectRef(bad)
		isTrue(t, !ok, bad)
	}
}

func (f fakeGitHub) answerBoard(fields, items []any) {
	f.t.Helper()
	f.answer("project-view", object{"id": "PVT_1", "number": 3, "title": "Roadmap",
		"url": "https://github.com/orgs/acme/projects/3"})
	f.answer("project-field-list", object{"fields": fields, "totalCount": len(fields)})
	f.answer("project-item-list", object{"items": items, "totalCount": len(items)})
}

func TestTheBoardIsReadWithItsStatusOptionsAndItems(t *testing.T) {
	t.Parallel()
	f := newFakeGitHub(t)
	f.answerBoard([]any{
		object{"id": "PVTF_t", "name": "Title", "type": "ProjectV2Field"},
		object{"id": "PVTSSF_s", "name": "Status", "type": "ProjectV2SingleSelectField", "options": []any{
			object{"id": "o1", "name": "Todo"}, object{"id": "o2", "name": "In review"}, object{"id": "o3", "name": "Done"},
		}},
	}, []any{
		object{"id": "PVTI_1", "title": "Login fails", "status": "In review", "content": object{
			"type": "Issue", "number": 12, "repository": "acme/api", "title": "Login fails",
			"url": "https://github.com/acme/api/issues/12",
		}},
		object{"id": "PVTI_2", "title": "A note", "content": object{"type": "DraftIssue", "title": "A note"}},
	})
	equal(t, must(f.Project(t.Context(), acmeProject))(t), ProjectRead{
		ID:          "PVT_1",
		Title:       "Roadmap",
		URL:         "https://github.com/orgs/acme/projects/3",
		StatusField: new("PVTSSF_s"),
		Statuses:    []proto.ProjectStatus{{ID: "o1", Name: "Todo"}, {ID: "o2", Name: "In review"}, {ID: "o3", Name: "Done"}},
		Items: []proto.ProjectItem{
			{
				ID: "PVTI_1", Title: "Login fails", StatusID: new("o2"), Kind: new(proto.WorkKindIssue),
				Repository: new("acme/api"), Number: new(uint32(12)), URL: new("https://github.com/acme/api/issues/12"),
				Sessions: []proto.LinkedSession{},
			},
			{ID: "PVTI_2", Title: "A note", Sessions: []proto.LinkedSession{}},
		},
	})
	// Each argument checked against `gh project <command> --help` of gh 2.97.0.
	equal(t, f.args("project-view"), []string{"project", "view", "3", "--owner=acme", "--format=json"})
	equal(t, f.args("project-field-list"), []string{"project", "field-list", "3", "--owner=acme", "--format=json"})
	equal(t, f.args("project-item-list"),
		[]string{"project", "item-list", "3", "--owner=acme", "--limit=200", "--format=json"})
	equal(t, f.log(), []string{"project-view", "project-field-list", "project-item-list"})
}

func TestMovingAndAddingAreOneCommandEach(t *testing.T) {
	t.Parallel()
	f := newFakeGitHub(t)
	check(t, f.MoveItem(t.Context(), "PVT_1", "PVTSSF_s", "PVTI_1", "o3"))
	equal(t, f.args("project-item-edit"), []string{
		"project", "item-edit", "--id=PVTI_1", "--project-id=PVT_1", "--field-id=PVTSSF_s",
		"--single-select-option-id=o3",
	})
	check(t, f.AddItem(t.Context(), acmeProject, "https://github.com/acme/api/issues/12"))
	equal(t, f.args("project-item-add"), []string{
		"project", "item-add", "3", "--owner=acme", "--url=https://github.com/acme/api/issues/12", "--format=json",
	})
}

func TestTokenWithoutTheProjectScopeSaysWhichCommandAddsIt(t *testing.T) {
	t.Parallel()
	f := newFakeGitHub(t)
	// What gh 2.97.0 printed for `gh project list` on a token without the scope, 2026-11-29.
	f.failWith("project-view", "error: your authentication token is missing required scopes [read:project]\n"+
		"To request it, run:  gh auth refresh -s read:project")
	reason := fails[*ConflictError](t, second(f.Project(t.Context(), acmeProject))).Why
	// Reading needs the read scope only; changing a project needs the write scope.
	equal(t, reason, "the GitHub token lacks the scope for GitHub projects: "+
		"run `gh auth refresh -s read:project` on the server's machine")
	command, ok := ScopeCommandIn(reason)
	isTrue(t, ok && command == readScopeCommand, command)

	f.failWith("project-item-edit", "error: your authentication token is missing required scopes [project]")
	command, ok = ScopeCommandIn(fails[*ConflictError](t, f.MoveItem(t.Context(), "P", "F", "I", "O")).Why)
	isTrue(t, ok && command == ScopeCommand, command)
	_, ok = ScopeCommandIn("something else")
	isTrue(t, !ok)
}

func TestTheTitleOfAProjectIsAskedAsAnOrganizationThenAsAUser(t *testing.T) {
	t.Parallel()
	f := newFakeGitHub(t)
	titled := func(kind, title string) object {
		return object{"data": object{kind: object{"projectV2": object{"title": title}}}}
	}
	f.answer("api-graphql", titled("organization", "SPRINTS"))
	equal(t, must(f.ProjectTitle(t.Context(), acmeProject))(t), "SPRINTS")
	args := f.args("api-graphql")
	contains(t, args[3], "organization(login:$login)")
	equal(t, args[4:], []string{"-f", "login=acme", "-F", "number=3"})
	equal(t, f.log(), []string{"api-graphql"})

	// A user's project is read from the `user` key.
	f = newFakeGitHub(t)
	f.answer("api-graphql", titled("user", "Mine"))
	equal(t, must(f.ProjectTitle(t.Context(), acmeProject))(t), "Mine")

	// An owner or a project that answers `null` is no project: both kinds are tried.
	f = newFakeGitHub(t)
	f.answer("api-graphql", object{"data": object{"organization": nil}})
	equal(t, fails[*ConflictError](t, second(f.ProjectTitle(t.Context(), acmeProject))).Why,
		"Could not resolve to a project acme/3")
	equal(t, f.log(), []string{"api-graphql", "api-graphql"})
	contains(t, strings.Join(f.args("api-graphql"), " "), "{user(login:$login)")
}

func TestProjectThatIsNowhereIsAConflictWithGitHubsWords(t *testing.T) {
	t.Parallel()
	f := newFakeGitHub(t)
	const said = "gh: Could not resolve to a ProjectV2 with the number 3."
	f.failWith("api-graphql", said)
	equal(t, fails[*ConflictError](t, second(f.ProjectTitle(t.Context(), acmeProject))).Why, said)
	// Both owner kinds were tried.
	equal(t, f.log(), []string{"api-graphql", "api-graphql"})

	// Another failure stops at the first call.
	f = newFakeGitHub(t)
	f.failWith("api-graphql", "gh: HTTP 502")
	fails[*CommandError](t, second(f.ProjectTitle(t.Context(), acmeProject)))
	equal(t, f.log(), []string{"api-graphql"})
}

func TestProjectOneIsAProjectAndTheStatusFieldIsTheOneNamedSoWithOptions(t *testing.T) {
	t.Parallel()
	project, ok := ParseProjectRef("acme/1")
	isTrue(t, ok && project.Number == 1)
	f := newFakeGitHub(t)
	// Another single-select field comes first; a "Status" without options is not it.
	f.answerBoard([]any{
		object{"id": "PVTSSF_p", "name": "Priority", "options": []any{object{"id": "p1", "name": "High"}}},
		object{"id": "PVTF_s", "name": "Status"},
		object{"id": "PVTSSF_s", "name": "Status", "options": []any{object{"id": "o1", "name": "Todo"}}},
	}, []any{})
	read := must(f.Project(t.Context(), acmeProject))(t)
	equal(t, *read.StatusField, "PVTSSF_s")
	equal(t, len(read.Statuses), 1)

	// A failure names the command it was.
	f.failWith("project-view", "HTTP 502")
	equal(t, *fails[*CommandError](t, second(f.Project(t.Context(), acmeProject))),
		CommandError{f.bin + "/gh project view", "HTTP 502"})
}
