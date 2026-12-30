package manager

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strconv"

	"calin/internal/core"
	"calin/internal/core/automations"
	"calin/internal/git"
	"calin/internal/proto"
)

const (
	causeSchedule = "schedule"
	causeManual   = "manual"
)

// githubItem is an issue or a pull request an automation fires for.
type githubItem struct {
	number           uint32
	title, body, url string
	author           *string
}

func issueItem(detail proto.IssueDetail) githubItem {
	issue := &detail.Issue
	return githubItem{issue.Number, issue.Title, detail.Body, issue.URL, issue.Author}
}

func pullItem(pull git.PullRequestItem) githubItem {
	return githubItem{pull.Number, pull.Title, pull.Body, pull.URL, pull.Author}
}

// firing is why an automation fires.
type firing struct {
	// cause is in words, as the run records it.
	cause string
	item  *githubItem
	// manual was asked for through the API: a session still active is a conflict, not a skip.
	manual bool
}

// RunAutomation fires an automation now, enabled or not. An issue or pull request trigger runs on
// the item the request names (Invalid without one, Missing when there is no such item); a schedule
// takes none. Conflict while its previous session is still at work. Once it starts the session, it
// goes on without its caller.
func (m *Manager) RunAutomation(ctx context.Context, id string, request proto.RunAutomationRequest) (proto.AutomationRun, error) {
	stored := m.automations.Get(id)
	if stored == nil {
		return proto.AutomationRun{}, unknownAutomation(id)
	}
	item, err := m.itemNamed(ctx, stored.Trigger, request.Number)
	if err != nil {
		return proto.AutomationRun{}, err
	}
	return m.fire(ctx, id, firing{cause: causeManual, item: item, manual: true})
}

func (m *Manager) itemNamed(ctx context.Context, trigger proto.AutomationTrigger, number *uint32) (*githubItem, error) {
	if isSchedule(trigger) {
		if number != nil {
			return nil, invalid("a schedule runs on no issue or pull request: leave out the number")
		}
		return nil, nil
	}
	if number == nil {
		return nil, invalid("the number of the issue or pull request to run on is required")
	}
	switch trigger := trigger.(type) {
	case *proto.TriggerIssue:
		detail, err := m.issue(ctx, trigger.RepoID, *number)
		if err != nil {
			return nil, err
		}
		return new(issueItem(*detail)), nil
	case *proto.TriggerPullRequest:
		pull, err := m.pullRequestItem(ctx, trigger.RepoID, *number)
		if err != nil {
			return nil, err
		}
		return new(pullItem(*pull)), nil
	case *proto.TriggerSchedule:
	}
	return nil, nil
}

// fire starts the automation's session, or records why it did not, and marks the item it fired for
// as seen unless it was skipped.
func (m *Manager) fire(ctx context.Context, id string, why firing) (proto.AutomationRun, error) {
	run, err := m.fireAlone(ctx, id, why)
	if err != nil {
		return proto.AutomationRun{}, err
	}
	kept := context.WithoutCancel(ctx)
	if run.Outcome == proto.AutomationOutcomeFailed {
		m.checkFailures(kept, id)
	}
	return run.View(m.sessionStatuses(kept)), nil
}

func (m *Manager) fireAlone(ctx context.Context, id string, why firing) (automations.StoredRun, error) {
	run := automations.StoredRun{ID: m.ids.Next(), Cause: why.cause, Outcome: proto.AutomationOutcomeStarted}
	release, err := m.scheduler.alone(ctx)
	if err != nil {
		return run, err
	}
	defer release()
	if err := m.background.ctx.Err(); err != nil {
		return run, err
	}
	// From here on only the end of the server cuts it short, not a caller that leaves.
	ctx, done := context.WithCancel(context.WithoutCancel(ctx))
	defer done()
	defer context.AfterFunc(m.background.ctx, done)()
	stored := m.automations.Get(id)
	if stored == nil {
		return run, unknownAutomation(id)
	}
	run.At = m.now()
	active, err := m.activeSession(ctx, id)
	switch {
	case err != nil:
		return run, err
	case active != nil:
		still := fmt.Sprintf("its previous session %s is still %s", active.ID, active.Status)
		if why.manual {
			return run, conflict("the automation cannot run now: %s", still)
		}
		run.Outcome, run.Detail = proto.AutomationOutcomeSkipped, &still
	default:
		created, err := m.startAutomated(ctx, stored, why.item, run.At)
		if err != nil && ctx.Err() != nil {
			// The server is ending: that says nothing about the automation.
			return run, err
		}
		if err != nil {
			run.Outcome, run.Detail = proto.AutomationOutcomeFailed, new(err.Error())
		} else {
			run.SessionID = &created.Session.ID
		}
	}
	// As it was when it fired: an edit since then does not give it a second run.
	usedUp := stored.Once && isSchedule(stored.Trigger) && !why.manual && run.Outcome == proto.AutomationOutcomeStarted
	return run, m.keepRun(id, run, why.item, usedUp)
}

// activeSession is the automation's session that is still at work, if there is one. An imported one
// never works here.
func (m *Manager) activeSession(ctx context.Context, id string) (*proto.Session, error) {
	sessions, err := m.store.Sessions(ctx)
	if err != nil {
		return nil, err
	}
	for i := range sessions {
		session := &sessions[i]
		if session.AutomationID != nil && *session.AutomationID == id && session.Imported == nil && atWork(session.Status) {
			return session, nil
		}
	}
	return nil, nil
}

// startAutomated starts the session of one fire: the rendered prompt, the issue for an issue
// trigger, the trigger's repo first for a pull request one.
func (m *Manager) startAutomated(ctx context.Context, stored *automations.Stored, item *githubItem, now int64) (*proto.SessionDetail, error) {
	template, err := automations.ParseTemplate(stored.Session.Prompt, offeredBy(stored.Trigger))
	if err != nil {
		return nil, invalid("%v", err)
	}
	values := automations.Values{Date: core.LocalDate(m.config.TimeZone, now).Format("2006-01-02")}
	title := stored.Name
	repos := stored.Session.Repos
	var issue *proto.FromIssue
	if item != nil {
		values.Number = strconv.FormatUint(uint64(item.number), 10)
		values.Title, values.Body, values.URL, values.Author = item.title, item.body, item.url, orEmpty(item.author)
		title = fmt.Sprintf("%s #%d", stored.Name, item.number)
		switch trigger := stored.Trigger.(type) {
		case *proto.TriggerIssue:
			issue = &proto.FromIssue{RepoID: trigger.RepoID, Number: item.number}
		case *proto.TriggerPullRequest:
			repos = withFirst(repos, []proto.FromIssue{{RepoID: trigger.RepoID}})
		case *proto.TriggerSchedule:
		}
	}
	return m.create(ctx, proto.CreateSessionRequest{
		Prompt:         template.Render(values),
		Title:          &title,
		Runner:         stored.Session.Runner,
		Model:          stored.Session.Model,
		Effort:         stored.Session.Effort,
		PermissionMode: &stored.Session.PermissionMode,
		Workflow:       stored.Session.Workflow,
		Issue:          issue,
		Repos:          repos,
	}, &stored.ID, nil)
}

// keepRun keeps the run, and the item it fired for as seen. A `once` automation whose schedule
// started a session is switched off, with no reason. Deleted meanwhile: its session still runs, and
// nothing is kept.
func (m *Manager) keepRun(id string, run automations.StoredRun, item *githubItem, usedUp bool) error {
	err := m.changeAutomation(id, func(stored *automations.Stored) {
		stored.Record(run)
		if item != nil && run.Outcome != proto.AutomationOutcomeSkipped {
			stored.Seen = append(stored.Seen, item.number)
		}
		if usedUp {
			stored.Enabled = false
		}
	})
	if core.IsKind(err, core.Missing) {
		return nil
	}
	return err
}

// checkFailures switches the automation off when its last runs since it was switched on failed
// automations.MaxFailures times in a row. It is true when it is off now.
func (m *Manager) checkFailures(ctx context.Context, id string) bool {
	outcomes, err := m.store.RunOutcomes(ctx)
	if err != nil {
		slog.Warn("could not read how the automation's runs ended", "automation", id, "err", err)
		return false
	}
	off := true
	err = m.changeAutomation(id, func(stored *automations.Stored) {
		if !stored.Enabled {
			return
		}
		failed := automations.FailuresInARow(stored.Runs, stored.EnabledAt, outcomes)
		if failed < automations.MaxFailures {
			off = false
			return
		}
		stored.Enabled, stored.NeedsBaseline = false, false
		stored.DisabledReason = new(fmt.Sprintf("Switched off after %d runs in a row failed; the last one: %s", failed, howItFailed(stored.Runs[0])))
		slog.Warn("switched an automation off after repeated failures", "automation", id)
	})
	if err != nil && !core.IsKind(err, core.Missing) {
		slog.Warn("could not switch the automation off", "automation", id, "err", err)
		return false
	}
	return off
}

func howItFailed(run automations.StoredRun) string {
	switch {
	case run.Detail != nil:
		return *run.Detail
	case run.SessionID != nil:
		return "session " + *run.SessionID + " failed"
	default:
		return "it failed"
	}
}

// archiveFinished archives the finished session of a run of an automation that asks for it, once per
// run: a session the user unarchived and continued is left alone. The automation's setting is read
// now; a deleted one does nothing. A refused archive (a child still at work) is tried again at the
// session's next change.
func (m *Manager) archiveFinished(ctx context.Context, id, sessionID string) {
	// Waits for fire to keep the run of a session that finished at once.
	release, err := m.scheduler.alone(ctx)
	if err != nil {
		return
	}
	defer release()
	stored := m.automations.Get(id)
	itsRun := func(run automations.StoredRun) bool {
		return run.SessionID != nil && *run.SessionID == sessionID
	}
	if stored == nil || !stored.AutoArchive ||
		!slices.ContainsFunc(stored.Runs, func(run automations.StoredRun) bool { return itsRun(run) && !run.Archived }) {
		return
	}
	if err := m.SetArchived(ctx, sessionID, true); err != nil {
		if ctx.Err() == nil {
			slog.Warn("could not archive the finished session", "automation", id, "session", sessionID, "err", err)
		}
		return
	}
	if err := m.changeAutomation(id, func(stored *automations.Stored) {
		for i, run := range stored.Runs {
			if itsRun(run) {
				stored.Runs[i].Archived = true
			}
		}
	}); err != nil && !core.IsKind(err, core.Missing) {
		slog.Warn("could not record the archive", "automation", id, "err", err)
	}
}
