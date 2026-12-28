package manager

import (
	"context"

	"calin/internal/proto"
)

// seenPulls are the pull requests of a repo as the work watcher last read them: none, until
// `watch.rs` is ported.
func (m *Manager) seenPulls(string) []proto.WorkPullRequest { return nil }

// refreshed is a pull request on record as the watcher last saw it, when that is newer.
func refreshed(pull proto.PullRequest, _ []proto.WorkPullRequest) proto.PullRequest { return pull }

// knownPulls are the pull requests of a repo as GitHub last gave them, without asking again; false
// when it never did.
//
//lint:ignore U1000 the port of `cleanup.rs` calls it
func (m *Manager) knownPulls(context.Context, string) ([]proto.WorkPullRequest, bool) {
	return nil, false
}
