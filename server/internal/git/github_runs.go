package git

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"calin/internal/proto"
)

// runFields is what is asked of `gh` about each CI run, in its `--json` vocabulary.
const runFields = "databaseId,workflowName,displayTitle,headBranch,headSha,event,status,conclusion,url,updatedAt"

// ListRuns are the newest CI runs of the repository dir is a clone of, newest first.
func (g GitHub) ListRuns(ctx context.Context, dir string, limit uint32) ([]proto.CiRun, error) {
	listed, err := askInClone[[]rawRun](ctx, g, dir, "run", "list", limitFlag(limit), "--json="+runFields)
	if err != nil {
		return nil, err
	}
	runs, err := tryMapped(listed, rawRun.run)
	slices.SortStableFunc(runs, func(a, b proto.CiRun) int { return cmp.Compare(b.UpdatedAt, a.UpdatedAt) })
	return runs, err
}

// outcomes are GitHub's words for how a run or a check ended or waits, as states.
var outcomes = map[string]proto.RunState{
	"SUCCESS":         proto.RunStateSuccess,
	"FAILURE":         proto.RunStateFailure,
	"ERROR":           proto.RunStateFailure,
	"TIMED_OUT":       proto.RunStateFailure,
	"STARTUP_FAILURE": proto.RunStateFailure,
	"ACTION_REQUIRED": proto.RunStateFailure,
	"CANCELLED":       proto.RunStateCancelled,
	"SKIPPED":         proto.RunStateSkipped,
	"NEUTRAL":         proto.RunStateNeutral,
	"STALE":           proto.RunStateNeutral,
	"QUEUED":          proto.RunStateQueued,
	"PENDING":         proto.RunStateQueued,
	"WAITING":         proto.RunStateQueued,
	"REQUESTED":       proto.RunStateQueued,
	"EXPECTED":        proto.RunStateQueued,
}

// runState is GitHub's status and conclusion, in either case, as one state. A word nobody knows
// yet is not an outcome: it reads as still in progress.
func runState(status string, conclusion *string) proto.RunState {
	outcome := strings.ToUpper(status)
	if outcome == "COMPLETED" {
		outcome = strings.ToUpper(orZero(conclusion))
	}
	return cmp.Or(outcomes[outcome], proto.RunStateInProgress)
}

type rawRun struct {
	DatabaseID   uint64  `json:"databaseId"`
	WorkflowName string  `json:"workflowName" absent:"ok"`
	DisplayTitle string  `json:"displayTitle" absent:"ok"`
	HeadBranch   string  `json:"headBranch" absent:"ok"`
	HeadSHA      string  `json:"headSha" absent:"ok"`
	Event        string  `json:"event" absent:"ok"`
	Status       string  `json:"status"`
	Conclusion   *string `json:"conclusion"`
	URL          string  `json:"url"`
	UpdatedAt    string  `json:"updatedAt"`
}

func (raw rawRun) run() (proto.CiRun, error) {
	updatedAt, err := timestamp("run list", raw.UpdatedAt)
	return proto.CiRun{
		ID:        raw.DatabaseID,
		Workflow:  raw.WorkflowName,
		Title:     raw.DisplayTitle,
		Branch:    filled(&raw.HeadBranch),
		SHA:       raw.HeadSHA,
		Event:     raw.Event,
		State:     runState(raw.Status, raw.Conclusion),
		URL:       raw.URL,
		UpdatedAt: updatedAt,
		Sessions:  []proto.LinkedSession{},
	}, err
}
