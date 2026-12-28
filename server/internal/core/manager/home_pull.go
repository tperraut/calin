package manager

import (
	"context"
	"encoding/json/v2"
	"log/slog"
	"os"
	"sync"
	"time"

	"calin/internal/core"
	"calin/internal/git"
	"calin/internal/proto"
)

const homePullEvery = 5 * time.Minute

type goodPull struct {
	LastPulledAt int64   `json:"last_pulled_at"`
	Head         *string `json:"head"`
}

type homePullState struct {
	mu      sync.Mutex
	running *reply[proto.HomePull]
	seen    proto.HomePull
}

func (m *Manager) startHomePull() {
	data, err := os.ReadFile(m.store.Home().HomePullPath())
	var good goodPull
	if err == nil && core.CheckObject(data, []string{"last_pulled_at"}) == nil && json.Unmarshal(data, &good) == nil {
		m.homePull.seen.LastPulledAt = &good.LastPulledAt
		m.homePull.seen.Head = good.Head
	}
	if m.config.HomePullPoll > 0 && !m.registry.DryRun() {
		m.background.start(func(ctx context.Context) {
			for ctx.Err() == nil {
				m.homePullTick(ctx)
				select {
				case <-ctx.Done():
					return
				case <-time.After(max(m.config.HomePullPoll, time.Millisecond)):
				}
			}
		})
	}
}

func (m *Manager) homePullEnabled() bool {
	s := m.Settings()
	if s.HomeRepo == nil {
		return false
	}
	if s.HomePull != nil {
		return *s.HomePull
	}
	return !m.config.HomePullDefaultOff
}

func (m *Manager) homePullTick(ctx context.Context) {
	if m.registry.DryRun() || !m.homePullEnabled() {
		return
	}
	now := m.config.Clock.NowMS()
	h := &m.homePull
	h.mu.Lock()
	due := h.seen.NextAt == nil || now >= *h.seen.NextAt
	h.mu.Unlock()
	if due {
		if _, err := m.PullHomeNow(ctx); err != nil {
			slog.Warn("could not pull the home repo", "err", err)
		}
	}
}

func (m *Manager) HomePullStatus() proto.HomePull {
	enabled := m.homePullEnabled()
	now := m.config.Clock.NowMS()
	if m.registry.DryRun() {
		status := proto.HomePull{Enabled: enabled, LastAttemptAt: new(now), LastPulledAt: new(now), Head: new("dry-run"), Outcome: &proto.HomePullOutcome{Kind: proto.HomePullKindUpToDate}}
		if enabled {
			status.NextAt = new(now + homePullEvery.Milliseconds())
		}
		return status
	}
	h := &m.homePull
	h.mu.Lock()
	defer h.mu.Unlock()
	status := h.seen
	status.Enabled = enabled
	status.Running = h.running != nil
	if !enabled {
		status.NextAt = nil
	} else if status.NextAt != nil {
		status.NextAt = new(max(now, *status.NextAt))
	}
	return copyPullStatus(status)
}

func copyPullStatus(status proto.HomePull) proto.HomePull {
	status.LastAttemptAt = core.ClonePtr(status.LastAttemptAt)
	status.LastPulledAt = core.ClonePtr(status.LastPulledAt)
	status.Head = core.ClonePtr(status.Head)
	status.NextAt = core.ClonePtr(status.NextAt)
	if status.Outcome != nil {
		status.Outcome = core.ClonePtr(status.Outcome)
		status.Outcome.Message = core.ClonePtr(status.Outcome.Message)
	}
	return status
}

func (m *Manager) PullHomeNow(ctx context.Context) (proto.HomePull, error) {
	home, err := m.homeRepoPath()
	if err != nil {
		return proto.HomePull{}, err
	}
	if m.registry.DryRun() {
		return m.HomePullStatus(), nil
	}
	h := &m.homePull
	h.mu.Lock()
	pending := h.running
	if pending == nil {
		pending = newReply[proto.HomePull]()
		h.running = pending
		if !m.background.start(func(context.Context) {
			var status proto.HomePull
			var err error = noLongerActive()
			defer func() {
				h.mu.Lock()
				h.running = nil
				pending.send(status, err)
				h.mu.Unlock()
			}()
			m.pullHome(context.WithoutCancel(ctx), home)
			status = m.HomePullStatus()
			status.Running = false
			err = nil
		}) {
			h.running = nil
			pending.drop()
		}
	}
	h.mu.Unlock()
	status, err := pending.wait(ctx)
	return copyPullStatus(status), err
}

func (m *Manager) pullHome(ctx context.Context, home string) {
	result := git.PullHome(ctx, home, m.config.HomePullLimit)
	now := m.config.Clock.NowMS()
	outcome := pullOutcome(result)
	good := result.Kind == git.UpToDate || result.Kind == git.Pulled
	h := &m.homePull
	h.mu.Lock()
	h.seen.LastAttemptAt = &now
	h.seen.NextAt = new(now + homePullEvery.Milliseconds())
	h.seen.Outcome = &outcome
	if result.Head != nil {
		h.seen.Head = result.Head
	}
	if good {
		h.seen.LastPulledAt = &now
	}
	h.mu.Unlock()
	if good {
		if err := core.WriteJSON(m.store.Home().HomePullPath(), goodPull{now, result.Head}); err != nil {
			slog.Warn("could not keep the time of the last pull of the home repo", "err", err)
		}
	}
	if result.Moved {
		if _, err := m.RefreshRepos(ctx); err != nil {
			slog.Warn("could not read the home repo again after a pull", "err", err)
		}
	}
}

func pullOutcome(result git.PullOutcome) proto.HomePullOutcome {
	switch result.Kind {
	case git.UpToDate:
		return proto.HomePullOutcome{Kind: proto.HomePullKindUpToDate}
	case git.Pulled:
		return proto.HomePullOutcome{Kind: proto.HomePullKindPulled}
	case git.NothingToPull:
		return proto.HomePullOutcome{Kind: proto.HomePullKindNothingToPull, Message: &result.Message}
	case git.PullConflict:
		return proto.HomePullOutcome{Kind: proto.HomePullKindConflict, Message: &result.Message}
	case git.PullFailed:
		return proto.HomePullOutcome{Kind: proto.HomePullKindFailed, Message: &result.Message}
	}
	panic("unknown home pull result")
}
