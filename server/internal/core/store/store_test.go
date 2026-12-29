package store

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"calin/internal/core"
	"calin/internal/proto"
)

func TestSequenceNumbersAreGaplessPerSession(t *testing.T) {
	s := open(t, t.TempDir())
	sessions := []string{create(s, "one").ID, create(s, "two").ID}
	var writing sync.WaitGroup
	for task := range 8 {
		writing.Go(func() {
			for range 50 {
				if _, err := s.Append(ctx, sessions[task%2], EventDraft{Body: message("hello")}); err != nil {
					t.Error(err)
				}
			}
		})
	}
	writing.Wait()

	ids := make(map[string]bool)
	for _, session := range sessions {
		log := readLog(t, s, session)
		if len(log) != 200 {
			t.Fatalf("%d events in the log", len(log))
		}
		for i, event := range log {
			if event.Seq != uint64(i)+1 || event.SessionID != session {
				t.Fatalf("event %d of session %s at line %d of %s", event.Seq, event.SessionID, i+1, session)
			}
			if ids[event.ID] {
				t.Fatalf("the id %s was given twice", event.ID)
			}
			ids[event.ID] = true
			if i > 0 && (event.ID <= log[i-1].ID || event.TS < log[i-1].TS) {
				t.Fatalf("event %d sorts before the one before it", event.Seq)
			}
		}
		if head := detailOf(s, session).Session.HeadSeq; head != 200 {
			t.Errorf("the head is %d", head)
		}
		same(t, backlog(t, s, session, 0), log)
	}
}

func TestAFollowedBacklogEndsAtTheFirstDamagedLine(t *testing.T) {
	s := open(t, t.TempDir())
	id := create(s, "damaged").ID
	for range 3 {
		add(s, id, "", message("hello"))
	}
	path := s.home.LogPath(id)
	log := must(os.ReadFile(path))
	second := bytes.IndexByte(log, '\n') + 1
	log[second] = '!'
	check(t, os.WriteFile(path, log, 0o600))
	followed := must(s.Follow(ctx, id, 0))
	defer followed.Live.Close()
	var seen []uint64
	var failures []error
	for event, err := range followed.Backlog {
		if err != nil {
			failures = append(failures, err)
			continue
		}
		seen = append(seen, event.Seq)
	}
	if !slices.Equal(seen, []uint64{1}) || len(failures) != 1 {
		t.Fatalf("events %v, errors %v", seen, failures)
	}
	wantKind(t, failures[0], core.Corrupt)
}

func TestAnEventIsInTheLogBeforeASubscriberSeesIt(t *testing.T) {
	s := open(t, t.TempDir())
	id := create(s, "log first").ID
	subscription := must(s.Subscribe(ctx, id, 0))
	defer subscription.Live.Close()
	if len(subscription.Backlog) != 0 || subscription.HeadSeq != 0 {
		t.Fatalf("a new session starts at %d", subscription.HeadSeq)
	}
	var writing sync.WaitGroup
	defer writing.Wait()
	writing.Go(func() {
		for range 100 {
			add(s, id, "", message("hello"))
		}
	})
	for seq := range uint64(100) {
		event := next(t, subscription.Live)
		if event.Seq != seq+1 {
			t.Fatalf("event %d came in place of %d", event.Seq, seq+1)
		}
		lines := strings.SplitAfter(string(must(os.ReadFile(s.home.LogPath(id)))), "\n")
		if uint64(len(lines)) <= seq || lines[seq] != wire(event)+"\n" {
			t.Fatalf("event %d was delivered before it was logged", event.Seq)
		}
	}
}

func TestReplayIsExactWhileEventsAreAppended(t *testing.T) {
	const total = 500
	s := open(t, t.TempDir())
	id := create(s, "replay").ID
	var running sync.WaitGroup
	appended := make([]*proto.Event, total)
	running.Go(func() {
		for i := range appended {
			appended[i] = add(s, id, "", message(fmt.Sprintf("message %d", i)))
		}
	})

	type replay struct {
		first uint64
		seen  []*proto.Event
	}
	var mu sync.Mutex
	var replays []replay
	rounds := 0
	for head := uint64(0); head < total; rounds++ {
		head = detailOf(s, id).Session.HeadSeq
		after := []uint64{0, head / 2, head - min(head, 1), head, min(head+3, total)}[rounds%5]
		subscription := must(s.Subscribe(ctx, id, after))
		running.Go(func() {
			defer subscription.Live.Close()
			// Ahead of the head nothing is replayed and delivery starts live.
			first := min(after, subscription.HeadSeq) + 1
			seen := subscription.Backlog
			if len(seen) > 0 && seen[len(seen)-1].Seq != subscription.HeadSeq {
				t.Errorf("a backlog ends at %d and not at the head %d", seen[len(seen)-1].Seq, subscription.HeadSeq)
			}
			for uint64(len(seen)) < total+1-first {
				event, err := subscription.Live.Next(t.Context())
				if err != nil {
					t.Error(err)
					return
				}
				seen = append(seen, event)
			}
			mu.Lock()
			defer mu.Unlock()
			replays = append(replays, replay{first, seen})
		})
	}
	running.Wait()
	if rounds <= 5 {
		t.Fatal("the test did not overlap with the appender")
	}
	for _, r := range replays {
		same(t, r.seen, appended[r.first-1:])
	}
}

func TestASubscriberThatFallsBehindIsCutOff(t *testing.T) {
	s := open(t, t.TempDir())
	id := create(s, "lag").ID
	subscription := must(s.Subscribe(ctx, id, 0))
	defer subscription.Live.Close()
	for range liveBuffer + 10 {
		add(s, id, "", message("hello"))
	}
	var lagged *LaggedError
	if _, err := subscription.Live.Next(ctx); !errors.As(err, &lagged) || lagged.Missed != 10 {
		t.Fatalf("got %v", err)
	}
	if again := backlog(t, s, id, 0); len(again) != liveBuffer+10 {
		t.Errorf("subscribing again replays %d events", len(again))
	}
}

func TestASubscriptionEndsWithTheStore(t *testing.T) {
	s := open(t, t.TempDir())
	id := create(s, "end").ID
	subscription := must(s.Subscribe(ctx, id, 0))
	add(s, id, "", message("last"))
	check(t, s.Close())
	if event := next(t, subscription.Live); event.Seq != 1 {
		t.Errorf("event %d", event.Seq)
	}
	_, err := subscription.Live.Next(ctx)
	wantKind(t, err, core.Closed)
	_, err = s.Append(ctx, id, EventDraft{Body: message("late")})
	wantKind(t, err, core.Closed)
}

func TestEventsKeepTheProjectionsCurrent(t *testing.T) {
	s := open(t, t.TempDir())
	older := create(s, "older")
	time.Sleep(3 * time.Millisecond)
	session := create(s, "newer")
	id := session.ID
	if session.Status != proto.SessionStatusQueued || session.HeadSeq != 0 || session.RootSessionID != id {
		t.Fatalf("a new session is %s", wire(session))
	}
	add(s, id, "", status(proto.SessionStatusRunning))
	if d := detailOf(s, id); d.Session.Status != proto.SessionStatusRunning || len(d.Agents) != 0 {
		t.Fatalf("after its first event it is %s", wire(d))
	}
	add(s, id, "", spawned(agent("a1", id)))
	add(s, id, "", spawned(agent("a2", id)))
	same(t, detailOf(s, id).Agents, []proto.Agent{agent("a1", id), agent("a2", id)})

	add(s, id, "a1", agentStatus(proto.AgentStatusIdle))
	last := add(s, id, "a1", &proto.EventUsage{CostUSD: 0.5, TokensIn: 1200, TokensOut: 350})
	first := agent("a1", id)
	first.Status, first.CostUSD, first.TokensIn, first.TokensOut = proto.AgentStatusIdle, 0.5, 1200, 350
	d := detailOf(s, id)
	same(t, d.Agents, []proto.Agent{first, agent("a2", id)})
	if d.Session.HeadSeq != 5 || last.Seq != 5 || d.Session.UpdatedAt != last.TS || d.Session.CreatedAt != session.CreatedAt {
		t.Errorf("the session is %s", wire(d.Session))
	}

	// The other session is untouched, and the list is newest first.
	sessions := must(s.Sessions(ctx))
	same(t, sessionIDsOf(sessions), []string{id, older.ID})
	same(t, sessions[1], older)
}

func TestSessionsCarryTheirReposInShortPrimaryFirst(t *testing.T) {
	s := open(t, t.TempDir())
	create(s, "bare")
	time.Sleep(2 * time.Millisecond)
	id := create(s, "two").ID
	repos := []proto.SessionRepo{sessionRepo(id, "api", true), sessionRepo(id, "web", false)}
	for _, repo := range repos {
		add(s, id, "", attached(repo))
	}
	listed := must(s.Sessions(ctx))
	if listed[0].ID != id || len(listed[1].AttachedRepos) != 0 {
		t.Fatalf("listed %s", wire(listed))
	}
	same(t, listed[0].AttachedRepos, summaries(repos))
	same(t, detailOf(s, id).Session.AttachedRepos, summaries(repos))
	existing, updates, err := s.SubscribeSessions(ctx)
	check(t, err)
	updates.Close()
	same(t, existing, listed)
	same(t, must(rebuilt(t, s).Sessions(ctx)), listed)
}

func TestUnknownSessionsAreNotFound(t *testing.T) {
	s := open(t, t.TempDir())
	for _, id := range []string{unknownID, "../../etc", ""} {
		_, err := s.Append(ctx, id, EventDraft{Body: message("hello")})
		wantKind(t, err, core.NotFound)
		_, err = s.Subscribe(ctx, id, 0)
		wantKind(t, err, core.NotFound)
		_, err = s.Session(ctx, id)
		wantKind(t, err, core.NotFound)
		_, err = s.Setup(ctx, id)
		wantKind(t, err, core.NotFound)
	}
	if left := must(os.ReadDir(s.home.SessionsDir())); len(left) != 0 {
		t.Errorf("a lookup created %v", left)
	}
}

func TestAgentSessionsReposAndPermissionsAreProjected(t *testing.T) {
	s := open(t, t.TempDir())
	id := create(s, "project").ID
	add(s, id, "", spawned(agent("a1", id)))

	announce := func(by, native string, model *string) proto.Agent {
		add(s, id, by, &proto.EventAgentSession{NativeSessionID: native, Model: model})
		return detailOf(s, id).Agents[0]
	}
	if lead := announce("a1", "n1", nil); *lead.NativeSessionID != "n1" || *lead.Model != "mock-1" {
		t.Errorf("a report without a model gives %s", wire(lead))
	}
	lead := announce("a1", "n2", new("mock-9"))
	if *lead.NativeSessionID != "n2" || *lead.Model != "mock-9" {
		t.Errorf("a report with a model gives %s", wire(lead))
	}
	// A report no agent made changes no agent.
	same(t, announce("", "n3", new("mock-0")), lead)

	// Repos keep their order; the branch is the first one any repo has.
	for i, name := range []string{"api", "web"} {
		add(s, id, "", attached(sessionRepo(id, name, i == 0)))
		if d := detailOf(s, id); len(d.Repos) != i+1 || (d.Session.Branch != nil) != (i == 1) {
			t.Errorf("with %s the session is %s", name, wire(d))
		}
	}

	// A request is open until it is resolved, whoever resolves it.
	wantResolved := func(want, wantFound bool) {
		t.Helper()
		if got, found, err := s.PermissionResolved(ctx, id, "p1"); got != want || found != wantFound || err != nil {
			t.Errorf("resolved %v, found %v, %v", got, found, err)
		}
	}
	wantResolved(false, false)
	asked := add(s, id, "a1", permissionRequested("p1"))
	same(t, must(s.OpenPermissions(ctx, &id)), []OpenPermission{{id, "p1", new("a1"), asked.ID}})
	wantResolved(false, true)
	add(s, id, "a1", resolved("p1"))
	wantResolved(true, true)
	if open := must(s.OpenPermissions(ctx, nil)); len(open) != 0 {
		t.Errorf("still open: %v", open)
	}

	// A file change projects nothing here, and a closed session frees its repos.
	add(s, id, "", &proto.EventFileChanged{Path: "/tmp/x", Op: proto.FileOpEdit})
	for _, c := range []struct {
		status proto.SessionStatus
		inUse  bool
	}{
		{proto.SessionStatusReview, true},
		{proto.SessionStatusCancelled, false},
		{proto.SessionStatusRunning, true},
		{proto.SessionStatusFailed, false},
		{proto.SessionStatusDone, false},
	} {
		add(s, id, "", status(c.status))
		if must(s.RepoInUse(ctx, "repo-web")) != c.inUse {
			t.Errorf("a repo of a session that is %s: in use is not %v", c.status, c.inUse)
		}
	}
}

func TestPullRequestsAreProjectedPerRepoAndSurviveAReindex(t *testing.T) {
	s := open(t, t.TempDir())
	id, other := create(s, "ship").ID, create(s, "other").ID
	api, web, docs := sessionRepo(id, "api", true), sessionRepo(id, "web", false), sessionRepo(id, "docs", false)
	elsewhere := sessionRepo(other, "api", true)
	for _, repo := range []proto.SessionRepo{api, web, docs} {
		add(s, id, "", attached(repo))
	}
	add(s, other, "", attached(elsewhere))
	if pulls := detailOf(s, id).PullRequests; len(pulls) != 0 {
		t.Fatalf("%v", pulls)
	}

	pull := func(repo proto.SessionRepo, number uint32, state proto.PullRequestState) proto.PullRequest {
		return proto.PullRequest{
			SessionRepoID: repo.ID, Number: number, URL: fmt.Sprintf("https://example.invalid/x/pull/%d", number),
			Title: "Add the thing", State: state, Checks: proto.CheckStateNone, Review: proto.ReviewStateNone,
			UpdatedAt: 1000 + int64(number),
		}
	}
	opened := func(session string, pull proto.PullRequest) {
		add(s, session, "", &proto.EventPullRequestOpened{PullRequest: pull})
	}
	updated := func(pull proto.PullRequest) { add(s, id, "", &proto.EventPullRequestUpdated{PullRequest: pull}) }
	// Opened in another order than the repos were attached in.
	opened(id, pull(docs, 7, proto.PullRequestStateDraft))
	opened(id, pull(api, 3, proto.PullRequestStateDraft))
	opened(other, pull(elsewhere, 5, proto.PullRequestStateOpen))
	// An update replaces the whole value; so does a newer pull request for the same repo.
	approved := pull(api, 3, proto.PullRequestStateOpen)
	approved.Checks, approved.Review = proto.CheckStatePassing, proto.ReviewStateApproved
	approved.Title, approved.UpdatedAt = "Renamed on GitHub", 9000
	updated(approved)
	opened(id, pull(docs, 8, proto.PullRequestStateOpen))
	// An update for a repo that has none on record yet still counts.
	updated(pull(web, 4, proto.PullRequestStateMerged))

	before := detailOf(s, id)
	same(t, before.PullRequests, []proto.PullRequest{
		approved, pull(web, 4, proto.PullRequestStateMerged), pull(docs, 8, proto.PullRequestStateOpen),
	})
	same(t, detailOf(s, other).PullRequests, []proto.PullRequest{pull(elsewhere, 5, proto.PullRequestStateOpen)})

	// Numbers are counted per repo across sessions, among URLs that match.
	reopened := rebuilt(t, s)
	same(t, detailOf(reopened, id), before)
	for _, c := range []struct {
		repo, prefix string
		want         uint32
	}{
		{"repo-api", "https://example.invalid/", 5},
		{"repo-docs", "https://example.invalid/", 8},
		{"repo-api", "https://github.com/", 0},
		{"repo-none", "https://example.invalid/", 0},
	} {
		if got := must(reopened.LastPullRequestNumber(ctx, c.repo, c.prefix)); got != c.want {
			t.Errorf("the last number of %s under %s is %d, want %d", c.repo, c.prefix, got, c.want)
		}
	}
}

func TestWhatASessionWasCreatedWithSurvivesAReindex(t *testing.T) {
	s := open(t, t.TempDir())
	asked := newSession("configured")
	asked.PermissionMode = proto.PermissionModeAutonomous
	asked.SessionSetup = SessionSetup{
		Model: new("opus"),
		Repos: []proto.AttachRepoRequest{{RepoID: "r1", Mode: new(proto.RepoModeLive)}, {RepoID: "r2"}},
	}
	configured := must(s.CreateSession(ctx, asked))
	plain := create(s, "plain")

	reopened := rebuilt(t, s)
	for _, s := range []struct {
		id   string
		want SessionSetup
	}{{configured.ID, asked.SessionSetup}, {plain.ID, SessionSetup{}}} {
		same(t, must(reopened.Setup(ctx, s.id)), s.want)
	}
	same(t, detailOf(reopened, configured.ID).Session, configured)

	// A session file written before M1 has none of the new fields.
	path := reopened.home.MetaPath(plain.ID)
	old := string(must(os.ReadFile(path)))
	for _, member := range []string{`"attached_repos":[],`, `"permission_mode":"ask",`} {
		if !strings.Contains(old, member) {
			t.Fatalf("session.json has no %s: %s", member, old)
		}
		old = strings.Replace(old, member, "", 1)
	}
	check(t, os.WriteFile(path, []byte(old), 0o600))
	again := rebuilt(t, reopened)
	same(t, detailOf(again, plain.ID).Session, plain)
	same(t, must(again.Setup(ctx, plain.ID)), SessionSetup{})
}

func TestADataDirectoryBelongsToOneStoreAtATime(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	_, err := Open(core.NewHome(dir))
	wantKind(t, err, core.InUse)
	// The first store is unharmed, and closing it frees the directory.
	mine := create(s, "mine")
	same(t, sessionIDsOf(must(reopen(t, s).Sessions(ctx))), []string{mine.ID})
}

func TestOnlyDirectoriesNamedLikeASessionAreSessions(t *testing.T) {
	s := open(t, t.TempDir())
	id := create(s, "real").ID
	add(s, id, "", message("hello"))
	// A copy of a real log in a directory with another name, and a file named like a session.
	check(t, os.CopyFS(s.home.SessionDir("backup"), os.DirFS(s.home.SessionDir(id))))
	check(t, os.WriteFile(s.home.SessionDir(unknownID), nil, 0o600))
	same(t, sessionIDsOf(must(reopen(t, s).Sessions(ctx))), []string{id})
}

func TestASessionDeletedFromDiskLeavesTheIndex(t *testing.T) {
	s := open(t, t.TempDir())
	ids := populate(s)
	check(t, s.Close())
	check(t, os.RemoveAll(s.home.SessionDir(ids[0])))
	left := sessionIDsOf(must(open(t, s.home.Root()).Sessions(ctx)))
	if !slices.Equal(left, ids[1:]) {
		t.Errorf("left %v", left)
	}
}
