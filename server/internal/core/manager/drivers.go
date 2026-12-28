package manager

import (
	"context"
	"maps"
	"slices"
	"sync"
)

// driverHandle is how the manager reaches a session's driver.
type driverHandle struct {
	commands *mailbox
	// done is closed when the driver has ended and released all it held.
	done chan struct{}
	// plannerID is the running agent that may decide on compaction in its team.
	plannerID   *string
	suggestions map[string]*compactionSuggestion
}

// drivers are the running drivers, by session. Commands are sent and drivers retire under its
// lock, so a command is never queued on a driver that has already decided to end.
type drivers struct {
	mu     sync.Mutex
	live   map[string]*driverHandle
	closed bool
}

// ask runs do in the session's driver and gives its answer. The driver goes on when ctx ends the
// wait. One is started if the session has none (after a restart, or once its agent exited).
func ask[T any](ctx context.Context, m *Manager, sessionID string, do func(*driver) (T, error)) (T, error) {
	answer := newReply[T]()
	if err := m.post(sessionID, asked(answer, do)); err != nil {
		var none T
		return none, err
	}
	return answer.wait(ctx)
}

func asked[T any](answer *reply[T], do func(*driver) (T, error)) command {
	return command{
		run: func(d *driver) bool {
			defer answer.drop()
			value, err := do(d)
			return answerWith(d, answer, value, err, "session command failed")
		},
		drop: answer.drop,
	}
}

// tell is ask for a command that only succeeds or fails.
func (m *Manager) tell(ctx context.Context, sessionID string, do func(*driver) error) error {
	_, err := ask(ctx, m, sessionID, func(d *driver) (struct{}, error) { return struct{}{}, do(d) })
	return err
}

// notify runs do in the session's driver; nobody waits for it, so two sessions that write to each
// other never wait on each other. what says what failed when the driver cannot go on after it.
func (m *Manager) notify(sessionID, what string, do func(*driver) error) error {
	return m.post(sessionID, command{
		run:  func(d *driver) bool { return d.goesOn(do(d), what) },
		drop: func() {},
	})
}

// post queues a command on the session's driver. It is the one place every command passes through,
// and so the one that refuses to change an imported session.
func (m *Manager) post(sessionID string, c command) error {
	if err := m.refuseImported(sessionID); err != nil {
		c.drop()
		return err
	}
	m.drivers.mu.Lock()
	defer m.drivers.mu.Unlock()
	h := m.drivers.live[sessionID]
	if h != nil && h.commands.put(c) {
		return nil
	}
	if m.drivers.closed {
		c.drop()
		return nil
	}
	// A closed mailbox belongs to a driver that is on its way out: the next one waits for it.
	next := m.spawnDriver(sessionID, h)
	next.commands.put(c)
	m.drivers.live[sessionID] = next
	return nil
}

func (m *Manager) spawnDriver(sessionID string, before *driverHandle) *driverHandle {
	h := &driverHandle{commands: newMailbox(), done: make(chan struct{}), suggestions: map[string]*compactionSuggestion{}}
	d := newDriver(m, sessionID, h)
	m.background.start(func(context.Context) {
		defer close(h.done)
		if before != nil {
			<-before.done
		}
		d.run()
	})
	return h
}

// withDriver runs do on the handle of the session's driver, if it has one. do must not block.
func (m *Manager) withDriver(sessionID string, do func(*driverHandle)) {
	m.drivers.mu.Lock()
	defer m.drivers.mu.Unlock()
	if h := m.drivers.live[sessionID]; h != nil {
		do(h)
	}
}

func (m *Manager) hasDriver(sessionID string) bool {
	found := false
	m.withDriver(sessionID, func(*driverHandle) { found = true })
	return found
}

// retire takes the driver off the map when no command waits for it. It is false when one does.
func (m *Manager) retire(d *driver) bool {
	m.drivers.mu.Lock()
	defer m.drivers.mu.Unlock()
	if !d.commands.isEmpty() {
		return false
	}
	if d.setup.Dispatch == nil {
		m.queue.leave(d.id)
	}
	m.forgetDriver(d)
	return true
}

func (m *Manager) dropDriver(d *driver) {
	m.drivers.mu.Lock()
	defer m.drivers.mu.Unlock()
	m.forgetDriver(d)
}

func (m *Manager) forgetDriver(d *driver) {
	d.commands.close()
	if m.drivers.live[d.id] == d.self {
		delete(m.drivers.live, d.id)
	}
}

// endDrivers ends every driver, with its agent, once it has done what is queued. A driver's last
// step may post to another session (a child's report), whose driver is then ended in turn.
func (m *Manager) endDrivers() {
	for {
		m.drivers.mu.Lock()
		running := slices.Collect(maps.Values(m.drivers.live))
		if len(running) == 0 {
			m.drivers.closed = true
		}
		for _, h := range running {
			h.commands.close()
		}
		m.drivers.mu.Unlock()
		if len(running) == 0 {
			return
		}
		for _, h := range running {
			<-h.done
		}
	}
}
