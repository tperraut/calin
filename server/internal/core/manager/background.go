package manager

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"

	"calin/internal/core"
)

// background holds the goroutines that outlive a call. Shutdown cancels their context and waits
// for them.
type background struct {
	ctx    context.Context
	cancel context.CancelFunc
	mu     sync.Mutex
	closed bool
	tasks  sync.WaitGroup
}

func newBackground() *background {
	ctx, cancel := context.WithCancel(context.Background())
	return &background{ctx: ctx, cancel: cancel}
}

// start runs task unless the manager is shut down; it says whether it did.
func (b *background) start(task func(context.Context)) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return false
	}
	b.tasks.Go(func() {
		_ = caught(func() error {
			task(b.ctx)
			return nil
		})
	})
	return true
}

func (b *background) wait() {
	b.mu.Lock()
	b.closed = true
	b.mu.Unlock()
	b.tasks.Wait()
}

// caught gives a panic of do as an error, with its stack in the log: one task that panics takes
// neither the server nor the other sessions with it.
func caught(do func() error) (err error) {
	defer func() {
		if failure := recover(); failure != nil {
			slog.Error("a background task panicked", "panic", failure, "stack", string(debug.Stack()))
			err = core.Storage(fmt.Errorf("task panicked with message %q", fmt.Sprint(failure)))
		}
	}()
	return do()
}

var errUnfinished = core.Storage(errors.New("the task did not run to its end"))

// job is work a driver runs beside itself. Its results arrive in order, and the last one says how it
// ended. The channel is never closed. The driver that started it owes it leave.
type job[T any] struct {
	results chan T
	// cancel asks the work to end early; what it still reports is read.
	cancel context.CancelFunc
	// leave is cancel, and nobody listens any more.
	leave context.CancelFunc
}

// startJob runs work, which reports each result through report. report is false once nobody
// listens. stop is done when the work is asked to end early. The last result is that of ended, given
// nil only when work returned nil: an error it returned, a panic and work that never ran are errors.
func startJob[T any](b *background, work func(stop context.Context, report func(T) bool) error, ended func(error) T) *job[T] {
	gone, leave := context.WithCancel(context.Background())
	stop, cancel := context.WithCancel(gone)
	j := &job[T]{results: make(chan T, 4), cancel: cancel, leave: leave}
	report := func(result T) bool {
		select {
		case <-gone.Done():
			return false
		default:
		}
		select {
		case j.results <- result:
			return true
		case <-gone.Done():
			return false
		}
	}
	started := b.start(func(context.Context) {
		defer cancel()
		err := errUnfinished
		defer func() { report(ended(err)) }()
		err = caught(func() error { return work(stop, report) })
	})
	if !started {
		cancel()
		report(ended(errUnfinished))
	}
	return j
}

// out is the results, or a channel that never yields for work that is not there.
func (j *job[T]) out() <-chan T {
	if j == nil {
		return nil
	}
	return j.results
}
