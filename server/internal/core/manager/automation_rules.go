package manager

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"calin/internal/core/automations"
	"calin/internal/core/settings"
	"calin/internal/proto"
)

// validAutomation is a request as it is kept: its name trimmed, its blank options left out. Invalid,
// with every problem it has at once.
func (m *Manager) validAutomation(request proto.AutomationRequest) (proto.AutomationRequest, error) {
	var problems []string
	problem := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	request.Name = strings.TrimSpace(request.Name)
	switch {
	case request.Name == "":
		problem("the name must not be blank")
	case utf8.RuneCountInString(request.Name) > automations.MaxNameChars:
		problem("the name must be at most %d characters", automations.MaxNameChars)
	}
	known := func(repoID string) bool { return m.repos.Get(repoID) != nil }
	request.Trigger = tidyTrigger(request.Trigger, known, problem)

	session := &request.Session
	if isBlank(session.Prompt) {
		problem("the prompt must not be blank")
	} else if _, err := automations.ParseTemplate(session.Prompt, offeredBy(request.Trigger)); err != nil {
		problem("%v", err)
	}
	if session.PermissionMode == proto.PermissionModeAsk {
		problem("the permission mode must be autonomous or accept_edits: nobody is there to answer an automated session")
	}
	session.Workflow = settings.Filled(session.Workflow)
	if session.Workflow != nil {
		if _, err := m.workflows.Resolve(session.Workflow); err != nil {
			problem("%v", err)
		}
	}
	// A list of its own: the caller keeps the one it sent.
	session.Repos = append([]proto.AttachRepoRequest{}, session.Repos...)
	for i, repo := range session.Repos {
		listed := func(other proto.AttachRepoRequest) bool { return other.RepoID == repo.RepoID }
		if !known(repo.RepoID) {
			problem("the session's repo %s is unknown", repo.RepoID)
		} else if slices.ContainsFunc(session.Repos[:i], listed) {
			problem("the session lists repo %s twice", repo.RepoID)
		}
	}
	session.Runner, session.Model = settings.Filled(session.Runner), settings.Filled(session.Model)
	if session.Runner != nil && m.registry.Resolve(session.Runner) == nil {
		problem("unknown runner %s", *session.Runner)
	}
	if len(problems) > 0 {
		return proto.AutomationRequest{}, invalid("%s", strings.Join(problems, "; "))
	}
	return request, nil
}

// tidyTrigger is the trigger with one space between the fields of a cron expression and a trimmed
// label, and says what is wrong with it.
func tidyTrigger(trigger proto.AutomationTrigger, known func(repoID string) bool, problem func(string, ...any)) proto.AutomationTrigger {
	checkRepo := func(repoID string) {
		if !known(repoID) {
			problem("the trigger's repo %s is unknown", repoID)
		}
	}
	switch trigger := trigger.(type) {
	case *proto.TriggerSchedule:
		cron := strings.Join(strings.Fields(trigger.Cron), " ")
		if _, err := automations.Parse(cron); err != nil {
			problem("the schedule is not valid: %v", err)
		}
		return &proto.TriggerSchedule{Cron: cron}
	case *proto.TriggerIssue:
		checkRepo(trigger.RepoID)
		if trigger.Label == nil {
			return &proto.TriggerIssue{RepoID: trigger.RepoID}
		}
		label := strings.TrimSpace(*trigger.Label)
		if label == "" {
			problem("the label must not be blank; leave it out to take every issue")
		}
		return &proto.TriggerIssue{RepoID: trigger.RepoID, Label: &label}
	case *proto.TriggerPullRequest:
		checkRepo(trigger.RepoID)
		return &proto.TriggerPullRequest{RepoID: trigger.RepoID}
	}
	return trigger
}

// offeredBy is what the prompt of a trigger's session may use.
func offeredBy(trigger proto.AutomationTrigger) automations.Variables {
	if isSchedule(trigger) {
		return automations.ScheduleVars
	}
	return automations.ItemVars
}
