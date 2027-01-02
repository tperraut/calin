package store

import (
	"testing"
	"testing/synctest"
	"time"

	"calin/internal/proto"
)

// quietLead is a session whose lead began a turn and said one thing.
func quietLead(s *Store) string {
	id := create(s, "work").ID
	add(s, id, "", status(proto.SessionStatusRunning))
	add(s, id, "", spawned(agent("lead", id)))
	add(s, id, "lead", startedText("i1"))
	return id
}

func startedText(id string) proto.EventBody {
	return &proto.EventItemStarted{Item: proto.Item{ID: id, Status: proto.ItemStatusRunning, Content: &proto.ContentText{}}}
}

func attentionOf(s *Store, id string) proto.Attention { return *detailOf(s, id).Session.Attention }

func TestALeadThatRunsAndSaysNothingIsSilentUntilItSpeaks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := open(t, t.TempDir())
		id := quietLead(s)
		time.Sleep(SilentAfter - time.Minute)
		same(t, attentionOf(s, id), proto.AttentionWorking)
		// What others send the session is not a word of its agent's.
		add(s, id, "", message("are you there?"))
		time.Sleep(time.Minute)
		same(t, attentionOf(s, id), proto.AttentionSilent)
		same(t, *must(s.Sessions(ctx))[0].Attention, proto.AttentionSilent)
		add(s, id, "lead", &proto.EventItemDelta{ItemID: "i1", Delta: &proto.DeltaText{Text: "Yes."}})
		same(t, attentionOf(s, id), proto.AttentionWorking)
	})
}

func TestATurnThatBeginsIsNotSilentForWhatTheLastOneLeft(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := open(t, t.TempDir())
		id := quietLead(s)
		add(s, id, "lead", agentStatus(proto.AgentStatusIdle))
		add(s, id, "", status(proto.SessionStatusReview))
		time.Sleep(2 * SilentAfter)
		same(t, attentionOf(s, id), proto.AttentionReview)
		add(s, id, "", status(proto.SessionStatusRunning))
		add(s, id, "lead", agentStatus(proto.AgentStatusRunning))
		same(t, attentionOf(s, id), proto.AttentionWorking)
		// It never says a word of this turn.
		time.Sleep(SilentAfter)
		same(t, attentionOf(s, id), proto.AttentionSilent)
	})
}

func TestTheTimeATurnOrItsSessionWaitedToRunIsNotSilence(t *testing.T) {
	for name, runs := range map[string]func(s *Store, id, input string){
		"a new session waited for a slot": func(s *Store, id, input string) {
			time.Sleep(2 * SilentAfter)
			add(s, id, "", status(proto.SessionStatusRunning))
			must(s.Append(ctx, id, EventDraft{Body: spawned(agent("lead", id)), ParentID: &input}))
		},
		"a turn waited for a limit to reset": func(s *Store, id, input string) {
			add(s, id, "", status(proto.SessionStatusRunning))
			must(s.Append(ctx, id, EventDraft{Body: spawned(agent("lead", id)), ParentID: &input}))
			add(s, id, "lead", agentStatus(proto.AgentStatusIdle))
			add(s, id, "", waiting(WaitingForReset))
			time.Sleep(2 * SilentAfter)
			add(s, id, "", status(proto.SessionStatusRunning))
			must(s.Append(ctx, id, EventDraft{AgentID: new("lead"), Body: agentStatus(proto.AgentStatusRunning), ParentID: &input}))
		},
		"a first turn in a session that ran": func(s *Store, id, input string) {
			add(s, id, "", status(proto.SessionStatusRunning))
			time.Sleep(2 * SilentAfter)
			must(s.Append(ctx, id, EventDraft{Body: spawned(agent("lead", id)), ParentID: &input}))
		},
		"a turn waited for the user": func(s *Store, id, _ string) {
			add(s, id, "", status(proto.SessionStatusRunning))
			add(s, id, "", spawned(agent("lead", id)))
			add(s, id, "", waiting(WaitingForAnswer))
			time.Sleep(2 * SilentAfter)
			add(s, id, "", status(proto.SessionStatusRunning))
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := open(t, t.TempDir())
				id := create(s, "work").ID
				runs(s, id, add(s, id, "", message("go")).ID)
				same(t, attentionOf(s, id), proto.AttentionWorking)
				time.Sleep(SilentAfter)
				same(t, attentionOf(s, id), proto.AttentionSilent)
			})
		})
	}
}

func TestALeadThatWaitsOnSomethingIsNotSilent(t *testing.T) {
	for name, waits := range map[string]func(s *Store, id string){
		"a tool call": func(s *Store, id string) {
			add(s, id, "lead", &proto.EventItemStarted{Item: proto.Item{ID: "t1", Status: proto.ItemStatusRunning, Content: &proto.ContentTool{Name: "Bash", ToolKind: proto.ToolKindExecute}}})
		},
		"the user":                   func(s *Store, id string) { add(s, id, "", waiting(WaitingForPermission)) },
		"a limit":                    func(s *Store, id string) { add(s, id, "", waiting(WaitingForReset)) },
		"a child, its own turn over": func(s *Store, id string) { add(s, id, "lead", agentStatus(proto.AgentStatusIdle)) },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := open(t, t.TempDir())
				id := quietLead(s)
				waits(s, id)
				time.Sleep(2 * SilentAfter)
				if got := attentionOf(s, id); got == proto.AttentionSilent {
					t.Fatal("shown as silent")
				}
			})
		})
	}
}

func TestASessionThatFallsSilentIsAnnouncedOnceAndItsRootSaysSo(t *testing.T) {
	feedTest(t, func(t *testing.T, s *Store, updates *Live[Feed]) {
		root := create(s, "root")
		child := must(s.CreateSession(ctx, newChild(root)))
		add(s, child.ID, "", status(proto.SessionStatusRunning))
		add(s, child.ID, "", spawned(agent("lead", child.ID)))
		upserts(t, updates)
		check(t, s.AnnounceSilent(ctx))
		same(t, len(upserts(t, updates)), 0)
		time.Sleep(SilentAfter)
		check(t, s.AnnounceSilent(ctx))
		seen := upserts(t, updates)
		same(t, len(seen), 2)
		for _, session := range seen {
			same(t, *session.Attention, proto.AttentionSilent)
		}
		check(t, s.AnnounceSilent(ctx))
		same(t, len(upserts(t, updates)), 0)
		// It speaks and falls silent again: that is news.
		add(s, child.ID, "lead", startedText("i1"))
		same(t, *upserts(t, updates)[0].Attention, proto.AttentionWorking)
		check(t, s.AnnounceSilent(ctx))
		time.Sleep(SilentAfter)
		check(t, s.AnnounceSilent(ctx))
		same(t, len(upserts(t, updates)), 2)
	})
}
