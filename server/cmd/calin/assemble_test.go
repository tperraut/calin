package main

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"calin/internal/agents"
	"calin/internal/containers"
	"calin/internal/core"
	"calin/internal/core/manager"
	"calin/internal/core/store"
	"calin/internal/proto"
	"calin/internal/testkit"

	ws "github.com/coder/websocket"
)

const (
	patience   = 30 * time.Second
	servingOn  = "Calin is serving on http://"
	api        = "/api/v1"
	unusedPort = "127.0.0.1:0"
)

type serving struct {
	t       *testing.T
	cmd     *exec.Cmd
	addr    string
	stdout  *bufio.Reader
	stderr  bytes.Buffer
	browser http.Header
}

func startServing(t *testing.T, data string, vars ...string) *serving {
	t.Helper()
	s := &serving{t: t, browser: http.Header{}}
	vars = append([]string{"CALIN_DRY_RUN=1", "CALIN_MOCK_DELAY_MS=0", "SHELL=/bin/sh"}, vars...)
	s.cmd = asCalin(t, t.TempDir(), vars, "serve", "--bind", unusedPort, "--home", data)
	stdout, err := s.cmd.StdoutPipe()
	must(t, err)
	s.stdout, s.cmd.Stderr = bufio.NewReader(stdout), &s.stderr
	must(t, s.cmd.Start())
	t.Cleanup(func() {
		if s.cmd.ProcessState == nil {
			_ = s.cmd.Process.Kill()
			_ = s.cmd.Wait()
		}
	})
	stuck := time.AfterFunc(patience, func() { _ = s.cmd.Process.Kill() })
	defer stuck.Stop()
	line, _ := s.stdout.ReadString('\n')
	addr, ok := strings.CutPrefix(strings.TrimSuffix(line, "\n"), servingOn)
	if !ok {
		_ = s.cmd.Wait()
		t.Fatalf("the server did not start: %q\n%s", line, &s.stderr)
	}
	s.addr = addr
	return s
}

func (s *serving) do(method, path, body string, headers http.Header) (int, string, http.Header) {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(s.t.Context(), patience)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, "http://"+s.addr+path, strings.NewReader(body))
	must(s.t, err)
	req.Header = headers.Clone()
	if req.Header == nil {
		req.Header = http.Header{}
	}
	if method != http.MethodGet {
		req.Header.Set("Origin", "http://"+s.addr)
		req.Header.Set("Content-Type", "application/json")
	}
	req.Close = true
	res, err := http.DefaultClient.Do(req)
	must(s.t, err)
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	must(s.t, err)
	return res.StatusCode, string(data), res.Header
}

func (s *serving) get(path string, want int) string {
	s.t.Helper()
	code, body, _ := s.do(http.MethodGet, path, "", s.browser)
	if code != want {
		s.t.Errorf("GET %s: HTTP %d, want %d: %s", path, code, want, body)
	}
	return body
}

func (s *serving) pair() {
	s.t.Helper()
	code, body, headers := s.do(http.MethodPost, api+"/browser/pair", "{}", nil)
	if code != http.StatusCreated {
		s.t.Fatalf("HTTP %d: %s", code, body)
	}
	key, err := proto.Unmarshal[proto.BrowserKey]([]byte(body))
	must(s.t, err)
	cookie, _, _ := strings.Cut(headers.Get("Set-Cookie"), ";")
	s.browser = http.Header{"Cookie": {cookie}, http.CanonicalHeaderKey(proto.BrowserKeyHeader): {key.Key}}
}

func (s *serving) socket(path string) *ws.Conn {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(s.t.Context(), patience)
	defer cancel()
	conn, _, err := ws.Dial(ctx, "ws://"+s.addr+api+path, &ws.DialOptions{
		HTTPClient: &http.Client{Transport: &http.Transport{DisableKeepAlives: true}},
		HTTPHeader: http.Header{"Cookie": s.browser["Cookie"], "Origin": {"http://" + s.addr}},
		Subprotocols: []string{
			proto.SocketProtocol, proto.SocketKeyPrefix + s.browser.Get(proto.BrowserKeyHeader),
		},
	})
	must(s.t, err)
	s.t.Cleanup(func() { _ = conn.CloseNow() })
	return conn
}

func (s *serving) history(conn *ws.Conn, id string) []proto.Event {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(s.t.Context(), patience)
	defer cancel()
	ask, err := proto.Marshal(&proto.ClientSubscribe{Topic: "session:" + id, AfterSeq: new(uint64(0))})
	must(s.t, err)
	must(s.t, conn.Write(ctx, ws.MessageText, ask))
	var events []proto.Event
	for {
		_, data, err := conn.Read(ctx)
		must(s.t, err)
		m, err := proto.Unmarshal[proto.ServerMsg](data)
		must(s.t, err)
		e, ok := m.(*proto.ServerEvent)
		if !ok {
			continue
		}
		events = append(events, e.Event)
		if e.Event.Seq != uint64(len(events)) {
			s.t.Fatalf("event %d came at place %d", e.Event.Seq, len(events))
		}
		if status, ok := e.Event.Body.(*proto.EventSessionStatus); ok && status.Status == proto.SessionStatusReview {
			return events
		}
	}
}

func (s *serving) shell(id string) (*ws.Conn, int) {
	s.t.Helper()
	conn := s.socket("/sessions/" + id + "/terminals/ws")
	ctx, cancel := context.WithTimeout(s.t.Context(), patience)
	defer cancel()
	must(s.t, conn.Write(ctx, ws.MessageBinary, []byte("echo pid-$$-\n")))
	for said := ""; ; {
		_, data, err := conn.Read(ctx)
		must(s.t, err)
		said += string(data)
		for part := range strings.SplitSeq(said, "pid-") {
			if digits, _, whole := strings.Cut(part, "-"); whole {
				if pid, err := strconv.Atoi(digits); err == nil {
					return conn, pid
				}
			}
		}
	}
}

func (s *serving) stop() string {
	s.t.Helper()
	must(s.t, s.cmd.Process.Signal(syscall.SIGTERM))
	stuck := time.AfterFunc(patience, func() { _ = s.cmd.Process.Kill() })
	defer stuck.Stop()
	rest, err := io.ReadAll(s.stdout)
	must(s.t, err)
	if len(rest) > 0 {
		s.t.Errorf("stdout also says %q", rest)
	}
	if err := s.cmd.Wait(); err != nil {
		s.t.Fatalf("%v\n%s", err, &s.stderr)
	}
	return s.stderr.String()
}

func untilClosed(t *testing.T, conn *ws.Conn) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), patience)
	defer cancel()
	for {
		if _, _, err := conn.Read(ctx); err != nil {
			if ctx.Err() != nil {
				t.Error("the socket stayed open")
			}
			return
		}
	}
}

func finished(t *testing.T, data string) (id string) {
	t.Helper()
	s, err := store.Open(core.NewHome(data))
	must(t, err)
	defer func() { must(t, s.Close()) }()
	c := manager.DefaultConfig()
	c.GHBin, c.HomePullPoll = "/nonexistent/calin/gh", 0
	registry := agents.NewRegistry(t.Context(), agents.RegistryConfig{DryRun: true, Mock: agents.MockRunner{Delay: new(time.Duration)}})
	m, err := manager.Start(context.Background(), s, registry, c)
	must(t, err)
	defer m.Shutdown()
	created, err := m.CreateSession(t.Context(), proto.CreateSessionRequest{
		Prompt: "hello", PermissionMode: new(proto.PermissionModeAutonomous),
	})
	must(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), patience)
	defer cancel()
	followed, err := s.Subscribe(ctx, created.Session.ID, 0)
	must(t, err)
	defer followed.Live.Close()
	events := followed.Backlog
	for {
		for _, e := range events {
			if status, ok := e.Body.(*proto.EventSessionStatus); ok && status.Status == proto.SessionStatusReview {
				return created.Session.ID
			}
		}
		e, err := followed.Live.Next(ctx)
		must(t, err)
		events = []*proto.Event{e}
	}
}

func TestLocalModeServesWithoutSignInAndKeepsNoAuthFile(t *testing.T) {
	t.Parallel()
	data := t.TempDir()
	s := startServing(t, data)
	contains(t, s.get(api+"/me", 200), `"mode":"local"`, `"identity":null`)
	s.get(api+"/sessions", 200)
	s.get("/auth/login", 404)
	s.get(api+"/tokens", 409)
	if got, want := s.get(api+"/health", 200), `{"name":"calin","version":"`+version+`","dry_run":true,"runners":["mock"],"github_problem":null,"advisor_problem":null,"private_network":null}`; got != want {
		t.Errorf("%s, want %s", got, want)
	}
	log := s.stop()
	contains(t, log, "dry run: every agent runs on the mock runner", "no browser is paired yet: the first to open Calin pairs",
		"server started", "shutting down", "server stopped")
	left, err := filepath.Glob(data + "/auth.json*")
	must(t, err)
	if len(left) > 0 {
		t.Error(left)
	}
}

func TestPublicModeStartsWithTheProviderDownAndAsksForSignIn(t *testing.T) {
	t.Parallel()
	s := startServing(t, t.TempDir(), "CALIN_PUBLIC_URL=http://localhost:4680", "CALIN_OIDC_ISSUER=http://127.0.0.1:9",
		"CALIN_OIDC_CLIENT_ID=calin-dev", "CALIN_ALLOWED_USERS=alice@example.com", envUnsafeHTTP+"=1")
	if got := s.get(api+"/health", 200); got != `{"name":"calin","auth":"required"}` {
		t.Error(got)
	}
	for _, path := range []string{"/me", "/sessions", "/settings", "/ws"} {
		s.get(api+path, 401)
	}
	s.browser.Set("Authorization", "Bearer calin_"+strings.Repeat("A", 43))
	s.get(api+"/me", 401)
	s.browser.Del("Authorization")
	s.get("/", 200)
	contains(t, s.get("/auth/login", 503), "temporarily unavailable")
	contains(t, s.stop(), "public mode: sign-in is required", envUnsafeHTTP, "the sign-in provider is not reachable yet")
}

func TestTheServerRunsWithTheDefaultLogFilterWhenTheirsIsWrong(t *testing.T) {
	t.Parallel()
	s := startServing(t, t.TempDir(), "CALIN_LOG=calin=nonsense")
	s.get(api+"/health", 200)
	contains(t, s.stop(), "ignoring CALIN_LOG=calin=nonsense; using info", "server started")
}

func TestAStopClosesTheSocketsAndTheTerminalsAndTheDataIsServedAgain(t *testing.T) {
	t.Parallel()
	data := t.TempDir()
	id := finished(t, data)
	s := startServing(t, data)
	contains(t, s.get("/", 200), "<title>Calin</title>")
	s.pair()
	events := s.socket("/ws")
	before := s.history(events, id)
	terminal, pid := s.shell(id)
	if !testkit.Alive(pid) {
		t.Fatalf("no shell %d", pid)
	}
	log := s.stop()
	untilClosed(t, events)
	untilClosed(t, terminal)
	if testkit.Alive(pid) {
		t.Errorf("the shell %d is still running", pid)
	}
	contains(t, log, "shutting down", "server stopped")

	again := startServing(t, data)
	again.browser = s.browser
	if after := again.history(again.socket("/ws"), id); !reflect.DeepEqual(after, before) {
		t.Errorf("%d events, %d before the restart", len(after), len(before))
	}
	contains(t, again.get(api+"/sessions", 200), id)
	contains(t, again.stop(), `msg="paired browsers read" browsers=1`)
}

func TestASessionStartedOverHTTPIsFollowedOnTheSocket(t *testing.T) {
	t.Parallel()
	data := t.TempDir()
	s := startServing(t, data)
	s.pair()
	code, body, _ := s.do(http.MethodPost, api+"/sessions", `{"prompt":"hello","permission_mode":"autonomous"}`, s.browser)
	if code != http.StatusCreated {
		t.Fatalf("HTTP %d: %s", code, body)
	}
	created, err := proto.Unmarshal[proto.SessionDetail]([]byte(body))
	must(t, err)
	before := s.history(s.socket("/ws"), created.Session.ID)
	s.stop()
	again := startServing(t, data)
	again.browser = s.browser
	if after := again.history(again.socket("/ws"), created.Session.ID); !reflect.DeepEqual(after, before) {
		t.Errorf("%d events, %d before the restart", len(after), len(before))
	}
	again.stop()
}

func TestAStartThatFailsClosesWhatItOpened(t *testing.T) {
	t.Parallel()
	data := t.TempDir()
	taken, err := net.Listen("tcp", unusedPort)
	must(t, err)
	defer taken.Close()
	addr := taken.Addr().String()
	got := binary(t, t.TempDir(), []string{"CALIN_DRY_RUN=1"}, "serve", "--bind", addr, "--home", data)
	if got.code != 1 || got.stdout != "" {
		t.Errorf("%+v", got)
	}
	contains(t, got.stderr, "Error: cannot listen on "+addr+"\n\nCaused by:\n    ")

	held, err := store.Open(core.NewHome(data))
	must(t, err)
	got = binary(t, t.TempDir(), []string{"CALIN_DRY_RUN=1"}, "serve", "--bind", unusedPort, "--home", data)
	must(t, held.Close())
	if got.code != 1 || got.stdout != "" {
		t.Errorf("%+v", got)
	}
	contains(t, got.stderr, "Error: cannot open the data directory "+data+"\n\nCaused by:\n    ")
	startServing(t, data).stop()
}

func TestTheConfigurationOfTheSessionManager(t *testing.T) {
	t.Parallel()
	usual := manager.DefaultConfig()
	dry := agents.RegistryConfig{DryRun: true}
	for _, c := range []struct {
		cfg  config
		want *containers.Engines
	}{
		{config{}, containers.New("podman", "docker")},
		{config{agents: dry}, containers.New()},
		{config{containerBin: "/opt/podman"}, containers.New("/opt/podman")},
		{config{agents: dry, containerBin: "/opt/podman"}, containers.New("/opt/podman")},
	} {
		if got := managerConfig(c.cfg).Containers; !reflect.DeepEqual(got, c.want) {
			t.Errorf("%+v, want %+v", got, c.want)
		}
	}
	if got := managerConfig(config{agents: dry}); !reflect.DeepEqual(got, usual) || usual.GHBin != "gh" {
		t.Errorf("%+v, want %+v", got, usual)
	}
	want := usual
	want.GHBin, want.ClaudeDir, want.CheckOutput = "/opt/gh/bin/gh", "/home/a/.claude", true
	want.AutoResume.Margin, want.AutoResume.MinDelay = time.Second, time.Second
	got := managerConfig(config{agents: dry, ghBin: "/opt/gh/bin/gh", claudeDir: "/home/a/.claude", checkOutput: true, shortResume: true})
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%+v, want %+v", got, want)
	}
	for _, c := range []struct {
		handoff handoff
		want    manager.IdleHandoff
	}{
		{handoff{observeOnly: true}, manager.IdleHandoff{ObserveOnly: true, MinIdle: time.Hour, MinTokens: 100_000}},
		{handoff{}, manager.IdleHandoff{MinIdle: time.Hour, MinTokens: 100_000}},
		{handoff{atOnce: true}, manager.IdleHandoff{MinTokens: 1}},
	} {
		if got := managerConfig(config{handoff: &c.handoff}).IdleHandoff; got == nil || *got != c.want {
			t.Errorf("%+v, want %+v", got, c.want)
		}
	}
}

func TestAStopDuringTheStartIsNotAnnouncedAsReady(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	home := core.NewHome(t.TempDir())
	var said strings.Builder
	must(t, run(ctx, config{addr: netip.MustParseAddrPort(unusedPort), home: home, agents: agents.RegistryConfig{DryRun: true}, ghBin: "/nonexistent/calin/gh"}, &said))
	if said.Len() > 0 {
		t.Errorf("stdout says %q", &said)
	}
	reopened, err := store.Open(home)
	must(t, err)
	must(t, reopened.Close())
}
