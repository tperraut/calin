package process

import (
	"context"
	"os/exec"
	"time"
)

// drainGrace is how long the output of a program that is gone may still trickle in.
const drainGrace = 500 * time.Millisecond

// Options changes how [Run] runs a program.
type Options struct {
	// Stdin is written to the program, when not nil.
	Stdin []byte

	// MaxStdout, when not zero, is after how many bytes stdout is closed.
	MaxStdout int

	// LeaveRunning waits for the end of the output as long as ctx allows, and leaves alone what
	// the program started and left running. Otherwise that is killed when the program exits, and
	// a stream that still does not end counts as empty.
	LeaveRunning bool
}

// Result is what a finished program said.
type Result struct {
	Status Status
	Stdout []byte
	Stderr []byte
}

// Run runs cmd to its end and collects both of its outputs. When ctx is done first, the program
// is killed with whatever it started and the error is that of ctx; any other error means it could
// not be started.
func Run(ctx context.Context, cmd *exec.Cmd, options Options) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	pipes := Stdout | Stderr
	if options.Stdin != nil {
		pipes |= Stdin
	}
	p, err := Start(cmd, pipes)
	if err != nil {
		return Result{}, err
	}
	defer p.Close()
	if p.Stdin != nil {
		go func() {
			defer p.Stdin.Close()
			// A closed pipe means the program stopped reading; its status tells why.
			_, _ = p.Stdin.Write(options.Stdin)
		}()
	}
	stdout, stderr := collect(p.Stdout, options.MaxStdout), collect(p.Stderr, 0)

	status, err := p.Wait(ctx)
	if err != nil {
		stdout.WaitFor(0)
		stderr.WaitFor(0)
		return Result{}, err
	}
	if options.LeaveRunning {
		if !stdout.Wait(ctx) || !stderr.Wait(ctx) {
			if err := ctx.Err(); err != nil {
				p.Kill()
				stderr.Wait(ctx)
				return Result{}, err
			}
		}
		return Result{status, stdout.taken(), stderr.taken()}, nil
	}
	p.Kill()
	stdout.WaitFor(drainGrace)
	stderr.WaitFor(drainGrace)
	return Result{status, stdout.taken(), stderr.taken()}, nil
}
