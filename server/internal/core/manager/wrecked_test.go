package manager

import (
	"context"
	"testing"
)

// wrecked is a job whose work panics before it reports.
func wrecked[T any](d *driver, ended func(error) T) *job[T] {
	return startJob(d.m.background, func(context.Context, func(T) bool) error { panic("boom") }, ended)
}

func TestACheckThatPanicsFailsItsNode(t *testing.T) {
	f := newFixture(t)
	plan := checkPlan{node: "tests"}
	work := wrecked(&driver{m: f.m}, plan.ended)
	defer work.leave()
	equal(t, (<-work.results).(checksDone).done, nodeLeft("tests", "fail", "the work ended unexpectedly"))
}
