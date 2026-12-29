package store

import (
	"fmt"
	"os"
	"testing"

	"calin/internal/core"
	"calin/internal/proto"
)

func conversation(s *Store, sessionID string) *proto.ConversationSnapshot {
	return must(s.Conversation(ctx, sessionID, false))
}

func addMessages(s *Store, sessionID string, count int) {
	for i := range count {
		add(s, sessionID, "", message(fmt.Sprintf("message %d", i)))
	}
}

func startsWith[T any](t *testing.T, all []proto.Event, first []T) {
	t.Helper()
	if len(all) < len(first) {
		t.Fatalf("%d events, want at least %d", len(all), len(first))
	}
	same(t, all[:len(first)], first)
}

func sequence(events []proto.Event) (seqs []uint64) {
	for i := range events {
		seqs = append(seqs, events[i].Seq)
	}
	return seqs
}

func TestConversationKeepsOpenRowsAndTheirCausesAcrossTheCut(t *testing.T) {
	s := open(t, t.TempDir())
	id := create(s, "p").ID
	add(s, id, "", &proto.EventMessageReceived{Message: letter(
		"brief", proto.MessageKindDispatch, end{"parent", "P"}, end{id, "L"}, "start")})
	queued := add(s, id, "", message("message 0"))
	request := permissionRequested("check").(*proto.EventPermissionRequested)
	request.Request.ItemID = new("call")
	for _, body := range []proto.EventBody{
		&proto.EventInputQueued{InputID: queued.ID, Until: proto.InputWaitTurnEnd},
		&proto.EventQuestionAsked{Question: proto.Question{ID: "q", Text: "Why?"}},
		started("call", proto.ToolKindExecute, "run"),
		request,
		outputDelta("call", "partial"),
		&proto.EventPlanUpdated{},
	} {
		add(s, id, "L", body)
	}
	pending := readLog(t, s, id)
	addMessages(s, id, 61)
	recent := conversation(s, id)
	if !recent.HasOlder || recent.RecentFrom != uint64(len(pending))+2 {
		t.Fatalf("recent from %d, older %v", recent.RecentFrom, recent.HasOlder)
	}
	startsWith(t, recent.Events, pending)
	for i := range recent.Events[1:] {
		if recent.Events[i].Seq >= recent.Events[i+1].Seq {
			t.Fatalf("out of order: %v", sequence(recent.Events))
		}
	}

	s = reopenedWithV23Index(t, s, id)
	same(t, conversation(s, id), recent)
	next := add(s, id, "L", outputDelta("call", "partial"))
	same(t, backlog(t, s, id, recent.HeadSeq), []*proto.Event{next})
	for _, body := range []proto.EventBody{
		resolved("check"),
		completed("call", proto.ToolKindExecute, "run"),
		&proto.EventInputHanded{InputID: queued.ID},
		&proto.EventQuestionAnswered{QuestionID: "q", Answer: "ok", By: proto.DecisionSourceUser},
	} {
		add(s, id, "L", body)
	}
	closed := conversation(s, id)
	if len(closed.Events) != 62 {
		t.Fatalf("%d events", len(closed.Events))
	}
	same(t, closed.Events[:2], []*proto.Event{pending[0], pending[len(pending)-1]})
	if last := closed.Events[61].Seq; closed.HeadSeq <= last {
		t.Errorf("the head %d is not after %d", closed.HeadSeq, last)
	}
	full := must(s.Conversation(ctx, id, true))
	same(t, full.Events, readLog(t, s, id))
	same(t, []uint64{closed.Prompts, closed.Questions, full.Prompts, full.Questions, full.RecentFrom},
		[]uint64{62, 1, 62, 1, 1})
}

func reopenedWithV23Index(t *testing.T, s *Store, sessionID string) *Store {
	t.Helper()
	check(t, s.Close())
	log := must(os.ReadFile(s.home.LogPath(sessionID)))
	db := must(openDatabase(s.home.DBPath()))
	check(t, db.script(`ALTER TABLE events DROP COLUMN conversation_key;
         ALTER TABLE events DROP COLUMN tool_item_id;
         ALTER TABLE events DROP COLUMN item_kind;
         PRAGMA user_version = 23;`))
	check(t, db.close())
	s = open(t, s.home.Root())
	if string(must(os.ReadFile(s.home.LogPath(sessionID)))) != string(log) {
		t.Fatal("the log changed")
	}
	return s
}

func TestConversationReadsACompactTailFromALongReindexedLog(t *testing.T) {
	s := open(t, t.TempDir())
	id := create(s, "long").ID
	check(t, s.Close())
	lines := []line{
		{0, "", attached(sessionRepo(id, "api", true))}, {1, "", status(proto.SessionStatusRunning)},
	}
	output := string(make([]byte, 400))
	for i := range int64(797) {
		key := fmt.Sprintf("call-%d", i+1)
		first, last := started(key, proto.ToolKindRead, "file"), completed(key, proto.ToolKindRead, "file")
		if i%2 == 0 {
			summary := proto.Item{ID: key, Status: proto.ItemStatusRunning, Content: &proto.ContentText{Text: "Summary"}}
			first = &proto.EventItemStarted{Item: summary}
			summary.Status = proto.ItemStatusCompleted
			last = &proto.EventItemCompleted{Item: summary}
		}
		lines = append(lines, line{i, "lead", first})
		for range 8 {
			lines = append(lines, line{i, "lead", outputDelta(key, output)})
		}
		lines = append(lines, line{i, "lead", last}, line{i, "lead", &proto.EventPlanUpdated{}},
			line{i, "lead", &proto.EventContextUsage{UsedTokens: uint64(i) + 1, MaxTokens: 1000}})
	}
	writeLog(t, s, id, lines...)
	recent := conversation(open(t, s.home.Root()), id)
	if recent.HeadSeq != 9566 || !recent.HasOlder || len(recent.Events) != 2+60*2+2 {
		t.Fatalf("head %d, older %v, %d events", recent.HeadSeq, recent.HasOlder, len(recent.Events))
	}
	seqs := sequence(recent.Events)
	same(t, append(seqs[:3:3], seqs[122:]...), []uint64{1, 2, 9566 - 60*12 + 1, 9565, 9566})
}

func TestConversationKeepsCompleteToolRunsAndTheLeadPageBeforeABusySubagent(t *testing.T) {
	s := open(t, t.TempDir())
	id := create(s, "p").ID
	check(t, s.Close())
	lines := []line{{0, "", spawned(agent("L", id))}}
	for i := range int64(70) {
		lines = append(lines, line{i, "", message(fmt.Sprintf("message %d", i))})
	}
	for i := range int64(80) {
		lines = append(lines, line{80 + i, "L", completed(fmt.Sprintf("t%d", i), proto.ToolKindRead, "do")})
	}
	lines = append(lines, line{160, "L", completed("delegate", proto.ToolKindTask, "do")},
		line{161, "L", helper("S", id, "L", "helper")})
	for i := range int64(80) {
		lines = append(lines, line{162 + i, "S", completed(fmt.Sprintf("s%d", i), proto.ToolKindRead, "do")})
	}
	writeLog(t, s, id, lines...)
	s = open(t, s.home.Root())
	recent := conversation(s, id)
	tail := readLog(t, s, id)[42:]
	if !recent.HasOlder || recent.RecentFrom > 43 || len(recent.Events) < len(tail) {
		t.Fatalf("recent from %d, older %v, %d events", recent.RecentFrom, recent.HasOlder, len(recent.Events))
	}
	same(t, recent.Events[len(recent.Events)-len(tail):], tail)
}

func TestConversationStopsAtTheRecentSubagentsOwnDelegation(t *testing.T) {
	s := open(t, t.TempDir())
	id := create(s, "p").ID
	add(s, id, "", spawned(agent("L", id)))
	for _, c := range []struct {
		name    string
		named   bool
		prompts uint64
	}{{"early", false, 175}, {"recent", true, 350}} {
		addMessages(s, id, 100)
		call := add(s, id, "L", started(c.name, proto.ToolKindTask, "delegate"))
		if spawn := helper(c.name, id, "L", "helper"); c.named {
			addAfter(s, id, "L", call.ID, spawn)
		} else {
			add(s, id, "L", spawn)
		}
		addMessages(s, id, 75)
		add(s, id, c.name, completed("read-"+c.name, proto.ToolKindRead, "file"))
		add(s, id, "L", completed(c.name, proto.ToolKindTask, "delegate"))
		recent := conversation(s, id)
		shown := 0
		for i := range recent.Events {
			if _, ok := recent.Events[i].Body.(*proto.EventUserMessage); ok {
				shown++
			}
		}
		if recent.RecentFrom != call.Seq || !recent.HasOlder || recent.Prompts != c.prompts || shown != 75 {
			t.Fatalf("%s: from %d (the call is %d), older %v, %d prompts, %d shown", c.name,
				recent.RecentFrom, call.Seq, recent.HasOlder, recent.Prompts, shown)
		}
	}
}

func TestConversationKeepsOlderLocationsAndErrorsAsContext(t *testing.T) {
	s := open(t, t.TempDir())
	id := create(s, "p").ID
	read := toolItem("read", proto.ToolKindRead, "file", proto.ItemStatusCompleted)
	read.Content.(*proto.ContentTool).Locations = []string{"/repo/file.rs"}
	add(s, id, "", &proto.EventItemCompleted{Item: read})
	add(s, id, "", &proto.EventError{Message: "Limit"})
	context := readLog(t, s, id)
	addMessages(s, id, 65)
	recent := conversation(s, id)
	startsWith(t, recent.Events, context)
	if recent.RecentFrom != 8 {
		t.Errorf("recent from %d", recent.RecentFrom)
	}
}

func TestConversationRetainsItemOrderButSkipsReplacedDeltasAndWithdrawals(t *testing.T) {
	s := open(t, t.TempDir())
	id := create(s, "p").ID
	start, end := started("x", proto.ToolKindExecute, "run"), completed("x", proto.ToolKindExecute, "run")
	user := add(s, id, "", message("message 1"))
	for _, body := range []proto.EventBody{
		start, end, start, outputDelta("x", "out"), &proto.EventInputWithdrawn{InputID: user.ID}, end,
	} {
		add(s, id, "", body)
	}
	all := readLog(t, s, id)
	same(t, conversation(s, id), &proto.ConversationSnapshot{
		HeadSeq: 7, RecentFrom: 1, Events: []proto.Event{*all[1], *all[6]}, Prompts: 1,
	})
}

func TestConversationKeepsUsageOnBothSidesOfCounterResetsAfterReindexing(t *testing.T) {
	s := open(t, t.TempDir())
	id := create(s, "p").ID
	check(t, s.Close())
	sample := func(ts int64, agent string, tokens uint64) line {
		return line{ts, agent, &proto.EventUsage{TokensIn: tokens}}
	}
	writeLog(t, s, id, sample(1, "a", 20), sample(2, "a", 30), sample(3, "b", 40), sample(4, "a", 1),
		sample(5, "a", 2), sample(6, "a", 50))
	recent := conversation(open(t, s.home.Root()), id)
	same(t, sequence(recent.Events), []uint64{2, 3, 4, 6})
	if recent.HasOlder {
		t.Error("nothing is older")
	}
}

func TestFoldLogReadsTheFirstEventsAndRefusesAShorterLog(t *testing.T) {
	s := open(t, t.TempDir())
	id := create(s, "p").ID
	addMessages(s, id, 3)
	var seen []*proto.Event
	keep := func(event *proto.Event) { seen = append(seen, event) }
	check(t, s.FoldLog(id, 2, keep))
	same(t, seen, readLog(t, s, id)[:2])
	err := s.FoldLog(id, 4, keep)
	wantKind(t, err, core.Corrupt)
	if want := "the log of session " + id + " is corrupt: it ends at event 3 of 4"; err.Error() != want {
		t.Errorf("got %q", err)
	}
}
