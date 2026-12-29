package manager

import (
	"context"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"calin/internal/core"
	"calin/internal/git"
	"calin/internal/proto"
)

func backoff(interval time.Duration, failures int) time.Duration {
	return min(min(interval, 30*time.Minute)<<min(failures, 6), 30*time.Minute)
}

func isRateLimit(reason string) bool {
	reason = core.LowerASCII(reason)
	return strings.Contains(reason, "rate limit") || strings.Contains(reason, "abuse detection")
}

type githubBudget struct {
	reads          atomic.Uint64
	mu             sync.Mutex
	pause, stretch *ratePause
	learned        bool
	checked        time.Time
}

type ratePause struct {
	until            time.Time
	remaining, limit *uint32
}

func (p *ratePause) active() bool { return p != nil && !time.Now().After(p.until) }

func windowPause(w git.RateWindow) *ratePause {
	const margin = 5 * time.Second
	now := time.Now()
	wait := max(time.UnixMilli(w.ResetsAt).Sub(now), 0)
	wait = min(wait, math.MaxInt64-margin)
	return &ratePause{now.Add(wait + margin), &w.Remaining, &w.Limit}
}

func (b *githubBudget) failed(reason string) {
	if !isRateLimit(reason) {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.pause.active() {
		b.pause = &ratePause{until: time.Now().Add(15 * time.Minute)}
		b.learned = false
	}
}

func (b *githubBudget) paused() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.pause.active()
}

func (b *githubBudget) mayAsk() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return !b.pause.active() && !b.stretch.active()
}

func (b *githubBudget) stretched() time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.stretch == nil {
		return 0
	}
	return max(0, time.Until(b.stretch.until))
}

func (b *githubBudget) limitShown() *proto.GithubLimit {
	b.mu.Lock()
	defer b.mu.Unlock()
	p := b.pause
	if !p.active() {
		p = b.stretch
	}
	if !p.active() {
		return nil
	}
	return &proto.GithubLimit{Reached: p == b.pause, ResumesAt: p.until.UnixMilli(), Remaining: p.remaining, Limit: p.limit}
}

func (b *githubBudget) learnDue() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.pause.active() || b.learned {
		return false
	}
	b.learned = true
	return true
}

func (b *githubBudget) learn(w git.RateWindow) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.pause == nil {
		return
	}
	if w.Remaining == 0 {
		b.pause = windowPause(w)
	} else {
		b.pause.remaining, b.pause.limit = &w.Remaining, &w.Limit
	}
}

func (b *githubBudget) due() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if time.Since(b.checked) < time.Minute {
		return false
	}
	b.checked = time.Now()
	return true
}

func (b *githubBudget) watch(w git.RateWindow) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.stretch = nil
	if uint64(w.Remaining)*10 < uint64(w.Limit) {
		b.stretch = windowPause(w)
	}
}

func (m *Manager) settleLimit(ctx context.Context, reads uint64) *proto.GithubLimit {
	if m.registry.DryRun() {
		return nil
	}
	b := &m.budget
	learn := b.learnDue()
	if learn || b.reads.Load() > reads && !b.paused() && b.due() {
		if rate, err := m.github.RateLimit(ctx); err == nil {
			if learn {
				if w := rate.Tightest(); w != nil {
					b.learn(*w)
				}
			} else if rate.GraphQL != nil {
				b.watch(*rate.GraphQL)
			} else if rate.Core != nil {
				b.watch(*rate.Core)
			}
		}
	}
	return b.limitShown()
}
