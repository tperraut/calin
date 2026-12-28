package manager

import (
	"cmp"
	"context"
	"log/slog"
	"reflect"
	"slices"

	"calin/internal/core/automations"
	"calin/internal/proto"
	"calin/internal/text"
)

// The automations as the web app edits them (integrations spec, section 3). `automation_rules.go`
// checks what it sends, `automation_fire.go` starts their sessions and `automation_schedule.go`
// knows when.

const cronPreviews = 5

func unknownAutomation(id string) error { return missing("unknown automation %s", id) }

func (m *Manager) now() int64 { return m.config.Clock.NowMS() }

// ListAutomations are all of them, by name.
func (m *Manager) ListAutomations(ctx context.Context) []proto.Automation {
	names, statuses, now := m.repoNames(), m.sessionStatuses(ctx), m.now()
	all := []proto.Automation{}
	for _, stored := range m.automations.All() {
		all = append(all, stored.View(now, m.config.TimeZone, names, statuses))
	}
	slices.SortFunc(all, func(a, b proto.Automation) int {
		return cmp.Or(cmp.Compare(text.Lower(a.Name), text.Lower(b.Name)), cmp.Compare(a.ID, b.ID))
	})
	return all
}

// Automation is one of them. Missing when there is none with that id.
func (m *Manager) Automation(ctx context.Context, id string) (proto.Automation, error) {
	stored := m.automations.Get(id)
	if stored == nil {
		return proto.Automation{}, unknownAutomation(id)
	}
	return m.viewAutomation(ctx, stored), nil
}

// AutomationRuns are its last runs, newest first.
func (m *Manager) AutomationRuns(ctx context.Context, id string) ([]proto.AutomationRun, error) {
	stored := m.automations.Get(id)
	if stored == nil {
		return nil, unknownAutomation(id)
	}
	statuses := m.sessionStatuses(ctx)
	runs := make([]proto.AutomationRun, len(stored.Runs))
	for i, run := range stored.Runs {
		runs[i] = run.View(statuses)
	}
	return runs, nil
}

// CronPreview says what a cron expression means, and the next five times it fires.
func (m *Manager) CronPreview(expr string) proto.CronPreview {
	cron, err := automations.Parse(expr)
	if err != nil {
		return proto.CronPreview{Next: []int64{}, Problem: new(err.Error())}
	}
	return proto.CronPreview{Text: new(cron.Describe()), Next: cron.NextTimes(m.now(), m.config.TimeZone, cronPreviews)}
}

// CreateAutomation saves a new one. Invalid, naming every problem, when it does not validate. An
// enabled trigger starts by marking every item that exists as seen.
func (m *Manager) CreateAutomation(ctx context.Context, request proto.AutomationRequest) (proto.Automation, error) {
	valid, err := m.validAutomation(request)
	if err != nil {
		return proto.Automation{}, err
	}
	stored := automations.Stored{ID: m.ids.Next(), CreatedAt: m.now()}
	redefine(&stored, valid, stored.CreatedAt)
	if err := m.automations.Change(func(all *[]automations.Stored) error {
		*all = append(*all, stored)
		return nil
	}); err != nil {
		return proto.Automation{}, err
	}
	m.scheduler.look()
	return m.viewAutomation(ctx, &stored), nil
}

// UpdateAutomation replaces the definition of one; its runs stay. Switching it on clears why it was
// switched off, and a trigger that is switched on or changed marks what exists as seen again.
// Missing for an unknown id, Invalid as for CreateAutomation.
func (m *Manager) UpdateAutomation(ctx context.Context, id string, request proto.AutomationRequest) (proto.Automation, error) {
	valid, err := m.validAutomation(request)
	if err != nil {
		return proto.Automation{}, err
	}
	var updated automations.Stored
	now := m.now()
	if err := m.changeAutomation(id, func(stored *automations.Stored) {
		redefine(stored, valid, now)
		updated = *stored
	}); err != nil {
		return proto.Automation{}, err
	}
	m.scheduler.look()
	return m.viewAutomation(ctx, &updated), nil
}

// DeleteAutomation forgets one and its runs. The sessions it started stay.
func (m *Manager) DeleteAutomation(id string) error {
	if err := m.automations.Change(func(all *[]automations.Stored) error {
		at := indexOf(*all, id)
		if at < 0 {
			return unknownAutomation(id)
		}
		*all = slices.Delete(*all, at, at+1)
		return nil
	}); err != nil {
		return err
	}
	m.scheduler.look()
	return nil
}

// changeAutomation saves a change to one of them. Missing when it is gone.
func (m *Manager) changeAutomation(id string, change func(*automations.Stored)) error {
	return m.automations.Change(func(all *[]automations.Stored) error {
		at := indexOf(*all, id)
		if at < 0 {
			return unknownAutomation(id)
		}
		change(&(*all)[at])
		return nil
	})
}

func indexOf(all []automations.Stored, id string) int {
	return slices.IndexFunc(all, func(stored automations.Stored) bool { return stored.ID == id })
}

// redefine gives an automation the definition a request has. A trigger that is new forgets what it
// saw; one that is new or switched on polls at once; one switched on forgets why it was switched
// off.
func redefine(stored *automations.Stored, request proto.AutomationRequest, now int64) {
	newTrigger := !reflect.DeepEqual(stored.Trigger, request.Trigger)
	switchedOn := request.Enabled && !stored.Enabled
	if newTrigger {
		stored.Seen = nil
	}
	if newTrigger || switchedOn {
		stored.LastPollAt, stored.LastPollProblem = nil, nil
	}
	if switchedOn {
		stored.EnabledAt, stored.DisabledReason = &now, nil
	}
	watches := request.Enabled && !isSchedule(request.Trigger)
	stored.NeedsBaseline = watches && (newTrigger || switchedOn || stored.NeedsBaseline)
	stored.Name = request.Name
	stored.Enabled = request.Enabled
	stored.Trigger = request.Trigger
	stored.Session = request.Session
	stored.AutoArchive = request.AutoArchive
	stored.Once = request.Once
}

func isSchedule(trigger proto.AutomationTrigger) bool {
	_, is := trigger.(*proto.TriggerSchedule)
	return is
}

func (m *Manager) viewAutomation(ctx context.Context, stored *automations.Stored) proto.Automation {
	return stored.View(m.now(), m.config.TimeZone, m.repoNames(), m.sessionStatuses(ctx))
}

func (m *Manager) repoNames() map[string]string {
	names := map[string]string{}
	for _, repo := range m.repos.List() {
		names[repo.ID] = repo.Name
	}
	return names
}

func (m *Manager) sessionStatuses(ctx context.Context) map[string]proto.SessionStatus {
	sessions, err := m.store.Sessions(ctx)
	if err != nil {
		slog.Warn("could not read the sessions' statuses", "err", err)
	}
	statuses := make(map[string]proto.SessionStatus, len(sessions))
	for _, session := range sessions {
		statuses[session.ID] = session.Status
	}
	return statuses
}
