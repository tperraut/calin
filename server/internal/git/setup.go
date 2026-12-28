package git

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"time"

	"calin/internal/process"
)

// setupOutputLimit is how much of a setup command's output is kept: the end of it, where a
// failing command says why.
const setupOutputLimit = 64 * 1024

// CheckOutputLimit is how much of a check's output is kept (workflows spec, section 3).
const CheckOutputLimit = 16 * 1024

// drainGrace is how long the output of a command that is gone may still trickle in. Something it
// left running in the background can hold the pipe open for ever.
const drainGrace = 500 * time.Millisecond

// End is how a shell command stopped running.
type End int

const (
	// Exited is a command that ended by itself; its status tells how.
	Exited End = iota

	// TimedOut is a command that was still running at its limit and was killed.
	TimedOut

	// Cancelled is a command killed because its context was done.
	Cancelled
)

// Live hears what a command writes, as it writes it, on the goroutine that reads the output. The
// bytes are only valid during the call.
type Live func([]byte)

// SetupRun is a setup command that ran, however it ended.
type SetupRun struct {
	// Output is standard output and standard error in the order they were written, cut to its
	// last 64 KiB with a note when it was longer.
	Output string
	End    End

	// Status is how the command exited, when it did: `exit status: 1`.
	Status process.Status
}

func (r SetupRun) Succeeded() bool { return r.End == Exited && r.Status.Success() }

// RunSetup runs command with `sh -c` in dir and waits for it, for at most limit. live may be nil.
//
// The command gets no input. It runs in a process group of its own, and the whole group is
// killed when the command ends, at the limit, or once ctx is done: nothing it started lives on.
//
// An error means the command could not be run at all; a command that ran and failed is a
// [SetupRun].
func RunSetup(ctx context.Context, dir, command string, limit time.Duration, live Live) (SetupRun, error) {
	ran, err := runShell(ctx, dir, command, "the setup command", limit, setupOutputLimit, live)
	if err != nil {
		return SetupRun{}, err
	}
	output, size, total := ran.tail.Text()
	if total > setupOutputLimit {
		output = fmt.Sprintf("[output truncated: last %d of %d bytes]\n%s", size, total, output)
	}
	return SetupRun{output, ran.end, ran.status}, nil
}

// CheckRun is a check command that ran, however it ended.
type CheckRun struct {
	// Output is standard output and standard error in the order they were written, cut to its
	// last 16 KiB.
	Output string
	End    End

	// Status is how the command exited, when it did. It has no code when a signal ended it.
	Status process.Status

	// Bytes is how much the command wrote in all.
	Bytes int

	// Complete is false when the output was given up before its end.
	Complete bool
}

// Passed is true when the command exited with status 0.
func (r CheckRun) Passed() bool { return r.End == Exited && r.Status.Success() }

// RunCheck runs a check as [RunSetup] runs a setup command, but keeps only the last
// [CheckOutputLimit] bytes of what it wrote, without a note about the cut. live, which may be
// nil, hears all of it.
func RunCheck(ctx context.Context, dir, command string, limit time.Duration, live Live) (CheckRun, error) {
	ran, err := runShell(ctx, dir, command, "the check command", limit, CheckOutputLimit, live)
	if err != nil {
		return CheckRun{}, err
	}
	output, _, total := ran.tail.Text()
	return CheckRun{output, ran.end, ran.status, total, ran.complete}, nil
}

type shellRun struct {
	tail     *process.Tail
	end      End
	status   process.Status
	complete bool
}

// runShell runs command, which errors call what, and keeps the last keep bytes of its output.
func runShell(ctx context.Context, dir, command, what string, limit time.Duration, keep int, live Live) (*shellRun, error) {
	dir, err := workDir(dir)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command("sh", "-c", command)
	cmd.Dir = dir
	// The command may run git, which must see the worktree it is in.
	cmd.Env = process.UserEnviron(inherited...)
	// One pipe for both streams keeps their lines in order.
	p, err := process.Start(cmd, process.Output)
	if err != nil {
		return nil, &IOError{"running " + what + " in " + dir, err}
	}
	ran := &shellRun{tail: process.NewTail(keep)}
	drain := process.NewDrain(p.Stdout, func(chunk []byte) bool {
		ran.tail.Add(chunk)
		if live != nil {
			live(chunk)
		}
		return true
	})
	limited, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	ran.status, err = p.Wait(limited)
	// What the command left running may still hold the pipe; kill the group even after a clean
	// exit, then take what was written.
	p.Kill()
	ran.complete = drain.WaitFor(drainGrace)
	switch {
	case err == nil:
	case errors.Is(err, context.DeadlineExceeded):
		ran.end = TimedOut
	case errors.Is(err, context.Canceled):
		ran.end = Cancelled
	default:
		return nil, &IOError{"running " + what + " in " + dir, err}
	}
	return ran, nil
}
