package git

import (
	"fmt"
	"testing"

	"calin/internal/proto"
)

var openIssues = IssueQuery{State: proto.IssueStateOpen, Limit: 50}

func rawIssueWith(overrides object) object {
	return with(object{
		"number":       12,
		"title":        "Login fails on mobile",
		"state":        "OPEN",
		"labels":       []any{object{"id": "L1", "name": "bug", "color": "d73a4a", "description": ""}},
		"author":       object{"id": "U1", "is_bot": false, "login": "octocat", "name": "Mona"},
		"assignees":    []any{object{"id": "U2", "login": "hubot"}},
		"createdAt":    "2026-11-19T08:30:00Z",
		"updatedAt":    "2026-11-20T08:30:00Z",
		"url":          "https://github.com/acme/api/issues/12",
		"body":         "Steps:\n1. open\n2. tap",
		"somethingNew": true,
	}, overrides)
}

func TestIssuesAreListedWithGhAndMappedFieldByField(t *testing.T) {
	t.Parallel()
	f := newFakeClone(t)
	f.answer("issue-list", []any{
		rawIssueWith(object{"number": 3, "labels": []any{}, "author": nil, "body": nil,
			"url": "https://github.com/acme/api/issues/3"}),
		rawIssueWith(nil),
	})
	issues := must(f.ListIssues(t.Context(), f.work, openIssues))(t)
	equal(t, issues, []proto.IssueDetail{
		{
			Issue: proto.Issue{
				Number:    12,
				Title:     "Login fails on mobile",
				State:     proto.IssueStateOpen,
				Labels:    []string{"bug"},
				Author:    new("octocat"),
				CreatedAt: new(int64(1_795_077_000_000)),
				Assignees: &[]string{"hubot"},
				UpdatedAt: 1_795_163_400_000,
				URL:       "https://github.com/acme/api/issues/12",
			},
			Body:     "Steps:\n1. open\n2. tap",
			Comments: []proto.WorkComment{},
		},
		{
			Issue: proto.Issue{
				Number:    3,
				Title:     "Login fails on mobile",
				State:     proto.IssueStateOpen,
				Labels:    []string{},
				CreatedAt: new(int64(1_795_077_000_000)),
				Assignees: &[]string{"hubot"},
				UpdatedAt: 1_795_163_400_000,
				URL:       "https://github.com/acme/api/issues/3",
			},
			Comments: []proto.WorkComment{},
		},
	})
	equal(t, f.args("issue-list"), []string{
		"issue", "list", "--state=open", "--limit=50",
		"--json=number,title,state,stateReason,labels,author,assignees,createdAt,updatedAt,url,body",
	})
	// Run in the clone, without prompts.
	equal(t, f.read("env-issue-list"), "1|1|"+f.work+"\n")
}

func TestTheStateTheSearchAndTheLabelArePassedAsFlags(t *testing.T) {
	t.Parallel()
	f := newFakeClone(t)
	f.set("out-issue-list", "[]")
	equal(t, len(must(f.ListIssues(t.Context(), f.work, IssueQuery{
		State:      proto.IssueStateClosed,
		Search:     new("  --crash on start "),
		Label:      new("agent"),
		AssigneeMe: true,
	}))(t)), 0)
	equal(t, f.args("issue-list"), []string{
		"issue", "list", "--state=closed", "--limit=1", "--json=" + issueFields,
		"--search=--crash on start", "--label=agent", "--assignee=@me",
	})
	// Blank filters are no filters.
	f.forget("issue-list")
	must(f.ListIssues(t.Context(), f.work, IssueQuery{State: proto.IssueStateOpen, Search: new("   "), Label: new("")}))(t)
	equal(t, len(f.args("issue-list")), 5)
}

func TestWhyAnIssueWasClosedIsReadFromItsStateReason(t *testing.T) {
	t.Parallel()
	f := newFakeClone(t)
	// An older `gh` leaves it out.
	listed := []any{rawIssueWith(object{"number": 1, "state": "CLOSED"})}
	for i, reason := range []any{nil, "SOMETHING_NEW", "", "REOPENED", "NOT_PLANNED", "COMPLETED"} {
		listed = append(listed, rawIssueWith(object{"number": 2 + i, "state": "CLOSED", "stateReason": reason}))
	}
	f.answer("issue-list", listed)
	issues := must(f.ListIssues(t.Context(), f.work, openIssues))(t)
	equal(t, mapped(issues, func(detail proto.IssueDetail) proto.IssueStateReason { return orZero(detail.Issue.StateReason) }),
		[]proto.IssueStateReason{proto.IssueStateReasonCompleted, proto.IssueStateReasonNotPlanned, "", "", "", "", ""})
}

func TestOneIssueIsViewedWithItsBody(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	f := newFakeClone(t)
	f.answer("issue-view", rawIssueWith(object{
		"state": "CLOSED", "stateReason": "NOT_PLANNED",
		"comments": []any{object{"author": nil, "createdAt": "2026-11-20T08:30:00Z", "url": "http://x"}},
	}))
	detail := must(f.Issue(ctx, f.work, 12))(t)
	equal(t, detail.Issue.State, proto.IssueStateClosed)
	equal(t, *detail.Issue.StateReason, proto.IssueStateReasonNotPlanned)
	equal(t, detail.Body, "Steps:\n1. open\n2. tap")
	equal(t, detail.Comments, []proto.WorkComment{{CreatedAt: 1_795_163_400_000}})
	equal(t, f.args("issue-view"), []string{
		"issue", "view", "12",
		"--json=number,title,state,stateReason,labels,author,assignees,createdAt,updatedAt,url,body,comments",
	})

	// A pull request is not an issue; neither is another number.
	f.answer("issue-view", rawIssueWith(object{"url": "https://github.com/acme/api/pull/12"}))
	equal(t, fails[*NotFoundError](t, second(f.Issue(ctx, f.work, 12))).What, "issue #12")
	f.answer("issue-view", rawIssueWith(object{"number": 13}))
	fails[*NotFoundError](t, second(f.Issue(ctx, f.work, 12)))

	// A number that names nothing.
	f.failWith("issue-view",
		"GraphQL: Could not resolve to an issue or pull request with the number of 99. (repository.issue)")
	equal(t, fails[*NotFoundError](t, second(f.Issue(ctx, f.work, 99))).What, "issue #99")
}

func TestOutputThatIsNotTheIssueJSONAskedForIsAnError(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	f := newFakeClone(t)
	outputs := []string{"", "not json", `{"number": 12`, "[]"}
	for _, wrong := range []object{
		without(rawIssueWith(nil), "title"),
		without(rawIssueWith(nil), "labels"),
		without(rawIssueWith(nil), "updatedAt"),
		without(rawIssueWith(nil), "url"),
		rawIssueWith(object{"state": "MERGED"}),
		rawIssueWith(object{"number": "12"}),
		rawIssueWith(object{"labels": []any{"bug"}}),
		rawIssueWith(object{"labels": []any{object{}}}),
		rawIssueWith(object{"author": "octocat"}),
		rawIssueWith(object{"author": object{"login": nil}}),
		rawIssueWith(object{"updatedAt": "yesterday"}),
		rawIssueWith(object{"updatedAt": 1_795_163_400}),
		rawIssueWith(object{"comments": nil}),
	} {
		outputs = append(outputs, toJSON(t, wrong))
	}
	for _, output := range outputs {
		f.set("out-issue-view", output)
		contains(t, fails[*CommandError](t, second(f.Issue(ctx, f.work, 12)), output).Stderr, "not what was asked")
	}
	// A list must be a list of issues.
	f.answer("issue-list", rawIssueWith(nil))
	fails[*CommandError](t, second(f.ListIssues(ctx, f.work, openIssues)))
	f.answer("issue-list", []any{rawIssueWith(object{"state": 1})})
	fails[*CommandError](t, second(f.ListIssues(ctx, f.work, openIssues)))
}

func TestRepositoryWithIssuesTurnedOffHasNoIssueAndIsNoError(t *testing.T) {
	t.Parallel()
	f := newFakeClone(t)
	f.failWith("issue-list", "the 'octo/site' repository has disabled issues")
	equal(t, must(f.ListIssues(t.Context(), f.work, openIssues))(t), []proto.IssueDetail{})
}

func TestFailingGhIsAnErrorOfTheListWithWhatItSaid(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	f := newFakeClone(t)
	f.failWith("issue-list", "HTTP 502: Bad Gateway")
	equal(t, fails[*CommandError](t, second(f.ListIssues(ctx, f.work, openIssues))).Stderr, "HTTP 502: Bad Gateway")
	// Any other failure of a view is not a missing issue.
	f.set("code-issue-view", "4")
	fails[*CommandError](t, second(f.Issue(ctx, f.work, 1)))

	fails[*IOError](t, second(NewGitHub(f.sandbox.path("nope/gh")).ListIssues(ctx, f.work, openIssues)))
}

func TestOpenPullRequestsAreListedAndViewed(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	f := newFakeClone(t)
	pull := func(number int) object {
		return object{
			"number":            number,
			"title":             "Bump the parser",
			"body":              nil,
			"url":               fmt.Sprintf("https://github.com/acme/api/pull/%d", number),
			"author":            object{"login": "dependabot[bot]"},
			"updatedAt":         "2026-11-20T08:30:00.250Z",
			"headRefName":       fmt.Sprintf("bump-%d", number),
			"isCrossRepository": number == 4,
		}
	}
	f.answer("pr-list", []any{pull(4), pull(9)})
	items := must(f.ListOpenPullRequests(ctx, f.work, 30))(t)
	equal(t, len(items), 2)
	equal(t, items[0], PullRequestItem{
		Number:    9,
		Title:     "Bump the parser",
		URL:       "https://github.com/acme/api/pull/9",
		Author:    new("dependabot[bot]"),
		UpdatedAt: 1_795_163_400_250,
		Branch:    new("bump-9"),
	})
	// A fork's branch is not the repository's own.
	isTrue(t, items[1].Number == 4 && items[1].Branch == nil, items[1])
	equal(t, f.args("pr-list"), []string{"pr", "list", "--state=open", "--limit=30", "--json=" + pullRequestItemFields})
	// No limit still asks for one.
	f.forget("pr-list")
	must(f.ListOpenPullRequests(ctx, f.work, 0))(t)
	equal(t, f.args("pr-list")[3], "--limit=1")

	f.answer("pr-view", pull(4))
	equal(t, must(f.PullRequestItem(ctx, f.work, 4))(t).Number, 4)
	equal(t, f.args("pr-view"), []string{"pr", "view", "4", "--json=" + pullRequestItemFields})
	equal(t, fails[*NotFoundError](t, second(f.PullRequestItem(ctx, f.work, 5))).What, "pull request #5")
	f.failWith("pr-view", "GraphQL: Could not resolve to a PullRequest with the number of 5.")
	equal(t, fails[*NotFoundError](t, second(f.PullRequestItem(ctx, f.work, 5))).What, "pull request #5")
	f.answer("pr-list", []any{object{"number": 1}})
	fails[*CommandError](t, second(f.ListOpenPullRequests(ctx, f.work, 30)))
}
