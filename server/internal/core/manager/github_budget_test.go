package manager

import (
	"math"
	"testing"
	"testing/synctest"
	"time"

	"calin/internal/git"
)

func rateWindow(n uint32, in time.Duration) git.RateWindow {
	return git.RateWindow{Limit: 5000, Remaining: n, ResetsAt: nowMS() + in.Milliseconds()}
}

func TestWorkBackoff(t *testing.T) {
	for n, want := range map[int]int{0: 1, 1: 2, 3: 8, 40: 30} {
		equal(t, backoff(time.Minute, n), time.Duration(want)*time.Minute)
	}
	for _, reason := range []string{"HTTP 403: API rate limit exceeded for user ID 1.", "You have exceeded a secondary rate limit", "abuse detection"} {
		equal(t, isRateLimit(reason), true)
	}
	var b githubBudget
	b.failed("HTTP 502: Bad Gateway")
	equal(t, b.paused(), false)
}

func TestRatePause(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var b githubBudget
		equal(t, b.limitShown() == nil, true)
		equal(t, b.learnDue(), false)
		b.failed("API rate limit already exceeded")
		equal(t, b.paused(), true)
		equal(t, b.learnDue(), true)
		equal(t, b.learnDue(), false)
		b.learn(rateWindow(0, 100*time.Second))
		shown := b.limitShown()
		equal(t, shown.Reached, true)
		equal(t, *shown.Remaining, uint32(0))
		equal(t, *shown.Limit, uint32(5000))
		equal(t, shown.ResumesAt, nowMS()+105000)
		b.failed("API rate limit already exceeded")
		time.Sleep(104 * time.Second)
		equal(t, b.paused(), true)
		time.Sleep(2 * time.Second)
		equal(t, b.paused(), false)
		equal(t, b.limitShown() == nil, true)
		b.failed("secondary rate limit")
		equal(t, b.learnDue(), true)
		b.learn(rateWindow(4000, 10*time.Second))
		equal(t, *b.limitShown().Remaining, uint32(4000))
		time.Sleep(14 * time.Minute)
		equal(t, b.paused(), true)
		time.Sleep(2 * time.Minute)
		equal(t, b.paused(), false)
	})
}

func TestBudgetReserve(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var b githubBudget
		equal(t, b.due(), true)
		equal(t, b.due(), false)
		time.Sleep(59 * time.Second)
		equal(t, b.due(), false)
		time.Sleep(time.Second)
		equal(t, b.due(), true)
		b.watch(rateWindow(500, 10*time.Minute))
		equal(t, b.stretched(), time.Duration(0))
		b.watch(rateWindow(499, 10*time.Minute))
		equal(t, b.stretched(), 605*time.Second)
		equal(t, b.limitShown().Reached, false)
		equal(t, *b.limitShown().Remaining, uint32(499))
		b.watch(rateWindow(4000, 10*time.Minute))
		equal(t, b.stretched(), time.Duration(0))
		equal(t, b.limitShown() == nil, true)
	})
}

func (b *githubBudget) expire() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.pause, b.stretch = nil, nil
}

func TestRateWindowBounds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now()
		for reset, want := range map[int64]time.Duration{math.MinInt64: 5 * time.Second, math.MaxInt64: math.MaxInt64, now.UnixMilli() + 1234: 6234 * time.Millisecond} {
			p := windowPause(git.RateWindow{ResetsAt: reset})
			equal(t, p.until.UnixMilli(), now.Add(want).UnixMilli())
			equal(t, p.active(), true)
		}
		equal(t, backoff(math.MaxInt64, 70), 30*time.Minute)
	})
}
