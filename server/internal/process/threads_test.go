package process

import (
	"bytes"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"testing"
	"time"
)

func threads(t *testing.T) int {
	t.Helper()
	switch runtime.GOOS {
	case "linux":
		tasks, err := os.ReadDir("/proc/self/task")
		if err != nil {
			t.Fatal(err)
		}
		return len(tasks)
	case "darwin":
		listed, err := exec.Command("ps", "-M", "-p", strconv.Itoa(os.Getpid())).Output()
		if err != nil {
			t.Fatal(err)
		}
		return bytes.Count(listed, []byte("\n")) - 1
	default:
		t.Skip("threads are not counted on " + runtime.GOOS)
		return 0
	}
}

func TestARunningProgramHoldsNoThread(t *testing.T) {
	const programs = 40
	before := threads(t)
	for range programs {
		p, err := Start(exec.Command("sleep", "60"), 0)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { p.Kill(); <-p.Exited() })
	}
	time.Sleep(200 * time.Millisecond)
	grown := threads(t) - before
	t.Logf("%d running programs hold %d threads", programs, grown)
	if grown > programs/2 {
		t.Error("the threads grow with the programs")
	}
}

func TestProgramsThatExitTogetherAreAllReported(t *testing.T) {
	const programs = 200
	started := make([]*Process, programs)
	for i := range started {
		p, err := Start(exec.Command("true"), 0)
		if err != nil {
			t.Fatal(err)
		}
		started[i] = p
	}
	for i, p := range started {
		select {
		case <-p.Exited():
			if !p.status.Success() || p.err != nil {
				t.Errorf("program %d: %v %v", i, p.status, p.err)
			}
		case <-time.After(20 * time.Second):
			t.Fatalf("program %d is not reported", i)
		}
	}
}
