package git

import (
	"testing"

	"calin/internal/proto"
)

func TestPullRequestInFullRefersToIssuesTooAndStillHasItsBody(t *testing.T) {
	t.Parallel()
	f := newFakeClone(t)
	f.answer("pr-view", rawPull(object{"body": "Resolves acme/web#5", "closingIssuesReferences": []any{}}))
	got := must(f.PullRequestDetail(t.Context(), f.work, 12))(t)
	equal(t, got.Body, "Resolves acme/web#5")
	equal(t, *got.PullRequest.Issues, []proto.IssueReference{named("acme/web", 5)})
}

func TestPullRequestInFullHasEachCheckReviewCommentAndPath(t *testing.T) {
	t.Parallel()
	f := newFakeClone(t)
	f.answer("pr-view", rawPull(object{
		"body": "## Why\nIt broke.",
		"comments": []any{object{"id": "IC_1", "author": object{"login": "github-actions"},
			"authorAssociation": "CONTRIBUTOR", "body": "Thanks!", "createdAt": "2026-11-28T14:20:53Z",
			"url": "https://github.com/acme/api/pull/12#issuecomment-1"}},
		"reviews": []any{
			object{"id": "PRR_1", "author": object{"login": "reviewer"}, "state": "CHANGES_REQUESTED",
				"body": "Not yet", "submittedAt": "2026-11-28T15:00:00Z"},
			object{"author": object{"login": "bot"}, "state": "COMMENTED", "body": "", "submittedAt": ""},
		},
		"reviewRequests": []any{object{"__typename": "User", "login": "babakks"}, object{"__typename": "Team", "name": "core"}},
		"files":          []any{object{"path": "src/login.rs", "additions": 12, "deletions": 3, "changeType": "MODIFIED"}},
		"additions":      12,
		"deletions":      3,
		"headRefOid":     "abc",
	}))
	got := must(f.PullRequestDetail(t.Context(), f.work, 12))(t)
	equal(t, got.PullRequest.Checks, proto.CheckStatePending)
	got.PullRequest = proto.WorkPullRequest{}
	equal(t, got, proto.PullRequestDetail{
		Body: "## Why\nIt broke.",
		Comments: []proto.WorkComment{{Author: new("github-actions"), Body: "Thanks!", CreatedAt: 1_795_875_653_000,
			URL: new("https://github.com/acme/api/pull/12#issuecomment-1")}},
		Reviews: []proto.WorkReview{
			{Author: new("reviewer"), State: proto.WorkReviewStateChangesRequested, Body: "Not yet",
				SubmittedAt: new(int64(1_795_878_000_000)), ID: new("PRR_1")},
			{Author: new("bot"), State: proto.WorkReviewStateCommented},
		},
		ReviewRequests: []string{"babakks", "core"},
		ReviewThreads:  []proto.ReviewThread{},
		Checks: []proto.CiCheck{
			{Name: "ci / test", Workflow: new("CI"), State: proto.RunStateSuccess,
				URL: new("https://github.com/acme/api/actions/runs/1/job/2")},
			{Name: "deploy/preview", State: proto.RunStateQueued, URL: new("https://preview.example.com/12")},
		},
		Files:               []proto.ChangedPath{{Path: "src/login.rs", Additions: 12, Deletions: 3}},
		Additions:           12,
		Deletions:           3,
		HeadSHA:             new("abc"),
		AllowedMergeMethods: []proto.MergeMethod{},
	})
	equal(t, f.args("pr-view"),
		[]string{"pr", "view", "12", "--json=" + workFields + ",comments,reviews,reviewRequests,files"})

	equal(t, fails[*NotFoundError](t, second(f.PullRequestDetail(t.Context(), f.work, 13))).What, "pull request #13")
	f.failWith("pr-view", "GraphQL: Could not resolve to a PullRequest with the number of 99.")
	equal(t, fails[*NotFoundError](t, second(f.PullRequestDetail(t.Context(), f.work, 99))).What, "pull request #99")
}
