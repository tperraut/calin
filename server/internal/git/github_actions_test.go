package git

import (
	"fmt"
	"strings"
	"testing"

	"calin/internal/proto"
)

// The argument lists below were checked against `gh <command> --help` of gh 2.97.0 (2026-11-29).
func TestEachActionIsTheOneGhCommandWithNothingMore(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	f := newFakeClone(t)
	check(t, f.Comment(ctx, f.work, true, 7, "Looks \"good\"\n- `x`"))
	equal(t, f.args("pr-comment"), []string{"pr", "comment", "7", "--body-file=-"})
	equal(t, f.read("stdin-pr-comment"), "Looks \"good\"\n- `x`")
	check(t, f.Comment(ctx, f.work, false, 4, "Thanks"))
	equal(t, f.args("issue-comment"), []string{"issue", "comment", "4", "--body-file=-"})

	check(t, f.MarkReady(ctx, f.work, 7))
	equal(t, f.args("pr-ready"), []string{"pr", "ready", "7"})
	// `--flag=value`: a login that starts with a hyphen stays a login.
	check(t, f.RequestReview(ctx, f.work, 7, "-octocat"))
	equal(t, f.args("pr-edit"), []string{"pr", "edit", "7", "--add-reviewer=-octocat"})
	f.forget("pr-edit")
	check(t, f.RequestReview(ctx, f.work, 7, proto.CopilotReviewer))
	equal(t, f.args("pr-edit"), []string{"pr", "edit", "7", "--add-reviewer=@copilot"})

	check(t, f.SetIssueState(ctx, f.work, 4, proto.IssueStateClosed))
	check(t, f.SetIssueState(ctx, f.work, 4, proto.IssueStateOpen))
	equal(t, f.args("issue-close"), []string{"issue", "close", "4"})
	equal(t, f.args("issue-reopen"), []string{"issue", "reopen", "4"})
	check(t, f.RerunFailed(ctx, f.work, 46_092_121_856))
	equal(t, f.args("run-rerun"), []string{"run", "rerun", "46092121856", "--failed"})
}

func TestMergeKeepsTheBranchNeverForcesAndNamesItsHead(t *testing.T) {
	t.Parallel()
	const sha = "0123456789abcdef0123456789abcdef01234567"
	f := newFakeClone(t)
	for method, flag := range map[proto.MergeMethod]string{
		proto.MergeMethodMerge:  "--merge",
		proto.MergeMethodSquash: "--squash",
		proto.MergeMethodRebase: "--rebase",
	} {
		check(t, f.Merge(t.Context(), f.work, 7, method, sha))
		equal(t, f.args("pr-merge"), []string{"pr", "merge", "7", flag, "--match-head-commit=" + sha})
		f.forget("pr-merge")
	}
	f.failWith("pr-merge", "Pull request is not mergeable: the base branch policy prohibits the merge")
	err := f.Merge(t.Context(), f.work, 7, proto.MergeMethodSquash, sha)
	contains(t, fails[*CommandError](t, err).Error(), "not mergeable")
}

func TestTheFailedJobsAndTheEndOfTheirLogAreRead(t *testing.T) {
	t.Parallel()
	f := newFakeClone(t)
	// As GitHub answered for a real run on 2026-11-29, trimmed.
	const job = "https://github.com/acme/api/actions/runs/1/job/2"
	f.answer("run-view", object{"jobs": []any{
		object{"completedAt": "2026-11-28T01:15:07Z", "conclusion": "failure", "databaseId": 140_815_203_377,
			"name": "no-response / noResponse", "startedAt": "2026-11-28T01:14:50Z", "status": "completed",
			"steps": []any{}, "url": job},
		object{"conclusion": "skipped", "name": "stale", "status": "completed", "url": "https://x"},
		object{"conclusion": "", "name": "queued one", "status": "queued", "url": nil},
	}})
	equal(t, must(f.FailedJobs(t.Context(), f.work, 1))(t), []FailedJob{{"no-response / noResponse", new(job)}})
	equal(t, f.args("run-view"), []string{"run", "view", "1", "--json=jobs"})

	var log strings.Builder
	for n := range 200 {
		fmt.Fprintf(&log, "no-response / noResponse\tRun\t2026-11-28T01:15:07Z line %d\n", n+1)
	}
	f.set("out-run-view", log.String())
	f.forget("run-view")
	end := must(f.FailedLogTail(t.Context(), f.work, 1))(t)
	equal(t, f.args("run-view"), []string{"run", "view", "1", "--log-failed"})
	isTrue(t, strings.HasSuffix(end, "line 200"), end)
	equal(t, len(lines(end)), logTailLines)
	isTrue(t, !strings.Contains(end, "line 120\n") && strings.Contains(end, "line 121\n"), end)
}

func TestTailIsCutAtACharacter(t *testing.T) {
	equal(t, tail("a\nb\nc", 2, 100), "b\nc")
	equal(t, tail("ééé", 5, 3), "é")
	equal(t, tail("", 5, 3), "")
}

func TestNothingIsRunForARepositoryNotOnGitHub(t *testing.T) {
	t.Parallel()
	f := newFakeCloneOf(t, "")
	fails[*ConflictError](t, f.MarkReady(t.Context(), f.work, 1))
	fails[*ConflictError](t, f.Comment(t.Context(), f.work, true, 1, "x"))
	fails[*ConflictError](t, second(f.FailedLogTail(t.Context(), f.work, 1)))
	equal(t, len(f.log()), 0)
}
