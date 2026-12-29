// Package process starts programs as leaders of a process group of their own, so that whatever
// they start can be killed with them.
//
// The caller owns the pipes. The end of a program and the end of its output are two events: a
// program can exit while something it started still writes. [Process.Wait] tells the first,
// [Drain.Wait] the second, and neither closes a pipe the other needs, which [exec.Cmd.Wait] does.
//
//	p, err := process.Start(cmd, process.Output)
//	drain := process.NewDrain(p.Stdout, func(b []byte) bool { ...; return true })
//	status, err := p.Wait(ctx)       // kills the group when ctx is done
//	p.Kill()                         // what the program left running
//	complete := drain.WaitFor(grace) // the rest of its output
package process

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"sync"
	"syscall"
)

// Pipes says which streams of a program the caller wants the other end of.
type Pipes uint8

const (
	Stdin Pipes = 1 << iota
	Stdout
	Stderr

	// Output is stdout and stderr on the one pipe [Process.Stdout], in the order they are written.
	Output
)

// Process is a running program and its group. The caller closes the pipes it asked for, by
// handing them to a [Drain] or with [Process.Close].
type Process struct {
	Stdin  *os.File
	Stdout *os.File
	Stderr *os.File

	leader *os.Process
	single bool
	sweep  func(leader int)
	exited chan struct{}
	status Status
	err    error

	mu   sync.Mutex
	over bool
}

// Start starts cmd, whose streams that are not in pipes must be nil or an [os.File]. A cmd that
// asks for a session of its own (a terminal) leads its group that way.
func Start(cmd *exec.Cmd, pipes Pipes) (*Process, error) {
	return (&Process{}).start(cmd, pipes)
}

// StartSingle starts a program whose Kill and Terminate signal only the program.
func StartSingle(cmd *exec.Cmd, pipes Pipes) (*Process, error) {
	return (&Process{single: true}).start(cmd, pipes)
}

// StartSession starts cmd as the leader of a session on the terminal that is its stdin. The leader
// is reaped only after waitAndSweep returns, so its PID cannot be reused during the cleanup.
func StartSession(cmd *exec.Cmd, waitAndSweep func(leader int)) (*Process, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	return (&Process{sweep: waitAndSweep}).start(cmd, 0)
}

func (p *Process) start(cmd *exec.Cmd, pipes Pipes) (*Process, error) {
	p.exited = make(chan struct{})
	theirs, err := p.connect(cmd, pipes)
	defer closeAll(theirs)
	if err != nil {
		p.Close()
		return nil, err
	}
	for _, stream := range []any{cmd.Stdin, cmd.Stdout, cmd.Stderr} {
		if _, isFile := stream.(*os.File); stream != nil && !isFile {
			p.Close()
			return nil, errors.New("process: a stream is neither a pipe nor a file")
		}
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = !p.single && !cmd.SysProcAttr.Setsid
	if err := cmd.Start(); err != nil {
		p.Close()
		return nil, err
	}
	p.leader = cmd.Process
	go p.reap()
	return p, nil
}

func (p *Process) connect(cmd *exec.Cmd, pipes Pipes) (theirs []*os.File, err error) {
	open := func(ours **os.File, writes bool) *os.File {
		if err != nil {
			return nil
		}
		var r, w *os.File
		if r, w, err = os.Pipe(); err != nil {
			return nil
		}
		if writes {
			r, w = w, r
		}
		*ours, theirs = r, append(theirs, w)
		return w
	}
	if pipes&Stdin != 0 {
		cmd.Stdin = open(&p.Stdin, true)
	}
	if pipes&(Stdout|Output) != 0 {
		cmd.Stdout = open(&p.Stdout, false)
	}
	switch {
	case pipes&Output != 0:
		cmd.Stderr = cmd.Stdout
	case pipes&Stderr != 0:
		cmd.Stderr = open(&p.Stderr, false)
	}
	return theirs, err
}

func (p *Process) reap() {
	awaitExit(p.PID())
	if p.sweep != nil {
		p.sweep(p.PID())
	}
	defer close(p.exited)
	state, err := p.leader.Wait()
	if err != nil {
		p.err = err
		return
	}
	p.status = Status{state.Sys().(syscall.WaitStatus)}
}

func (p *Process) PID() int { return p.leader.Pid }

// Exited is closed once the program itself has exited and is reaped.
func (p *Process) Exited() <-chan struct{} { return p.exited }

// Wait waits for the program itself to exit. When ctx is done first, the whole group is killed
// and the error is that of ctx. A program that has exited wins over a ctx that is done.
func (p *Process) Wait(ctx context.Context) (Status, error) {
	select {
	case <-p.exited:
		return p.status, p.err
	default:
	}
	select {
	case <-p.exited:
		return p.status, p.err
	case <-ctx.Done():
		p.Kill()
		<-p.exited
		return Status{}, ctx.Err()
	}
}

// Terminate asks every process of the group to exit.
func (p *Process) Terminate() { p.signal(syscall.SIGTERM) }

// Kill kills every process of the group. Call it also right after the program exited, for what
// it left running. Later calls do nothing: the group's number may belong to another by then.
func (p *Process) Kill() { p.signal(syscall.SIGKILL) }

func (p *Process) signal(signal syscall.Signal) {
	if p.single {
		_ = p.leader.Signal(signal)
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.over {
		return
	}
	select {
	case <-p.exited:
		p.over = signal == syscall.SIGKILL
	default:
	}
	// Fails when the group is already empty, which is the goal.
	_ = syscall.Kill(-p.leader.Pid, signal)
}

// Close closes the caller's ends of the pipes. Closing one twice does no harm.
func (p *Process) Close() { closeAll([]*os.File{p.Stdin, p.Stdout, p.Stderr}) }

func closeAll(files []*os.File) {
	for _, file := range files {
		if file != nil {
			_ = file.Close()
		}
	}
}
