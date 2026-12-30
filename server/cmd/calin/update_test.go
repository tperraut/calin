package main

import (
	"encoding/json/v2"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"calin/internal/proto"
	"calin/internal/testkit"
	"calin/internal/testkit/releases"
	"calin/internal/update"
)

// built is a real binary of a version. A broken one fails as its serve command starts, in the way
// the statement says.
func built(t *testing.T, version, broken string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "calin")
	args := []string{"build", "-race", "-o", path, "-ldflags", "-s -w -X calin/internal/server.Version=" + version}
	if broken != "" {
		here, err := os.Getwd()
		must(t, err)
		source := filepath.Join(dir, "broken.go")
		must(t, os.WriteFile(source, []byte(`package main

import ("context"; "errors"; "io")

func init() {
	serveCommand.action = func(context.Context, invocation, io.Writer) error { `+broken+` }
}

var errBroken = errors.New("broken on purpose")
`), 0o600))
		overlay, err := json.Marshal(map[string]map[string]string{"Replace": {filepath.Join(here, "broken.go"): source}})
		must(t, err)
		must(t, os.WriteFile(source+".json", overlay, 0o600))
		args = append(args, "-overlay", source+".json")
	}
	if out, err := exec.Command("go", append(args, ".")...).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return path
}

func freeAddress(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", unusedPort)
	must(t, err)
	defer l.Close()
	return l.Addr().String()
}

// updatable is a server of version 1.0.0 that runs from a copy of its binary, in dry run.
func updatable(t *testing.T, binary string, github *releases.GitHub) (s *serving, path string) {
	t.Helper()
	home := t.TempDir()
	path = filepath.Join(home, "calin")
	content, err := os.ReadFile(binary)
	must(t, err)
	must(t, os.WriteFile(path, content, 0o755))
	addr := freeAddress(t)
	s = &serving{t: t, addr: addr, browser: http.Header{}}
	s.cmd = exec.Command(path, "serve", "--bind", addr, "--home", filepath.Join(home, "data"))
	s.cmd.Env = append(asCalin(t, home, nil).Env, "CALIN_DRY_RUN=1", "CALIN_MOCK_DELAY_MS=60000", update.EnvDevURL+"="+github.URL)
	s.cmd.Dir, s.cmd.Stderr = home, &s.stderr
	must(t, s.cmd.Start())
	t.Cleanup(func() {
		_ = s.cmd.Process.Signal(syscall.SIGTERM)
		stuck := time.AfterFunc(patience, func() { _ = s.cmd.Process.Kill() })
		defer stuck.Stop()
		if err := s.cmd.Wait(); err != nil {
			t.Errorf("the server did not stop cleanly: %v", err)
		}
		if t.Failed() {
			t.Log(&s.stderr)
		}
	})
	s.until("the server listens", s.listens)
	s.pair()
	return s, path
}

func (s *serving) until(what string, reached func() bool) {
	s.t.Helper()
	for deadline := time.Now().Add(patience); !reached(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			s.t.Fatalf("not reached: %s", what)
		}
	}
}

func (s *serving) listens() bool {
	conn, err := net.Dial("tcp", s.addr)
	if err != nil {
		return false
	}
	return conn.Close() == nil
}

func (s *serving) updateStatus() proto.UpdateStatus {
	s.t.Helper()
	status, err := proto.Unmarshal[proto.UpdateStatus]([]byte(s.get(api+"/update", 200)))
	must(s.t, err)
	return status
}

func (s *serving) post(path, body string, want int) string {
	s.t.Helper()
	code, answer, _ := s.do(http.MethodPost, api+path, body, s.browser)
	if code != want {
		s.t.Fatalf("POST %s: HTTP %d, want %d: %s", path, code, want, answer)
	}
	return answer
}

// update confirms the update to 1.1.0 and waits for whatever version answers after it.
func (s *serving) update() proto.UpdateStatus {
	s.t.Helper()
	s.until("the update is found", func() bool { return s.updateStatus().Available != nil })
	given, err := proto.Unmarshal[proto.Confirmation]([]byte(s.post("/confirmations", `{"action":"update","version":"1.1.0"}`, 201)))
	must(s.t, err)
	events := s.socket("/ws")
	s.browser.Set(proto.ConfirmHeader, given.Token)
	s.post("/update", `{"version":"1.1.0"}`, 202)
	s.browser.Del(proto.ConfirmHeader)
	untilClosed(s.t, events)
	var after proto.UpdateStatus
	s.until("a server that does not stop answers", func() bool {
		status, answered := s.tryUpdateStatus()
		after = status
		return answered && status.Phase == nil
	})
	return after
}

// tryUpdateStatus is false when no server answers: the one that stops can still take a connection
// and drop it.
func (s *serving) tryUpdateStatus() (status proto.UpdateStatus, answered bool) {
	req, err := http.NewRequestWithContext(s.t.Context(), http.MethodGet, "http://"+s.addr+api+"/update", nil)
	must(s.t, err)
	req.Header, req.Close = s.browser.Clone(), true
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return status, false
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != http.StatusOK {
		return status, false
	}
	status, err = proto.Unmarshal[proto.UpdateStatus](data)
	must(s.t, err)
	return status, true
}

func content(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	must(t, err)
	return string(data)
}

func TestARealBinaryUpdatesItself(t *testing.T) {
	t.Parallel()
	old, next := built(t, "1.0.0", ""), built(t, "1.1.0", "")
	s, path := updatable(t, old, releases.Start(t, releases.Release{Tag: "v1.1.0", Notes: "Better.", Binary: []byte(content(t, next))}))
	created, err := proto.Unmarshal[proto.SessionDetail]([]byte(s.post("/sessions", `{"prompt":"hello","permission_mode":"autonomous"}`, 201)))
	must(t, err)
	id := created.Session.ID
	s.until("the task runs", func() bool { return s.updateStatus().RunningTasks == 1 })

	after := s.update()
	if after.Version != "1.1.0" || after.Failure != nil || after.Phase != nil || after.RunningTasks != 0 {
		t.Errorf("%+v", after)
	}
	contains(t, s.get(api+"/health", 200), `"version":"1.1.0"`)
	contains(t, s.get(api+"/sessions/"+id, 200), `"status":"failed"`)
	if content(t, path) != content(t, next) || content(t, path+".previous") != content(t, old) {
		t.Error("the two binaries are not where they should be")
	}
	if !testkit.Alive(s.cmd.Process.Pid) {
		t.Error("the new version runs as another process")
	}
	if runtime.GOOS == "linux" {
		environ := content(t, "/proc/"+strconv.Itoa(s.cmd.Process.Pid)+"/environ")
		if !strings.Contains(environ, "CALIN_DRY_RUN=1\x00") {
			t.Errorf("the environment was not kept: %q", environ)
		}
	}
	if out, err := exec.Command(path, "--version").Output(); err != nil || string(out) != "calin 1.1.0\n" {
		t.Errorf("%q %v", out, err)
	}
}

func TestAVersionThatDoesNotStartGivesWayToThePreviousOne(t *testing.T) {
	t.Parallel()
	old := built(t, "1.0.0", "")
	for name, c := range map[string]struct{ broken, says string }{
		"error": {"return errBroken", "broken on purpose"},
		"panic": {"panic(errBroken)", "panic: broken on purpose"},
		"end":   {"return nil", "it ended before it listened"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			next := built(t, "1.1.0", c.broken)
			s, path := updatable(t, old, releases.Start(t, releases.Release{Tag: "v1.1.0", Binary: []byte(content(t, next))}))
			after := s.update()
			if after.Version != "1.0.0" || after.Failure == nil || *after.Failure != (proto.UpdateFailure{Version: "1.1.0", Message: c.says, WentBack: true}) {
				t.Errorf("%+v", after)
			}
			if content(t, path) != content(t, old) {
				t.Error("the previous binary is not back")
			}
			s.until("the version is offered again", func() bool { return s.updateStatus().Available != nil })
		})
	}
}
