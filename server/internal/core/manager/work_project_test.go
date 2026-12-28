package manager

import (
	"strings"
	"testing"

	"calin/internal/git"
	"calin/internal/proto"
)

func (gh workGH) project() *fixture {
	f := gh.page("api")
	gh.set("issues-api.json", "["+ghIssue("api", 1)+","+ghIssue("api", 2)+","+ghIssue("api", 3)+"]")
	gh.set("graphql.json", `{"data":{"search":{"nodes":[
 {"number":1,"projectItems":{"nodes":[{"project":{"number":3,"owner":{"login":"acme"},"priorityField":{"options":[{"id":"a","name":"High"},{"id":"b","name":"Low"}]},"statusField":{"options":[{"id":"t1","name":"Todo"},{"id":"t2","name":"In review"}]}},"sprint":{"title":"Sprint 25","startDate":"2026-12-07"},"priority":{"name":"Low","optionId":"b"},"status":{"name":"In review","optionId":"t2"}}]}},
 {"number":2,"projectItems":{"nodes":[{"project":{"number":9,"owner":{"login":"acme"}},"sprint":{"title":"Elsewhere"}}]}},
 {"number":3,"projectItems":{"nodes":[{"project":{"number":3,"owner":{"login":"acme"}},"sprint":null,"priority":{}}]}}
 ]}}}`)
	gh.mine(false, "acme/api")
	f.configure(proto.Settings{GithubProject: new("acme/3")})
	return f
}

func TestProjectColumns(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.project()
	f.configure(proto.Settings{})
	first := f.openIssues(false, false)
	equal(t, len(first.Items), 3)
	equal(t, first.ProjectFields == nil, true)
	equal(t, len(gh.calls("api graphql")), 0)
	f.configure(proto.Settings{GithubProject: new("acme/3")})
	list := f.openIssues(false, false)
	equal(t, len(list.Problems), 0)
	equal(t, *list.ProjectFields, true)
	equal(t, len(list.Items), 3)
	for _, v := range list.Items {
		if v.Issue.Number == 1 {
			equal(t, v.Sprint.Title, "Sprint 25")
			equal(t, v.Priority.Name, "Low")
			equal(t, *v.Priority.Rank, uint32(1))
			equal(t, v.Status.Name, "In review")
			equal(t, *v.Status.Rank, uint32(1))
		} else {
			equal(t, v.Sprint == nil && v.Priority == nil && v.Status == nil, true)
		}
	}
	equal(t, len(gh.calls("api graphql")), 1)
	equal(t, strings.Contains(gh.calls("issue list")[0], "--assignee"), false)
	mine := f.openIssues(true, false)
	equal(t, len(mine.Items), 1)
	equal(t, mine.Items[0].Sprint.Title, "Sprint 25")
	equal(t, strings.Contains(gh.calls("api graphql")[1], "assignee:@me"), true)
	equal(t, len(gh.calls("issue list")), 2)
}

const scopeFailure = "error: your authentication token is missing required scopes [read:project]"
const projectMissing = "gh: Could not resolve to a ProjectV2 with the number 3."

func TestProjectFailures(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.project()
	for _, reason := range []string{scopeFailure, "HTTP 502: Bad Gateway"} {
		gh.set("graphql-fail", reason)
		list := f.openIssues(false, true)
		equal(t, len(list.Items), 3)
		equal(t, len(list.Problems), 0)
		equal(t, list.ProjectFields == nil, true)
		for _, v := range list.Items {
			equal(t, v.Sprint == nil && v.Priority == nil && v.Status == nil, true)
		}
		problem := list.ProjectProblem
		if reason == scopeFailure {
			equal(t, problem.Kind, proto.ProjectProblemKindScope)
			equal(t, *problem.Command, "gh auth refresh -s read:project")
		} else {
			equal(t, problem.Kind, proto.ProjectProblemKindUnreadable)
			equal(t, problem.Command == nil, true)
		}
		equal(t, len(gh.containing("login=")), 0)
	}
	gh.set("scope-fail", scopeFailure)
	mine := f.openIssues(true, false)
	equal(t, mine.ProjectProblem.Kind, proto.ProjectProblemKindScope)
	equal(t, len(mine.Items), 1)
	equal(t, len(gh.containing("assignee:@me")), 2)
}

func TestProjectTitle(t *testing.T) {
	for _, missing := range []bool{false, true} {
		t.Run(map[bool]string{true: "missing", false: "present"}[missing], func(t *testing.T) {
			gh := newWorkGH(t)
			f := gh.project()
			gh.set("graphql.json", `{"data":{"search":{"nodes":[]}}}`)
			if missing {
				gh.set("title-fail", projectMissing)
			}
			for range 2 {
				list := f.openIssues(false, true)
				equal(t, len(list.Items), 3)
				equal(t, len(list.Problems), 0)
				if missing {
					equal(t, list.ProjectFields == nil, true)
					equal(t, list.ProjectProblem.Kind, proto.ProjectProblemKindNotFound)
					equal(t, list.ProjectProblem.Command == nil && strings.Contains(list.ProjectProblem.Message, "acme/3"), true)
				} else {
					equal(t, *list.ProjectFields, true)
					equal(t, list.ProjectProblem == nil, true)
				}
			}
			want := 1
			if missing {
				want = 2
			}
			equal(t, len(gh.containing("login=")), want)
		})
	}
}

func TestShortProjectProblem(t *testing.T) {
	p := projectProblem(git.ProjectRef{Owner: "acme", Number: 1}, "gh: the first sentence. "+strings.Repeat("Déjà vu. ", 40))
	equal(t, p.Kind, proto.ProjectProblemKindUnreadable)
	equal(t, strings.Contains(p.Message, "the first sentence") && len([]rune(p.Message)) < 320 && strings.HasSuffix(p.Message, "…"), true)
}

func (gh workGH) containing(text string) []string {
	var found []string
	for _, line := range gh.calls("api graphql") {
		if strings.Contains(line, text) {
			found = append(found, line)
		}
	}
	return found
}
