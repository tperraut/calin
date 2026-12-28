package store

import (
	"os"
	"strings"
	"testing"

	"calin/internal/core"
	"calin/internal/proto"
)

func TestTheIndexIsRebuiltFromTheLogs(t *testing.T) {
	s := open(t, t.TempDir())
	ids := populate(s)
	sessions := must(s.Sessions(ctx))
	permissions := must(s.OpenPermissions(ctx, nil))
	if len(permissions) != 2 {
		t.Fatalf("open: %v", permissions)
	}
	var details []*proto.SessionDetail
	var logs [][]*proto.Event
	for i, id := range ids {
		d := detailOf(s, id)
		prompt := []string{"alpha", "beta"}[i]
		want := []proto.SessionStatus{proto.SessionStatusReview, proto.SessionStatusRunning}[i]
		if d.Session.Status != want || *d.Agents[0].NativeSessionID != "native-"+prompt || *d.Agents[0].Model != "mock-2" ||
			*d.Session.Branch != "calin/topic-abc123" {
			t.Errorf("%s is %s", prompt, wire(d))
		}
		same(t, d.Repos, []proto.SessionRepo{sessionRepo(id, "api", true), sessionRepo(id, "web", false)})
		details = append(details, d)
		logs = append(logs, backlog(t, s, id, 0))
	}

	reopened := rebuilt(t, s)
	_, err := s.Sessions(ctx)
	wantKind(t, err, core.Closed)
	same(t, must(reopened.Sessions(ctx)), sessions)
	same(t, must(reopened.OpenPermissions(ctx, nil)), permissions)
	for i, id := range ids {
		same(t, detailOf(reopened, id), details[i])
		same(t, backlog(t, reopened, id, 0), logs[i])
		// Replay from the middle needs the rebuilt byte offsets.
		same(t, backlog(t, reopened, id, 3), logs[i][3:])
		for request, want := range map[string][2]bool{
			"answered": {true, true}, "open": {false, true}, "never asked": {false, false},
		} {
			got, found, err := reopened.PermissionResolved(ctx, id, request)
			if [2]bool{got, found} != want || err != nil {
				t.Errorf("%s: resolved %v, found %v, %v", request, got, found, err)
			}
		}
	}
	// One is in review and the other running: both still hold their repos.
	if !must(reopened.RepoInUse(ctx, "repo-api")) || must(reopened.RepoInUse(ctx, "repo-other")) {
		t.Error("the repos in use are not those of the sessions")
	}
	if event := add(reopened, ids[1], "", message("next")); event.Seq != uint64(len(logs[1]))+1 {
		t.Errorf("appending goes on at %d", event.Seq)
	}
}

func TestASessionWithoutItsMetadataFileIsRebuiltFromItsEvents(t *testing.T) {
	s := open(t, t.TempDir())
	id := populate(s)[0]
	before := detailOf(s, id)
	check(t, os.Remove(s.home.MetaPath(id)))
	after := detailOf(rebuilt(t, s), id)
	same(t, after.Agents, before.Agents)
	// The title was only in the metadata; it falls back to the prompt. The runner comes from the
	// first agent, which spawned after the prompt.
	if after.Session.Title != "message 1" || after.Session.Prompt != "message 1" || after.Session.Runner != before.Session.Runner ||
		after.Session.Status != before.Session.Status || after.Session.HeadSeq != before.Session.HeadSeq {
		t.Errorf("the session is now %s", wire(after.Session))
	}
}

func TestThePerTaskSettingsSurviveARebuildOfTheIndex(t *testing.T) {
	s := open(t, t.TempDir())
	asked := newSession("off")
	asked.AutoResume, asked.Advisor = new(false), new(true)
	off := must(s.CreateSession(ctx, asked)).ID
	changed, untouched := create(s, "changed").ID, create(s, "untouched").ID
	add(s, changed, "", &proto.EventAutoResumeChanged{Enabled: false})
	add(s, changed, "", &proto.EventAdvisorChanged{Enabled: true})

	reopened := rebuilt(t, s)
	set := []*bool{new(false), new(true)}
	for id, want := range map[string][]*bool{off: set, changed: set, untouched: {nil, nil}} {
		session := detailOf(reopened, id).Session
		same(t, []*bool{session.AutoResume, session.Advisor}, want)
	}
}

// following is the line of an event the index has not seen, right after last.
func following(last *proto.Event) (*proto.Event, string) {
	event := *last
	event.ID, event.Seq, event.Body = unknownID, last.Seq+1, status(proto.SessionStatusRunning)
	return &event, wire(&event) + "\n"
}

func TestEventsLoggedButNotIndexedAreCaughtUpOnStartup(t *testing.T) {
	s := open(t, t.TempDir())
	id := create(s, "crash").ID
	orphan, line := following(add(s, id, "", message("hello")))
	check(t, s.Close())
	// A crash right after the log write: one whole line the index never saw, then half of another.
	appendToLog(t, s, id, line+`{"id":"torn`)

	reopened := open(t, s.home.Root())
	if session := detailOf(reopened, id).Session; session.HeadSeq != 2 || session.Status != proto.SessionStatusRunning {
		t.Fatalf("caught up to %s", wire(session))
	}
	if event := add(reopened, id, "", message("next")); event.Seq != 3 {
		t.Errorf("appending goes on at %d", event.Seq)
	}
	log := readLog(t, reopened, id)
	if len(log) != 3 {
		t.Fatalf("%d lines", len(log))
	}
	same(t, log[1], orphan)
	same(t, backlog(t, reopened, id, 1), log[1:])
}

func TestASessionWhoseLogIsMissingStartsItsLogAgain(t *testing.T) {
	// A crash between writing session.json and creating the log leaves a session without a log.
	s := open(t, t.TempDir())
	id := create(s, "torn").ID
	check(t, os.Remove(s.home.LogPath(id)))
	reopened := reopen(t, s)
	first := add(reopened, id, "", message("hello"))
	if first.Seq != 1 {
		t.Errorf("the first event is %d", first.Seq)
	}
	same(t, readLog(t, reopened, id), []*proto.Event{first})
}

func TestACorruptLineStopsTheCatchUpAndWhatPrecedesItStaysIndexed(t *testing.T) {
	// An empty line is as corrupt as garbage: appending after it would hand out a sequence number
	// the log already holds.
	for name, bad := range map[string]string{"garbage": "not an event", "empty": ""} {
		t.Run(name, func(t *testing.T) {
			s := open(t, t.TempDir())
			id := create(s, "rot").ID
			_, line := following(add(s, id, "", message("hello")))
			check(t, s.Close())
			appendToLog(t, s, id, line+bad+"\n")

			reopened := open(t, s.home.Root())
			if session := detailOf(reopened, id).Session; session.HeadSeq != 2 || session.Status != proto.SessionStatusRunning {
				t.Errorf("indexed up to %s", wire(session))
			}
			_, err := reopened.Append(ctx, id, EventDraft{Body: message("next")})
			wantKind(t, err, core.Corrupt)
		})
	}
}

func TestALineOfAnotherSessionOrPlaceIsCorrupt(t *testing.T) {
	s := open(t, t.TempDir())
	id := create(s, "mixed").ID
	event, _ := following(add(s, id, "", message("hello")))
	check(t, s.Close())
	for _, c := range []struct {
		session string
		seq     uint64
		want    string
	}{
		{unknownID, 2, "line 2 belongs to session " + unknownID},
		{id, 3, "expected seq 2, found 3"},
	} {
		event.SessionID, event.Seq = c.session, c.seq
		if _, err := RepoIDs(nil).parseLine([]byte(wire(event)), id, 2); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("got %v, want %s", err, c.want)
		}
	}
}

func TestABacklogTheIndexLostIsCorruptNotSkipped(t *testing.T) {
	s := open(t, t.TempDir())
	id := create(s, "hole").ID
	for range 3 {
		add(s, id, "", message("hello"))
	}
	check(t, s.db.exec("DELETE FROM events WHERE session_id = ?1 AND seq = 2", text(id)))

	reopened := reopen(t, s)
	_, err := reopened.Subscribe(ctx, id, 1)
	wantKind(t, err, core.Corrupt)
	if !strings.Contains(err.Error(), id) || !strings.Contains(err.Error(), "event 2 is not indexed") {
		t.Errorf("got %v", err)
	}
	// What follows the hole is still served.
	if after := backlog(t, reopened, id, 2); len(after) != 1 || after[0].Seq != 3 {
		t.Errorf("after the hole: %s", wire(after))
	}
}

func TestALogShorterThanItsIndexIsIndexedAgainFromTheLog(t *testing.T) {
	s := open(t, t.TempDir())
	id := create(s, "cut").ID
	first := add(s, id, "", message("hello"))
	add(s, id, "", status(proto.SessionStatusRunning))
	add(s, id, "", spawned(agent("a1", id)))
	check(t, s.Close())
	check(t, os.Truncate(s.home.LogPath(id), int64(len(wire(first)))+1))

	reopened := open(t, s.home.Root())
	d := detailOf(reopened, id)
	if d.Session.HeadSeq != 1 || d.Session.Status != proto.SessionStatusQueued || d.Session.Title != "title of cut" || len(d.Agents) != 0 {
		t.Errorf("indexed again as %s", wire(d))
	}
	if event := add(reopened, id, "", message("next")); event.Seq != 2 {
		t.Errorf("appending goes on at %d", event.Seq)
	}
	if lines := logLines(t, reopened, id); len(lines) != 2 {
		t.Errorf("%d lines", len(lines))
	}
}

func TestALineOfSeveralMegabytesIsReplayed(t *testing.T) {
	s := open(t, t.TempDir())
	id := create(s, "long").ID
	add(s, id, "", message("short"))
	add(s, id, "", message(strings.Repeat("0123456789é\n", 300_000)))
	add(s, id, "", message("short again"))
	log := backlog(t, s, id, 0)
	same(t, readLog(t, s, id), log)
	same(t, backlog(t, rebuilt(t, s), id, 1), log[1:])
}

func TestManualTodosSurviveAReindex(t *testing.T) {
	s := open(t, t.TempDir())
	id := create(s, "check").ID
	todo := []proto.StepTodo{&proto.StepTodoManual{ID: "x", Text: "Test", Blocking: true}}
	add(s, id, "", &proto.EventStepsSet{Steps: []proto.Step{
		{Title: "First", State: proto.StepStateNeedsUser, Todos: todo},
		{Title: "Second", State: proto.StepStatePending, Todos: todo},
	}})
	add(s, id, "", &proto.EventTodoChanged{
		Todo: proto.SetTodoRequest{Step: "First", ID: "x", Done: true}, Resumed: true,
	})
	steps := detailOf(s, id).Steps
	done := func(step int) bool { return steps[step].Todos[0].(*proto.TaskTodoManual).Done }
	if steps[0].State != proto.StepStateRunning || !done(0) || done(1) {
		t.Errorf("the steps are %s", wire(steps))
	}
	same(t, detailOf(rebuilt(t, s), id).Steps, steps)
}
