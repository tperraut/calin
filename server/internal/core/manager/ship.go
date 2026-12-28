package manager

import (
	"log/slog"
	"slices"

	"calin/internal/proto"
)

// shippingState is the delivery of a session that is under way, and the pull requests asked of
// GitHub meanwhile. Nothing starts a delivery until shipping is ported: every answer here is that
// of a session that is not being delivered. The port of the shipping part of `driver.rs` replaces
// it.
type shippingState struct{}

// results are the steps a delivery reports, each to be recorded by the driver.
func (shippingState) results() <-chan func(*driver) error { return nil }

func (shippingState) idle() bool { return true }

func (shippingState) isShipping() bool { return false }

func (shippingState) abort() {}

// stopShipping waits, within the grace period, for the push or the `gh` call that already runs, so
// that a pull request it opens is on record.
func (d *driver) stopShipping() error { return nil }

// keepPullRequest keeps the pull request on record, one per repo.
func (d *driver) keepPullRequest(pull proto.PullRequest) {
	at := slices.IndexFunc(d.pullRequests, func(known proto.PullRequest) bool { return known.SessionRepoID == pull.SessionRepoID })
	if at < 0 {
		d.pullRequests = append(d.pullRequests, pull)
		return
	}
	d.pullRequests[at] = pull
}

// startShip starts the background work of a ship, for the Ship action and for a workflow's `ship`
// node alike. A blank title is the session's own. Its end calls runShipped first.
//
//lint:ignore U1000 the port of `driver/run.rs` calls it
func (d *driver) startShip(_, _ *string, _ bool) {
	slog.Error("could not ship", "session", d.id, "err", notPorted("shipping"))
}

// samePullRequest is true when two values describe the same pull request in the same state,
// whenever each was observed.
//
//lint:ignore U1000 the ports of `delivery.rs` and `watch.rs` call it
func samePullRequest(a, b proto.PullRequest) bool {
	a.UpdatedAt, b.UpdatedAt = 0, 0
	return a == b
}
