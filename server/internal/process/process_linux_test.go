package process

import (
	"os"
	"os/exec"
	"testing"
	"time"
)

func threads(t *testing.T) int {
	t.Helper()
	tasks, err := os.ReadDir("/proc/self/task")
	if err != nil {
		t.Fatal(err)
	}
	return len(tasks)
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
	if grown := threads(t) - before; grown > programs/2 {
		t.Errorf("%d running programs hold %d threads", programs, grown)
	}
}
