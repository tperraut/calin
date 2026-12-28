package server

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"calin/internal/proto"
	"calin/internal/testkit"

	ws "github.com/coder/websocket"
)

const homeTerminals = "/terminals/ws"

func terminalsOf(sessionID string) string { return "/sessions/" + sessionID + "/terminals/ws" }

func (p *peer) types(line string) {
	p.t.Helper()
	p.write(ws.MessageBinary, line+"\n")
}

// screen is what a terminal socket has said.
type screen struct {
	*peer
	text   string
	frames []proto.TermServerMsg
	closed bool
}

func (s *screen) read(until func() bool) {
	s.t.Helper()
	for !until() && !s.closed {
		kind, data, err := s.peer.read()
		switch {
		case err != nil:
			s.closed = true
		case kind == ws.MessageBinary:
			s.text += string(data)
		default:
			m, err := proto.Unmarshal[proto.TermServerMsg](data)
			check(s.t, err)
			s.frames = append(s.frames, m)
		}
	}
}

func (s *screen) shows(text string) {
	s.t.Helper()
	s.read(func() bool { return strings.Contains(s.text, text) })
	if s.closed {
		s.t.Fatalf("the terminal never printed %q but %q, and sent %#v", text, s.text, s.frames)
	}
}

func (s *screen) ends() {
	s.t.Helper()
	s.read(func() bool { return false })
}

// answers runs a sum, so that the answer differs from the echo of what was typed.
func (s *screen) answers() bool {
	s.t.Helper()
	s.types("echo ok-$((2+3))")
	s.read(func() bool { return strings.Contains(s.text, "ok-5") })
	return !s.closed
}

func (s *served) terminal(path string) *screen {
	s.t.Helper()
	return &screen{peer: s.connect(path)}
}

func (s *served) refused(path string, want int, headers ...string) {
	s.t.Helper()
	if _, code := dial(s.t, s.addr, path, append(s.credentials(), headers...)...); code != want {
		s.t.Errorf("%s: HTTP %d, want %d", path, code, want)
	}
	status(s.t, s.call("GET", path, "", headers...), want)
}

// clone makes a repository with one commit under a new folder.
func (m *managed) newClone(name string) string {
	m.t.Helper()
	parent, err := filepath.EvalSymlinks(m.t.TempDir())
	check(m.t, err)
	path := filepath.Join(parent, name)
	for _, args := range [][]string{
		{"init", "-q", "-b", "main", path},
		{"-C", path, "config", "user.name", "Calin Test"},
		{"-C", path, "config", "user.email", "test@calin.invalid"},
		{"-C", path, "commit", "-q", "--allow-empty", "-m", "initial"},
	} {
		git := exec.Command("git", args...)
		git.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		out, err := git.CombinedOutput()
		if err != nil {
			m.t.Fatalf("git %q: %v: %s", args, err, out)
		}
	}
	return path
}

// withRepo starts a session with one worktree and waits for the end of its turn.
func (m *managed) withRepo() *proto.SessionDetail {
	m.t.Helper()
	repo := m.newRepo("api")
	mode := proto.PermissionModeAutonomous
	created, err := m.manager.CreateSession(m.t.Context(), proto.CreateSessionRequest{
		Prompt: "terminal", PermissionMode: &mode, Repos: []proto.AttachRepoRequest{{RepoID: repo.ID}},
	})
	check(m.t, err)
	m.reviewed(created.Session.ID)
	detail, err := m.manager.Get(m.t.Context(), created.Session.ID)
	check(m.t, err)
	return detail
}

func eventually(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(patience); !done(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal(what)
		}
	}
}

func TestTerminalSlots(t *testing.T) {
	var open terminals
	var releases []func()
	for range maxTerminals {
		releases = append(releases, open.acquire("s1"))
	}
	equal(t, open.acquire("s1") == nil, true)
	other, home := open.acquire("s2"), open.acquire(homeRepo)
	releases[0]()
	releases[0]()
	releases[0] = open.acquire("s1")
	equal(t, releases[0] != nil, true)
	equal(t, open.acquire("s1") == nil, true)
	equal(t, open.sessionHasOpen("s1"), true)
	for _, release := range append(releases, other, home) {
		release()
	}
	equal(t, open.sessionHasOpen("s1"), false)
	equal(t, len(open.open), 0)
}

func TestTerminal(t *testing.T) {
	s := serve(t, managedOptions{})
	detail := s.withRepo()
	id, repo := detail.Session.ID, detail.Repos[0]
	client := s.terminal(terminalsOf(id) + "?cols=90&rows=20")
	client.types("echo calin-$((6*7))")
	client.shows("calin-42")
	client.types(`echo "dir=$(pwd)="`)
	client.shows("dir=" + repo.Path + "=")
	client.types(`echo "sid=$CALIN_SESSION_ID="`)
	client.shows("sid=" + id + "=")
	client.types(`echo "size=$(stty size)="`)
	client.shows("size=20 90=")
	client.send(&proto.TermClientResize{Cols: 100, Rows: 30})
	client.types(`echo "size=$(stty size)="`)
	client.shows("size=30 100=")
	client.write(ws.MessageText, "{}")
	equal(t, client.answers(), true)
	equal(t, len(client.frames), 0)

	client.types("exit 7")
	client.ends()
	same(t, client.frames, []proto.TermServerMsg{&proto.TermServerExit{Code: new(int32(7))}})
	eventually(t, "the terminal's place was not given back", func() bool { return !s.terminals.sessionHasOpen(id) })

	client = s.terminal(terminalsOf(id) + "?session_repo_id=" + repo.ID)
	client.types(`echo "size=$(stty size)="`)
	client.shows("size=24 80=")
	equal(t, s.terminals.sessionHasOpen(id), true)
}

var printedPIDs = regexp.MustCompile(`pids=(\d+),(\d+)=\r`)

// leavesJob starts a background job, which outlives a shell that is merely hung up on, and gives a
// test for whether the shell or the job is still there.
func (s *screen) leavesJob() (alive func() bool) {
	s.t.Helper()
	s.types("sleep 300 &")
	s.types(`echo "pids=$$,$!="`)
	s.read(func() bool { return printedPIDs.MatchString(s.text) })
	found := printedPIDs.FindStringSubmatch(s.text)
	if found == nil {
		s.t.Fatalf("no process numbers in %q", s.text)
	}
	shell, _ := strconv.Atoi(found[1])
	job, _ := strconv.Atoi(found[2])
	equal(s.t, testkit.Alive(shell) && testkit.Alive(job), true)
	return func() bool { return testkit.Alive(shell) || testkit.Alive(job) }
}

func TestSocketEndKillsShell(t *testing.T) {
	s := serve(t, managedOptions{})
	id := s.start("jobs")
	for name, leave := range map[string]func(*peer){
		"closed":  func(p *peer) { _ = p.Close(ws.StatusNormalClosure, "") },
		"dropped": func(p *peer) { _ = p.CloseNow() },
	} {
		client := s.terminal(terminalsOf(id))
		alive := client.leavesJob()
		leave(client.peer)
		eventually(t, "the shell survived a socket that was "+name, func() bool { return !alive() })
	}
	client := s.terminal(terminalsOf(id))
	alive := client.leavesJob()
	s.stop()
	equal(t, alive(), false)
	client.gone()
}

func (s *served) limited(path, owner string) {
	t := s.t
	t.Helper()
	var open []*screen
	for range maxTerminals {
		open = append(open, s.terminal(path))
	}
	extra := s.terminal(path)
	extra.ends()
	same(t, extra.frames, []proto.TermServerMsg{&proto.TermServerError{Message: owner + " already has 8 terminals open; close one first"}})
	equal(t, extra.text, "")
	equal(t, open[0].answers(), true)

	check(t, open[1].Close(ws.StatusNormalClosure, ""))
	eventually(t, "the closed terminal never gave its place back", func() bool { return s.terminal(path).answers() })
}

func TestTerminalLimits(t *testing.T) {
	s := serve(t, managedOptions{})
	s.setHome(s.newClone("home"))
	many, one := s.start("many terminals"), s.start("one terminal")
	s.limited(terminalsOf(many), "this session")
	s.limited(homeTerminals, "the home repo")
	equal(t, s.terminal(terminalsOf(one)).answers(), true)
}

func (m *managed) setHome(path string) {
	m.t.Helper()
	_, err := m.manager.ModifySettings(m.t.Context(), func(s *proto.Settings) { s.HomeRepo = &path })
	check(m.t, err)
}

func (s *screen) isAt(dir string) {
	s.t.Helper()
	s.text = ""
	s.types(`echo "at=$(pwd)= sid=${CALIN_SESSION_ID-none}=$((6*7))"`)
	s.shows("at=" + dir + "= sid=none=42")
}

func TestHomeTerminal(t *testing.T) {
	s := serve(t, managedOptions{})
	s.refused(homeTerminals, 409)
	first, second := s.newClone("first"), s.newClone("second")
	s.setHome(first)
	opened := s.terminal(homeTerminals + "?cols=90&rows=20")
	opened.isAt(first)
	opened.types(`echo "size=$(stty size)="`)
	opened.shows("size=20 90=")

	s.setHome(second)
	s.terminal(homeTerminals).isAt(second)
	opened.isAt(first)

	check(t, os.RemoveAll(second))
	s.refused(homeTerminals, 404)
	s.refused(homeTerminals, 403, "Origin", "https://evil.example", "Upgrade", "websocket")
}

func TestRefusedTerminal(t *testing.T) {
	s := serve(t, managedOptions{})
	id := s.start("no terminal")
	path := terminalsOf(id)
	s.refused(terminalsOf("01ARZ3NDEKTSV4RRFFQ69G5FAV"), 404)
	s.refused(path+"?session_repo_id=nope", 404)
	for query, text := range map[string]string{
		"cols=wide":                           "cols: invalid digit found in string",
		"rows=-1":                             "rows: invalid digit found in string",
		"cols=70000":                          "cols: number too large to fit in target type",
		"cols=":                               "cols: cannot parse integer from empty string",
		"cols=1&cols=2":                       "duplicate field `cols`",
		"session_repo_id=a&session_repo_id=b": "duplicate field `session_repo_id`",
	} {
		s.refused(path+"?"+query, 400)
		w := s.call("GET", path+"?"+query, "")
		equal(t, read[proto.ApiError](t, w, 400).Error, "Failed to deserialize query string: "+text)
	}
	status(t, s.call("GET", path+"?session_repo_id=", ""), 400)
	s.refused(path, 403, "Origin", "https://evil.example", "Upgrade", "websocket")
	equal(t, s.terminals.sessionHasOpen(id), false)
}

func TestTerminalThatCannotStart(t *testing.T) {
	s := serve(t, managedOptions{app: func(c *Config) { c.Shell = []string{"/nonexistent/calin/shell"} }})
	id := s.start("no shell")
	client := s.terminal(terminalsOf(id))
	client.ends()
	equal(t, len(client.frames), 1)
	message := client.frames[0].(*proto.TermServerError).Message
	equal(t, strings.HasPrefix(message, "failed to start terminal: "), true)
	eventually(t, "the place was kept", func() bool { return !s.terminals.sessionHasOpen(id) })
}

// Revocation and sign-out, on both sockets.
func TestSocketsNeedLiveCredentials(t *testing.T) {
	s := serve(t, managedOptions{app: func(c *Config) { c.Lookup = publicEnv().lookup }})
	id := s.start("sockets")
	cookie := session(t, s.App, "alice@example.com")
	device := token(t, s.App, cookie)
	bearer := "Bearer " + device.Token
	paths := []string{"/ws", terminalsOf(id)}
	refused := func(want int, headers ...string) {
		t.Helper()
		for _, path := range paths {
			if _, code := dial(t, s.addr, path, headers...); code != want {
				t.Errorf("%s with %q: HTTP %d, want %d", path, headers, code, want)
			}
		}
	}
	name, _, _ := strings.Cut(cookie, "=")
	refused(401)
	refused(401, "Cookie", name+"="+strings.Repeat("A", 43))
	refused(401, "Authorization", "Bearer calin_nope")
	refused(401, "Cookie", bearer)
	refused(401, "Authorization", cookie)
	refused(403, "Cookie", cookie, "Origin", "https://evil.example")

	open := func(headers ...string) (events *peer, shell *screen, alive func() bool) {
		t.Helper()
		events, code := dial(t, s.addr, paths[0], headers...)
		equal(t, code, 101)
		p, code := dial(t, s.addr, paths[1], headers...)
		equal(t, code, 101)
		shell = &screen{peer: p}
		return events, shell, shell.leavesJob()
	}
	works := func(events *peer, shell *screen) {
		t.Helper()
		events.send(&proto.ClientPing{})
		events.wants(&proto.ServerPong{})
		equal(t, shell.answers(), true)
	}
	bySession, sessionShell, sessionAlive := open("Cookie", cookie, "Origin", site)
	byToken, tokenShell, tokenAlive := open("Authorization", bearer)
	works(byToken, tokenShell)
	status(t, call(s, "DELETE", apiRoot+"/tokens/"+device.Info.ID, "", "Cookie", cookie), 204)
	byToken.gone()
	tokenShell.gone()
	eventually(t, "the shell survived its token", func() bool { return !tokenAlive() })
	refused(401, "Authorization", bearer)
	works(bySession, sessionShell)

	w := call(s, "POST", "/auth/logout", "", "Cookie", cookie, "Origin", "http://"+local)
	equal(t, w.Code < 400, true)
	bySession.gone()
	sessionShell.gone()
	eventually(t, "the shell survived its sign-in", func() bool { return !sessionAlive() })
	refused(401, "Cookie", cookie)
}

func TestRevokedBrowser(t *testing.T) {
	s := serve(t, managedOptions{})
	id := s.start("sockets")
	first := s.browser
	second := pair(t, s.App, local, issueCode(t, s.App, first))
	stays := s.connect("/ws")
	s.browser = second
	events, shell := s.connect("/ws"), s.terminal(terminalsOf(id))
	alive := shell.leavesJob()

	listed, err := proto.UnmarshalList[proto.PairedBrowserInfo](s.call("GET", "/browsers", "").Body.Bytes())
	check(t, err)
	at := slices.IndexFunc(listed, func(b proto.PairedBrowserInfo) bool { return b.Current })
	status(t, call(s, "DELETE", apiRoot+"/browsers/"+listed[at].ID, "", first...), 204)
	events.gone()
	shell.gone()
	eventually(t, "the shell survived its browser", func() bool { return !alive() })
	s.refused("/ws", 403)
	s.refused(terminalsOf(id), 403)
	stays.send(&proto.ClientPing{})
	stays.wants(&proto.ServerPong{})
}

func TestShellThatPrintsWithoutEnd(t *testing.T) {
	s := serve(t, managedOptions{})
	id := s.start("yes")
	client := s.terminal(terminalsOf(id))
	client.types(`echo "pids=$$,$$="`)
	client.read(func() bool { return printedPIDs.MatchString(client.text) })
	shell, _ := strconv.Atoi(printedPIDs.FindStringSubmatch(client.text)[1])
	client.types("yes")
	client.shows(strings.Repeat("y\r\n", 1000))
	// The client reads nothing more; the server still ends on time, and so does the shell.
	started := time.Now()
	s.stop()
	if took := time.Since(started); took > 4*time.Second {
		t.Errorf("shutdown took %s", took)
	}
	equal(t, testkit.Alive(shell), false)
}
