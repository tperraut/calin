package git

import (
	"fmt"
	"testing"

	"calin/internal/proto"
)

func TestRunsAreListedNewestFirstWithOneState(t *testing.T) {
	t.Parallel()
	f := newFakeClone(t)
	run := func(id int, status, conclusion, at string) object {
		return object{"attempt": 1, "conclusion": conclusion, "createdAt": at, "databaseId": id,
			"displayTitle": "Fix the login", "event": "pull_request", "headBranch": "fix/login",
			"headSha": "aec38089", "name": "CI", "number": 7, "status": status, "updatedAt": at,
			"url": fmt.Sprintf("https://github.com/acme/api/actions/runs/%d", id), "workflowName": "CI"}
	}
	f.answer("run-list", []any{
		run(1, "completed", "failure", "2026-11-28T01:15:07Z"),
		run(2, "in_progress", "", "2026-11-29T10:00:00Z"),
		run(3, "completed", "success", "2026-11-28T09:00:00Z"),
	})
	runs := must(f.ListRuns(t.Context(), f.work, 20))(t)
	equal(t, mapped(runs, func(run proto.CiRun) uint64 { return run.ID }), []uint64{2, 3, 1})
	equal(t, mapped(runs, func(run proto.CiRun) proto.RunState { return run.State }),
		[]proto.RunState{proto.RunStateInProgress, proto.RunStateSuccess, proto.RunStateFailure})
	equal(t, runs[0], proto.CiRun{
		ID:        2,
		Workflow:  "CI",
		Title:     "Fix the login",
		Branch:    new("fix/login"),
		SHA:       "aec38089",
		Event:     "pull_request",
		State:     proto.RunStateInProgress,
		URL:       "https://github.com/acme/api/actions/runs/2",
		UpdatedAt: 1_795_946_400_000,
		Sessions:  []proto.LinkedSession{},
	})
	equal(t, f.args("run-list"), []string{"run", "list", "--limit=20", "--json=" + runFields})
}

func TestStatesReadAlikeInEitherCase(t *testing.T) {
	for _, c := range []struct {
		status, conclusion string
		state              proto.RunState
	}{
		{"COMPLETED", "SUCCESS", proto.RunStateSuccess},
		{"completed", "timed_out", proto.RunStateFailure},
		{"completed", "cancelled", proto.RunStateCancelled},
		{"completed", "skipped", proto.RunStateSkipped},
		{"completed", "neutral", proto.RunStateNeutral},
		{"queued", "", proto.RunStateQueued},
		{"in_progress", "", proto.RunStateInProgress},
		// Every word GitHub uses, each to its state.
		{"COMPLETED", "FAILURE", proto.RunStateFailure},
		{"COMPLETED", "ERROR", proto.RunStateFailure},
		{"COMPLETED", "TIMED_OUT", proto.RunStateFailure},
		{"COMPLETED", "STARTUP_FAILURE", proto.RunStateFailure},
		{"COMPLETED", "ACTION_REQUIRED", proto.RunStateFailure},
		{"COMPLETED", "CANCELLED", proto.RunStateCancelled},
		{"COMPLETED", "SKIPPED", proto.RunStateSkipped},
		{"COMPLETED", "NEUTRAL", proto.RunStateNeutral},
		{"COMPLETED", "STALE", proto.RunStateNeutral},
		{"QUEUED", "", proto.RunStateQueued},
		{"PENDING", "", proto.RunStateQueued},
		{"WAITING", "", proto.RunStateQueued},
		{"REQUESTED", "", proto.RunStateQueued},
		{"EXPECTED", "", proto.RunStateQueued},
		// Something GitHub adds later is not over.
		{"completed", "new_thing", proto.RunStateInProgress},
	} {
		equal(t, runState(c.status, filled(&c.conclusion)), c.state, c)
	}
}
