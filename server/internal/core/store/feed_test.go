package store

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"calin/internal/proto"
)

type announced struct {
	proto.Session
	at time.Time
}

// upserts collects what the feed announces until it is quiet for two intervals.
func upserts(t *testing.T, updates *Live[Feed]) (seen []announced) {
	t.Helper()
	for {
		quiet, cancel := context.WithTimeout(ctx, 2*upsertInterval)
		update, err := updates.Next(quiet)
		cancel()
		if err == context.DeadlineExceeded {
			return seen
		}
		check(t, err)
		seen = append(seen, announced{*update.Session, time.Now()})
	}
}

func heads(seen []announced, sessionID string) (heads []uint64) {
	for i := range seen {
		if seen[i].ID == sessionID {
			heads = append(heads, seen[i].HeadSeq)
		}
	}
	return heads
}

// feedTest runs with a store and its feed on a clock that moves only when everybody waits.
func feedTest(t *testing.T, do func(t *testing.T, s *Store, updates *Live[Feed])) {
	synctest.Test(t, func(t *testing.T) {
		s := open(t, t.TempDir())
		_, updates, err := s.SubscribeSessions(ctx)
		check(t, err)
		defer updates.Close()
		do(t, s, updates)
	})
}

func nextSession(t *testing.T, updates *Live[Feed]) *proto.Session {
	t.Helper()
	update := next(t, updates)
	if update.Session == nil {
		t.Fatal("the update is not about a session")
	}
	return update.Session
}

func TestSessionUpsertsFollowCreationAndStatusChanges(t *testing.T) {
	feedTest(t, func(t *testing.T, s *Store, updates *Live[Feed]) {
		first := create(s, "first")
		same(t, nextSession(t, updates), first)
		add(s, first.ID, "", message("hello"))
		add(s, first.ID, "", status(proto.SessionStatusRunning))
		upserted := nextSession(t, updates)
		if upserted.ID != first.ID || upserted.Status != proto.SessionStatusRunning || upserted.HeadSeq != 2 {
			t.Errorf("announced as %s", wire(upserted))
		}
		s.WorkChanged("repo-api")
		if update := next(t, updates); update.WorkChanged == nil || *update.WorkChanged != "repo-api" {
			t.Errorf("announced %+v", update)
		}
		s.UpdateChanged(proto.UpdateStatus{Version: "1.0.0"})
		if update := next(t, updates); update.Update == nil || update.Update.Version != "1.0.0" {
			t.Errorf("announced %+v", update)
		}
	})
}

func TestAChildThatWaitsOnTheUserAnnouncesItsRootToo(t *testing.T) {
	feedTest(t, func(t *testing.T, s *Store, updates *Live[Feed]) {
		root := create(s, "root")
		add(s, root.ID, "", status(proto.SessionStatusReview))
		child := must(s.CreateSession(ctx, newChild(root)))
		upserts(t, updates)

		wantAnnounced := func(id string, attention proto.Attention) *proto.Session {
			t.Helper()
			session := nextSession(t, updates)
			if session.ID != id || *session.Attention != attention {
				t.Errorf("announced %s, want %s of %s", wire(session), attention, id)
			}
			return session
		}
		add(s, child.ID, "", waiting("limit"))
		wantAnnounced(child.ID, proto.AttentionLimit)
		// The root's own is still review: the team view is what changed.
		if root := wantAnnounced(root.ID, proto.AttentionLimit); root.Status != proto.SessionStatusReview {
			t.Errorf("the root is %s", root.Status)
		}
		add(s, child.ID, "", status(proto.SessionStatusReview))
		wantAnnounced(child.ID, proto.AttentionReview)
		wantAnnounced(root.ID, proto.AttentionReview)
	})
}

func TestASessionInReviewWorksWhileBackgroundWorkRuns(t *testing.T) {
	feedTest(t, func(t *testing.T, s *Store, updates *Live[Feed]) {
		id := create(s, "bg").ID
		add(s, id, "", spawned(agent("lead", id)))
		add(s, id, "", status(proto.SessionStatusReview))
		upserts(t, updates)
		want := func(attention proto.Attention) {
			t.Helper()
			if got := *detailOf(s, id).Session.Attention; got != attention {
				t.Errorf("the attention is %s, want %s", got, attention)
			}
		}
		want(proto.AttentionReview)
		// A subagent left running makes the task work again, and the list hears of it.
		add(s, id, "", spawned(subagent("sub", id)))
		if got := *nextSession(t, updates).Attention; got != proto.AttentionWorking {
			t.Errorf("announced as %s", got)
		}
		want(proto.AttentionWorking)
		// Its end, with no status change of the session, is pushed at once.
		add(s, id, "sub", agentStatus(proto.AgentStatusDone))
		if got := *nextSession(t, updates).Attention; got != proto.AttentionReview {
			t.Errorf("announced as %s", got)
		}
	})
}

func TestAnAttachedRepoIsAnnouncedAtOnce(t *testing.T) {
	feedTest(t, func(t *testing.T, s *Store, updates *Live[Feed]) {
		id := create(s, "attach").ID
		repo := sessionRepo(id, "api", true)
		// Both come within the interval that the creation started. The attach is announced anyway;
		// the message is owed until the interval is over.
		add(s, id, "", attached(repo))
		add(s, id, "", message("hello"))
		seen := upserts(t, updates)
		same(t, heads(seen, id), []uint64{0, 1, 2})
		same(t, seen[1].AttachedRepos, summaries([]proto.SessionRepo{repo}))
		if after := seen[2].at.Sub(seen[1].at); after != upsertInterval {
			t.Errorf("the message was announced after %v", after)
		}
	})
}

func TestManualTodosAreAnnouncedAtOnce(t *testing.T) {
	feedTest(t, func(t *testing.T, s *Store, updates *Live[Feed]) {
		id := create(s, "check").ID
		start := time.Now()
		add(s, id, "", &proto.EventStepsSet{Steps: []proto.Step{{
			Title: "First", State: proto.StepStateNeedsUser,
			Todos: []proto.StepTodo{&proto.StepTodoManual{ID: "x", Text: "Test"}},
		}}})
		add(s, id, "", &proto.EventTodoChanged{Todo: proto.SetTodoRequest{Step: "First", ID: "x", Done: true}})
		add(s, id, "", status(proto.SessionStatusRunning))
		seen := upserts(t, updates)
		same(t, heads(seen, id), []uint64{0, 1, 2, 3})
		if last := seen[3].at; last != start {
			t.Errorf("the last came after %v", last.Sub(start))
		}
	})
}

func TestAnOwedUpsertComesOnceItsIntervalIsOverAndOnlyForSessionsWithNews(t *testing.T) {
	feedTest(t, func(t *testing.T, s *Store, updates *Live[Feed]) {
		created := make(map[string]time.Time)
		announce := func(prompt string) string {
			id := create(s, prompt).ID
			created[id] = time.Now()
			return id
		}
		early := announce("early")
		time.Sleep(upsertInterval / 2)
		late, quiet := announce("late"), announce("quiet")
		// Each event comes too soon after its session was announced: both are owed.
		add(s, early, "", message("hello"))
		add(s, late, "", message("hello"))
		seen := upserts(t, updates)
		same(t, [][]uint64{heads(seen, early), heads(seen, late), heads(seen, quiet)}, [][]uint64{{0, 1}, {0, 1}, {0}})
		// Each owed upsert waits for its own interval, not for the first one due.
		for _, session := range seen {
			if wait := session.at.Sub(created[session.ID]); session.HeadSeq == 1 && wait != upsertInterval {
				t.Errorf("%s was announced after %v", session.Title, wait)
			}
		}
		// The first event of a quiet session is announced at once, the next one when its interval
		// is over.
		add(s, early, "", message("hello"))
		add(s, early, "", message("hello"))
		same(t, heads(upserts(t, updates), early), []uint64{2, 3})
	})
}

func TestUpsertsAreThrottledWhileEventsArriveAndEndOnTheNewest(t *testing.T) {
	feedTest(t, func(t *testing.T, s *Store, updates *Live[Feed]) {
		const burst = 300
		id, other := create(s, "busy").ID, create(s, "quiet").ID
		upserts(t, updates)
		for range burst {
			add(s, id, "", message("hello"))
			time.Sleep(10 * time.Millisecond)
		}
		// One at the start, one per interval the burst spans, the last with the newest event.
		seen := upserts(t, updates)
		same(t, len(seen), 4)
		if last := seen[3]; last.HeadSeq != burst || last.UpdatedAt != detailOf(s, id).Session.UpdatedAt {
			t.Errorf("the last one is %s", wire(last.Session))
		}
		if !slices.IsSortedFunc(seen, func(a, b announced) int { return int(a.HeadSeq) - int(b.HeadSeq) }) {
			t.Errorf("announced out of order: %v", heads(seen, id))
		}

		// After a quiet spell the first event is announced without delay. The next one is owed,
		// and a status change is announced at once and settles it: nothing follows the status.
		add(s, id, "", message("hello"))
		add(s, id, "", message("hello"))
		add(s, id, "", status(proto.SessionStatusRunning))
		seen = upserts(t, updates)
		same(t, heads(seen, id), []uint64{burst + 1, burst + 3})
		if seen[1].Status != proto.SessionStatusRunning {
			t.Errorf("the last one is %s", seen[1].Status)
		}
		same(t, heads(seen, other), []uint64(nil))
	})
}
