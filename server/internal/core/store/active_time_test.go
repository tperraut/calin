package store

import (
	"testing"

	"calin/internal/proto"
)

// at is a change of a session's status, at a time in milliseconds.
type at struct {
	ts     int64
	status proto.SessionStatus
}

// writeLog fills the log of a new session of a closed store.
func writeLog(t *testing.T, s *Store, sessionID string, changes ...at) {
	t.Helper()
	for i, change := range changes {
		appendToLog(t, s, sessionID, wire(&proto.Event{
			ID: sessionID + "-" + string(rune('a'+i)), SessionID: sessionID, Seq: uint64(i) + 1, TS: change.ts,
			Body: status(change.status),
		})+"\n")
	}
}

func working(spent, since int64) *proto.ActiveTime {
	return &proto.ActiveTime{SpentMS: spent, RunningSince: &since}
}

func stopped(spent, at int64) *proto.ActiveTime {
	return &proto.ActiveTime{SpentMS: spent, StoppedAt: &at}
}

func activeTime(s *Store, sessionID string) *proto.ActiveTime {
	return detailOf(s, sessionID).Session.ActiveTime
}

func TestReplayCountsOverlappingWorkOncePerTaskAndSeparatelyPerMember(t *testing.T) {
	s := open(t, t.TempDir())
	child := func(parent *proto.Session) *proto.Session { return must(s.CreateSession(ctx, newChild(parent))) }
	root := create(s, "task")
	first, sibling := child(root), child(root)
	nested, other := child(first), create(s, "other")
	check(t, s.Close())
	writeLog(t, s, root.ID, at{1, proto.SessionStatusQueued}, at{10, proto.SessionStatusPreparing},
		at{15, proto.SessionStatusRunning}, at{20, proto.SessionStatusRunning}, at{30, proto.SessionStatusWaiting},
		at{50, proto.SessionStatusRunning}, at{60, proto.SessionStatusCancelled},
		at{100, proto.SessionStatusRunning}, at{115, proto.SessionStatusReview})
	writeLog(t, s, first.ID, at{20, proto.SessionStatusRunning}, at{40, proto.SessionStatusFailed},
		at{90, proto.SessionStatusRunning}, at{110, proto.SessionStatusDone})
	writeLog(t, s, sibling.ID, at{23, proto.SessionStatusRunning}, at{25, proto.SessionStatusShipping},
		at{80, proto.SessionStatusRunning}, at{90, proto.SessionStatusDone})
	writeLog(t, s, nested.ID, at{35, proto.SessionStatusRunning}, at{48, proto.SessionStatusWaiting},
		at{105, proto.SessionStatusPreparing})
	writeLog(t, s, other.ID, at{5, proto.SessionStatusRunning})

	s = open(t, s.home.Root())
	listed := make(map[string]proto.Session)
	for _, session := range must(s.Sessions(ctx)) {
		listed[session.ID] = session
	}
	all := must(readIntervals(s.db, ofTree, root.ID))
	for _, c := range []struct {
		id         string
		own, shown *proto.ActiveTime
	}{
		{root.ID, stopped(45, 115), working(48, 80)},
		{first.ID, stopped(40, 110), stopped(40, 110)},
		{sibling.ID, stopped(12, 90), stopped(12, 90)},
		{nested.ID, working(13, 105), working(13, 105)},
	} {
		same(t, all.own(c.id), c.own)
		session := detailOf(s, c.id).Session
		same(t, session.ActiveTime, c.shown)
		same(t, listed[c.id], session)
	}
}

func TestActiveTimeUpdatesLiveWhileTheRootStillWaitsForAnAnswer(t *testing.T) {
	feedTest(t, func(t *testing.T, s *Store, updates *Live[Feed]) {
		root := create(s, "task")
		same(t, root.ActiveTime, proto.ActiveTime{})
		add(s, root.ID, "", status(proto.SessionStatusWaiting))
		child := must(s.CreateSession(ctx, newChild(root)))
		upserts(t, updates)
		start := add(s, child.ID, "", status(proto.SessionStatusRunning)).TS
		stop := add(s, child.ID, "", status(proto.SessionStatusCancelled)).TS
		for _, want := range []*proto.ActiveTime{working(0, start), stopped(stop-start, stop)} {
			for _, id := range []string{child.ID, root.ID} {
				session := nextSession(t, updates)
				same(t, session.ID, id)
				same(t, session.ActiveTime, want)
				if id == root.ID {
					same(t, session.Attention, proto.AttentionQuestion)
				}
			}
		}
	})
}

func TestASiblingStartingAfterAClockResetPreservesTheEarlierWork(t *testing.T) {
	s := open(t, t.TempDir())
	task := create(s, "task")
	first, second := must(s.CreateSession(ctx, newChild(task))), must(s.CreateSession(ctx, newChild(task)))
	check(t, s.Close())
	writeLog(t, s, first.ID, at{0, proto.SessionStatusRunning}, at{300, proto.SessionStatusReview},
		at{60, proto.SessionStatusRunning}, at{100, proto.SessionStatusReview})
	writeLog(t, s, second.ID, at{110, proto.SessionStatusRunning})

	s = open(t, s.home.Root())
	same(t, activeTime(s, task.ID), working(340, 110))
	stop := add(s, second.ID, "", status(proto.SessionStatusReview)).TS
	for _, session := range must(s.Sessions(ctx)) {
		if session.ID == task.ID {
			same(t, session.ActiveTime, stopped(340+stop-110, stop))
		}
	}
}

func TestResumingAfterAClockChangeKeepsCompletedWorkAndPinningPreservesTheStop(t *testing.T) {
	s := open(t, t.TempDir())
	task := create(s, "task")
	child := must(s.CreateSession(ctx, newChild(task)))
	check(t, s.Close())
	writeLog(t, s, child.ID, at{0, proto.SessionStatusRunning}, at{300, proto.SessionStatusReview},
		at{180, proto.SessionStatusRunning})

	s = open(t, s.home.Root())
	same(t, activeTime(s, task.ID), working(300, 180))
	stop := add(s, child.ID, "", status(proto.SessionStatusReview)).TS
	add(s, task.ID, "", &proto.EventSessionPinned{Pinned: true})
	same(t, activeTime(s, task.ID), stopped(300+stop-180, stop))
}
