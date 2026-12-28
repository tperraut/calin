package git

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"calin/internal/proto"
)

var acmeProject = ProjectRef{Owner: "acme", Number: 3}

func nodes(all ...any) object { return object{"nodes": append([]any{}, all...)} }

func mineNode(number int, repository string, items any) object {
	return object{
		"number":       number,
		"title":        fmt.Sprintf("Issue %d", number),
		"state":        "OPEN",
		"stateReason":  nil,
		"url":          fmt.Sprintf("https://github.com/%s/issues/%d", repository, number),
		"createdAt":    "2026-11-19T08:30:00Z",
		"updatedAt":    "2026-11-20T08:30:00Z",
		"author":       object{"login": "octocat"},
		"labels":       nodes(object{"name": "bug"}),
		"assignees":    nodes(object{"login": "hubot"}),
		"repository":   object{"nameWithOwner": repository},
		"projectItems": items,
	}
}

// inProject is a project item in "Sprint 25" with a priority, among options.
func inProject(priority any, options ...any) object {
	return nodes(object{
		"project": object{
			"number": 3, "owner": object{"login": "acme"},
			"priorityField": object{"options": append([]any{}, options...)},
			"statusField":   object{"options": []any{object{"id": "t", "name": "Todo"}}},
		},
		"sprint":   object{"title": "Sprint 25", "startDate": "2026-12-07"},
		"priority": priority,
		"status":   nil,
	})
}

func (f fakeGitHub) answerMine(more bool, found ...any) {
	f.t.Helper()
	f.answer("api-graphql", object{"data": object{"search": with(nodes(found...), object{"pageInfo": object{"hasNextPage": more}})}})
}

func (f fakeGitHub) queryText() string {
	args := f.args("api-graphql")
	at := slices.IndexFunc(args, func(arg string) bool { return strings.HasPrefix(arg, "query=") })
	return args[at]
}

func TestTheIssuesOfEveryRepoComeInOneCallWithTheirProjectFields(t *testing.T) {
	t.Parallel()
	f := newFakeGitHub(t)
	high := inProject(object{"name": "High", "optionId": "a"}, object{"id": "a", "name": "High"})
	f.answerMine(false, mineNode(1, "acme/api", high), mineNode(2, "acme/web", nodes()), object{}, nil)
	mine := must(f.MyIssues(t.Context(), proto.IssueStateOpen, &acmeProject))(t)
	// A node that is no issue is dropped; the second issue is not in the project.
	issue := proto.Issue{
		Number: 1, Title: "Issue 1", State: proto.IssueStateOpen, Labels: []string{"bug"}, Author: new("octocat"),
		CreatedAt: new(int64(1_795_077_000_000)), Assignees: &[]string{"hubot"}, UpdatedAt: 1_795_163_400_000,
		URL: "https://github.com/acme/api/issues/1",
	}
	other := issue
	other.Number, other.Title, other.URL = 2, "Issue 2", "https://github.com/acme/web/issues/2"
	equal(t, mine, Mine{Complete: true, Issues: []MineIssue{
		{"acme/api", issue, &ProjectFields{
			Sprint:   &proto.IssueSprint{Title: "Sprint 25", StartDate: "2026-12-07"},
			Priority: &proto.IssueChoice{Name: "High", Rank: new(uint32(0))},
		}},
		{"acme/web", other, nil},
	}})
	// One call: the search for the viewer's open issues, with the project fields in its query.
	equal(t, f.log(), []string{"api-graphql"})
	isTrue(t, slices.Contains(f.args("api-graphql"),
		"q=is:issue is:open assignee:@me archived:false sort:created-desc"), f.args("api-graphql"))
	contains(t, f.queryText(), "projectItems")
	contains(t, f.queryText(), "repository{nameWithOwner}")
}

func TestWithoutAProjectTheQueryLeavesTheFieldsOut(t *testing.T) {
	t.Parallel()
	f := newFakeGitHub(t)
	f.answerMine(false, mineNode(1, "acme/api", nil))
	mine := must(f.MyIssues(t.Context(), proto.IssueStateClosed, nil))(t)
	isTrue(t, mine.Issues[0].Fields == nil)
	contains(t, strings.Join(f.args("api-graphql"), " "), "is:closed assignee:@me")
	isTrue(t, !strings.Contains(f.queryText(), "projectItems"))
}

func TestMoreThanOnePageIsNotComplete(t *testing.T) {
	t.Parallel()
	f := newFakeGitHub(t)
	f.answerMine(true, mineNode(1, "acme/api", nil))
	isTrue(t, !must(f.MyIssues(t.Context(), proto.IssueStateOpen, nil))(t).Complete)
}

func TestTokenWithoutTheScopeIsAConflictTheCallerCanRetryWithoutTheProject(t *testing.T) {
	t.Parallel()
	f := newFakeGitHub(t)
	f.failWith("api-graphql",
		"error: your authentication token has not been granted the required scopes [read:project]")
	err := second(f.MyIssues(t.Context(), proto.IssueStateOpen, &acmeProject))
	contains(t, fails[*ConflictError](t, err).Why, MissingScope)
}

func TestTheIssueLevelPriorityReachesTheIssuesOfTheViewer(t *testing.T) {
	t.Parallel()
	f := newFakeGitHub(t)
	issue := mineNode(1, "acme/api", inProject(nil))
	issue["issueFieldValues"] = nodes(object{
		"name": "Urgent", "color": "PINK", "optionId": "i1",
		"field": object{"name": "Priority", "options": []any{
			object{"id": "i1", "name": "Urgent", "color": "PINK"}, object{"id": "i2", "name": "Low"},
		}},
	})
	f.answerMine(false, issue)
	mine := must(f.MyIssues(t.Context(), proto.IssueStateOpen, &acmeProject))(t)
	equal(t, mine.Issues[0].Fields.Priority,
		&proto.IssueChoice{Name: "Urgent", Rank: new(uint32(0)), Color: new(proto.ChoiceColorPink)})
	contains(t, f.queryText(), "issueFieldValues")
}

func rawMyPullOf(url, branch string, fromFork bool) object {
	return object{
		"title":             "Add the tool",
		"url":               url,
		"createdAt":         "2026-12-26T13:57:08Z",
		"headRefName":       branch,
		"isCrossRepository": fromFork,
	}
}

func rawMyPullsOf(pulls ...any) object {
	return object{"data": object{"viewer": object{"pullRequests": nodes(pulls...)}}}
}

func TestTheViewersNewestPullRequestsComeInOneCall(t *testing.T) {
	t.Parallel()
	f := newFakeGitHub(t)
	f.answer("api-graphql", rawMyPullsOf(
		rawMyPullOf("https://github.com/Acme/Home/pull/35", "tp-tool", false),
		rawMyPullOf("https://github.com/other/lib/pull/2", "main", true),
	))
	mine := must(f.MyPullRequests(t.Context()))(t)
	equal(t, len(mine), 2)
	equal(t, mine[0], MyPullRequest{
		Repository: "acme/home",
		Number:     35,
		URL:        "https://github.com/Acme/Home/pull/35",
		Title:      "Add the tool",
		Branch:     "tp-tool",
		CreatedAt:  1_798_293_428_000,
	})
	isTrue(t, mine[1].FromFork)
	equal(t, f.log(), []string{"api-graphql"})
	contains(t, f.queryText(), "viewer{pullRequests(")
	contains(t, f.queryText(), "CREATED_AT")
}

func TestPullRequestGitHubHidesDoesNotHideTheOthers(t *testing.T) {
	t.Parallel()
	f := newFakeGitHub(t)
	shown := rawMyPullOf("https://github.com/acme/home/pull/35", "tp-tool", false)
	f.answer("api-graphql", with(rawMyPullsOf(nil, shown), object{"errors": []any{object{"type": "FORBIDDEN"}}}))
	f.failWith("api-graphql", "gh: Resource protected by SAML")
	equal(t, len(must(f.MyPullRequests(t.Context()))(t)), 1)

	f.set("out-api-graphql", "")
	f.failWith("api-graphql", "gh: API rate limit exceeded")
	contains(t, fails[*CommandError](t, second(f.MyPullRequests(t.Context()))).Stderr, "rate limit")
	f.set("code-api-graphql", "0")
	contains(t, fails[*CommandError](t, second(f.MyPullRequests(t.Context()))).Stderr, "not what was asked")
}
