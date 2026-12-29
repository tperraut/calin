package manager

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync/atomic"
	"time"

	"calin/internal/core/automations"
	"calin/internal/core/store"
	"calin/internal/proto"
)

// maxSleep is the longest the scheduler sleeps without looking again: a clock that jumped (a machine
// that slept) is noticed within this.
const maxSleep = time.Hour

// scheduler is when automations fire.
type scheduler struct {
	// wake asks the background task to plan again: an automation changed.
	wake chan struct{}
	// lastTick is when the scheduler last looked. A schedule fires for a matching minute after it; it
	// begins at the start of the server, so nothing missed while that was down is made up.
	lastTick atomic.Int64
	// firing holds one value while an automation fires, so two never both find no active session.
	firing chan struct{}
}

func newScheduler(now int64) *scheduler {
	s := &scheduler{wake: make(chan struct{}, 1), firing: make(chan struct{}, 1)}
	s.lastTick.Store(now)
	return s
}

// look asks the background task to look again now.
func (s *scheduler) look() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// alone waits for its turn to fire, which the caller gives back.
func (s *scheduler) alone(ctx context.Context) (release func(), err error) {
	select {
	case s.firing <- struct{}{}:
		return func() { <-s.firing }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// startAutomations runs what fires automations when they are due, and what switches off one whose
// sessions keep failing as soon as the third one does.
func (m *Manager) startAutomations() {
	m.background.start(m.runSchedules)
	m.background.start(m.watchAutomated)
}

func (m *Manager) runSchedules(ctx context.Context) {
	for ctx.Err() == nil {
		m.automationsTick(ctx)
		again := time.NewTimer(m.untilNextDue())
		select {
		case <-ctx.Done():
		case <-again.C:
		case <-m.scheduler.wake:
		}
		again.Stop()
	}
}

func (m *Manager) untilNextDue() time.Duration {
	now := m.now()
	wait := maxSleep.Milliseconds()
	for _, stored := range m.automations.All() {
		if at, due := m.nextDue(&stored, now); due {
			wait = min(wait, max(at-now, 0))
		}
	}
	return time.Duration(wait) * time.Millisecond
}

func (m *Manager) nextDue(stored *automations.Stored, now int64) (at int64, due bool) {
	if !stored.Enabled {
		return 0, false
	}
	if schedule, ok := stored.Trigger.(*proto.TriggerSchedule); ok {
		cron, err := automations.Parse(schedule.Cron)
		if err != nil {
			return 0, false
		}
		return cron.NextAfter(now, m.config.TimeZone)
	}
	switch {
	case m.registry.DryRun():
		return 0, false
	case stored.LastPollAt == nil:
		return now, true
	default:
		return *stored.LastPollAt + m.config.TriggerPoll.Milliseconds(), true
	}
}

// watchAutomated follows the sessions automations started, until the store closes.
func (m *Manager) watchAutomated(ctx context.Context) {
	_, live, err := m.store.SubscribeSessions(ctx)
	if err != nil {
		return
	}
	defer live.Close()
	for {
		changed, err := live.Next(ctx)
		if _, lagged := errors.AsType[*store.LaggedError](err); lagged {
			// The next tick looks at every automation.
			continue
		}
		if err != nil {
			return
		}
		session := changed.Session
		if session == nil || session.AutomationID == nil || session.Imported != nil {
			continue
		}
		switch session.Status {
		case proto.SessionStatusFailed:
			m.checkFailedSession(ctx, *session.AutomationID)
		case proto.SessionStatusReview, proto.SessionStatusDone:
			m.archiveFinished(ctx, *session.AutomationID, session.ID)
		case proto.SessionStatusQueued, proto.SessionStatusPreparing, proto.SessionStatusRunning,
			proto.SessionStatusWaiting, proto.SessionStatusShipping, proto.SessionStatusCancelled:
		}
	}
}

// checkFailedSession is checkFailures once fire has kept the run of a session that failed at once.
func (m *Manager) checkFailedSession(ctx context.Context, id string) {
	release, err := m.scheduler.alone(ctx)
	if err != nil {
		return
	}
	defer release()
	m.checkFailures(ctx, id)
}

// automationsTick is what the scheduler does each time it wakes: fire the schedules that matched a
// minute since it last looked, ask GitHub for the triggers whose poll is due, and switch off what
// keeps failing.
func (m *Manager) automationsTick(ctx context.Context) {
	now := m.now()
	since := m.scheduler.lastTick.Swap(now)
	for _, stored := range m.automations.All() {
		if ctx.Err() != nil {
			return
		}
		if !stored.Enabled || m.checkFailures(ctx, stored.ID) {
			continue
		}
		if schedule, ok := stored.Trigger.(*proto.TriggerSchedule); ok {
			m.fireIfDue(ctx, &stored, schedule.Cron, since, now)
			continue
		}
		at, due := m.nextDue(&stored, now)
		if due && at <= now {
			m.poll(ctx, &stored, now)
		}
	}
}

// fireIfDue fires a schedule that matched a minute after since.
func (m *Manager) fireIfDue(ctx context.Context, stored *automations.Stored, expr string, since, now int64) {
	cron, err := automations.Parse(expr)
	if err != nil {
		return
	}
	// Not for a minute before it was switched on.
	if stored.EnabledAt != nil {
		since = max(since, *stored.EnabledAt)
	}
	if next, due := cron.NextAfter(since, m.config.TimeZone); due && next <= now {
		m.fireOrWarn(ctx, stored.ID, firing{cause: causeSchedule})
	}
}

// poll asks GitHub for the trigger's open items and fires once for each that was not seen, oldest
// first, until one is skipped: that one and the rest stay unseen for the next poll. A first poll
// after the trigger was switched on only marks what is there as seen. A poll that fails is recorded
// and tried again at the next one.
func (m *Manager) poll(ctx context.Context, stored *automations.Stored, now int64) {
	items, err := m.openItems(ctx, stored.Trigger)
	if ctx.Err() == nil {
		m.polled(ctx, stored, now, items, err)
	}
}

func (m *Manager) openItems(ctx context.Context, trigger proto.AutomationTrigger) ([]githubItem, error) {
	var items []githubItem
	switch trigger := trigger.(type) {
	case *proto.TriggerIssue:
		issues, err := m.openIssues(ctx, trigger.RepoID, trigger.Label)
		if err != nil {
			return nil, err
		}
		for _, issue := range issues {
			items = append(items, issueItem(issue))
		}
	case *proto.TriggerPullRequest:
		pulls, err := m.openPullRequests(ctx, trigger.RepoID)
		if err != nil {
			return nil, err
		}
		for _, pull := range pulls {
			items = append(items, pullItem(pull))
		}
	case *proto.TriggerSchedule:
	}
	return items, nil
}

// polled records when the trigger was polled and what went wrong, then fires for what is new.
func (m *Manager) polled(ctx context.Context, stored *automations.Stored, now int64, items []githubItem, problem error) {
	baseline := false
	var seen []uint32
	err := m.changeAutomation(stored.ID, func(stored *automations.Stored) {
		stored.LastPollAt, stored.LastPollProblem = &now, nil
		if problem != nil {
			stored.LastPollProblem = new(problem.Error())
			return
		}
		seen = stored.Seen
		if baseline = stored.NeedsBaseline; baseline {
			for _, item := range items {
				stored.Seen = append(stored.Seen, item.number)
			}
			stored.NeedsBaseline = false
		}
	})
	if err != nil {
		slog.Warn("could not record the poll", "automation", stored.ID, "err", err)
		return
	}
	if problem != nil || baseline {
		return
	}
	items = slices.DeleteFunc(items, func(item githubItem) bool { return slices.Contains(seen, item.number) })
	slices.SortStableFunc(items, func(a, b githubItem) int { return int(a.number) - int(b.number) })
	noun := "pull request"
	if _, isIssue := stored.Trigger.(*proto.TriggerIssue); isIssue {
		noun = "issue"
	}
	for _, item := range items {
		run := m.fireOrWarn(ctx, stored.ID, firing{cause: fmt.Sprintf("%s #%d", noun, item.number), item: &item})
		if run == nil || run.Outcome == proto.AutomationOutcomeSkipped {
			return
		}
	}
}

// fireOrWarn is fire for the scheduler, which has nobody to tell but the log.
func (m *Manager) fireOrWarn(ctx context.Context, id string, why firing) *proto.AutomationRun {
	run, err := m.fire(ctx, id, why)
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("could not fire the automation", "automation", id, "err", err)
		}
		return nil
	}
	return &run
}
