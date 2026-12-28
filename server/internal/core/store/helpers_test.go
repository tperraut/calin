package store

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"calin/internal/core"
	"calin/internal/proto"
)

const (
	patience  = 20 * time.Second
	unknownID = "01ARZ3NDEKTSV4RRFFQ69G5FAV"
)

var ctx = context.Background()

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func wire(v any) string { return string(must(json.Marshal(v, json.Deterministic(true)))) }

// same compares what two values are on the wire.
func same(t *testing.T, got, want any) {
	t.Helper()
	if got, want := wire(got), wire(want); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func wantKind(t *testing.T, err error, kind core.ErrorKind) {
	t.Helper()
	if !core.IsKind(err, kind) {
		t.Fatalf("got the error %v, want the kind %v", err, kind)
	}
}

func open(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(core.NewHome(dir))
	check(t, err)
	t.Cleanup(func() { s.Close() })
	return s
}

// reopen closes the store and opens it again on the same directory.
func reopen(t *testing.T, s *Store) *Store {
	t.Helper()
	check(t, s.Close())
	return open(t, s.home.Root())
}

// rebuilt is the store reopened without its index.
func rebuilt(t *testing.T, s *Store) *Store {
	t.Helper()
	check(t, s.Close())
	check(t, os.Remove(s.home.DBPath()))
	return open(t, s.home.Root())
}

func newSession(prompt string) *NewSession {
	return &NewSession{
		Title: "title of " + prompt, Prompt: prompt, Runner: "mock", PermissionMode: proto.PermissionModeAsk,
	}
}

func newChild(parent *proto.Session) *NewSession {
	child := newSession("child")
	child.Dispatch = &Dispatch{
		ParentSessionID: parent.ID, RootSessionID: parent.RootSessionID,
		AgentID: "a1", LeadAgentID: "a2", MessageID: "m1",
	}
	return child
}

func create(s *Store, prompt string) *proto.Session {
	return must(s.CreateSession(ctx, newSession(prompt)))
}

// add appends an event of an agent, or of nobody when agent is empty.
func add(s *Store, sessionID, agent string, body proto.EventBody) *proto.Event {
	draft := EventDraft{Body: body}
	if agent != "" {
		draft.AgentID = &agent
	}
	return must(s.Append(ctx, sessionID, draft))
}

// addAfter appends an event that another one caused.
func addAfter(s *Store, sessionID, agent, cause string, body proto.EventBody) *proto.Event {
	draft := EventDraft{ParentID: &cause, Body: body}
	if agent != "" {
		draft.AgentID = &agent
	}
	return must(s.Append(ctx, sessionID, draft))
}

// tick lets the clock move on, so that what follows is later than what came before.
func tick() { time.Sleep(3 * time.Millisecond) }

func detailOf(s *Store, sessionID string) *proto.SessionDetail {
	return must(s.Session(ctx, sessionID))
}

func backlog(t *testing.T, s *Store, sessionID string, after uint64) []*proto.Event {
	t.Helper()
	subscription, err := s.Subscribe(ctx, sessionID, after)
	check(t, err)
	subscription.Live.Close()
	return subscription.Backlog
}

func message(text string) proto.EventBody { return &proto.EventUserMessage{Text: text} }

func status(status proto.SessionStatus) proto.EventBody {
	return &proto.EventSessionStatus{Status: status}
}

func waiting(reason string) proto.EventBody {
	return &proto.EventSessionStatus{Status: proto.SessionStatusWaiting, Reason: &reason}
}

func agentStatus(status proto.AgentStatus) proto.EventBody {
	return &proto.EventAgentStatus{Status: status}
}

func agent(id, sessionID string) proto.Agent {
	return proto.Agent{
		ID: id, SessionID: sessionID, Kind: proto.AgentKindProcess, Role: "lead", Runner: "mock",
		Model: new("mock-1"), Status: proto.AgentStatusRunning,
	}
}

func subagent(id, sessionID string) proto.Agent {
	a := agent(id, sessionID)
	a.Kind = proto.AgentKindSubagent
	return a
}

// helper is a subagent with a role of its own, under another agent.
func helper(id, sessionID, parent, role string) proto.EventBody {
	a := subagent(id, sessionID)
	a.ParentAgentID, a.Role, a.Model = &parent, role, nil
	return spawned(a)
}

func toolItem(id string, kind proto.ToolKind, title string, status proto.ItemStatus) proto.Item {
	return proto.Item{ID: id, Status: status, Content: &proto.ContentTool{
		Name: "Tool", ToolKind: kind, Title: title, Input: []byte("{}"),
	}}
}

func started(id string, kind proto.ToolKind, title string) proto.EventBody {
	return &proto.EventItemStarted{Item: toolItem(id, kind, title, proto.ItemStatusRunning)}
}

func completed(id string, kind proto.ToolKind, title string) proto.EventBody {
	return &proto.EventItemCompleted{Item: toolItem(id, kind, title, proto.ItemStatusCompleted)}
}

func failed(id string, kind proto.ToolKind, title string) proto.EventBody {
	return &proto.EventItemCompleted{Item: toolItem(id, kind, title, proto.ItemStatusFailed)}
}

func outputDelta(itemID, output string) proto.EventBody {
	return &proto.EventItemDelta{ItemID: itemID, Delta: &proto.DeltaOutput{Text: output}}
}

func spawned(agent proto.Agent) proto.EventBody { return &proto.EventAgentSpawned{Agent: agent} }

func sessionRepo(sessionID, name string, primary bool) proto.SessionRepo {
	repo := proto.SessionRepo{
		ID: sessionID + "-" + name, SessionID: sessionID, RepoID: "repo-" + name, Name: name,
		Mode: proto.RepoModeLive, Path: "/work/" + name, BaseRef: new("0123abcd"), Primary: primary,
	}
	if !primary {
		// The primary repo here has no branch: the second one names the session's.
		repo.Mode, repo.Branch = proto.RepoModeWrite, new("calin/topic-abc123")
	}
	return repo
}

func attached(repo proto.SessionRepo) proto.EventBody { return &proto.EventRepoAttached{Repo: repo} }

func permissionRequested(id string) proto.EventBody {
	return &proto.EventPermissionRequested{Request: proto.PermissionRequest{
		ID: id, ToolName: "Bash", ToolKind: proto.ToolKindExecute, Title: "cargo test",
		Input: []byte(`{"command":"cargo test"}`),
	}}
}

func resolved(requestID string) proto.EventBody {
	return &proto.EventPermissionResolved{
		RequestID: requestID, Decision: proto.PermissionDecisionAllow, By: proto.DecisionSourceUser,
	}
}

// populate makes two sessions with agents, usage, repos, permission requests and different
// statuses.
func populate(s *Store) (ids []string) {
	for i, prompt := range []string{"alpha", "beta"} {
		id, lead := create(s, prompt).ID, "agent-"+prompt
		add(s, id, "", status(proto.SessionStatusQueued))
		add(s, id, "", message("message 1"))
		add(s, id, "", status(proto.SessionStatusRunning))
		add(s, id, "", spawned(agent(lead, id)))
		add(s, id, lead, &proto.EventUsage{CostUSD: 0.25, TokensIn: 10, TokensOut: 20})
		add(s, id, lead, &proto.EventAgentSession{NativeSessionID: "native-" + prompt, Model: new("mock-2")})
		add(s, id, "", attached(sessionRepo(id, "api", true)))
		add(s, id, "", attached(sessionRepo(id, "web", false)))
		add(s, id, lead, permissionRequested("answered"))
		add(s, id, lead, permissionRequested("open"))
		add(s, id, lead, resolved("answered"))
		if i == 0 {
			add(s, id, lead, agentStatus(proto.AgentStatusIdle))
			add(s, id, "", status(proto.SessionStatusReview))
		}
		ids = append(ids, id)
		time.Sleep(2 * time.Millisecond)
	}
	return ids
}

func logLines(t *testing.T, s *Store, sessionID string) []string {
	t.Helper()
	data, err := os.ReadFile(s.home.LogPath(sessionID))
	check(t, err)
	if len(data) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

func readLog(t *testing.T, s *Store, sessionID string) (events []*proto.Event) {
	t.Helper()
	for _, line := range logLines(t, s, sessionID) {
		event, err := proto.Unmarshal[proto.Event]([]byte(line))
		check(t, err)
		events = append(events, &event)
	}
	return events
}

func appendToLog(t *testing.T, s *Store, sessionID, text string) {
	t.Helper()
	file, err := os.OpenFile(s.home.LogPath(sessionID), os.O_APPEND|os.O_WRONLY, 0)
	check(t, err)
	_, err = file.WriteString(text)
	check(t, errors.Join(err, file.Close()))
}

// line is an event of a log written by hand; agent is empty for nobody's.
type line struct {
	ts    int64
	agent string
	body  proto.EventBody
}

// writeLog fills the empty log of a session of a closed store.
func writeLog(t *testing.T, s *Store, sessionID string, lines ...line) {
	t.Helper()
	var log strings.Builder
	for i, line := range lines {
		event := proto.Event{
			ID: fmt.Sprintf("%s-%04d", sessionID, i), SessionID: sessionID, Seq: uint64(i) + 1, TS: line.ts, Body: line.body,
		}
		if line.agent != "" {
			event.AgentID = &line.agent
		}
		log.WriteString(wire(&event) + "\n")
	}
	appendToLog(t, s, sessionID, log.String())
}

func next[T any](t *testing.T, live *Live[T]) T {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	update, err := live.Next(ctx)
	check(t, err)
	return update
}

func sessionIDsOf(sessions []proto.Session) (ids []string) {
	for i := range sessions {
		ids = append(ids, sessions[i].ID)
	}
	return ids
}
