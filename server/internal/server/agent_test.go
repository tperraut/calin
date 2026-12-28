package server

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"calin/internal/agents"
	"calin/internal/proto"
)

// capture is a runner that hands the test the agent's end of every start.
type capture struct {
	agents.MockRunner
	starts chan *started
}

func (capture) ID() string                                { return "capture" }
func (capture) Model() *string                            { return nil }
func (capture) TakesInputMidTurn() bool                   { return false }
func (capture) Discover(context.Context) agents.Discovery { return agents.Discovery{} }

func (capture) LimitsNow(context.Context) (agents.Limits, error) {
	return nil, errors.New("this runner cannot report its limits")
}

func (c capture) Start(ctx context.Context, params agents.StartParams) (*agents.Handle, error) {
	agent := &started{params: params}
	ready := make(chan struct{})
	handle := agents.NewHandle(ctx, func(ctx context.Context, io *agents.AgentIO) {
		agent.io = io
		close(ready)
		<-ctx.Done()
	})
	<-ready
	c.starts <- agent
	return handle, nil
}

// started is an agent the test plays.
type started struct {
	params agents.StartParams
	io     *agents.AgentIO
}

func (a *agent) emit(outputs ...agents.Output) {
	a.t.Helper()
	for _, output := range outputs {
		if !a.io.Emit(output) {
			a.t.Fatalf("the agent is over: it cannot say %#v", output)
		}
	}
}

func (a *agent) input() agents.Input {
	a.t.Helper()
	select {
	case <-a.io.Ready():
		return a.io.Receive()
	case <-time.After(patience):
		a.t.Fatal("the agent was told nothing")
		return nil
	}
}

func (a *agent) message() string {
	a.t.Helper()
	text, ok := a.input().(agents.UserMessage)
	equal(a.t, ok, true)
	return string(text)
}

// agent is a session whose agent the test plays, with its tool endpoint as a path of the app.
type agent struct {
	*played
	*started
	id, endpoint string
}

// played is an app whose sessions run on the capture runner.
type played struct {
	*managed
	starts chan *started
}

func play(t *testing.T, with managedOptions) *played {
	t.Helper()
	starts := make(chan *started, 100)
	with.live, with.runners = true, append(with.runners, capture{starts: starts})
	m := manage(t, with)
	m.manager.SetToolEndpoint("http://" + local + apiRoot + "/mcp")
	return &played{m, starts}
}

// next is the agent that starts next.
func (p *played) next() *agent {
	p.t.Helper()
	select {
	case s := <-p.starts:
		if s.params.ToolEndpoint == nil {
			p.t.Fatal("no tool endpoint")
		}
		endpoint, err := url.Parse(*s.params.ToolEndpoint)
		check(p.t, err)
		p.until(s.params.SessionID, 0, func(e *proto.Event) bool { _, ok := e.Body.(*proto.EventAgentSpawned); return ok })
		return &agent{p, s, s.params.SessionID, endpoint.Path}
	case <-time.After(patience):
		p.t.Fatal("no agent was started")
		return nil
	}
}

func (p *played) begin(prompt string, repos ...proto.AttachRepoRequest) *agent {
	p.t.Helper()
	_, err := p.manager.CreateSession(p.t.Context(), proto.CreateSessionRequest{
		Prompt: prompt, Runner: new("capture"), PermissionMode: new(proto.PermissionModeAutonomous), Repos: repos,
	})
	check(p.t, err)
	return p.next()
}

func (m *managed) register(name string) proto.Repo {
	m.t.Helper()
	repo, err := m.manager.RegisterRepo(m.t.Context(), proto.RegisterRepoRequest{Path: m.clone(name)})
	check(m.t, err)
	return repo
}

// lead is the agent of a root session with `api` attached, where `web` and `docs` are known too.
func lead(t *testing.T, with managedOptions) *agent {
	t.Helper()
	p := play(t, with)
	api := p.register("api")
	p.register("web")
	p.register("docs")
	return p.begin("work", proto.AttachRepoRequest{RepoID: api.ID})
}

func (a *agent) detail() *proto.SessionDetail { return a.get(a.id) }

func (m *managed) get(id string) *proto.SessionDetail {
	m.t.Helper()
	detail, err := m.manager.Get(m.t.Context(), id)
	check(m.t, err)
	return detail
}

// reaches waits for the session to have that status.
func (m *managed) reaches(id string, status proto.SessionStatus) {
	m.t.Helper()
	eventually(m.t, id+" never got "+string(status), func() bool { return m.get(id).Session.Status == status })
}

type answer struct {
	ID    any    `json:"id"`
	RPC   string `json:"jsonrpc"`
	Error *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
	Result map[string]any `json:"result"`
}

func (a *agent) rpc(id, method, params string) answer {
	a.t.Helper()
	w := call(a, "POST", a.endpoint, fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"method":%q,"params":%s}`, id, method, params))
	status(a.t, w, 200)
	equal(a.t, w.Header().Get("Content-Type"), "application/json")
	got := decodeAnswer(a.t, w.Body.Bytes())
	var sent any
	check(a.t, json.Unmarshal([]byte(id), &sent))
	equal(a.t, got.ID, sent)
	return got
}

func decodeAnswer(t *testing.T, body []byte) answer {
	t.Helper()
	var got answer
	check(t, json.Unmarshal(body, &got))
	equal(t, got.RPC, "2.0")
	return got
}

// tool calls a tool; its text and whether it is an error. A real client sends _meta too.
func (a *agent) tool(name, args string) (string, bool) {
	a.t.Helper()
	got := a.rpc("3", "tools/call", fmt.Sprintf(`{"name":%q,"arguments":%s,"_meta":{"progressToken":7}}`, name, args))
	if got.Error != nil {
		a.t.Fatalf("%s: %+v", name, got.Error)
	}
	content := got.Result["content"].([]any)
	equal(a.t, len(content), 1)
	item := content[0].(map[string]any)
	equal(a.t, item["type"], any("text"))
	return item["text"].(string), got.Result["isError"].(bool)
}

func (a *agent) does(name, args string) string {
	a.t.Helper()
	text, failed := a.tool(name, args)
	if failed {
		a.t.Fatalf("%s %s: %s", name, args, text)
	}
	return text
}

func (a *agent) refused(name, args string) string {
	a.t.Helper()
	text, failed := a.tool(name, args)
	if !failed {
		a.t.Fatalf("%s %s: %s", name, args, text)
	}
	return text
}

func (a *agent) dispatches(title string) (string, *agent) {
	a.t.Helper()
	text := a.does("dispatch", fmt.Sprintf(`{"title":%q,"brief":"Do the thing.\nThen report."}`, title))
	return text, a.next()
}

func wantIn(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(text, part) {
			t.Fatalf("%q is not in:\n%s", part, text)
		}
	}
}

func wantStart(t *testing.T, text, start string) {
	t.Helper()
	if !strings.HasPrefix(text, start) {
		t.Fatalf("%q does not start with %q", text, start)
	}
}

func put(t *testing.T, root, name, text string) {
	t.Helper()
	path := filepath.Join(root, name)
	check(t, os.MkdirAll(filepath.Dir(path), 0o755))
	check(t, os.WriteFile(path, []byte(text), 0o644))
}

// needs skips a test of a route that is not ported yet.
func (m *managed) needs(method, path string) {
	m.t.Helper()
	for _, row := range m.routes {
		if row.method == method && row.path == apiRoot+path {
			return
		}
	}
	m.t.Skip("needs the route " + method + " " + path)
}

func fileText(t *testing.T, path ...string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(path...))
	check(t, err)
	return string(data)
}

func (m *managed) repo(name string) proto.Repo {
	m.t.Helper()
	repos := m.manager.ListRepos()
	at := slices.IndexFunc(repos, func(repo proto.Repo) bool { return repo.Name == name })
	return repos[at]
}

// log is what the session's log holds now.
func (m *managed) log(id string) []*proto.Event {
	m.t.Helper()
	followed, err := m.manager.Store().Subscribe(m.t.Context(), id, 0)
	check(m.t, err)
	followed.Live.Close()
	return followed.Backlog
}
