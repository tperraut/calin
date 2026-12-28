package server

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/core/store"
	"calin/internal/proto"
	"calin/internal/push"
	"calin/internal/push/pushtest"
)

func TestOneLine(t *testing.T) {
	equal(t, oneLine("  \n Which color?\nMore."), "Which color?")
	equal(t, oneLine("a\r\nb"), "a")
	equal(t, oneLine(""), "")
	equal(t, oneLine(" \n\t\n"), "")
	equal(t, oneLine(strings.Repeat("é", maxLine+10)), strings.Repeat("é", maxLine-1)+"…")
	equal(t, oneLine(strings.Repeat("é", maxLine)), strings.Repeat("é", maxLine))
}

func TestPushKind(t *testing.T) {
	const running, shipping = proto.SessionStatusRunning, proto.SessionStatusShipping
	for _, change := range []struct {
		from, to    proto.SessionStatus
		root, child proto.PushKind
	}{
		{running, proto.SessionStatusWaiting, proto.PushKindWaiting, proto.PushKindWaiting},
		{running, proto.SessionStatusReview, proto.PushKindReview, ""},
		{running, proto.SessionStatusFailed, proto.PushKindFailed, ""},
		{shipping, proto.SessionStatusDone, proto.PushKindMerged, ""},
		{running, proto.SessionStatusDone, "", ""},
		{running, proto.SessionStatusCancelled, "", ""},
		{proto.SessionStatusReview, running, "", ""},
	} {
		equal(t, pushKind(change.from, &proto.Session{Status: change.to}), change.root)
		equal(t, pushKind(change.from, &proto.Session{Status: change.to, ParentSessionID: new("p")}), change.child)
	}
}

// diary is a session in a store of its own.
type diary struct {
	*watcher
	t       *testing.T
	session *proto.Session
}

func newDiary(t *testing.T) *diary {
	t.Helper()
	s, err := store.Open(core.NewHome(t.TempDir()))
	check(t, err)
	t.Cleanup(func() { check(t, s.Close()) })
	session, err := s.CreateSession(t.Context(), &store.NewSession{Title: "Fix the login bug", Prompt: "fix it", Runner: "mock", PermissionMode: proto.PermissionModeAsk})
	check(t, err)
	return &diary{&watcher{store: s}, t, session}
}

func (l *diary) append(bodies ...proto.EventBody) {
	l.t.Helper()
	for _, body := range bodies {
		event, err := l.store.Append(l.t.Context(), l.session.ID, store.EventDraft{Body: body})
		check(l.t, err)
		l.session.HeadSeq = event.Seq
	}
}

func (l *diary) messages(n int) {
	l.t.Helper()
	for i := range n {
		l.append(&proto.EventUserMessage{Text: fmt.Sprint("message ", i)})
	}
}

func (l *diary) wants(title string) {
	l.t.Helper()
	l.append(&proto.EventPermissionRequested{Request: proto.PermissionRequest{ID: "p1", ToolName: "Bash", ToolKind: proto.ToolKindExecute, Title: title}})
}

func turned(status proto.SessionStatus, reason *string) *proto.EventSessionStatus {
	return &proto.EventSessionStatus{Status: status, Reason: reason}
}

func TestWaitingReason(t *testing.T) {
	t.Parallel()
	l := newDiary(t)
	l.messages(3)
	equal(t, l.waitingReason(t.Context(), l.session), "Waiting for you.")
	l.wants("cargo test")
	l.messages(3)
	equal(t, l.waitingReason(t.Context(), l.session), "Wants to run: cargo test")
	// A request older than the end of the log is found in the whole.
	l.messages(logTail + 10)
	equal(t, l.waitingReason(t.Context(), l.session), "Wants to run: cargo test")
	l.append(&proto.EventQuestionAsked{Question: proto.Question{ID: "q1", Text: "\nWhich color?\nBlue.", Options: []string{}}})
	equal(t, l.waitingReason(t.Context(), l.session), "Which color?")
}

func TestFailureReason(t *testing.T) {
	t.Parallel()
	l := newDiary(t)
	equal(t, l.failureReason(t.Context(), l.session), "The session failed.")
	l.append(turned(proto.SessionStatusFailed, new("overloaded\nretry")))
	equal(t, l.failureReason(t.Context(), l.session), "overloaded")
	l.append(turned(proto.SessionStatusReview, nil), turned(proto.SessionStatusFailed, new(" \n")))
	equal(t, l.failureReason(t.Context(), l.session), "The session failed.")
}

func TestReviewSummary(t *testing.T) {
	t.Parallel()
	l := newDiary(t)
	summary := func(want string) {
		t.Helper()
		l.append(turned(proto.SessionStatusReview, nil))
		equal(t, l.reviewSummary(t.Context(), l.session), want)
	}
	changed := func(repo *string, paths ...string) {
		for _, path := range paths {
			l.append(&proto.EventFileChanged{SessionRepoID: repo, Path: path, Op: proto.FileOpEdit})
		}
	}
	equal(t, l.reviewSummary(t.Context(), l.session), "Ready for review.")
	changed(new("r1"), "a")
	summary("Finished. 1 file changed in 1 repo.")
	// Only the last turn counts, each file once.
	changed(new("r1"), "a", "b", "a")
	changed(new("r2"), "a")
	changed(nil, "elsewhere")
	summary("Finished. 3 files changed in 2 repos.")
	summary("Ready for review.")
	// The turn began before the part that is read.
	changed(new("r1"), "a")
	l.messages(logTail)
	changed(new("r1"), "b")
	summary("Ready for review.")
}

const workflowWithGate = `
version: 1
name: Gated
nodes:
  - { id: start, type: start }
  - { id: work, type: agent, prompt: "{{task}}" }
  - { id: gate, type: gate, message: "Good enough to ship?\nSay why not." }
  - { id: end, type: end }
edges:
  - { from: start, to: work }
  - { from: work.done, to: gate }
  - { from: gate.approve, to: end }
`

// notified is a public server whose notifications go to a fake push service. Alice and Bob may
// sign in, and Alice has a device, `alice-phone`.
type notified struct {
	*played
	service   *pushtest.Service
	clock     *push.ManualClock
	decisions chan decision
	seen      []decision
	address   string
	stop      func()
	alice     string
}

const (
	aliceID = "alice@example.com"
	bobID   = "bob@example.com"
)

func watched(t *testing.T, with managedOptions, capture bool) *notified {
	t.Helper()
	service := pushtest.Start()
	t.Cleanup(service.Close)
	with.app = func(c *Config) { c.Lookup, c.Dev = publicEnv().lookup, true }
	var p *played
	if capture {
		p = play(t, with)
	} else {
		p = &played{managed: manage(t, with)}
	}
	n := &notified{played: p, service: service, clock: push.NewManualClock(1_800_000_000_000), decisions: make(chan decision, 100)}
	keys, err := push.LoadOrGenerate(filepath.Join(p.home, PushKeyFile))
	check(t, err)
	settings := push.NewConfig(site)
	settings.EndpointPolicy = push.AllowLoopbackHTTPForDevelopment
	n.push.sender, err = push.NewSender(keys, n.push.store, n.clock, settings)
	check(t, err)
	n.App.decided = func(d decision) { n.decisions <- d }
	n.address, n.stop = startServer(t, n.App)
	// An answer means that the sessions are followed.
	equal(t, exchange(t, n.address, "/", n.address).StatusCode, 200)
	n.alice = n.device(aliceID, "alice-phone")
	return n
}

// device signs the identity in with a device that is subscribed, and gives its cookie.
func (n *notified) device(identity, name string) string {
	n.t.Helper()
	cookie := session(n.t, n.App, identity)
	n.subscribeAs(cookie, n.service.Subscription(name))
	return cookie
}

func (n *notified) subscribeAs(cookie string, request proto.PushSubscriptionRequest) {
	n.t.Helper()
	data, err := proto.Marshal(&request)
	check(n.t, err)
	status(n.t, call(n, "POST", apiRoot+"/push/subscriptions", string(data), "Cookie", cookie), 201)
}

// next is the next decision on the session for the identity, or the next that notifies nobody.
func (n *notified) next(id, identity string) decision {
	n.t.Helper()
	for {
		select {
		case d := <-n.decisions:
			if d.session == id && (d.identity == identity || d.identity == "") {
				n.seen = append(n.seen, d)
				return d
			}
		case <-time.After(patience):
			n.t.Fatalf("no decision for %s; seen %+v", identity, n.seen)
		}
	}
}

func (n *notified) forAlice(id string, kind proto.PushKind, want outcome) {
	n.t.Helper()
	got := n.next(id, aliceID)
	equal(n.t, got.kind, kind)
	equal(n.t, got.outcome, want)
	if want == pushSent {
		equal(n.t, got.accepted, 1)
	}
}

func (n *notified) wantPayload(place int, kind proto.PushKind, title, body, id string) pushtest.ReceivedPush {
	n.t.Helper()
	got := n.service.WaitFor(place+1, patience)
	equal(n.t, len(got), place+1)
	same(n.t, got[place].Payload, proto.PushPayload{Kind: kind, Title: title, Body: body, Path: "/tasks/" + id, SessionID: &id})
	return got[place]
}

func (n *notified) create(title, prompt string, mode proto.PermissionMode, change func(*proto.CreateSessionRequest)) string {
	n.t.Helper()
	request := proto.CreateSessionRequest{Prompt: prompt, Title: &title, PermissionMode: &mode}
	if change != nil {
		change(&request)
	}
	created, err := n.manager.CreateSession(n.t.Context(), request)
	check(n.t, err)
	return created.Session.ID
}

func (n *notified) inRepo(request *proto.CreateSessionRequest) {
	request.Repos = []proto.AttachRepoRequest{{RepoID: n.newRepo("api").ID}}
}

func (n *notified) playedAs(title string) *agent {
	n.t.Helper()
	n.create(title, "work", proto.PermissionModeAutonomous, func(r *proto.CreateSessionRequest) { r.Runner = new("capture"); n.inRepo(r) })
	return n.played.next()
}

func (n *notified) allow(id string) {
	n.t.Helper()
	open, err := n.manager.Store().OpenPermissions(n.t.Context(), &id)
	check(n.t, err)
	equal(n.t, len(open), 1)
	check(n.t, n.manager.ResolvePermission(n.t.Context(), id, open[0].RequestID, proto.PermissionDecisionAllow, nil))
}

func (n *notified) answer(id, text string) {
	n.t.Helper()
	open, err := n.manager.Store().OpenQuestions(n.t.Context(), &id)
	check(n.t, err)
	equal(n.t, len(open), 1)
	check(n.t, n.manager.AnswerQuestion(n.t.Context(), id, open[0].QuestionID, text, nil))
	n.reaches(id, proto.SessionStatusRunning)
}

// merges ships the session in dry run, then records every pull request merged and the session done,
// as the watcher of pull requests does outside dry run.
func (n *notified) merges(id string) {
	n.t.Helper()
	check(n.t, n.manager.Ship(n.t.Context(), id, proto.ShipRequest{Title: new("Add the note")}))
	n.reaches(id, proto.SessionStatusShipping)
	shipped := n.get(id).PullRequests
	equal(n.t, len(shipped), 1)
	shipped[0].State = proto.PullRequestStateMerged
	n.record(id, &proto.EventPullRequestUpdated{PullRequest: shipped[0]}, turned(proto.SessionStatusDone, nil))
}

func (n *notified) record(id string, bodies ...proto.EventBody) {
	n.t.Helper()
	for _, body := range bodies {
		_, err := n.manager.Store().Append(n.t.Context(), id, store.EventDraft{Body: body})
		check(n.t, err)
	}
}

func TestNotifiesWaitingThenReviewThenMerged(t *testing.T) {
	n := watched(t, managedOptions{}, false)
	const title = "Fix the login bug"
	id := n.create(title, title, proto.PermissionModeAsk, n.inRepo)
	n.forAlice(id, proto.PushKindWaiting, pushSent)
	got := n.wantPayload(0, proto.PushKindWaiting, title, "Wants to run: cargo test -q", id)
	equal(t, got.Device, "alice-phone")
	equal(t, got.Headers["urgency"], "high")
	// The second request, within the minute, is held back.
	n.allow(id)
	n.forAlice(id, proto.PushKindWaiting, pushThrottle)
	n.clock.Advance(push.SessionThrottle)
	n.allow(id)
	n.forAlice(id, proto.PushKindReview, pushSent)
	n.wantPayload(1, proto.PushKindReview, title, "Finished. 1 file changed in 1 repo.", id)
	n.clock.Advance(push.SessionThrottle)
	n.merges(id)
	n.forAlice(id, proto.PushKindMerged, pushSent)
	n.wantPayload(2, proto.PushKindMerged, title, "All pull requests merged.", id)
	// Each status change once.
	equal(t, len(n.seen), 4)
}

func TestNotifiesFailure(t *testing.T) {
	n := watched(t, managedOptions{}, true)
	a := n.playedAs("Migrate the database")
	a.emit(agents.Exited{Error: new("the model is overloaded\nretry later")})
	n.forAlice(a.id, proto.PushKindFailed, pushSent)
	got := n.wantPayload(0, proto.PushKindFailed, "Migrate the database", "the model is overloaded", a.id)
	equal(t, got.Headers["urgency"], "normal")
}

func TestNotifiesGate(t *testing.T) {
	n := watched(t, managedOptions{}, false)
	home := n.newClone("home")
	put(t, home, ".calin/workflows/gated.yaml", workflowWithGate)
	n.setHome(home)
	id := n.create("Add the button", "Add it", proto.PermissionModeAutonomous, func(r *proto.CreateSessionRequest) { r.Workflow = new("gated") })
	n.forAlice(id, proto.PushKindWaiting, pushSent)
	n.wantPayload(0, proto.PushKindWaiting, "Add the button", "Good enough to ship?", id)
}

func TestPushKindsSwitchedOff(t *testing.T) {
	n := watched(t, managedOptions{}, false)
	prefer := func(p proto.PushPreferences) {
		data, err := proto.Marshal(&p)
		check(t, err)
		status(t, call(n, "PUT", apiRoot+"/push/preferences", string(data), "Cookie", n.alice), 200)
	}
	prefer(proto.PushPreferences{})
	id := n.create("Fix it", "Fix it", proto.PermissionModeAsk, n.inRepo)
	n.forAlice(id, proto.PushKindWaiting, pushDisabled)
	n.allow(id)
	// A notification switched off takes no throttle slot.
	n.forAlice(id, proto.PushKindWaiting, pushDisabled)
	n.allow(id)
	n.forAlice(id, proto.PushKindReview, pushDisabled)
	n.merges(id)
	n.forAlice(id, proto.PushKindMerged, pushDisabled)
	other := n.create("Other", "Other", proto.PermissionModeAutonomous, nil)
	n.forAlice(other, proto.PushKindReview, pushDisabled)
	failed := turned(proto.SessionStatusFailed, new("the disk is full"))
	n.record(other, failed)
	n.forAlice(other, proto.PushKindFailed, pushDisabled)
	equal(t, len(n.service.Received()), 0)

	// Switched back on, the same change notifies, and the failure right after is within the minute.
	prefer(proto.DefaultPushPreferences())
	n.record(other, turned(proto.SessionStatusReview, nil))
	n.forAlice(other, proto.PushKindReview, pushSent)
	n.record(other, failed)
	n.forAlice(other, proto.PushKindFailed, pushThrottle)
	equal(t, len(n.service.WaitFor(1, patience)), 1)
}

func TestNotifiesForChild(t *testing.T) {
	n := watched(t, managedOptions{}, true)
	root := n.playedAs("Ship the docs site")
	_, child := root.dispatches("Write the docs")
	child.does("ask_user", `{"question":"Which tone?"}`)
	child.emit(agents.TurnEnded{})
	n.forAlice(child.id, proto.PushKindWaiting, pushSent)
	n.wantPayload(0, proto.PushKindWaiting, "Ship the docs site", "In \"Write the docs\": Which tone?", child.id)

	// Past the throttle, only the rule keeps the review quiet.
	n.clock.Advance(push.SessionThrottle)
	n.answer(child.id, "Friendly")
	child.emit(agents.TurnEnded{})
	quiet := n.next(child.id, aliceID)
	equal(t, quiet, decision{session: child.id, status: proto.SessionStatusReview, outcome: notNotified})
	equal(t, len(n.service.Received()), 1)
}

func TestSkipsWhoLooksAtTheSession(t *testing.T) {
	n := watched(t, managedOptions{}, true)
	n.device(bobID, "bob-phone")
	a := n.playedAs("Tidy the logs")
	p, code := dial(t, n.address, "/ws", "Cookie", n.alice)
	equal(t, code, 101)
	p.subscribe("session:" + a.id)
	p.session("session:"+a.id, func(*proto.Event) bool { return true })
	equal(t, n.viewers.viewing(aliceID, a.id), true)

	a.does("ask_user", `{"question":"Keep the old ones?\nThey are large."}`)
	a.emit(agents.TurnEnded{})
	n.forAlice(a.id, proto.PushKindWaiting, sessionOpen)
	equal(t, n.next(a.id, bobID).outcome, pushSent)
	equal(t, n.wantPayload(0, proto.PushKindWaiting, "Tidy the logs", "Keep the old ones?", a.id).Device, "bob-phone")

	// Once the socket is gone, Alice is notified again.
	check(t, p.CloseNow())
	eventually(t, "the socket's subscription goes on", func() bool { return !n.viewers.viewing(aliceID, a.id) })
	n.clock.Advance(push.SessionThrottle)
	n.answer(a.id, "No")
	a.does("ask_user", `{"question":"And the archives?"}`)
	a.emit(agents.TurnEnded{})
	n.forAlice(a.id, proto.PushKindWaiting, pushSent)
}

func TestRecoveryIsNoNews(t *testing.T) {
	home := t.TempDir()
	var cut string
	t.Run("first run", func(t *testing.T) {
		s, err := store.Open(core.NewHome(home))
		check(t, err)
		session, err := s.CreateSession(t.Context(), &store.NewSession{Title: "Cut short", Prompt: "Cut short", Runner: "mock", PermissionMode: proto.PermissionModeAsk})
		check(t, err)
		cut = session.ID
		_, err = s.Append(t.Context(), cut, store.EventDraft{Body: turned(proto.SessionStatusRunning, nil)})
		check(t, err)
		check(t, s.Close())
	})
	// The next start fails it as cut short by the restart.
	n := watched(t, managedOptions{home: home}, false)
	equal(t, n.get(cut).Session.Status, proto.SessionStatusFailed)
	id := n.create("Fresh", "Fresh", proto.PermissionModeAsk, nil)
	for {
		var d decision
		select {
		case d = <-n.decisions:
		case <-time.After(patience):
			t.Fatal("the new session was not notified")
		}
		equal(t, d.session, id)
		if d.identity == aliceID {
			equal(t, d.outcome, pushSent)
			break
		}
	}
	got := n.service.WaitFor(1, patience)
	equal(t, len(got), 1)
	equal(t, *got[0].Payload.SessionID, id)
}

// A push service that hangs does not hold up the shutdown.
func TestShutdownWithHangingPushService(t *testing.T) {
	n := watched(t, managedOptions{}, false)
	reached := make(chan struct{})
	hanging := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		close(reached)
		<-r.Context().Done()
	}))
	t.Cleanup(hanging.Close)
	request := n.service.Subscription("bob-phone")
	request.Endpoint = hanging.URL + "/push"
	n.subscribeAs(session(t, n.App, bobID), request)
	n.create("Fix it", "Fix it", proto.PermissionModeAsk, nil)
	<-reached
	n.stop()
}

// After a lag, the new snapshot says what changed while updates were lost.
func TestNotifiesAfterLag(t *testing.T) {
	t.Parallel()
	l := newDiary(t)
	l.append(turned(proto.SessionStatusRunning, nil))
	_, live, err := l.store.SubscribeSessions(t.Context())
	check(t, err)
	l.known = map[string]proto.SessionStatus{l.session.ID: proto.SessionStatusRunning}
	l.queue = make(chan notification, maxPending)
	for i := range 300 {
		status := proto.SessionStatusRunning
		if i%2 == 0 {
			status = proto.SessionStatusQueued
		}
		l.append(turned(status, nil))
	}
	l.append(turned(proto.SessionStatusReview, nil))
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); l.watch(ctx, live) }()
	select {
	case n := <-l.queue:
		equal(t, n.payload.Kind, proto.PushKindReview)
	case <-time.After(patience):
		t.Error("the change was lost")
	}
	cancel()
	<-done
	equal(t, len(l.queue), 0)
}

func TestFullQueueDrops(t *testing.T) {
	t.Parallel()
	l := newDiary(t)
	l.queue = make(chan notification, 1)
	l.known = map[string]proto.SessionStatus{}
	for _, status := range []proto.SessionStatus{proto.SessionStatusRunning, proto.SessionStatusReview, proto.SessionStatusRunning, proto.SessionStatusReview} {
		l.session.Status = status
		l.seen(t.Context(), l.session)
	}
	equal(t, len(l.queue), 1)
}
