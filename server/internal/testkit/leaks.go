package testkit

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

const Marker = "CALIN_TEST_PROCESS"

const settle = 5 * time.Second

// Main runs the tests of a package, in a temporary folder whose path has no link, then fails when
// they left a goroutine or a process running. A package calls it from its TestMain.
func Main(m *testing.M) {
	mark := strconv.Itoa(os.Getpid())
	if err := os.Setenv(Marker, mark); err != nil {
		panic(err)
	}
	// macOS's temporary folder is under /var, a link to /private/var.
	temp, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		panic(err)
	}
	if err := os.Setenv("TMPDIR", temp); err != nil {
		panic(err)
	}
	code := m.Run()
	if code == 0 {
		if left := leftAfter(settle, mark); len(left) > 0 {
			fmt.Fprintf(os.Stderr, "FAIL: the tests left behind:\n\n%s\n", strings.Join(left, "\n\n"))
			code = 1
		}
	}
	os.Exit(code)
}

func leftAfter(limit time.Duration, mark string) []string {
	for deadline := time.Now().Add(limit); ; time.Sleep(20 * time.Millisecond) {
		left := append(goroutines(), processes(mark)...)
		if len(left) == 0 || time.Now().After(deadline) {
			return left
		}
	}
}

func goroutines() []string {
	stacks := make([]byte, 1<<20)
	for {
		n := runtime.Stack(stacks, true)
		if n < len(stacks) {
			stacks = stacks[:n]
			break
		}
		stacks = make([]byte, 2*len(stacks))
	}
	var left []string
	for i, stack := range strings.Split(string(stacks), "\n\n") {
		if i > 0 && strings.Contains(stack, "calin/internal/") {
			left = append(left, stack)
		}
	}
	return left
}

func processes(mark string) []string {
	stats, _ := filepath.Glob("/proc/[0-9]*/stat")
	if len(stats) == 0 {
		return children()
	}
	var left []string
	for _, path := range stats {
		dir := filepath.Dir(path)
		stat, err := os.ReadFile(path)
		if err != nil || filepath.Base(dir) == strconv.Itoa(os.Getpid()) {
			continue
		}
		_, parent, ok := parseStat(string(stat))
		environ, _ := os.ReadFile(filepath.Join(dir, "environ"))
		marked := bytes.Contains(append([]byte{0}, environ...), []byte("\x00"+Marker+"="+mark+"\x00"))
		if marked || ok && parent == os.Getpid() {
			left = append(left, "process "+strings.TrimSpace(string(stat)))
		}
	}
	return left
}

func children() []string {
	ps := exec.Command("ps", "-axo", "pid=,ppid=,stat=,command=")
	listed, err := ps.Output()
	if err != nil {
		return []string{fmt.Sprintf("ps could not list the processes: %v", err)}
	}
	var left []string
	for line := range strings.Lines(string(listed)) {
		fields := strings.Fields(line)
		if len(fields) > 2 && fields[1] == strconv.Itoa(os.Getpid()) && fields[0] != strconv.Itoa(ps.Process.Pid) {
			left = append(left, "process "+strings.TrimSpace(line))
		}
	}
	return left
}
