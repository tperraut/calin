package process

import (
	"sync"

	"golang.org/x/sys/unix"
)

var exits exitWatcher

// exitWatcher holds one thread for all the programs that run, and none when there are none.
type exitWatcher struct {
	mu       sync.Mutex
	queue    int
	open     bool
	watching bool
	waiting  map[uint64]chan struct{}
}

// awaitExit returns once the child pid has exited, without reaping it. [os.Process.Wait] holds a
// thread for as long as the child runs. Where the child cannot be watched, it returns at once and
// the wait that follows blocks.
// https://developer.apple.com/library/archive/documentation/System/Conceptual/ManPages_iPhoneOS/man2/kqueue.2.html
func awaitExit(pid int) {
	if exited := exits.add(uint64(pid)); exited != nil {
		<-exited
	}
}

func (w *exitWatcher) add(pid uint64) <-chan struct{} {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.open {
		queue, err := unix.Kqueue()
		if err != nil {
			return nil
		}
		unix.CloseOnExec(queue)
		w.queue, w.open, w.waiting = queue, true, make(map[uint64]chan struct{})
	}
	exit := []unix.Kevent_t{{Ident: pid, Filter: unix.EVFILT_PROC, Flags: unix.EV_ADD | unix.EV_ONESHOT, Fflags: unix.NOTE_EXIT}}
	if _, err := kevent(w.queue, exit, nil); err != nil {
		return nil
	}
	exited := make(chan struct{})
	w.waiting[pid] = exited
	if !w.watching {
		w.watching = true
		go w.watch(w.queue)
	}
	return exited
}

func (w *exitWatcher) watch(queue int) {
	events := make([]unix.Kevent_t, 16)
	for {
		n, err := kevent(queue, nil, events)
		if w.release(events[:max(n, 0)], err != nil) {
			return
		}
	}
}

func (w *exitWatcher) release(events []unix.Kevent_t, failed bool) (idle bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, event := range events {
		if exited, ok := w.waiting[event.Ident]; ok {
			close(exited)
			delete(w.waiting, event.Ident)
		}
	}
	if failed {
		for pid, exited := range w.waiting {
			close(exited)
			delete(w.waiting, pid)
		}
	}
	w.watching = len(w.waiting) > 0
	return !w.watching
}

func kevent(queue int, changes, events []unix.Kevent_t) (int, error) {
	for {
		n, err := unix.Kevent(queue, changes, events, nil)
		if err != unix.EINTR {
			return n, err
		}
	}
}
