package manager

import (
	"fmt"
	"sync"
	"testing"

	"calin/internal/core"
	"calin/internal/proto"
)

// answeredInARace is true for what a command that raced with the end of its session may say.
func answeredInARace(err error) bool { return err == nil || core.IsKind(err, core.Conflict) }

func (f *fixture) wantNothingHeld(id string) {
	f.t.Helper()
	eventually(f.t, "the driver ended", func() bool { return !f.m.hasDriver(id) })
	equal(f.t, f.m.queue.holds(id), false)
	equal(f.t, f.m.autoResumes.get(id), (*armed)(nil))
	for at, event := range f.log(id) {
		equal(f.t, event.Seq, uint64(at+1))
	}
}

func TestCommandsThatRaceWithTheEndOfADriverAreAllAnswered(t *testing.T) {
	f := start(t, t.TempDir(), options{dryRun: true})
	id := f.session("first", "")
	f.until(id, 0, proto.SessionStatusReview)
	for round := range 15 {
		commands := []func() error{
			func() error { return f.message(id, fmt.Sprint("message ", round)) },
			func() error { return f.message(id, fmt.Sprint("another ", round)) },
			func() error { return f.m.Stop(f.ctx, id) },
			func() error { return f.m.Interrupt(f.ctx, id) },
			func() error { return f.m.SetModel(f.ctx, id, new("mock-2")) },
			func() error { return f.m.SetModel(f.ctx, id, nil) },
			func() error { return f.m.SetArchived(f.ctx, id, round%2 == 0) },
			func() error { return f.m.SetArchived(f.ctx, id, false) },
			func() error { return f.m.Rename(f.ctx, id, fmt.Sprint("title ", round)) },
		}
		var racing sync.WaitGroup
		for _, command := range commands {
			racing.Go(func() {
				if err := command(); !answeredInARace(err) {
					t.Errorf("round %d: %v", round, err)
				}
			})
		}
		racing.Wait()
	}
	if err := finish(t, async(func() error { return f.m.Stop(f.ctx, id) })); !answeredInARace(err) {
		t.Fatal(err)
	}
	f.wantNothingHeld(id)
}

func TestCommandsThatRaceWithTheShutdownAreAllAnswered(t *testing.T) {
	f := newFixture(t)
	var ids []string
	for i := range 8 {
		id := f.session(fmt.Sprint("session ", i), "mock")
		ids = append(ids, id)
	}
	before := make(chan struct{})
	var racing sync.WaitGroup
	for _, id := range ids {
		for _, command := range []func() error{
			func() error { return f.message(id, "go on") },
			func() error { return f.m.SetModel(f.ctx, id, new("mock-2")) },
			func() error { return f.m.Interrupt(f.ctx, id) },
			func() error { return f.m.Stop(f.ctx, id) },
		} {
			racing.Go(func() {
				<-before
				if err := command(); !answeredInARace(err) {
					t.Errorf("%v", err)
				}
			})
		}
	}
	close(before)
	f.m.Shutdown()
	check(t, finish(t, async(func() error { racing.Wait(); return nil })))
	for _, id := range ids {
		f.wantNothingHeld(id)
	}
}
