package automations

import (
	"calin/internal/proto"
	"strings"
	"time"
)

const (
	MaxRuns      = 50
	MaxFailures  = 3
	MaxNameChars = 80
)

func (s *Stored) Record(run StoredRun) {
	s.Runs = append([]StoredRun{run}, s.Runs[:min(len(s.Runs), MaxRuns-1)]...)
}
func (r StoredRun) View(statuses map[string]proto.SessionStatus) proto.AutomationRun {
	v := proto.AutomationRun{ID: r.ID, At: r.At, Cause: r.Cause, Outcome: r.Outcome, SessionID: r.SessionID, Detail: r.Detail}
	if r.SessionID != nil {
		if status, ok := statuses[*r.SessionID]; ok {
			v.SessionStatus = &status
		}
	}
	return v
}
func (s Stored) View(now int64, z *time.Location, names map[string]string, statuses map[string]proto.SessionStatus) proto.Automation {
	v := proto.Automation{ID: s.ID, Name: s.Name, Enabled: s.Enabled, Trigger: s.Trigger, Session: s.Session, AutoArchive: s.AutoArchive, Once: s.Once, TriggerText: TriggerText(s.Trigger, names), DisabledReason: s.DisabledReason, CreatedAt: s.CreatedAt}
	if schedule, ok := s.Trigger.(*proto.TriggerSchedule); ok {
		if c, err := Parse(schedule.Cron); err == nil && s.Enabled {
			if at, ok := c.NextAfter(now, z); ok {
				v.NextRunAt = &at
			}
		}
	} else {
		v.LastPollAt, v.LastPollProblem = s.LastPollAt, s.LastPollProblem
	}
	if len(s.Runs) > 0 {
		v.LastRun = new(s.Runs[0].View(statuses))
	}
	return v
}

func TriggerText(trigger proto.AutomationTrigger, names map[string]string) string {
	name := func(id string) string {
		if n, ok := names[id]; ok {
			return n
		}
		return id
	}
	switch tr := trigger.(type) {
	case *proto.TriggerSchedule:
		if c, err := Parse(tr.Cron); err == nil {
			return c.Describe()
		}
		return "Cron: " + strings.Join(strings.Fields(tr.Cron), " ")
	case *proto.TriggerIssue:
		label := ""
		if tr.Label != nil {
			label = " labelled `" + *tr.Label + "`"
		}
		return "New issue" + label + " in " + name(tr.RepoID)
	case *proto.TriggerPullRequest:
		return "New pull request in " + name(tr.RepoID)
	}
	return ""
}
func FailuresInARow(runs []StoredRun, since *int64, statuses map[string]proto.SessionStatus) int {
	n := 0
	for _, r := range runs {
		if since != nil && r.At < *since {
			continue
		}
		switch r.Outcome {
		case proto.AutomationOutcomeSkipped:
			continue
		case proto.AutomationOutcomeFailed:
			n++
		case proto.AutomationOutcomeStarted:
			if r.SessionID == nil || statuses[*r.SessionID] != proto.SessionStatusFailed {
				return n
			}
			n++
		}
	}
	return n
}
