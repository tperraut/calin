package git

import (
	"fmt"
	"strings"
	"testing"

	"calin/internal/proto"
)

// rawPull is a pull request as `gh pr list` gives it, the way GitHub answered for a real
// repository on 2026-11-29 (fields Calin does not ask for left in).
func rawPull(overrides object) object {
	return with(object{
		"additions":         40,
		"deletions":         7,
		"author":            object{"id": "U1", "is_bot": false, "login": "octocat", "name": "Mona"},
		"baseRefName":       "main",
		"headRefName":       "fix/login",
		"isCrossRepository": false,
		"isDraft":           false,
		"number":            12,
		"reviewDecision":    "REVIEW_REQUIRED",
		"state":             "OPEN",
		"statusCheckRollup": []any{
			object{"__typename": "CheckRun", "completedAt": "2026-11-28T14:20:50Z", "conclusion": "SUCCESS",
				"detailsUrl": "https://github.com/acme/api/actions/runs/1/job/2", "name": "ci / test",
				"startedAt": "2026-11-28T14:20:44Z", "status": "COMPLETED", "workflowName": "CI"},
			object{"__typename": "StatusContext", "context": "deploy/preview", "state": "PENDING",
				"targetUrl": "https://preview.example.com/12"},
		},
		"assignees": []any{object{"login": "hubot"}},
		"labels":    []any{object{"name": "bug"}},
		"createdAt": "2026-11-27T10:00:00Z",
		"title":     "Fix the login",
		"updatedAt": "2026-11-28T14:22:25Z",
		"url":       "https://github.com/acme/api/pull/12",
	}, overrides)
}

func (f fakeGitHub) list(states PullRequestStates, pulls ...any) []proto.WorkPullRequest {
	f.t.Helper()
	f.answer("pr-list", pulls)
	return must(f.ListPullRequests(f.t.Context(), f.work, states, 30))(f.t)
}

func TestPullRequestsAreListedWithTheirChecksReviewAndBranch(t *testing.T) {
	t.Parallel()
	f := newFakeClone(t)
	head := strings.Repeat("c", 40)
	items := f.list(AllPullRequests,
		rawPull(object{"number": 3, "updatedAt": "2026-11-20T08:00:00Z", "isDraft": true,
			"statusCheckRollup": nil, "reviewDecision": "", "author": nil}),
		rawPull(nil),
		rawPull(object{"number": 4, "isCrossRepository": true, "state": "MERGED",
			"updatedAt": "2026-11-21T08:00:00Z", "reviewDecision": "APPROVED", "headRefOid": head}),
	)
	first := proto.WorkPullRequest{
		Number:     12,
		Title:      "Fix the login",
		State:      proto.PullRequestStateOpen,
		Author:     new("octocat"),
		CreatedAt:  new(int64(1_795_773_600_000)),
		Assignees:  &[]string{"hubot"},
		Labels:     &[]string{"bug"},
		UpdatedAt:  1_795_875_745_000,
		URL:        "https://github.com/acme/api/pull/12",
		Branch:     new("fix/login"),
		Base:       new("main"),
		Checks:     proto.CheckStatePending,
		Review:     proto.ReviewStateNone,
		Sessions:   []proto.LinkedSession{},
		Repository: new("acme/api"),
		Additions:  new(uint32(40)),
		Deletions:  new(uint32(7)),
	}
	// A fork's branch is not the repository's; a merged one is merged, with its head's last
	// commit, which a clean-up checks a merged branch against.
	merged := first
	merged.Number, merged.State, merged.Review = 4, proto.PullRequestStateMerged, proto.ReviewStateApproved
	merged.Branch, merged.HeadSHA, merged.UpdatedAt = nil, &head, 1_795_248_000_000
	draft := first
	draft.Number, draft.State, draft.Checks = 3, proto.PullRequestStateDraft, proto.CheckStateNone
	draft.Author, draft.UpdatedAt = nil, 1_795_161_600_000
	equal(t, items, []proto.WorkPullRequest{first, merged, draft})
	equal(t, f.args("pr-list"), []string{
		"pr", "list", "--state=all", "--limit=30",
		"--json=number,title,state,isDraft,author,updatedAt,url,headRefName,baseRefName," +
			"isCrossRepository,statusCheckRollup,reviewDecision,additions,deletions,assignees,createdAt,labels," +
			"body,closingIssuesReferences,headRefOid",
	})
}

func TestListedPullRequestRefersToTheIssuesGitHubAndItsTextName(t *testing.T) {
	t.Parallel()
	f := newFakeClone(t)
	// An issue as `gh pr list --json closingIssuesReferences` gives it (real shape, 2026-12).
	closing := func(owner, name string, number int) object {
		return object{"id": "I_1", "number": number,
			"url":        fmt.Sprintf("https://github.com/%s/%s/issues/%d", owner, name, number),
			"repository": object{"id": "R_1", "name": name, "owner": object{"id": "O_1", "login": owner}}}
	}
	items := f.list(OpenPullRequests,
		// The base is not the default branch: GitHub's list is empty, the text says it.
		rawPull(object{"number": 174, "title": "fix(ops): logout button #173", "body": "Closes #173",
			"closingIssuesReferences": []any{}}),
		rawPull(object{"number": 13, "title": "Fix the thing", "body": "Fixes #8",
			"closingIssuesReferences": []any{closing("acme", "api", 8), closing("acme", "core", 9)}}),
		rawPull(object{"number": 14, "title": "Nothing to say", "body": ""}),
	)
	equal(t, mapped(items, func(item proto.WorkPullRequest) *[]proto.IssueReference { return item.Issues }),
		[]*[]proto.IssueReference{
			{named("acme/api", 173)},
			{named("acme/api", 8), named("acme/core", 9)},
			nil,
		})
	equal(t, f.args("pr-list")[2], "--state=open")
}

func TestTheBodyIsNotKeptOnTheListedPullRequest(t *testing.T) {
	t.Parallel()
	items := newFakeClone(t).list(OpenPullRequests, rawPull(object{"body": "Closes #1 and a long text"}))
	isTrue(t, len(items) == 1 && !strings.Contains(toJSON(t, items), "long text"), items)
}

func TestLinesAnOlderGhLeavesOutAreUnknownNotZero(t *testing.T) {
	t.Parallel()
	items := newFakeClone(t).list(OpenPullRequests, without(without(rawPull(nil), "additions"), "deletions"))
	isTrue(t, items[0].Additions == nil && items[0].Deletions == nil)
}

func TestTheRepositoryIsReadFromAPullRequestAddress(t *testing.T) {
	for url, repository := range map[string]string{
		"https://github.com/acme/api/pull/12":           "acme/api",
		"https://ghe.example.com/acme/web/pull/3/files": "acme/web",
		"https://github.com/acme/api/issues/12":         "acme/api",
		"https://example.invalid/api/pull/5":            "",
		"https://github.com/acme/api/issues/x":          "",
		"https://github.com/acme/api/pull/x":            "",
		"https://github.com//api/pull/1":                "",
		"not a url":                                     "",
	} {
		equal(t, RepositoryOf(url), repository, url)
	}
}

func TestPullRequestsDiffIsReadWithGhPrDiffAndSplitIntoFiles(t *testing.T) {
	t.Parallel()
	f := newFakeClone(t)
	f.set("out-pr-diff", "diff --git a/a.txt b/a.txt\nindex 1..2 100644\n--- a/a.txt\n+++ b/a.txt\n@@ -1 +1 @@\n-x\n+y\n")
	got := must(f.PullRequestDiff(t.Context(), f.work, 12))(t)
	equal(t, patchPaths(got), []string{"a.txt"})
	isTrue(t, !got.Truncated)
	equal(t, f.args("pr-diff"), []string{"pr", "diff", "12", "--color=never"})
	// No gh call but the one: the number is an argument, nothing else is asked.
	equal(t, f.log(), []string{"pr-diff"})
}

func TestDiffGitHubWillNotRenderIsEmptyAndTruncatedAndAMissingNumberIsNotFound(t *testing.T) {
	t.Parallel()
	f := newFakeClone(t)
	f.failWith("pr-diff", "could not find pull request diff: HTTP 406: Sorry, the diff exceeded the maximum number of lines (20000)")
	equal(t, must(f.PullRequestDiff(t.Context(), f.work, 12))(t),
		proto.PullRequestDiff{Files: []proto.PullRequestFileDiff{}, Truncated: true})
	f.failWith("pr-diff", "GraphQL: Could not resolve to a PullRequest with the number of 99.")
	equal(t, fails[*NotFoundError](t, second(f.PullRequestDiff(t.Context(), f.work, 99))).What, "pull request #99")
	f.failWith("pr-diff", "HTTP 502")
	fails[*CommandError](t, second(f.PullRequestDiff(t.Context(), f.work, 12)))
}

func TestTheMergeMethodsARepositoryAllowsAreReadInCalinsOrder(t *testing.T) {
	t.Parallel()
	f := newFakeClone(t)
	// The shape `gh repo view --json` gives (gh 2.97.0); values made up.
	f.answer("repo-view", object{"mergeCommitAllowed": false, "rebaseMergeAllowed": true, "squashMergeAllowed": true})
	equal(t, must(f.MergeMethods(t.Context(), f.work))(t),
		[]proto.MergeMethod{proto.MergeMethodSquash, proto.MergeMethodRebase})
	equal(t, f.args("repo-view"),
		[]string{"repo", "view", "--json=mergeCommitAllowed,rebaseMergeAllowed,squashMergeAllowed"})
	f.answer("repo-view", object{"mergeCommitAllowed": true})
	equal(t, must(f.MergeMethods(t.Context(), f.work))(t), []proto.MergeMethod{proto.MergeMethodMerge})
}

func TestPullRequestsOfARepositoryNotOnGitHubAreRefusedBeforeGhRuns(t *testing.T) {
	t.Parallel()
	f := newFakeCloneOf(t, "")
	fails[*ConflictError](t, second(f.ListPullRequests(t.Context(), f.work, OpenPullRequests, 5)))
	fails[*ConflictError](t, second(f.PullRequestsByNumber(t.Context(), f.work, []uint32{1})))
	fails[*ConflictError](t, second(f.PullRequestDiff(t.Context(), f.work, 1)))
	equal(t, len(f.log()), 0)
}

// What `gh` 2.97.0 answered for a real private repository on 2026-11-29 (scrubbed): a merged pull
// request with no checks and no review, and a push run.
func TestTheShapesGitHubGaveOnARealRepositoryParse(t *testing.T) {
	t.Parallel()
	f := newFakeClone(t)
	merged := object{"additions": 1985, "author": object{"id": "U_1", "is_bot": false, "login": "someone",
		"name": "Some One"}, "baseRefName": "main", "body": "(scrubbed)", "comments": []any{}, "deletions": 406,
		"files":       []any{object{"path": "src/page.astro", "additions": 12, "deletions": 0, "changeType": "MODIFIED"}},
		"headRefName": "pages-copy-refresh", "isCrossRepository": false, "isDraft": false, "number": 4,
		"reviewDecision": "", "reviewRequests": []any{}, "reviews": []any{}, "state": "MERGED",
		"statusCheckRollup": []any{}, "title": "(scrubbed)", "updatedAt": "2026-10-25T11:02:17Z",
		"url": "https://github.com/acme/site/pull/4"}
	f.answer("pr-view", merged)
	detail := must(f.PullRequestDetail(t.Context(), f.work, 4))(t)
	pull := detail.PullRequest
	equal(t, pull.State, proto.PullRequestStateMerged)
	equal(t, pull.Checks, proto.CheckStateNone)
	equal(t, pull.Review, proto.ReviewStateNone)
	equal(t, *pull.Branch, "pages-copy-refresh")
	isTrue(t, len(detail.Checks) == 0 && len(detail.Reviews) == 0)
	equal(t, f.list(AllPullRequests, merged)[0].Number, 4)

	f.answer("run-list", []any{object{"conclusion": "success", "databaseId": 40_187_201_681, "displayTitle": "(scrubbed)",
		"event": "push", "headBranch": "main", "headSha": "33583f1e475d5ae570771a358981b23114ed611e",
		"status": "completed", "updatedAt": "2026-10-25T11:03:51Z",
		"url": "https://github.com/acme/site/actions/runs/40187201681", "workflowName": "deploy"}})
	runs := must(f.ListRuns(t.Context(), f.work, 30))(t)
	isTrue(t, runs[0].State == proto.RunStateSuccess && runs[0].Event == "push", runs[0])
}

func TestMissingPullsKeepAvailableAnswersButPropagateRateLimits(t *testing.T) {
	t.Parallel()
	f := newFakeClone(t)
	ask := func() ([]proto.WorkPullRequest, error) {
		return f.PullRequestsByNumber(t.Context(), f.work, []uint32{5, 12})
	}
	merged := rawPull(object{"state": "MERGED", "statusCheckRollup": nil, "check": object{"state": "SUCCESS"}})
	f.answer("api-graphql", object{
		"data":   object{"repository": object{"p12": merged, "p5": nil}},
		"errors": []any{object{"type": "NOT_FOUND"}},
	})
	f.failWith("api-graphql", "gh: Could not resolve to a PullRequest")
	pulls := must(ask())(t)
	equal(t, len(pulls), 1)
	isTrue(t, pulls[0].Number == 12 && pulls[0].State == proto.PullRequestStateMerged &&
		pulls[0].Checks == proto.CheckStatePassing, pulls[0])
	args := f.args("api-graphql")
	contains(t, args[3], "p5:pullRequest(number:5)")
	contains(t, args[3], "p12:pullRequest(number:12)")
	equal(t, args[4:], []string{"-F", "owner={owner}", "-F", "name={repo}"})

	f.set("out-api-graphql", `{"data":{"repository":{}},"errors":[{"type":"RATE_LIMITED"}]}`)
	f.failWith("api-graphql", "API rate limit exceeded")
	contains(t, fails[*CommandError](t, second(ask())).Stderr, "rate limit")

	f.set("code-api-graphql", "0")
	f.answer("api-graphql", object{"data": object{"repository": object{"p12": merged, "p5": rawPull(object{"number": 5})}}})
	equal(t, mapped(must(ask())(t), func(pull proto.WorkPullRequest) uint32 { return pull.Number }), []uint32{5, 12})
}
