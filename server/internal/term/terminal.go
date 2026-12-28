package term

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"time"

	"calin/internal/process"
	"calin/internal/text"
	"github.com/creack/pty"
	"golang.org/x/sys/unix"
)

type Config struct {
	Cwd        string
	Cols, Rows uint16
	Program    string
	Args, Env  []string
}

func NewConfig(cwd string) Config { return Config{Cwd: cwd, Cols: 80, Rows: 24} }

func defaultShell(shell string) string {
	for _, path := range []string{shell, "/bin/bash"} {
		if fi, err := os.Stat(path); err == nil && fi.Mode().IsRegular() {
			return path
		}
	}
	return "/bin/sh"
}

func (c Config) command() (string, []string) {
	if c.Program != "" {
		return c.Program, c.Args
	}
	return defaultShell(os.Getenv("SHELL")), []string{"-i"}
}

var ErrClosed = errors.New("terminal is closed")

const killTimeout = 5 * time.Second

type Terminal struct {
	Output                 <-chan []byte
	input                  chan []byte
	child                  *process.Process
	signal                 func()
	master                 *os.File
	fd                     int
	live                   sync.Mutex
	ended                  bool
	inputEnded             chan struct{}
	exit                   *os.File
	done, closed, finished chan struct{}
	closeOnce, killOnce    sync.Once
	code                   *int32
}

func size(cols, rows uint16) *unix.Winsize {
	return &unix.Winsize{Col: min(max(cols, 1), 1000), Row: min(max(rows, 1), 1000)}
}

func Spawn(ctx context.Context, c Config) (*Terminal, error) {
	if fi, err := os.Stat(c.Cwd); err != nil || !fi.IsDir() {
		return nil, fmt.Errorf("failed to start terminal: %s is not a directory", c.Cwd)
	}
	master, slave, err := pty.Open()
	if err != nil {
		return nil, fmt.Errorf("failed to start terminal: open a pty: %w", err)
	}
	defer slave.Close()
	t, err := start(ctx, c, master, slave)
	if err != nil {
		master.Close()
		return nil, fmt.Errorf("failed to start terminal: %w", err)
	}
	return t, nil
}

func start(ctx context.Context, c Config, master, slave *os.File) (*Terminal, error) {
	fd := int(master.Fd())
	if err := unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, size(c.Cols, c.Rows)); err != nil {
		return nil, fmt.Errorf("size the pty: %w", err)
	}
	if err := unix.SetNonblock(fd, true); err != nil {
		return nil, fmt.Errorf("configure the pty: %w", err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	prog, args := c.command()
	cmd := exec.Command(prog, args...)
	cmd.Dir = c.Cwd
	cmd.Env = append(process.UserEnviron(), c.Env...)
	cmd.Env = append(cmd.Env, "TERM=xterm-256color", "COLORTERM=truecolor")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	output := make(chan []byte, 64)
	t := &Terminal{
		Output: output, input: make(chan []byte, 64), master: master, fd: fd, exit: r,
		done: make(chan struct{}), closed: make(chan struct{}), finished: make(chan struct{}), inputEnded: make(chan struct{}),
	}
	t.child, err = process.StartSession(cmd, func(leader int) { waitAndSweep(leader); t.live.Lock(); t.ended = true; t.live.Unlock() })
	if err != nil {
		r.Close()
		w.Close()
		return nil, fmt.Errorf("%s: %s", prog, text.OSError(err))
	}
	t.signal = t.kill
	go t.run(ctx, w, output)
	return t, nil
}

func (t *Terminal) run(ctx context.Context, signal *os.File, out chan []byte) {
	defer close(t.finished)
	defer t.master.Close()
	defer t.exit.Close()
	stop := context.AfterFunc(ctx, t.Close)
	defer stop()
	var wg sync.WaitGroup
	wg.Go(func() { defer close(out); t.read(out) })
	wg.Go(t.write)
	status, err := t.child.Wait(context.Background())
	if code, ok := status.Code(); ok && err == nil {
		t.code = new(int32(code))
	}
	close(t.done)
	signal.Close()
	wg.Wait()
}

func (t *Terminal) PID() int { return t.child.PID() }

func (t *Terminal) Wait(ctx context.Context) (*int32, error) {
	select {
	case <-t.done:
	default:
		select {
		case <-t.done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if t.code == nil {
		return nil, nil
	}
	return new(*t.code), nil
}

func (t *Terminal) Kill() {
	t.killOnce.Do(func() {
		t.live.Lock()
		defer t.live.Unlock()
		if !t.ended {
			t.signal()
		}
	})
}

func (t *Terminal) Close() {
	t.closeOnce.Do(func() { close(t.closed); t.Kill() })
	select {
	case <-t.finished:
	case <-time.After(killTimeout):
	}
}

func (t *Terminal) Resize(cols, rows uint16) error {
	t.live.Lock()
	defer t.live.Unlock()
	if t.ended {
		return ErrClosed
	}
	if err := unix.IoctlSetWinsize(t.fd, unix.TIOCSWINSZ, size(cols, rows)); err != nil {
		return fmt.Errorf("terminal I/O error: %w", err)
	}
	return nil
}

func (t *Terminal) Write(ctx context.Context, data []byte) error {
	select {
	case <-t.done:
		return ErrClosed
	case <-t.inputEnded:
		return ErrClosed
	default:
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.done:
		return ErrClosed
	case <-t.inputEnded:
		return ErrClosed
	case t.input <- append([]byte(nil), data...):
		return nil
	}
}
