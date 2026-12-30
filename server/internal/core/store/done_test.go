package store

import (
	"testing"

	"calin/internal/proto"
)

func movedTo(status proto.SessionStatus, merged ...proto.WorkRef) proto.EventBody {
	return &proto.EventSessionStatus{Status: status, Merged: &merged}
}

func mergedPull(number uint32) proto.WorkRef {
	return proto.WorkRef{RepoID: "repo-api", Kind: proto.WorkKindPullRequest, Number: number}
}

func TestTheLastMoveToOrFromDoneSaysWhatWasMerged(t *testing.T) {
	s := open(t, t.TempDir())
	id := create(s, "task").ID
	add(s, id, "", status(proto.SessionStatusReview))
	if last := must(s.LastDone(ctx, id)); last != nil {
		t.Fatalf("never done, and yet %v", last)
	}
	older := add(s, id, "", status(proto.SessionStatusDone))
	same(t, must(s.LastDone(ctx, id)), &LastDone{At: older.TS})
	add(s, id, "", movedTo(proto.SessionStatusDone))
	same(t, must(s.LastDone(ctx, id)).Merged, &[]proto.WorkRef{})
	left := add(s, id, "", movedTo(proto.SessionStatusRunning, mergedPull(7)))
	add(s, id, "", status(proto.SessionStatusReview))
	want := &LastDone{At: left.TS, Merged: &[]proto.WorkRef{mergedPull(7)}}
	same(t, must(s.LastDone(ctx, id)), want)
	same(t, must(rebuilt(t, s).LastDone(ctx, id)), want)
}

func TestAnEventWrittenForAnEarlierMomentLeavesTheListInOrder(t *testing.T) {
	s := open(t, t.TempDir())
	id := create(s, "old").ID
	at := add(s, id, "", status(proto.SessionStatusFailed)).TS
	tick()
	moved := must(s.Append(ctx, id, EventDraft{Body: movedTo(proto.SessionStatusDone), TS: at}))
	if moved.TS != at {
		t.Fatalf("written at %d, not %d", moved.TS, at)
	}
	before := detailOf(s, id).Session
	same(t, []any{before.Status, before.UpdatedAt}, []any{proto.SessionStatusDone, at})
	same(t, detailOf(rebuilt(t, s), id).Session, before)
}
