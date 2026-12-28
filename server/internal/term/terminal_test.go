package term

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"calin/internal/testkit"
)

func sh(script string) Config {
	c := NewConfig("/")
	c.Program = "/bin/sh"
	c.Args = []string{"-c", script}
	return c
}
func spawn(t *testing.T, c Config) *Terminal {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	p, err := Spawn(ctx, c)
	check(t, err)
	t.Cleanup(p.Close)
	return p
}
func all(p *Terminal) string {
	var b strings.Builder
	for v := range p.Output {
		b.Write(v)
	}
	return b.String()
}
func until(t *testing.T, p *Terminal, needle string) string {
	t.Helper()
	var b strings.Builder
	for v := range p.Output {
		b.Write(v)
		if strings.Contains(b.String(), needle) {
			return b.String()
		}
	}
	t.Fatalf("missing %q in %q", needle, b.String())
	return ""
}
func pid(t *testing.T, s string) int {
	t.Helper()
	var n int
	_, err := fmt.Sscanf(s, "child:%d.", &n)
	check(t, err)
	if n <= 1 {
		t.Fatal("invalid pid")
	}
	return n
}
func waitCode(t *testing.T, p *Terminal) *int32 {
	t.Helper()
	code, err := p.Wait(t.Context())
	check(t, err)
	return code
}

func TestCanceledWait(t *testing.T) {
	p := spawn(t, sh("read go; exit 7"))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := p.Wait(ctx)
	equal(t, err, context.Canceled)
	check(t, p.Write(t.Context(), []byte("\n")))
	equal(t, *waitCode(t, p), int32(7))
	p.signal = func() { t.Error("signalled a reaped leader") }
	p.Kill()
}

func TestCloseAfterRefusedKill(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &Terminal{closed: make(chan struct{}), finished: make(chan struct{})}
		p.signal = func() {}
		time.AfterFunc(time.Minute, func() { close(p.finished) })
		start := time.Now()
		p.Close()
		equal(t, time.Since(start), 5*time.Second)
	})
}

func TestWriteCopiesInput(t *testing.T) {
	p := &Terminal{input: make(chan []byte, 1)}
	data := []byte("hello")
	check(t, p.Write(t.Context(), data))
	data[0] = 'j'
	equal(t, string(<-p.input), "hello")
}

func TestDescriptors(t *testing.T) {
	count := func() int {
		fds, err := os.ReadDir("/dev/fd")
		check(t, err)
		return len(fds)
	}
	spawn(t, sh("exit")).Close()
	before := count()
	for range 3 {
		p := spawn(t, sh("exit"))
		all(p)
		p.Close()
	}
	equal(t, count(), before)
}

func TestShared(t *testing.T) {
	p := spawn(t, sh("read go; exit 4"))
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() {
			if c, err := p.Wait(t.Context()); err != nil || c == nil || *c != 4 {
				t.Error("wrong exit code")
			}
		})
	}
	check(t, p.Write(t.Context(), []byte("\n")))
	wg.Wait()
}
func TestExitZero(t *testing.T) {
	p := spawn(t, sh("printf 'hello %s' world"))
	equal(t, all(p), "hello world")
	equal(t, *waitCode(t, p), int32(0))
	equal(t, *waitCode(t, p), int32(0))
}
func TestNonzero(t *testing.T) {
	p := spawn(t, sh("echo bye; exit 3"))
	equal(t, *waitCode(t, p), int32(3))
	equal(t, all(p), "bye\r\n")
}
func TestCWD(t *testing.T) {
	c := sh("pwd -P")
	cwd, err := filepath.EvalSymlinks(t.TempDir())
	check(t, err)
	c.Cwd = cwd
	p := spawn(t, c)
	equal(t, strings.TrimSpace(all(p)), cwd)
	equal(t, *waitCode(t, p), int32(0))
}
func TestInput(t *testing.T) {
	t.Setenv("CALIN_INSTANCE", "go")
	t.Setenv("CALIN_HOME", "directory")
	t.Setenv("CALIN_SESSION_ID", "sid")
	c := sh(`read line; echo "got:$line:$CALIN_TEST_VALUE:$CALIN_INSTANCE:$CALIN_HOME:$CALIN_SESSION_ID:$CALIN_ARTIFACTS_DIR"`)
	c.Env = []string{"CALIN_TEST_VALUE=from-config"}
	p := spawn(t, c)
	check(t, p.Write(t.Context(), []byte("typed\n")))
	equal(t, strings.Contains(all(p), "got:typed:from-config::::\r\n"), true)
	equal(t, *waitCode(t, p), int32(0))
}
func TestTermEnv(t *testing.T) {
	c := sh(`echo "$TERM/$COLORTERM"`)
	c.Env = []string{"TERM=dumb", "COLORTERM=no"}
	equal(t, strings.TrimSpace(all(spawn(t, c))), "xterm-256color/truecolor")
}
func TestResize(t *testing.T) {
	c := sh("stty size; read a; stty size; read b; stty size")
	c.Cols, c.Rows = 100, 30
	p := spawn(t, c)
	until(t, p, "30 100\r\n")
	check(t, p.Resize(132, 43))
	check(t, p.Write(t.Context(), []byte("\n")))
	until(t, p, "43 132\r\n")
	check(t, p.Resize(0, 5000))
	check(t, p.Write(t.Context(), []byte("\n")))
	until(t, p, "1000 1\r\n")
	equal(t, *waitCode(t, p), int32(0))
}
func TestInitialSize(t *testing.T) {
	c := sh("stty size")
	c.Cols, c.Rows = 0, 0
	equal(t, all(spawn(t, c)), "1 1\r\n")
}
func TestKill(t *testing.T) {
	p := spawn(t, sh(`sleep 1000 & echo "child:$!."; sleep 1000`))
	child := pid(t, until(t, p, "."))
	equal(t, testkit.Alive(child), true)
	start := time.Now()
	p.Kill()
	equal(t, waitCode(t, p), nil)
	equal(t, time.Since(start) < 2*time.Second, true)
	equal(t, testkit.Alive(child), false)
	equal(t, testkit.Alive(p.PID()), false)
	all(p)
	p.Kill()
	equal(t, p.Write(t.Context(), []byte("x")), ErrClosed)
	equal(t, p.Resize(80, 24), ErrClosed)
}
func TestJobGroup(t *testing.T) {
	p := spawn(t, sh(`set -m; sleep 1000 & echo "child:$!."; wait`))
	child := pid(t, until(t, p, "."))
	group, err := syscall.Getpgid(child)
	check(t, err)
	equal(t, group, child)
	if runtime.GOOS == "linux" {
		b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", child))
		check(t, err)
		v, ok := parseStat(string(b))
		equal(t, ok, true)
		equal(t, v.session, p.PID())
	}
	p.Kill()
	equal(t, waitCode(t, p), nil)
	equal(t, testkit.Alive(child), false)
}
func TestExitCleanup(t *testing.T) {
	p := spawn(t, sh(`trap "" HUP; sleep 1000 & echo "child:$!."; exit 7`))
	child := pid(t, until(t, p, "."))
	equal(t, *waitCode(t, p), int32(7))
	equal(t, testkit.Alive(child), false)
	all(p)
}
func TestClose(t *testing.T) {
	p := spawn(t, sh(`sleep 1000 & echo "child:$!."; echo "shell:$$."; wait`))
	out := until(t, p, fmt.Sprintf("shell:%d.", p.PID()))
	child := pid(t, out)
	p.Close()
	all(p)
	equal(t, testkit.Alive(p.PID()), false)
	equal(t, testkit.Alive(child), false)
}
func TestSlowReader(t *testing.T) {
	p := spawn(t, sh("stty -onlcr; seq 1 750000"))
	select {
	case <-p.done:
		t.Fatal("no backpressure")
	case <-time.After(300 * time.Millisecond):
	}
	equal(t, cap(p.Output), 64)
	var out bytes.Buffer
	n := 0
	for b := range p.Output {
		out.Write(b)
		n++
		if n%4 == 0 {
			time.Sleep(time.Millisecond)
		}
	}
	expected := make([]byte, 0, 5200000)
	for i := 1; i <= 750000; i++ {
		expected = strconv.AppendInt(expected, int64(i), 10)
		expected = append(expected, '\n')
	}
	equal(t, len(expected) > 5000000, true)
	equal(t, out.Len(), len(expected))
	equal(t, bytes.Equal(out.Bytes(), expected), true)
	equal(t, *waitCode(t, p), int32(0))
}
func TestBlockedInput(t *testing.T) {
	p := spawn(t, sh("stty raw -echo; echo ready; exec sleep 1000"))
	until(t, p, "ready\n")
	input := bytes.Repeat([]byte{'x'}, 65536)
	stalled := false
	for range 500 {
		ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
		err := p.Write(ctx, input)
		cancel()
		if err == context.DeadlineExceeded {
			stalled = true
			break
		}
		check(t, err)
	}
	equal(t, stalled, true)
	p.Kill()
	equal(t, waitCode(t, p), nil)
	equal(t, all(p), "")
	equal(t, p.Write(t.Context(), input), ErrClosed)
}

const setsid = `perl -MPOSIX -e "POSIX::setsid(); exec @ARGV" `

func TestDetachedTTY(t *testing.T) {
	p := spawn(t, sh(setsid+`sh -c 'echo detached; exec sleep 1000' & echo "child:$!."; read go; echo bye`))
	out := until(t, p, ".")
	child := pid(t, out)
	defer syscall.Kill(child, syscall.SIGKILL)
	if !strings.Contains(out, "detached") {
		until(t, p, "detached")
	}
	check(t, p.Write(t.Context(), []byte("\n")))
	equal(t, *waitCode(t, p), int32(0))
	start := time.Now()
	equal(t, strings.Contains(all(p), "bye"), true)
	equal(t, time.Since(start) < 5*time.Second, true)
	equal(t, testkit.Alive(child), true)
}
func TestDetachedWriter(t *testing.T) {
	p := spawn(t, sh(setsid+`sh -c 'echo "child:$$."; exec yes' & read go; exit 0`))
	child := pid(t, until(t, p, "."))
	defer syscall.Kill(child, syscall.SIGKILL)
	check(t, p.Write(t.Context(), []byte("\n")))
	equal(t, *waitCode(t, p), int32(0))
	start := time.Now()
	n := 0
	for v := range p.Output {
		n += len(v)
	}
	equal(t, time.Since(start) < 10*time.Second, true)
	equal(t, n < 2*1024*1024, true)
}
func TestSpawnErrors(t *testing.T) {
	for _, v := range []string{"/nonexistent/program", "/nonexistent/directory"} {
		c := NewConfig("/")
		if strings.HasSuffix(v, "program") {
			c.Program = v
		} else {
			c.Cwd = v
		}
		_, err := Spawn(t.Context(), c)
		if err == nil || !strings.Contains(err.Error(), v) {
			t.Fatal(err)
		}
	}
}

func TestCancelWhileOutputFull(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	p, err := Spawn(ctx, sh("exec yes"))
	check(t, err)
	deadline := time.Now().Add(5 * time.Second)
	for len(p.Output) < 64 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	equal(t, len(p.Output), 64)
	cancel()
	select {
	case <-p.finished:
	case <-time.After(5 * time.Second):
		t.Fatal("terminal stayed open")
	}
	equal(t, testkit.Alive(p.PID()), false)
}

func TestProgramHasAControllingTerminal(t *testing.T) {
	// A shell would take the terminal by itself.
	c := NewConfig("/")
	c.Program, c.Args = "/bin/cp", []string{"/dev/null", "/dev/tty"}
	equal(t, *waitCode(t, spawn(t, c)), 0)
}
