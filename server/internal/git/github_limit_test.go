package git

import "testing"

func TestTheBudgetIsReadWithTheFreeRateLimitCall(t *testing.T) {
	t.Parallel()
	f := newFakeGitHub(t)
	f.answer("api-rate_limit", object{"resources": object{
		"core":    object{"limit": 5000, "used": 10, "remaining": 4990, "reset": 1_800_000_000},
		"graphql": object{"limit": 5000, "used": 4999, "remaining": 1, "reset": 1_800_003_600},
		"search":  object{"limit": 30, "used": 0, "remaining": 30, "reset": 1_800_000_060},
	}, "rate": object{}})
	read := must(f.RateLimit(t.Context()))(t)
	equal(t, f.args("api-rate_limit"), []string{"api", "rate_limit"})
	equal(t, *read.GraphQL, RateWindow{5000, 1, 1_800_003_600_000})
	equal(t, read.Core.Remaining, 4990)
	isTrue(t, read.Tightest() == read.GraphQL)
	read.Core.Remaining = 0
	isTrue(t, read.Tightest() == read.Core)
}

func TestMissingWindowIsNoneAndAnUnreadableAnswerIsAnError(t *testing.T) {
	t.Parallel()
	f := newFakeGitHub(t)
	f.answer("api-rate_limit", object{"resources": object{"core": object{"limit": 60, "remaining": 59, "reset": 1}}})
	read := must(f.RateLimit(t.Context()))(t)
	isTrue(t, read.GraphQL == nil && read.Core != nil && read.Tightest() == read.Core)
	isTrue(t, RateLimit{}.Tightest() == nil)
	f.set("out-api-rate_limit", "not json")
	fails[*CommandError](t, second(f.RateLimit(t.Context())))
	f.set("out-api-rate_limit", "")
	f.failWith("api-rate_limit", "gh: no network")
	equal(t, fails[*CommandError](t, second(f.RateLimit(t.Context()))).Stderr, "gh: no network")
}
