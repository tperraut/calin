package manager

import (
	"context"
	"log/slog"
	"runtime/debug"
	"sync"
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
		// One task that panics takes neither the server nor the other sessions with it.
		defer func() {
			if failure := recover(); failure != nil {
				slog.Error("a background task panicked", "panic", failure, "stack", string(debug.Stack()))
			}
		}()
		task(b.ctx)
	})
	return true
}

func (b *background) wait() {
	b.mu.Lock()
	b.closed = true
	b.mu.Unlock()
	b.tasks.Wait()
}

// job is work a driver runs beside itself. Its results arrive in order; the channel closes when
// the work is over. The driver that started it owes it leave.
type job[T any] struct {
	results chan T
	// cancel asks the work to end early; what it still reports is read.
	cancel context.CancelFunc
	// leave is cancel, and nobody listens any more.
	leave context.CancelFunc
}

// startJob runs work, which reports each result through report. report is false once nobody
// listens. stop is done when the work is asked to end early.
func startJob[T any](b *background, work func(stop context.Context, report func(T) bool)) *job[T] {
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
		defer close(j.results)
		defer cancel()
		work(stop, report)
	})
	if !started {
		cancel()
		close(j.results)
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
