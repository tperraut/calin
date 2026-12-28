package git

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"calin/internal/testkit"
)

// hanging is a script that writes its pid to a file, then outlasts any limit.
type hanging struct{ path, pidFile string }

func newHanging(t *testing.T, path string) hanging {
	t.Helper()
	h := hanging{path, path + ".pid"}
	writeExecutable(t, path, "#!/bin/sh\n[ \"$1\" = --warm ] && exit 0\necho $$ > '"+h.pidFile+"'\nexec sleep 30\n")
	// macOS checks a new executable on its first run: about 100 ms, far more when many tests start
	// at once. Paid here, it does not eat into the limit under test.
	check(t, exec.Command(path, "--warm").Run())
	return h
}

// expectGone waits for the end of the process the script was.
func (h hanging) expectGone(t *testing.T) {
	t.Helper()
	pid := must(strconv.Atoi(strings.TrimSpace(read(t, "", h.pidFile))))(t)
	for until := time.Now().Add(2 * time.Second); testkit.Alive(pid); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(until) {
			t.Fatalf("%s still runs", h.path)
		}
	}
}

// cancelOnce is a context that ends once the script runs.
func cancelOnce(t *testing.T, h hanging) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		for !exists(h.pidFile) && ctx.Err() == nil {
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
	}()
	return ctx, cancel
}
