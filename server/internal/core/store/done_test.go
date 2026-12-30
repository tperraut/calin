package store

import (
	"errors"
	"os"
	"strings"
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

func TestHowTheWorkOfARunEndedOutlivesDoneAndUnarchiving(t *testing.T) {
	s := open(t, t.TempDir())
	automated := func(states ...proto.SessionStatus) string {
		wanted := newSession("run")
		wanted.AutomationID = new("nightly")
		id := must(s.CreateSession(ctx, wanted)).ID
		for _, state := range states {
			add(s, id, "", status(state))
		}
		return id
	}
	running, review, failed, done := proto.SessionStatusRunning, proto.SessionStatusReview, proto.SessionStatusFailed, proto.SessionStatusDone
	want := map[string]proto.SessionStatus{
		automated(running, failed):                                      failed,
		automated(running, failed, done):                                failed,
		automated(running, failed, done, review):                        failed,
		automated(running, failed, done, review, done, review):          failed,
		automated(running, failed, done, review, running, review):       review,
		automated(running, failed, done, review, running, review, done): review,
		automated(running, review, done, running):                       running,
	}
	add(s, create(s, "by hand").ID, "", status(failed))
	same(t, must(s.RunOutcomes(ctx)), want)
}

func TestATaskTakesAsLongAsItsWorkNotUntilItIsDone(t *testing.T) {
	s := open(t, t.TempDir())
	task := create(s, "task")
	check(t, s.Close())
	start := task.CreatedAt
	writeLog(t, s, task.ID,
		line{start, "", spawnedOn("a", task.ID, "claude", nil)},
		line{start, "a", reported(0.25, 30, 2)},
		at(start+3, proto.SessionStatusRunning),
		at(start+6, proto.SessionStatusReview),
		at(start+90, proto.SessionStatusDone),
		at(start+95, proto.SessionStatusReview))
	m := currentUsage(open(t, s.home.Root()),
		&UsageQuery{From: start, To: start + 100, By: proto.UsageBySession, Zone: testZone})
	same(t, m.MedianDurationMS, new(6.0))
}

func TestAReturnFromTheQueueIsNoWork(t *testing.T) {
	const running, review, queued = proto.SessionStatusRunning, proto.SessionStatusReview, proto.SessionStatusQueued
	const failed, waiting, done = proto.SessionStatusFailed, proto.SessionStatusWaiting, proto.SessionStatusDone
	for name, one := range map[string]struct {
		states []proto.SessionStatus
		ended  proto.SessionStatus
		after  float64
	}{
		"taken back in review":             {[]proto.SessionStatus{running, review, queued, review}, review, 20},
		"taken back when done":             {[]proto.SessionStatus{running, review, done, queued, done}, review, 20},
		"taken back once unarchived":       {[]proto.SessionStatus{running, failed, done, review, queued, review}, failed, 20},
		"taken back after a failure":       {[]proto.SessionStatus{running, failed, queued, failed, done}, failed, 20},
		"at rest while it waited its turn": {[]proto.SessionStatus{running, waiting, queued, review}, review, 40},
		"stopped before it ran":            {[]proto.SessionStatus{queued, proto.SessionStatusCancelled}, proto.SessionStatusCancelled, 20},
	} {
		t.Run(name, func(t *testing.T) {
			s := open(t, t.TempDir())
			wanted := newSession("run")
			wanted.AutomationID = new("nightly")
			task := must(s.CreateSession(ctx, wanted))
			add(s, task.ID, "", spawnedOn("a", task.ID, "claude", nil))
			add(s, task.ID, "a", reported(0.25, 30, 2))
			for i, state := range one.states {
				must(s.Append(ctx, task.ID, EventDraft{Body: status(state), TS: task.CreatedAt + int64(i+1)*10}))
			}
			m := currentUsage(s, &UsageQuery{From: task.CreatedAt, To: task.CreatedAt + 60_000, By: proto.UsageBySession, Zone: testZone})
			same(t, m.MedianDurationMS, &one.after)
			same(t, must(s.RunOutcomes(ctx)), map[string]proto.SessionStatus{task.ID: one.ended})
		})
	}
}

func TestALaterTurnDoesNotChangeTheDurationOfAnEarlierPeriod(t *testing.T) {
	s := open(t, t.TempDir())
	task := create(s, "task")
	add(s, task.ID, "", spawnedOn("a", task.ID, "claude", nil))
	add(s, task.ID, "a", reported(0.25, 30, 2))
	for i, state := range []proto.SessionStatus{proto.SessionStatusRunning, proto.SessionStatusReview, proto.SessionStatusQueued, proto.SessionStatusRunning} {
		must(s.Append(ctx, task.ID, EventDraft{Body: status(state), TS: task.CreatedAt + int64(i+1)*100}))
	}
	m := currentUsage(s, &UsageQuery{From: task.CreatedAt, To: task.CreatedAt + 350, By: proto.UsageBySession, Zone: testZone})
	same(t, m.MedianDurationMS, nil)
}

func TestAnEventIsRefusedOnceTheTeamItWasDecidedOnMoved(t *testing.T) {
	s := open(t, t.TempDir())
	root := create(s, "task")
	child := must(s.CreateSession(ctx, newChild(root)))
	other := create(s, "another task")
	team := func() map[string]uint64 {
		return map[string]uint64{root.ID: detailOf(s, root.ID).Session.HeadSeq, child.ID: detailOf(s, child.ID).Session.HeadSeq}
	}
	decide := func(team map[string]uint64) error {
		_, err := s.Append(ctx, root.ID, EventDraft{Body: movedTo(proto.SessionStatusDone), Team: team})
		return err
	}
	for name, move := range map[string]func(){
		"the task itself": func() { add(s, root.ID, "", message("more")) },
		"a child":         func() { add(s, child.ID, "", status(proto.SessionStatusRunning)) },
		"a new child":     func() { must(s.CreateSession(ctx, newChild(root))) },
	} {
		before := team()
		move()
		head := detailOf(s, root.ID).Session.HeadSeq
		if err := decide(before); !errors.Is(err, ErrTeamMoved) {
			t.Errorf("%s moved: %v", name, err)
		}
		if got := detailOf(s, root.ID).Session.HeadSeq; got != head {
			t.Errorf("%s moved, and yet event %d was written", name, got)
		}
		if name == "a new child" {
			return
		}
		before = team()
		add(s, other.ID, "", message("elsewhere"))
		check(t, decide(before))
	}
}

func TestALogWithAStatusThisBuildNoLongerKnowsIsReadAndWrittenOn(t *testing.T) {
	s := open(t, t.TempDir())
	id := create(s, "shipped").ID
	add(s, id, "", status(proto.SessionStatusReview))
	add(s, id, "", status(proto.SessionStatusQueued))
	queued := add(s, id, "", &proto.EventInputQueued{InputID: "i1", Until: proto.InputWaitSlot})
	add(s, id, "", status(proto.SessionStatusReview))
	check(t, s.Close())
	path := s.home.LogPath(id)
	log := string(must(os.ReadFile(path)))
	log = strings.Replace(log, `"status":"queued"`, `"status":"shipping"`, 1)
	log = strings.Replace(log, `"until":"slot"`, `"until":"shipping"`, 1)
	check(t, os.WriteFile(path, []byte(log), 0o666))
	check(t, os.Remove(s.home.DBPath()))

	s = open(t, s.home.Root())
	same(t, []any{detailOf(s, id).Session.Status, detailOf(s, id).Session.HeadSeq}, []any{proto.SessionStatusReview, 4})
	events := backlog(t, s, id, 0)
	same(t, []any{events[1].Body, events[2].Body, events[2].ID}, []any{&proto.EventIgnored{}, &proto.EventIgnored{}, queued.ID})
	same(t, add(s, id, "", status(proto.SessionStatusRunning)).Seq, 5)
}
