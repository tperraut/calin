package manager

import "sync"

// inFlight counts the messages on their way between the sessions of each team, by its root. The
// report of a child counts from before the child is seen at rest.
type inFlight struct {
	mu     sync.Mutex
	byRoot map[string]int
}

func (f *inFlight) begin(rootID string) (arrived func()) {
	f.add(rootID, 1)
	return sync.OnceFunc(func() { f.add(rootID, -1) })
}

func (f *inFlight) add(rootID string, n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.byRoot == nil {
		f.byRoot = map[string]int{}
	}
	if f.byRoot[rootID] += n; f.byRoot[rootID] == 0 {
		delete(f.byRoot, rootID)
	}
}

func (f *inFlight) any(rootID string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.byRoot[rootID] > 0
}
