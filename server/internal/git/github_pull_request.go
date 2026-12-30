package git

import (
	"cmp"
	"fmt"
	"strconv"

	"calin/internal/proto"
)

func decimal(number uint32) string { return strconv.FormatUint(uint64(number), 10) }

type rawState proto.PullRequestState

func (s *rawState) UnmarshalText(word []byte) error {
	switch string(word) {
	case "OPEN":
		*s = rawState(proto.PullRequestStateOpen)
	case "CLOSED":
		*s = rawState(proto.PullRequestStateClosed)
	case "MERGED":
		*s = rawState(proto.PullRequestStateMerged)
	default:
		return fmt.Errorf("unknown variant `%s`, expected one of `OPEN`, `CLOSED`, `MERGED`", word)
	}
	return nil
}

func (s rawState) withDraft(draft bool) proto.PullRequestState {
	state := proto.PullRequestState(s)
	if draft && state == proto.PullRequestStateOpen {
		return proto.PullRequestStateDraft
	}
	return state
}

func reviewState(decision *string) proto.ReviewState {
	switch orZero(decision) {
	case "APPROVED":
		return proto.ReviewStateApproved
	case "CHANGES_REQUESTED":
		return proto.ReviewStateChangesRequested
	}
	return proto.ReviewStateNone
}

// rawCheck is one entry of the rollup: a check run (`status`, then `conclusion` once it is
// completed) or a commit status (`state` only).
type rawCheck struct {
	Name       *string `json:"name"`
	Context    *string `json:"context"`
	Status     *string `json:"status"`
	Conclusion *string `json:"conclusion"`
	State      *string `json:"state"`
}

// checkState is the combined result, sorted the way `gh pr checks` sorts: one failure makes the
// whole failing, else one check still to finish makes it pending.
func checkState(checks []rawCheck) proto.CheckState {
	combined := proto.CheckStateNone
	for _, check := range checks {
		switch check.result() {
		case proto.CheckStateFailing:
			return proto.CheckStateFailing
		case proto.CheckStatePassing:
			if combined == proto.CheckStateNone {
				combined = proto.CheckStatePassing
			}
		case proto.CheckStatePending, proto.CheckStateNone:
			combined = proto.CheckStatePending
		}
	}
	return combined
}

func (check rawCheck) result() proto.CheckState {
	outcome := orZero(check.State)
	if outcome == "" {
		outcome = orZero(check.Status)
		if outcome == "COMPLETED" {
			outcome = orZero(check.Conclusion)
		}
	}
	switch outcome {
	case "FAILURE", "ERROR", "CANCELLED", "TIMED_OUT", "ACTION_REQUIRED", "STARTUP_FAILURE":
		return proto.CheckStateFailing
	case "SUCCESS", "NEUTRAL", "SKIPPED":
		return proto.CheckStatePassing
	}
	return proto.CheckStatePending
}

// failingCheck is the name of the first check that failed, nil when GitHub gave none.
func failingCheck(checks []rawCheck) *string {
	for _, check := range checks {
		if name := cmp.Or(orZero(check.Name), orZero(check.Context)); name != "" && check.result() == proto.CheckStateFailing {
			return &name
		}
	}
	return nil
}
