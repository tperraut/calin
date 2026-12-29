package manager

import "sync"

// command is work a driver does for a caller. Commands posted to one session run in the order they
// were posted.
type command struct {
	// run does the work and answers the caller. False when the driver cannot go on after it.
	run func(*driver) bool
	// drop answers a caller whose command came too late, and releases what the command holds.
	drop func()
}

// mailbox is the unbounded queue of a driver's commands: a sender never waits for the driver.
type mailbox struct {
	mu       sync.Mutex
	commands []command
	closed   bool
	// news holds a token whenever a receiver has something to look at: a command, or the end.
	news chan struct{}
}

func newMailbox() *mailbox { return &mailbox{news: make(chan struct{}, 1)} }

// put is false when the mailbox is closed: the command was not taken.
func (b *mailbox) put(c command) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return false
	}
	b.commands = append(b.commands, c)
	b.wake()
	return true
}

// close lets the driver end once it has done what is queued.
func (b *mailbox) close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	b.wake()
}

// take gives the next command, if there is one; ended is true once there will be no more.
func (b *mailbox) take() (next command, found, ended bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.commands) == 0 {
		return command{}, false, b.closed
	}
	next = b.commands[0]
	b.commands[0] = command{}
	b.commands = b.commands[1:]
	if len(b.commands) > 0 || b.closed {
		b.wake()
	}
	return next, true, false
}

func (b *mailbox) isEmpty() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.commands) == 0
}

func (b *mailbox) wake() {
	select {
	case b.news <- struct{}{}:
	default:
	}
}
