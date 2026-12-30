package manager

import (
	"slices"
	"strings"
	"sync"
)

// queue is the session queue (the "queue" semantics in `internal/proto/api.go`): at most
// `Settings::max_parallel` root sessions prepare or run at a time. A session's driver takes a slot
// before it sets either status and gives it back with any other; a driver that finds none waits
// here, oldest session first. Child sessions never come here: they have a limit of their own.
type queue struct {
	mu    sync.Mutex
	limit int
	// active are the sessions that hold a slot.
	active map[string]bool
	// waiting are the sessions that wait for one, oldest first: session ids sort in the order the
	// sessions were created.
	waiting []waiter
}

type waiter struct {
	sessionID string
	// granted is closed when the session was given a slot. A session that stops waiting calls
	// leave, which takes the waiter off the list.
	granted chan struct{}
}

func newQueue(limit uint32) *queue {
	return &queue{limit: int(limit), active: map[string]bool{}}
}

// setLimit changes how many sessions may run at once. A higher limit starts the sessions that wait
// at once; a lower one stops nothing that runs.
func (q *queue) setLimit(limit uint32) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.limit = int(limit)
	q.grant()
}

func (q *queue) available(sessionID string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.active[sessionID] || q.freeForNewcomer()
}

// tryAcquire is true when the session holds a slot after the call: it did already, or one was free.
func (q *queue) tryAcquire(sessionID string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.take(sessionID)
}

// acquire takes a slot, or joins the queue when none is free. The channel is closed once the
// session holds a slot, which may be at once.
func (q *queue) acquire(sessionID string) <-chan struct{} {
	q.mu.Lock()
	defer q.mu.Unlock()
	granted := make(chan struct{})
	if q.take(sessionID) {
		close(granted)
		return granted
	}
	q.forget(sessionID)
	at, _ := slices.BinarySearchFunc(q.waiting, sessionID, func(w waiter, id string) int {
		return strings.Compare(w.sessionID, id)
	})
	q.waiting = slices.Insert(q.waiting, at, waiter{sessionID, granted})
	return granted
}

// leave gives the session's slot back, or takes it out of the queue, and starts whoever is next.
// It does nothing for a session that has neither.
func (q *queue) leave(sessionID string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	delete(q.active, sessionID)
	q.forget(sessionID)
	q.grant()
}

func (q *queue) running() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.active)
}

func (q *queue) holds(sessionID string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.active[sessionID]
}

func (q *queue) forget(sessionID string) {
	q.waiting = slices.DeleteFunc(q.waiting, func(w waiter) bool { return w.sessionID == sessionID })
}

func (q *queue) freeForNewcomer() bool {
	return len(q.waiting) == 0 && len(q.active) < q.limit
}

func (q *queue) take(sessionID string) bool {
	if q.active[sessionID] {
		return true
	}
	// Whoever waits is older than a newcomer and goes first.
	q.grant()
	if !q.freeForNewcomer() {
		return false
	}
	q.active[sessionID] = true
	return true
}

func (q *queue) grant() {
	for len(q.active) < q.limit && len(q.waiting) > 0 {
		next := q.waiting[0]
		q.waiting = slices.Delete(q.waiting, 0, 1)
		q.active[next.sessionID] = true
		close(next.granted)
	}
}
