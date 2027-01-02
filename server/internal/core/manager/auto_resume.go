package manager

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"sync"
	"time"

	"calin/internal/core"
	"calin/internal/core/store"
	"calin/internal/proto"
)

// longestWait is how long an automatic resume goes without a look at the clock: a timer stands still
// while the machine sleeps.
const longestWait = time.Minute

// AutoResumeTiming says when automatic resume acts: a session that waits on a usage limit continues
// by itself once the limit has reset (integrations spec, section 1).
type AutoResumeTiming struct {
	// Margin is added to the reset time, so that the window has surely reset.
	Margin time.Duration
	// UnknownDelay is the wait when no reset time is known.
	UnknownDelay time.Duration
	// UnknownTries is how many unknown-reset waits in a row before the session is left to the user.
	UnknownTries uint32
	// MinDelay is the shortest wait, so that a limit hit again at once never loops.
	MinDelay time.Duration
}

func defaultAutoResumeTiming() AutoResumeTiming {
	return AutoResumeTiming{
		Margin:       45 * time.Second,
		UnknownDelay: 30 * time.Minute,
		UnknownTries: 4,
		MinDelay:     time.Minute,
	}
}

// due is when a session is to be resumed, and how many waits in a row had no reset time.
type due struct {
	atMS    int64
	unknown uint32
	// guessed is true when the reset time was not known: the wait is the fixed one.
	guessed bool
}

type armed struct {
	due    due
	cancel context.CancelFunc
}

// timers are the armed sessions, by id. A timer that fired stays, so that a limit hit again counts
// the unknown waits in a row.
type timers struct {
	mu    sync.Mutex
	armed map[string]*armed
}

func (t *timers) get(sessionID string) *armed {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.armed[sessionID]
}

func (t *timers) put(sessionID string, next *armed) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if before := t.armed[sessionID]; before != nil {
		before.cancel()
	}
	if t.armed == nil {
		t.armed = map[string]*armed{}
	}
	t.armed[sessionID] = next
}

func (t *timers) drop(sessionID string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if before := t.armed[sessionID]; before != nil {
		before.cancel()
		delete(t.armed, sessionID)
	}
}

func (t *timers) forget(sessionID string, fired *armed) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.armed[sessionID] == fired {
		delete(t.armed, sessionID)
	}
}

// waitsOnLimit is true for a session that waits on a usage limit and may be resumed.
func waitsOnLimit(session *proto.Session) bool {
	return session.Status == proto.SessionStatusWaiting &&
		session.Attention != nil && *session.Attention == proto.AttentionLimit &&
		!session.Archived
}

func resumesByItself(session *proto.Session) bool {
	return session.AutoResume == nil || *session.AutoResume
}

// autoResumeDue is when a session that just began waiting on a limit is to be resumed, or nil when
// the user turned it off or the unknown-reset waits are used up. resetAt is when the refused window
// resets, if known.
func (m *Manager) autoResumeDue(ctx context.Context, sessionID string, resetAt *int64) (*due, error) {
	detail, err := m.store.Session(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	var when *due
	if resumesByItself(&detail.Session) {
		when = m.dueFor(sessionID, resetAt)
	}
	if when == nil {
		// Left to the user: nothing stays armed, and the count starts over.
		m.disarmAutoResume(sessionID)
	}
	return when, nil
}

func (m *Manager) dueFor(sessionID string, resetAt *int64) *due {
	timing := m.config.AutoResume
	now := m.config.Clock.NowMS()
	if resetAt != nil {
		margin := timing.Margin.Milliseconds()
		return &due{atMS: max(min(*resetAt, math.MaxInt64-margin)+margin, now+timing.MinDelay.Milliseconds())}
	}
	unknown := uint32(1)
	// Waits in a row: the previous one fell due not long ago.
	if before := m.autoResumes.get(sessionID); before != nil && now-before.due.atMS < 5*timing.MinDelay.Milliseconds() {
		unknown = before.due.unknown + 1
	}
	if unknown > timing.UnknownTries {
		return nil
	}
	return &due{
		atMS:    now + max(timing.UnknownDelay, timing.MinDelay).Milliseconds(),
		unknown: unknown,
		guessed: true,
	}
}

// armAutoResume arms the one timer of the session, replacing an earlier one.
func (m *Manager) armAutoResume(sessionID string, when due) {
	ctx, cancel := context.WithCancel(m.background.ctx)
	next := &armed{due: when, cancel: cancel}
	m.autoResumes.put(sessionID, next)
	started := m.background.start(func(context.Context) {
		defer cancel()
		if m.waitUntil(ctx, when.atMS) {
			m.fireAutoResume(ctx, sessionID, next)
		}
	})
	if !started {
		cancel()
	}
}

// waitUntil waits for that time of the clock, and is false when ctx ended first. A long wait looks at
// the clock again on the way.
func (m *Manager) waitUntil(ctx context.Context, atMS int64) bool {
	for {
		left := max(atMS-m.config.Clock.NowMS(), 0)
		select {
		case <-ctx.Done():
			return false
		case <-time.After(time.Duration(min(left, longestWait.Milliseconds())) * time.Millisecond):
		}
		if left <= longestWait.Milliseconds() {
			return true
		}
	}
}

// disarmAutoResume forgets the session's timer: the user acted, or turned it off.
func (m *Manager) disarmAutoResume(sessionID string) { m.autoResumes.drop(sessionID) }

// fireAutoResume resumes the session when it still waits on the limit with the setting on, and does
// nothing otherwise.
func (m *Manager) fireAutoResume(ctx context.Context, sessionID string, fired *armed) {
	detail, err := m.Get(ctx, sessionID)
	switch {
	case ctx.Err() != nil:
		return
	case err != nil:
		slog.Warn("automatic resume could not read the session", "session", sessionID, "err", err)
		return
	case !waitsOnLimit(&detail.Session) || !resumesByItself(&detail.Session):
		// The user (or a fallback) moved it first: nothing is left to do.
		m.autoResumes.forget(sessionID, fired)
		return
	}
	err = m.resumeWith(ctx, sessionID, true)
	switch {
	case err == nil || ctx.Err() != nil:
	case core.IsKind(err, core.Conflict):
		// Moved between the check and the command: the same as above.
		m.autoResumes.forget(sessionID, fired)
	default:
		slog.Warn("automatic resume failed", "session", sessionID, "err", err)
	}
}

// SetAutoResume turns automatic resume on or off for this session; an `auto_resume_changed` event
// unless unchanged.
func (m *Manager) SetAutoResume(ctx context.Context, sessionID string, enabled bool) error {
	// An unknown id is a 404, not a driver that cannot load it.
	if _, err := m.Get(ctx, sessionID); err != nil {
		return err
	}
	return m.tell(ctx, sessionID, func(d *driver) error { return d.setAutoResume(enabled) })
}

// rearmAfterRestart gives a session that waits on a limit with the setting on its timer again
// (integrations spec, section 1).
func (m *Manager) rearmAfterRestart(ctx context.Context, session *proto.Session) error {
	if !waitsOnLimit(session) || !resumesByItself(session) {
		return nil
	}
	reset, err := m.resetOf(ctx, session)
	if err != nil {
		return err
	}
	if when := m.dueFor(session.ID, reset); when != nil {
		m.armAutoResume(session.ID, *when)
	}
	return nil
}

// resetOf is when the limit the session waits on resets: the board's, else the session's own log's
// (which may be past: then it resumes at once).
func (m *Manager) resetOf(ctx context.Context, session *proto.Session) (*int64, error) {
	if reset := m.knownReset(session.Runner); reset != nil {
		return reset, nil
	}
	return m.loggedReset(ctx, session.ID)
}

// knownReset is when the runner's refused windows reset, from the board.
func (m *Manager) knownReset(runner string) *int64 {
	if refusing := m.limits.Refusing(runner, m.config.Clock.NowMS()); refusing != nil {
		return refusing.ResetsAt
	}
	return nil
}

// loggedReset is the newest reset time of a refused window in the session's log.
func (m *Manager) loggedReset(ctx context.Context, sessionID string) (*int64, error) {
	backlog, err := m.backlog(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	for _, event := range slices.Backward(backlog) {
		if limits, ok := event.Body.(*proto.EventLimits); ok {
			return latestReset(limits.Windows), nil
		}
	}
	return nil, nil
}

func latestReset(windows []proto.LimitWindow) *int64 {
	var latest *int64
	for _, window := range windows {
		if window.Refused && window.ResetsAt != nil && (latest == nil || *window.ResetsAt > *latest) {
			latest = window.ResetsAt
		}
	}
	return latest
}

// backlog is every event of the session so far.
func (m *Manager) backlog(ctx context.Context, sessionID string) ([]*proto.Event, error) {
	subscription, err := m.store.Subscribe(ctx, sessionID, 0)
	if err != nil {
		return nil, err
	}
	defer subscription.Live.Close()
	return subscription.Backlog, nil
}

// whenWords is "at 18:02", "on 2026-12-09 at 09:30" in the server's time zone, or "in about 30
// minutes" when the reset time was only guessed.
func (m *Manager) whenWords(when due) string {
	now := m.config.Clock.NowMS()
	if when.guessed {
		return fmt.Sprintf("in about %d minutes", max((when.atMS-now)/60_000, 1))
	}
	at := time.UnixMilli(when.atMS).In(m.config.TimeZone)
	if core.LocalDate(m.config.TimeZone, when.atMS).Equal(core.LocalDate(m.config.TimeZone, now)) {
		return at.Format("at 15:04")
	}
	return at.Format("on 2006-01-02 at 15:04")
}

func (m *Manager) record(ctx context.Context, sessionID string, body proto.EventBody) (*proto.Event, error) {
	return m.store.Append(ctx, sessionID, store.EventDraft{Body: body})
}
