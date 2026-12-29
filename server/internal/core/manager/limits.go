package manager

import (
	"context"
	"log/slog"
	"time"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/proto"
)

const (
	// waitForRunning is how long a question that another caller put is waited for.
	waitForRunning = 20 * time.Second
	askedAgain     = 20 * time.Millisecond
)

// Limits are the newest plan limits of each runner: what an agent reported, or what the runner's
// CLI said when asked. It answers at once with what is known; a report older than five minutes
// starts a question in the background.
func (m *Manager) Limits() []proto.RunnerLimits {
	m.askLimits()
	return m.limits.Newest()
}

// LimitsFresh is Limits, but asks every runner that can report its limits now, whatever the age of
// its report, and waits for the answers. A question already running is waited for, not doubled; a
// runner forced less than ten seconds ago is not asked again. What the CLIs could not answer stays
// as it was.
func (m *Manager) LimitsFresh(ctx context.Context) []proto.RunnerLimits {
	var started []<-chan struct{}
	var running []string
	for _, runner := range m.registry.LimitRunners() {
		askedAt := m.config.Clock.NowMS()
		switch m.limits.BeginForcedQuestion(runner.ID(), askedAt) {
		case core.Started:
			started = append(started, m.askRunner(runner, askedAt))
		case core.Running:
			running = append(running, runner.ID())
		case core.TooSoon:
		}
	}
	for _, answered := range started {
		select {
		case <-answered:
		case <-ctx.Done():
			return m.limits.Newest()
		}
	}
	m.waitForQuestions(ctx, running)
	return m.limits.Newest()
}

// waitForQuestions waits for questions another caller put, which end within their own time limit.
func (m *Manager) waitForQuestions(ctx context.Context, runners []string) {
	ctx, cancel := context.WithTimeout(ctx, waitForRunning)
	defer cancel()
	tick := time.NewTicker(askedAgain)
	defer tick.Stop()
	for _, runner := range runners {
		for m.limits.IsAsking(runner) {
			select {
			case <-tick.C:
			case <-ctx.Done():
				return
			}
		}
	}
}

// askLimits asks each runner that can report its limits with no agent (integrations spec, section
// 1) for them, in the background: only those with nothing newer than five minutes, one question at
// a time per runner. No session is involved, so nothing is logged; a failure is a debug line.
func (m *Manager) askLimits() {
	for _, runner := range m.registry.LimitRunners() {
		askedAt := m.config.Clock.NowMS()
		if m.limits.BeginQuestion(runner.ID(), askedAt) {
			m.askRunner(runner, askedAt)
		}
	}
}

// askRunner puts a question the board allowed, and ends it when it is answered or failed. The
// channel closes then.
func (m *Manager) askRunner(runner agents.Runner, askedAt int64) <-chan struct{} {
	answered := make(chan struct{})
	started := m.background.start(func(ctx context.Context) {
		defer close(answered)
		defer func() { m.limits.EndQuestion(runner.ID(), m.config.Clock.NowMS()) }()
		windows, err := runner.LimitsNow(ctx)
		if err != nil {
			slog.Debug("no plan limits from the CLI", "runner", runner.ID(), "why", err)
			return
		}
		m.limits.Answer(runner.ID(), windows, askedAt, m.config.Clock.NowMS())
	})
	if !started {
		m.limits.EndQuestion(runner.ID(), askedAt)
		close(answered)
	}
	return answered
}
