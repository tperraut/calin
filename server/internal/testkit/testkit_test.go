package testkit

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) { Main(m) }

func TestTheTemporaryFolderHasNoLinkInItsPath(t *testing.T) {
	dir := t.TempDir()
	if real, err := filepath.EvalSymlinks(dir); err != nil || real != dir {
		t.Errorf("%s is %s: %v", dir, real, err)
	}
}

func start(t *testing.T, name string, args ...string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	return cmd
}

func stop(cmd *exec.Cmd) {
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
}

func TestARunningProcessIsAliveUntilItExits(t *testing.T) {
	child := start(t, "sleep", "30")
	if !Alive(child.Process.Pid) {
		t.Error("a running process is not alive")
	}
	stop(child)
	if Alive(child.Process.Pid) {
		t.Error("a reaped process is alive")
	}
}

func TestAZombieIsNotAlive(t *testing.T) {
	child := start(t, "sh", "-c", "exit 0")
	for deadline := time.Now().Add(5 * time.Second); Alive(child.Process.Pid); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("it never exited")
		}
	}
	_ = child.Wait()
}

func TestThisProcessIsAlive(t *testing.T) {
	if !Alive(os.Getpid()) {
		t.Error("this process is not alive")
	}
}

func TestALeftGoroutineIsFound(t *testing.T) {
	release := make(chan struct{})
	go func() { <-release }()
	left := strings.Join(leftAfter(0, os.Getenv(Marker)), "\n")
	close(release)
	if !strings.Contains(left, "TestALeftGoroutineIsFound") {
		t.Errorf("not found in %q", left)
	}
}

func TestALeftProcessIsFoundAlsoWhenItsParentIsGone(t *testing.T) {
	child := start(t, "sleep", "30")
	left := processes(os.Getenv(Marker))
	stop(child)
	if len(left) != 1 || !strings.Contains(left[0], "sleep") {
		t.Errorf("a child: %q", left)
	}

	if _, err := os.Stat("/proc/self/environ"); err != nil {
		t.Skip("an orphan is only looked for where there is /proc")
	}
	if err := exec.Command("sh", "-c", "sleep 1 >/dev/null 2>&1 &").Run(); err != nil {
		t.Fatal(err)
	}
	if left := processes(os.Getenv(Marker)); len(left) != 1 || !strings.Contains(left[0], "sleep") {
		t.Errorf("an orphan: %q", left)
	}
	for deadline := time.Now().Add(settle); len(processes(os.Getenv(Marker))) > 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the orphan is still listed after it exited")
		}
	}
}
