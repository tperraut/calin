package git

import (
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
	Status     *string `json:"status"`
	Conclusion *string `json:"conclusion"`
	State      *string `json:"state"`
}

// checkState is the combined result, sorted the way `gh pr checks` sorts: one failure makes the
// whole failing, else one check still to finish makes it pending.
func checkState(checks []rawCheck) proto.CheckState {
	combined := proto.CheckStateNone
	for _, check := range checks {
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
			if combined == proto.CheckStateNone {
				combined = proto.CheckStatePassing
			}
		default:
			combined = proto.CheckStatePending
		}
	}
	return combined
}
