package server

import (
	"context"
	"fmt"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"calin/internal/core/store"
	"calin/internal/proto"
)

const unknownSession = "01ARZ3NDEKTSV4RRFFQ69G5FAV"

func (m *managed) expect(code int, method, path, body string, headers ...string) *httptest.ResponseRecorder {
	m.t.Helper()
	w := m.call(method, path, body, headers...)
	if w.Code != code {
		m.t.Fatalf("%s %s: got HTTP %d, want %d: %.300s", method, path, w.Code, code, w.Body.String())
	}
	if code >= 400 {
		equal(m.t, read[proto.ApiError](m.t, w, code).Error != "", true)
	}
	if code == 204 || code == 202 {
		equal(m.t, w.Body.Len(), 0)
	}
	return w
}

func getList[T any](m *managed, path string) []T {
	m.t.Helper()
	v, err := proto.UnmarshalList[T](m.expect(200, "GET", path, "").Body.Bytes())
	check(m.t, err)
	return v
}

func getOne[T any](m *managed, path string) T {
	m.t.Helper()
	return read[T](m.t, m.expect(200, "GET", path, ""), 200)
}

func (m *managed) create(body string) proto.Session {
	m.t.Helper()
	return read[proto.SessionDetail](m.t, m.expect(201, "POST", "/sessions", body), 201).Session
}

func (m *managed) detail(id string) proto.SessionDetail {
	m.t.Helper()
	return getOne[proto.SessionDetail](m, "/sessions/"+id)
}

func (m *managed) eventAfter(id string, seq uint64, want func(proto.EventBody) bool) *proto.Event {
	m.t.Helper()
	ctx, cancel := context.WithTimeout(m.t.Context(), 10*time.Second)
	defer cancel()
	s, err := m.manager.Store().Subscribe(ctx, id, seq)
	check(m.t, err)
	defer s.Live.Close()
	for _, e := range s.Backlog {
		if want(e.Body) {
			return e
		}
	}
	for {
		e, err := s.Live.Next(ctx)
		check(m.t, err)
		if want(e.Body) {
			return e
		}
	}
}

func (m *managed) waitStatus(id string, status proto.SessionStatus) proto.SessionDetail {
	m.t.Helper()
	d := m.detail(id)
	if d.Session.Status != status {
		m.eventAfter(id, d.Session.HeadSeq, func(b proto.EventBody) bool { v, ok := b.(*proto.EventSessionStatus); return ok && v.Status == status })
		d = m.detail(id)
		equal(m.t, d.Session.Status, status)
	}
	return d
}

func (m *managed) review(id string) proto.SessionDetail {
	m.t.Helper()
	return m.waitStatus(id, proto.SessionStatusReview)
}

func TestSessionLifecycle(t *testing.T) {
	m := manage(t, managedOptions{})
	equal(t, len(getList[proto.Session](m, "/sessions")), 0)
	created := read[proto.SessionDetail](t, m.expect(201, "POST", "/sessions", `{"prompt":"Fix the login bug\nwith details"}`), 201)
	s := created.Session
	equal(t, s.Title, "Fix the login bug")
	equal(t, s.Runner, "mock")
	equal(t, s.Status, "queued")
	equal(t, s.PermissionMode, "autonomous")
	equal(t, len(created.Agents)+len(created.Repos), 0)
	d := m.review(s.ID)
	equal(t, d.Session.ID, s.ID)
	equal(t, len(d.Agents), 2)
	lead, sub := d.Agents[0], d.Agents[1]
	equal(t, lead.Role, "lead")
	equal(t, sub.Kind, "subagent")
	equal(t, *sub.ParentAgentID, lead.ID)
	equal(t, lead.TokensIn, 1200)
	equal(t, lead.NativeSessionID != nil, true)
	equal(t, d.Session.HeadSeq > 10, true)
	second := m.create(`{"prompt":"second","title":"Named","runner":"claude"}`)
	equal(t, second.Title, "Named")
	equal(t, second.Runner, "mock")
	equal(t, second.PermissionMode, "autonomous")
	list := getList[proto.Session](m, "/sessions")
	equal(t, len(list), 2)
	equal(t, list[0].ID, second.ID)
	equal(t, list[1].ID, s.ID)
	for _, id := range []string{unknownSession, "..%2F..%2Fetc"} {
		m.expect(404, "GET", "/sessions/"+id, "")
	}
}

func TestInvalidSessions(t *testing.T) {
	m := manage(t, managedOptions{live: true})
	for _, body := range []string{`{"prompt":""}`, `{"prompt":" \n "}`, `{"title":"no prompt"}`, `{"prompt":7}`, `{"prompt":"x","runner":"claude"}`, `{"prompt":"x","permission_mode":"yolo"}`, `{"prompt":"x","repos":[{"repo_id":"` + unknownSession + `"}]}`, `{"prompt":"x","repos":[{"mode":"write"}]}`, `"just a string"`, `{"prompt":`, ""} {
		m.expect(400, "POST", "/sessions", body)
	}
	r := httptest.NewRequest("POST", apiRoot+"/sessions", strings.NewReader(`{"prompt":"ok"}`))
	r.Host = local
	r.RemoteAddr = "127.0.0.1:50000"
	for i := 2; i < len(m.browser); i += 2 {
		r.Header.Add(m.browser[i], m.browser[i+1])
	}
	w := httptest.NewRecorder()
	m.ServeHTTP(w, r)
	status(t, w, 400)
	equal(t, len(getList[proto.Session](m, "/sessions")), 0)
}

func TestConversation(t *testing.T) {
	m := manage(t, managedOptions{})
	id := m.create(`{"prompt":"History"}`).ID
	m.review(id)
	s := m.manager.Store()
	for i := range 61 {
		_, err := s.Append(t.Context(), id, store.EventDraft{Body: &proto.EventUserMessage{Text: fmt.Sprint("message ", i)}})
		check(t, err)
	}
	replay, err := s.Subscribe(t.Context(), id, 0)
	check(t, err)
	defer replay.Live.Close()
	path := "/sessions/" + id + "/conversation"
	recent := getOne[proto.ConversationSnapshot](m, path)
	equal(t, recent.HeadSeq, replay.HeadSeq)
	equal(t, recent.HasOlder, true)
	var messages []uint64
	for _, e := range recent.Events {
		if _, ok := e.Body.(*proto.EventUserMessage); ok {
			messages = append(messages, e.Seq)
		}
	}
	equal(t, len(messages), 60)
	equal(t, messages[0], replay.HeadSeq-59)
	full := getOne[proto.ConversationSnapshot](m, path+"?full=true")
	equal(t, full.HasOlder, false)
	equal(t, full.HeadSeq, replay.HeadSeq)
	equal(t, reflect.DeepEqual(pointers(full.Events), replay.Backlog), true)
	m.expect(400, "GET", path+"?full=invalid", "")
	m.expect(404, "GET", "/sessions/"+unknownSession+"/conversation", "")
}

func TestWithdrawMessage(t *testing.T) {
	m := manage(t, managedOptions{})
	id := m.create(`{"prompt":"Plan it. demo: ponder"}`).ID
	base := "/sessions/" + id
	prompt := m.eventAfter(id, 0, func(b proto.EventBody) bool { _, ok := b.(*proto.EventUserMessage); return ok })
	m.eventAfter(id, prompt.Seq, func(b proto.EventBody) bool { _, ok := b.(*proto.EventItemDelta); return ok })
	m.expect(202, "POST", base+"/messages", `{"text":"and the docs"}`)
	message := m.eventAfter(id, prompt.Seq, func(b proto.EventBody) bool {
		v, ok := b.(*proto.EventUserMessage)
		return ok && v.Text == "and the docs"
	})
	path := base + "/inputs/" + message.ID + "/withdraw"
	status(t, call(m, "POST", apiRoot+path, ""), 403)
	got := read[proto.WithdrawnMessage](t, m.expect(200, "POST", path, ""), 200)
	equal(t, got.Text, "and the docs")
	equal(t, len(got.Attachments), 0)
	m.expect(409, "POST", path, "")
	m.expect(409, "POST", base+"/inputs/"+prompt.ID+"/withdraw", "")
	m.expect(404, "POST", base+"/inputs/unknown/withdraw", "")
	m.expect(404, "POST", strings.Replace(path, id, unknownSession, 1), "")
	m.expect(202, "POST", base+"/stop", "")
}

func TestMessages(t *testing.T) {
	m := manage(t, managedOptions{})
	id := m.create(`{"prompt":"first"}`).ID
	base := "/sessions/" + id
	before := m.review(id)
	messages := base + "/messages"
	m.expect(202, "POST", messages, `{"text":"and the docs"}`)
	equal(t, m.detail(id).Session.HeadSeq > before.Session.HeadSeq, true)
	m.eventAfter(id, before.Session.HeadSeq, func(b proto.EventBody) bool {
		s, ok := b.(*proto.EventSessionStatus)
		return ok && s.Status == "review"
	})
	equal(t, m.review(id).Agents[0].TokensIn, 2400)
	for _, bad := range []string{`{"text":" "}`, `{}`, `{"text":null}`} {
		m.expect(400, "POST", messages, bad)
	}
	m.expect(404, "POST", "/sessions/"+unknownSession+"/messages", `{"text":"hi"}`)
	m.expect(202, "POST", base+"/stop", "")
	equal(t, m.detail(id).Session.Status, "cancelled")
	m.expect(409, "POST", base+"/stop", "")
	m.expect(404, "POST", "/sessions/"+unknownSession+"/stop", "")
	m.expect(202, "POST", messages, `{"text":"not done yet"}`)
	leads := 0
	for _, a := range m.review(id).Agents {
		if a.Role == "lead" {
			leads++
		}
	}
	equal(t, leads, 1)
	_, err := m.manager.Store().Append(t.Context(), id, store.EventDraft{Body: &proto.EventSessionStatus{Status: "done"}})
	check(t, err)
	m.expect(409, "POST", messages, `{"text":"too late"}`)
	m.expect(409, "POST", base+"/stop", "")
}

func TestSessionGraphAndTimeline(t *testing.T) {
	m := manage(t, managedOptions{})
	id := m.create(`{"prompt":"History"}`).ID
	m.review(id)
	base := "/sessions/" + id
	graph := getOne[proto.Graph](m, base+"/graph")
	equal(t, graph.RootSessionID, id)
	equal(t, graph.At, graph.ToTS)
	equal(t, getOne[proto.Graph](m, fmt.Sprintf("%s/graph?at=%d", base, graph.FromTS)).At, graph.FromTS)
	for _, q := range []string{"at=wrong", "at=1&at=2", "at=9223372036854775808"} {
		m.expect(400, "GET", base+"/graph?"+q, "")
	}
	equal(t, getOne[proto.Timeline](m, base+"/timeline").RootSessionID, id)
	m.expect(404, "POST", base+"/questions/nope", `{"answer":"something"}`)
	m.expect(400, "PUT", base+"/todo", "{}")
}
