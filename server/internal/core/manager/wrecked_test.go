package manager

import (
	"context"
	"testing"

	"calin/internal/proto"
)

// wrecked is a job whose work panics before it reports.
func wrecked[T any](d *driver, ended func(error) T) *job[T] {
	return startJob(d.m.background, func(context.Context, func(T) bool) error { panic("boom") }, ended)
}

func TestAShipThatPanicsSaysSoAndLeavesTheSessionInReview(t *testing.T) {
	f := newFixture(t)
	id, agent := f.puppet("work")
	f.settleTurn(agent)
	seen := f.headOf(id)
	check(t, f.m.tell(f.ctx, id, func(d *driver) error {
		d.shipping.delivered = false
		d.shipping.ship = wrecked(d, shipOver)
		return nil
	}))
	f.untilLabel(id, seen, `error:could not ship: storage: task panicked with message "boom"`)
	equal(t, f.get(id).Session.Status, proto.SessionStatusReview)
}

func TestALookAtPullRequestsThatPanicsLetsTheNextOneStart(t *testing.T) {
	f := newFixture(t)
	id, agent := f.puppet("work")
	f.settleTurn(agent)
	waiting := newReply[struct{}]()
	check(t, f.m.tell(f.ctx, id, func(d *driver) error {
		d.shipping.waiting = waiting
		d.shipping.poll = wrecked(d, func(error) []proto.PullRequest { return nil })
		return nil
	}))
	_, err := waiting.wait(f.ctx)
	check(t, err)
	check(t, f.m.tell(f.ctx, id, func(d *driver) error {
		equal(t, d.shipping.poll == nil, true)
		return nil
	}))
}

func TestACheckThatPanicsFailsItsNode(t *testing.T) {
	f := newFixture(t)
	plan := checkPlan{node: "tests"}
	work := wrecked(&driver{m: f.m}, plan.ended)
	defer work.leave()
	equal(t, (<-work.results).(checksDone).done, nodeLeft("tests", "fail", "the work ended unexpectedly"))
}
