package process

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"calin/internal/testkit"
)

func TestMain(m *testing.M) { testkit.Main(m) }

func sh(script string) *exec.Cmd { return exec.Command("sh", "-c", script) }

func run(t *testing.T, script string, options Options) Result {
	t.Helper()
	result, err := Run(t.Context(), sh(script), options)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func pidIn(t *testing.T, file string) int {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		content, _ := os.ReadFile(file)
		if pid, err := strconv.Atoi(strings.TrimSpace(string(content))); err == nil {
			return pid
		}
	}
	t.Fatalf("no pid in %s", file)
	return 0
}

func expectGone(t *testing.T, pid int) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); testkit.Alive(pid); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("process %d still runs", pid)
		}
	}
}

func TestBothOutputsAndTheStatusAreReported(t *testing.T) {
	result := run(t, "echo out; echo err >&2; exit 3", Options{})
	if string(result.Stdout) != "out\n" || string(result.Stderr) != "err\n" {
		t.Errorf("%q %q", result.Stdout, result.Stderr)
	}
	if code, exited := result.Status.Code(); code != 3 || !exited || result.Status.Success() {
		t.Errorf("%v", result.Status)
	}
}

func TestInputAndOutputLargerThanAPipeDoNotBlock(t *testing.T) {
	big := bytes.Repeat([]byte("0123456789abcdef"), 1<<16)
	for _, leave := range []bool{false, true} {
		if got := run(t, "cat", Options{Stdin: big, LeaveRunning: leave}); !bytes.Equal(got.Stdout, big) {
			t.Errorf("%d bytes came back of %d", len(got.Stdout), len(big))
		}
	}
	// A program that does not read its input ends all the same.
	if got := run(t, "echo done", Options{Stdin: big}); string(got.Stdout) != "done\n" {
		t.Errorf("%q", got.Stdout)
	}
}

func TestAProgramWithoutInputReadsItsEndAtOnce(t *testing.T) {
	if got := run(t, "cat; echo done", Options{}); string(got.Stdout) != "done\n" {
		t.Errorf("%q", got.Stdout)
	}
}

func TestOutputWrittenUntilTheVeryExitIsKept(t *testing.T) {
	// A background job writes the last lines after the program itself is gone.
	result := run(t, "head -c 300000 /dev/zero; (sleep 0.1; echo late) &", Options{LeaveRunning: true})
	if len(result.Stdout) != 300000+len("late\n") {
		t.Errorf("%d bytes", len(result.Stdout))
	}
	if result := run(t, "head -c 300000 /dev/zero", Options{}); len(result.Stdout) != 300000 {
		t.Errorf("%d bytes", len(result.Stdout))
	}
}

func TestStdoutIsClosedAtItsLimit(t *testing.T) {
	result := run(t, "exec yes", Options{MaxStdout: 100001})
	if len(result.Stdout) != 100001 {
		t.Errorf("%d bytes", len(result.Stdout))
	}
}

func TestWhatAProgramLeftRunningIsKilledAndDoesNotHoldItUp(t *testing.T) {
	file := filepath.Join(t.TempDir(), "pid")
	started := time.Now()
	result := run(t, "sleep 60 & echo $! > '"+file+"'; echo started", Options{})
	if string(result.Stdout) != "started\n" || time.Since(started) > 10*time.Second {
		t.Errorf("%q after %v", result.Stdout, time.Since(started))
	}
	expectGone(t, pidIn(t, file))
}

func TestWhatLeftTheGroupCannotHoldThePipeOpenForEver(t *testing.T) {
	if _, err := exec.LookPath("setsid"); err != nil {
		t.Skip("no setsid here")
	}
	file := filepath.Join(t.TempDir(), "pid")
	script := "echo lost; setsid sh -c 'echo $$ > \"" + file + "\"; exec sleep 60' & while [ ! -s '" + file + "' ]; do :; done"
	started := time.Now()
	result := run(t, script, Options{})
	pid := pidIn(t, file)
	defer syscall.Kill(pid, syscall.SIGKILL)
	if len(result.Stdout) != 0 || time.Since(started) > 10*time.Second {
		t.Errorf("%q after %v", result.Stdout, time.Since(started))
	}
	if !testkit.Alive(pid) {
		t.Error("a process of another session was killed")
	}
}

func TestACancelledProgramIsKilledWithWhatItStarted(t *testing.T) {
	for _, leave := range []bool{false, true} {
		file := filepath.Join(t.TempDir(), "pid")
		ctx, cancel := context.WithCancel(t.Context())
		go func() {
			defer cancel()
			for i := 0; i < 1000; i++ {
				if content, _ := os.ReadFile(file); len(content) > 0 {
					return
				}
				time.Sleep(5 * time.Millisecond)
			}
		}()
		_, err := Run(ctx, sh("sleep 60 & echo $! > '"+file+"'; wait"), Options{LeaveRunning: leave})
		if !errors.Is(err, context.Canceled) {
			t.Errorf("%v", err)
		}
		expectGone(t, pidIn(t, file))
	}
}

func TestAJobThatOutlivesItsProgramIsKilledWhenCancelled(t *testing.T) {
	file := filepath.Join(t.TempDir(), "pid")
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	_, err := Run(ctx, sh("sleep 60 & echo $! > '"+file+"'"), Options{LeaveRunning: true})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("%v", err)
	}
	expectGone(t, pidIn(t, file))
}

func TestAProgramThatCannotStartIsAnError(t *testing.T) {
	_, err := Run(t.Context(), exec.Command(filepath.Join(t.TempDir(), "nope")), Options{Stdin: []byte("x")})
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("%v", err)
	}
	cmd := sh("true")
	cmd.Stdout = &bytes.Buffer{}
	if _, err := Start(cmd, 0); err == nil {
		t.Error("a stream that needs a goroutine of os/exec was accepted")
	}
	done, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Run(done, sh("true"), Options{}); !errors.Is(err, context.Canceled) {
		t.Errorf("%v", err)
	}
}

func TestAProcessIsAskedToExitBeforeItIsKilled(t *testing.T) {
	p, err := Start(sh("trap 'echo bye; exit 7' TERM; echo ready; while :; do sleep 0.01; done"), Output)
	if err != nil {
		t.Fatal(err)
	}
	ready := make(chan struct{}, 1)
	tail := NewTail(100)
	drain := NewDrain(p.Stdout, func(chunk []byte) bool {
		tail.Add(chunk)
		select {
		case ready <- struct{}{}:
		default:
		}
		return true
	})
	<-ready
	p.Terminate()
	status, err := p.Wait(t.Context())
	if err != nil || status.String() != "exit status: 7" {
		t.Errorf("%v %v", status, err)
	}
	p.Kill()
	p.Kill()
	if !drain.WaitFor(5 * time.Second) {
		t.Error("the output did not end")
	}
	if kept, _, _ := tail.Text(); kept != "ready\nbye\n" {
		t.Errorf("%q", kept)
	}
}

func TestAStatusReadsAsRustWritesIt(t *testing.T) {
	for script, want := range map[string]string{
		"exit 0":        "exit status: 0",
		"exit 4":        "exit status: 4",
		"kill -9 $$":    "signal: 9 (SIGKILL)",
		"kill -TERM $$": "signal: 15 (SIGTERM)",
	} {
		if got := run(t, script, Options{}).Status.String(); got != want {
			t.Errorf("%s: %s", script, got)
		}
	}
	if got := (Status{syscall.WaitStatus(134)}).String(); got != "signal: 6 (SIGABRT) (core dumped)" {
		t.Error(got)
	}
}
