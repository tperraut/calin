package server

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"calin/internal/core/store"
	"calin/internal/proto"

	ws "github.com/coder/websocket"
)

// frame gives the next server frame, or nil once the server closed the socket.
func (p *peer) frame() proto.ServerMsg {
	p.t.Helper()
	kind, data, err := p.read()
	if err != nil {
		return nil
	}
	equal(p.t, kind, ws.MessageText)
	m, err := proto.Unmarshal[proto.ServerMsg](data)
	check(p.t, err)
	return m
}

func (p *peer) wants(want proto.ServerMsg) {
	p.t.Helper()
	if got := p.frame(); !reflect.DeepEqual(got, want) {
		p.t.Fatalf("got %#v, want %#v", got, want)
	}
}

func (p *peer) subscribe(topic string, after ...uint64) {
	p.t.Helper()
	m := &proto.ClientSubscribe{Topic: topic}
	if len(after) > 0 {
		m.AfterSeq = &after[0]
	}
	p.send(m)
}

func isReview(e *proto.Event) bool {
	s, ok := e.Body.(*proto.EventSessionStatus)
	return ok && s.Status == proto.SessionStatusReview
}

// session reads a topic until the event last picks and `subscribed` have both arrived.
func (p *peer) session(topic string, last func(*proto.Event) bool) (events []proto.Event, head uint64) {
	p.t.Helper()
	subscribed := false
	for finished := false; !subscribed || !finished; {
		switch m := p.frame().(type) {
		case *proto.ServerEvent:
			equal(p.t, m.Topic, topic)
			if subscribed && m.Event.Seq <= head {
				p.t.Fatalf("event %d was replayed after `subscribed` at %d", m.Event.Seq, head)
			}
			finished = finished || last(&m.Event)
			events = append(events, m.Event)
		case *proto.ServerSubscribed:
			equal(p.t, m.Topic, topic)
			equal(p.t, subscribed, false)
			subscribed, head = true, m.HeadSeq
			if n := len(events); n > 0 && events[n-1].Seq > head {
				p.t.Fatalf("event %d came before `subscribed` at %d", events[n-1].Seq, head)
			}
		case nil, *proto.ServerError, *proto.ServerPong, *proto.ServerSessionUpserted, *proto.ServerWorkChanged:
			p.t.Fatalf("unexpected frame %#v", m)
		}
	}
	return events, head
}

func (m *managed) start(prompt string) string {
	m.t.Helper()
	mode := proto.PermissionModeAutonomous
	detail, err := m.manager.CreateSession(m.t.Context(), proto.CreateSessionRequest{Prompt: prompt, PermissionMode: &mode})
	check(m.t, err)
	return detail.Session.ID
}

// until gives the session's events after a sequence number, up to the first that last accepts.
func (m *managed) until(id string, after uint64, last func(*proto.Event) bool) []*proto.Event {
	m.t.Helper()
	ctx, cancel := context.WithTimeout(m.t.Context(), patience)
	defer cancel()
	followed, err := m.manager.Store().Subscribe(ctx, id, after)
	check(m.t, err)
	defer followed.Live.Close()
	for i, e := range followed.Backlog {
		if last(e) {
			return followed.Backlog[:i+1]
		}
	}
	events := followed.Backlog
	for {
		e, err := followed.Live.Next(ctx)
		check(m.t, err)
		events = append(events, e)
		if last(e) {
			return events
		}
	}
}

// reviewed waits for the end of the session's turn and tells the number of its last event.
func (m *managed) reviewed(id string) uint64 {
	m.t.Helper()
	events := m.until(id, 0, isReview)
	return events[len(events)-1].Seq
}

func inOrder(t *testing.T, events []proto.Event, first uint64) {
	t.Helper()
	for i, e := range events {
		if e.Seq != first+uint64(i) {
			t.Fatalf("event %d at place %d after %d", e.Seq, i, first)
		}
	}
}

func same(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func TestReplayThenLive(t *testing.T) {
	s := serve(t, managedOptions{})
	id := s.start("stream me")
	topic := proto.SessionTopic(id)

	client := s.connect("/ws")
	client.subscribe(topic)
	all, _ := client.session(topic, isReview)
	inOrder(t, all, 1)
	total := uint64(len(all))
	if total <= 20 {
		t.Fatalf("only %d events", total)
	}
	equal(t, all[0].Body.(*proto.EventSessionStatus).Status, proto.SessionStatusQueued)

	again := s.connect("/ws")
	again.subscribe(topic, total/2)
	suffix, head := again.session(topic, isReview)
	same(t, suffix, all[total/2:])
	equal(t, head, total)

	// On the socket that is already subscribed, it starts over.
	client.subscribe(topic, total-3)
	tail, head := client.session(topic, isReview)
	same(t, tail, all[total-3:])
	equal(t, head, total)

	live := s.connect("/ws")
	live.subscribe(topic, total)
	live.wants(&proto.ServerSubscribed{Topic: topic, HeadSeq: total})
	_, err := s.manager.SendMessage(t.Context(), id, "once more", nil, nil)
	check(t, err)
	var turns [2][]proto.Event
	for i, p := range []*peer{live, again} {
		for len(turns[i]) == 0 || !isReview(&turns[i][len(turns[i])-1]) {
			turns[i] = append(turns[i], p.frame().(*proto.ServerEvent).Event)
		}
		inOrder(t, turns[i], total+1)
	}
	same(t, turns[0], turns[1])
}

func TestSessionsTopic(t *testing.T) {
	s := serve(t, managedOptions{})
	first, second := s.start("first"), s.start("second")
	s.reviewed(first)
	s.reviewed(second)

	client := s.connect("/ws")
	client.subscribe(proto.TopicSessions)
	listed := map[string]proto.SessionStatus{}
	for done := false; !done; {
		switch m := client.frame().(type) {
		case *proto.ServerSessionUpserted:
			listed[m.Session.ID] = m.Session.Status
		case *proto.ServerSubscribed:
			same(t, m, &proto.ServerSubscribed{Topic: proto.TopicSessions})
			done = true
		case nil, *proto.ServerError, *proto.ServerPong, *proto.ServerEvent, *proto.ServerWorkChanged:
			t.Fatalf("unexpected frame %#v", m)
		}
	}
	same(t, listed, map[string]proto.SessionStatus{first: proto.SessionStatusReview, second: proto.SessionStatusReview})

	third := s.start("third")
	var statuses []proto.SessionStatus
	for len(statuses) == 0 || statuses[len(statuses)-1] != proto.SessionStatusReview {
		m := client.frame().(*proto.ServerSessionUpserted)
		equal(t, m.Session.ID, third)
		statuses = append(statuses, m.Session.Status)
	}
	equal(t, statuses[0], proto.SessionStatusQueued)
	equal(t, strings.Contains(fmt.Sprint(statuses), string(proto.SessionStatusRunning)), true)

	client.send(&proto.ClientUnsubscribe{Topic: proto.TopicSessions})
	client.send(&proto.ClientPing{})
	client.wants(&proto.ServerPong{})
	s.reviewed(s.start("fourth"))
	client.send(&proto.ClientPing{})
	client.wants(&proto.ServerPong{})
}

func TestSessionsTopicFollowsAttach(t *testing.T) {
	s := serve(t, managedOptions{})
	detail := s.withRepo()
	id, api := detail.Session.ID, detail.Repos[0]
	want := []proto.SessionRepoSummary{{ID: api.ID, RepoID: api.RepoID, Name: "api", Mode: proto.RepoModeWrite, Primary: true}}
	listed := func() []proto.SessionRepoSummary {
		t.Helper()
		sessions, err := proto.UnmarshalList[proto.Session](s.call("GET", "/sessions", "").Body.Bytes())
		check(t, err)
		equal(t, len(sessions), 1)
		return sessions[0].AttachedRepos
	}
	same(t, detail.Session.AttachedRepos, want)
	same(t, listed(), want)
	client := s.connect("/ws")
	client.subscribe(proto.TopicSessions)
	same(t, client.frame().(*proto.ServerSessionUpserted).Session.AttachedRepos, want)
	client.wants(&proto.ServerSubscribed{Topic: proto.TopicSessions})

	web := s.newRepo("web")
	mode := proto.RepoModeRead
	attached, err := s.manager.AttachRepo(t.Context(), id, proto.AttachRepoRequest{RepoID: web.ID, Mode: &mode})
	check(t, err)
	want = append(want, proto.SessionRepoSummary{ID: attached.ID, RepoID: web.ID, Name: "web", Mode: mode})
	var upserted proto.Session
	for len(upserted.AttachedRepos) != 2 {
		upserted = client.frame().(*proto.ServerSessionUpserted).Session
	}
	equal(t, upserted.ID, id)
	same(t, upserted.AttachedRepos, want)
	same(t, listed(), want)
}

func TestWorkChanged(t *testing.T) {
	s := serve(t, managedOptions{})
	client := s.connect("/ws")
	client.subscribe(proto.TopicSessions)
	client.wants(&proto.ServerSubscribed{Topic: proto.TopicSessions})
	s.manager.Store().WorkChanged("api")
	client.wants(&proto.ServerWorkChanged{RepoID: "api"})
}

func TestBadFrames(t *testing.T) {
	s := serve(t, managedOptions{})
	client := s.connect("/ws")
	client.send(&proto.ClientPing{})
	client.wants(&proto.ServerPong{})
	refused := func(topic *string, message string) {
		t.Helper()
		client.wants(&proto.ServerError{Message: message, Topic: topic})
	}
	const nobody = "01AAAAAAAAAAAAAAAAAAAAAAAA"
	unknown := proto.SessionTopic(nobody)
	client.subscribe(unknown)
	refused(&unknown, "unknown session "+nobody)
	for _, topic := range []string{"session:", "nonsense", "", "sessions:all"} {
		client.subscribe(topic)
		refused(&topic, "unknown topic "+topic)
		client.send(&proto.ClientUnsubscribe{Topic: topic})
		refused(&topic, "unknown topic "+topic)
	}
	for _, raw := range []string{"not json", "{}", `{"op":"dance"}`, `{"op":"subscribe"}`, strings.Repeat("x", eventFrameSize)} {
		client.write(ws.MessageText, raw)
		m, ok := client.frame().(*proto.ServerError)
		if !ok || m.Topic != nil || !strings.HasPrefix(m.Message, "unreadable frame: ") {
			t.Fatalf("%.20s: %#v", raw, m)
		}
	}
	client.write(ws.MessageBinary, "\x01\x02\x03")
	refused(nil, "binary frames are not supported")

	client.send(&proto.ClientUnsubscribe{Topic: proto.TopicSessions})
	client.send(&proto.ClientPing{})
	client.wants(&proto.ServerPong{})
	id := s.start("still works")
	client.subscribe(proto.SessionTopic(id))
	events, _ := client.session(proto.SessionTopic(id), isReview)
	inOrder(t, events, 1)
}

func TestFramesThatEndTheSocket(t *testing.T) {
	s := serve(t, managedOptions{})
	for name, frame := range map[string]string{"too large": strings.Repeat("x", eventFrameSize+1), "not UTF-8": "\"\xff\""} {
		client := s.connect("/ws")
		client.write(ws.MessageText, frame)
		if m := client.frame(); m != nil {
			t.Errorf("%s: %#v", name, m)
		}
	}
}

func TestTopicLimit(t *testing.T) {
	s := serve(t, managedOptions{})
	id := s.start("many topics")
	head := s.reviewed(id)
	client := s.connect("/ws")
	name := func(i int) string { return proto.SessionTopic(fmt.Sprint("nobody", i)) }
	for i := range maxTopics - 1 {
		client.subscribe(name(i))
		client.wants(&proto.ServerError{Message: fmt.Sprint("unknown session nobody", i), Topic: new(name(i))})
	}
	topic := proto.SessionTopic(id)
	client.subscribe(topic, head)
	client.wants(&proto.ServerSubscribed{Topic: topic, HeadSeq: head})
	client.subscribe(proto.TopicSessions)
	client.wants(&proto.ServerError{Message: "too many subscriptions on one socket (limit 256)", Topic: new(proto.TopicSessions)})
	// One that is held already starts over.
	client.subscribe(topic, head)
	client.wants(&proto.ServerSubscribed{Topic: topic, HeadSeq: head})
	client.send(&proto.ClientUnsubscribe{Topic: name(0)})
	client.subscribe(proto.TopicSessions)
	equal(t, client.frame().(*proto.ServerSessionUpserted).Session.ID, id)
}

func TestSlowClient(t *testing.T) {
	const more = 1800
	s := serve(t, managedOptions{})
	id := s.start("flood")
	topic := proto.SessionTopic(id)
	before := s.reviewed(id)
	slow := s.connect("/ws")
	slow.subscribe(topic, before)
	slow.wants(&proto.ServerSubscribed{Topic: topic, HeadSeq: before})
	other := s.connect("/ws")

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	text := strings.Repeat("x", 24<<10)
	for range more {
		_, err := s.manager.Store().Append(ctx, id, store.EventDraft{Body: &proto.EventUserMessage{Text: text}})
		check(t, err)
	}
	head := before + more
	other.send(&proto.ClientPing{})
	other.wants(&proto.ServerPong{})

	last := before
	for m := slow.frame(); m != nil; m = slow.frame() {
		equal(t, m.(*proto.ServerEvent).Event.Seq, last+1)
		last++
	}
	if last >= head {
		t.Fatal("the slow client was never disconnected")
	}
	back := s.connect("/ws")
	back.subscribe(topic, last)
	rest, subscribed := back.session(topic, func(e *proto.Event) bool { return e.Seq == head })
	inOrder(t, rest, last+1)
	equal(t, subscribed, head)
}

func TestShutdownClosesEventSockets(t *testing.T) {
	s := serve(t, managedOptions{})
	client := s.connect("/ws")
	client.subscribe(proto.TopicSessions)
	client.wants(&proto.ServerSubscribed{Topic: proto.TopicSessions})
	s.stop()
	client.gone()
}

func TestSocketViewers(t *testing.T) {
	s := serve(t, managedOptions{app: func(c *Config) { c.Lookup = publicEnv().lookup }})
	id := s.start("look at me")
	topic := proto.SessionTopic(id)
	cookie := session(t, s.App, "alice@example.com")
	who := s.store.AuthenticateRequest([]string{cookie}, nil).Identity.String()
	client, _ := dial(t, s.addr, "/ws", "Cookie", cookie)
	seen := func(want bool) {
		t.Helper()
		client.send(&proto.ClientPing{})
		for m := client.frame(); ; m = client.frame() {
			if _, pong := m.(*proto.ServerPong); pong {
				break
			}
		}
		equal(t, s.viewers.viewing(who, id), want)
	}
	seen(false)
	client.subscribe(topic)
	seen(true)
	client.subscribe(topic)
	seen(true)
	client.send(&proto.ClientUnsubscribe{Topic: topic})
	seen(false)
	client.subscribe(topic)
	seen(true)
	if err := client.CloseNow(); err != nil && !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	s.stop()
	equal(t, s.viewers.viewing(who, id), false)
}
