package manager

import (
	"testing"
	"time"

	"calin/internal/proto"
)

func TestADriverRunsOnlyOnceTheOneBeforeItLetGoOfTheSession(t *testing.T) {
	s := newShell(t, map[string]string{"a.txt": "a\n"})
	s.endTurn()
	s.exitAgent(s.agent)
	eventually(t, "the driver retired", func() bool { return !s.m.hasDriver(s.id) })

	// The next one has nothing to do but this, and is then held up while it lets go.
	var before *driverHandle
	check(t, s.m.tell(s.ctx, s.id, func(d *driver) error {
		before = d.self
		s.m.trackers.mu.Lock()
		return nil
	}))
	eventually(t, "the driver takes no more commands", func() bool {
		before.commands.mu.Lock()
		defer before.commands.mu.Unlock()
		return before.commands.closed
	})
	letGo := false
	after := async(func() error {
		return s.m.tell(s.ctx, s.id, func(*driver) error {
			select {
			case <-before.done:
				letGo = true
			default:
			}
			return nil
		})
	})
	// Long enough for a driver that does not wait to have run it.
	time.Sleep(100 * time.Millisecond)
	s.m.trackers.mu.Unlock()
	check(t, finish(t, after))
	equal(t, letGo, true)

	// What the shell changes in the next turn is found.
	s.send(s.id, "more")
	s.agent = s.fixture.agent()
	api := s.repo("api")
	writeFile(t, api.Path, "a.txt", "changed\n")
	wantChanges(t, s.endTurn(), changeIn(api, "a.txt", proto.FileOpEdit))
}
