package manager

import (
	"context"
	"sync"
	"time"
)

// githubStatusTTL is how long the answer of `gh` about itself is kept.
const githubStatusTTL = time.Minute

// githubStatus is the last answer about why GitHub cannot be used, kept for githubStatusTTL.
type githubStatus struct {
	mu      sync.Mutex
	readAt  time.Time
	problem string
}

// GitHubProblem says why pull requests cannot be opened from this server (`gh` is missing or not
// signed in); empty when they can. Always empty in dry run. It asks `gh` at most once a minute.
func (m *Manager) GitHubProblem(ctx context.Context) string { return m.githubProblem(ctx, false) }

// githubProblem is GitHubProblem that, with recheck, asks again about a problem it remembers, so
// that fixing it works at once. Callers wait for the one that asks, and share its answer.
func (m *Manager) githubProblem(ctx context.Context, recheck bool) string {
	if m.registry.DryRun() {
		return ""
	}
	status := &m.githubStatus
	status.mu.Lock()
	defer status.mu.Unlock()
	fresh := !status.readAt.IsZero() && time.Since(status.readAt) < githubStatusTTL
	if fresh && (!recheck || status.problem == "") {
		return status.problem
	}
	// The answer is kept for others: a caller that goes away must not leave them its cancellation.
	status.problem = m.github.Status(context.WithoutCancel(ctx))
	status.readAt = time.Now()
	return status.problem
}
