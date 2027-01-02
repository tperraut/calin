package store

import (
	"testing"

	"calin/internal/proto"
)

func TestEachStatusAndReasonHasItsAttention(t *testing.T) {
	for _, c := range []struct {
		status proto.SessionStatus
		reason string
		want   proto.Attention
	}{
		{proto.SessionStatusQueued, "", proto.AttentionWorking},
		{proto.SessionStatusPreparing, "", proto.AttentionWorking},
		{proto.SessionStatusRunning, "", proto.AttentionWorking},
		{proto.SessionStatusWaiting, "limit", proto.AttentionLimit},
		{proto.SessionStatusWaiting, "permission", proto.AttentionPermission},
		{proto.SessionStatusWaiting, "question", proto.AttentionQuestion},
		{proto.SessionStatusWaiting, "gate", proto.AttentionQuestion},
		{proto.SessionStatusReview, "", proto.AttentionReview},
		{proto.SessionStatusDone, "", proto.AttentionDone},
		{proto.SessionStatusFailed, "", proto.AttentionError},
		{proto.SessionStatusCancelled, "", proto.AttentionStopped},
	} {
		if got := ownAttention(c.status, c.reason, openWork{}); got != c.want {
			t.Errorf("%s %q gives %s, want %s", c.status, c.reason, got, c.want)
		}
	}
}

func TestWhatIsOpenDecidesTheAttention(t *testing.T) {
	for _, c := range []struct {
		status proto.SessionStatus
		reason string
		open   openWork
		want   proto.Attention
	}{
		{proto.SessionStatusWaiting, "permission", openWork{question: true, permission: true}, proto.AttentionQuestion},
		{proto.SessionStatusWaiting, "question", openWork{permission: true}, proto.AttentionPermission},
		{proto.SessionStatusReview, "", openWork{background: true}, proto.AttentionWorking},
		{proto.SessionStatusRunning, "", openWork{silent: true}, proto.AttentionSilent},
		// A wait on the user is theirs, whatever runs.
		{proto.SessionStatusWaiting, "question", openWork{background: true}, proto.AttentionQuestion},
		{proto.SessionStatusWaiting, "", openWork{background: true, question: true}, proto.AttentionQuestion},
		{proto.SessionStatusDone, "", openWork{background: true}, proto.AttentionWorking},
	} {
		if got := ownAttention(c.status, c.reason, c.open); got != c.want {
			t.Errorf("%s %q %+v gives %s, want %s", c.status, c.reason, c.open, got, c.want)
		}
	}
}

func TestATeamShowsTheMostUrgentWaitThenWork(t *testing.T) {
	type attentions = []proto.Attention
	for _, c := range []struct {
		root     proto.Attention
		children attentions
		want     proto.Attention
	}{
		{proto.AttentionReview, attentions{proto.AttentionWorking, proto.AttentionPermission}, proto.AttentionPermission},
		{proto.AttentionLimit, attentions{proto.AttentionQuestion}, proto.AttentionQuestion},
		{proto.AttentionReview, attentions{proto.AttentionWorking, proto.AttentionDone}, proto.AttentionWorking},
		{proto.AttentionWorking, attentions{proto.AttentionWorking, proto.AttentionSilent}, proto.AttentionSilent},
		{proto.AttentionSilent, attentions{proto.AttentionLimit}, proto.AttentionLimit},
		{proto.AttentionError, attentions{proto.AttentionWorking}, proto.AttentionError},
		// A child's own end is its parent's business.
		{proto.AttentionWorking, attentions{proto.AttentionError}, proto.AttentionWorking},
		{proto.AttentionReview, attentions{proto.AttentionError, proto.AttentionReview}, proto.AttentionReview},
		{proto.AttentionDone, nil, proto.AttentionDone},
	} {
		if got := teamAttention(c.root, c.children); got != c.want {
			t.Errorf("%s with %v gives %s, want %s", c.root, c.children, got, c.want)
		}
	}
}
