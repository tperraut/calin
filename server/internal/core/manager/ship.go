package manager

import (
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
