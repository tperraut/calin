package git

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"calin/internal/proto"
)

// answerThreads has the shape `gh api graphql` answered on 2026-12-15 for a public pull request
// with a Copilot review; the values are made up.
func (f fakeGitHub) answerThreads(threads ...any) {
	f.t.Helper()
	f.answerActivity(nodes(threads...), nodes())
}

func (f fakeGitHub) answerActivity(threads, requests object) {
	f.t.Helper()
	f.answer("api-graphql", object{"data": object{"repository": object{"pullRequest": object{
		"reviewThreads": threads, "reviewRequests": requests}}}})
}

func (f fakeGitHub) threads(number uint32) ([]proto.ReviewThread, error) {
	activity, err := f.ReviewActivity(f.t.Context(), f.work, number)
	return activity.Threads, err
}

func TestReviewThreadsAreReadWithOneGraphQLCallAndNameTheirReview(t *testing.T) {
	t.Parallel()
	f := newFakeClone(t)
	const link = "https://github.com/acme/api/pull/12#discussion_r1"
	f.answerThreads(
		object{"isResolved": false, "isOutdated": false, "path": "pkg/cmd/lister.go", "line": 23, "comments": nodes(
			object{"author": object{"login": "copilot-pull-request-reviewer"}, "body": "Cover the other triggers",
				"createdAt": "2026-12-15T14:43:25Z", "url": link, "pullRequestReview": object{"id": "PRR_kwDOA"}},
			object{"author": nil, "body": "Done", "createdAt": "2026-12-15T15:00:00Z",
				"url": "http://insecure.example/x", "pullRequestReview": nil},
		)},
		object{"isResolved": true, "isOutdated": true, "path": "README.md", "line": nil, "comments": nodes()},
	)
	equal(t, must(f.threads(12))(t), []proto.ReviewThread{
		{Path: "pkg/cmd/lister.go", Line: new(uint32(23)), ReviewID: new("PRR_kwDOA"), Comments: []proto.WorkComment{
			{Author: new("copilot-pull-request-reviewer"), Body: "Cover the other triggers",
				CreatedAt: 1_797_345_805_000, URL: new(link)},
			{Body: "Done", CreatedAt: 1_797_346_800_000},
		}},
		{Path: "README.md", Resolved: true, Outdated: true, Comments: []proto.WorkComment{}},
	})
	args := f.args("api-graphql")
	equal(t, args[:3], []string{"api", "graphql", "-f"})
	isTrue(t, strings.HasPrefix(args[3], "query=query($owner: String!"), args)
	equal(t, args[4:], []string{"-F", "owner={owner}", "-F", "name={repo}", "-F", "number=12"})
}

func TestReviewThreadsAndTheirCommentsAreCappedAndALongBodyIsCut(t *testing.T) {
	t.Parallel()
	f := newFakeClone(t)
	thread := func(comments ...any) any {
		return object{"isResolved": false, "isOutdated": false, "path": "a.rs", "line": 1, "comments": nodes(comments...)}
	}
	comment := func(body string) any {
		return object{"author": object{"login": "a"}, "body": body, "createdAt": "2026-12-15T14:43:25Z"}
	}
	long := strings.Repeat("é", proto.MaxCommentChars+10)
	f.answerThreads(slices.Concat(
		[]any{thread(comment(long)), thread(slices.Repeat([]any{comment("x")}, 60)...)},
		slices.Repeat([]any{thread()}, 120),
	)...)
	threads := must(f.threads(12))(t)
	equal(t, len(threads), 100)
	equal(t, utf8.RuneCountInString(threads[0].Comments[0].Body), proto.MaxCommentChars)
	equal(t, len(threads[1].Comments), 50)
}

func TestReviewThreadsOfAMissingPullRequestOrAFailedCallAreErrors(t *testing.T) {
	t.Parallel()
	f := newFakeClone(t)
	f.answer("api-graphql", object{"data": object{"repository": object{"pullRequest": nil}}})
	equal(t, fails[*NotFoundError](t, second(f.threads(99))).What, "pull request #99")
	f.failWith("api-graphql", "HTTP 502: Bad Gateway")
	contains(t, fails[*CommandError](t, second(f.threads(12))).Error(), "502")
}

func TestReviewActivityNamesTheBotsAskedToReviewAndNobodyElse(t *testing.T) {
	t.Parallel()
	asked := func(reviewer any) any { return object{"requestedReviewer": reviewer} }
	bot := asked(object{"__typename": "Bot", "login": "copilot-pull-request-reviewer"})
	user := asked(object{"__typename": "User"})
	for _, one := range []struct {
		requests object
		bots     []string
	}{
		{nodes(bot), []string{"copilot-pull-request-reviewer"}},
		{nodes(user, asked(object{"__typename": "Team"}), asked(nil), bot), []string{"copilot-pull-request-reviewer"}},
		{nodes(user), nil},
		{nodes(), nil},
	} {
		f := newFakeClone(t)
		f.answerActivity(nodes(), one.requests)
		equal(t, must(f.ReviewActivity(t.Context(), f.work, 12))(t).AskedBots, one.bots)
		contains(t, f.args("api-graphql")[3], "reviewRequests(first: 100)")
	}
}
