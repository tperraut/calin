package manager

import (
	"context"
	"log/slog"
	"slices"
	"strings"

	"calin/internal/core"
	"calin/internal/core/briefing"
	"calin/internal/git"
	"calin/internal/proto"
)

const noReport = "(The child session ended its turn without a report.)"

// ending is how a child session came to an end that its parent is told about.
type ending struct {
	how endedHow
	// why is the reason of a failure.
	why string
}

type endedHow int

const (
	// endedRested is a child that came to rest in `review`.
	endedRested endedHow = iota
	endedFailed
	// endedStopped is a child that was stopped before it came to rest.
	endedStopped
)

// childEnd is that end as a workflow node sees it.
type childEnd int

const (
	childReviewed childEnd = iota
	childFailed
)

// AgentReport keeps summary as what the agent's child session reports when it next reaches `review`
// or `failed`, and sends it at once when the session is in `review` already. Conflict when the session
// was not dispatched by another or is archived, Invalid for a blank summary.
func (m *Manager) AgentReport(ctx context.Context, agent core.AgentRef, summary string) error {
	summary = strings.TrimSpace(summary)
	if summary == "" {
		return invalid("the summary must not be blank")
	}
	return m.tell(ctx, agent.SessionID, func(d *driver) error { return d.keepReport(summary) })
}

func (d *driver) keepReport(summary string) error {
	if d.setup.Dispatch == nil {
		return conflict("this session was not dispatched by another session, so there is nobody to report to. Say what you did in your answer to the user instead.")
	}
	if d.archived {
		return conflict("this session is archived, so nobody waits for its report.")
	}
	d.child.report = &summary
	if d.status == proto.SessionStatusReview {
		defer d.m.messages.begin(d.rootSessionID)()
		return d.sendReport(ending{how: endedRested})
	}
	return nil
}

// settle moves the session to a status no agent works in, and tells the agent that dispatched it when
// it owes that a report.
func (d *driver) settle(status proto.SessionStatus, reason *string, owesReport bool, end ending) error {
	if owesReport {
		defer d.m.messages.begin(d.rootSessionID)()
	}
	if err := d.setStatus(status, reason); err != nil || !owesReport {
		return err
	}
	return d.sendReport(end)
}

// sendReport is for a child session that came to rest, failed or was stopped for the first time
// since it was dispatched or last reported, or whose agent reported from its rest: the report goes
// to the agent that dispatched it (the "Child sessions" semantics in `internal/proto/api.go`).
func (d *driver) sendReport(end ending) error {
	dispatch := d.setup.Dispatch
	if dispatch == nil {
		return nil
	}
	said := d.child.report
	if said == nil {
		said = d.child.lastText
	}
	d.child = childState{}
	body, status, ended := noReport, proto.SessionStatusReview, childReviewed
	switch end.how {
	case endedRested:
		if orEmpty(said) != "" {
			body = *said
		}
	case endedFailed:
		body, status, ended = briefing.ChildFailedReport(end.why, said), proto.SessionStatusFailed, childFailed
	case endedStopped:
		body, status, ended = briefing.ChildStoppedReport(said), proto.SessionStatusCancelled, childFailed
	}
	// A child that failed before its agent started still reports, as the agent it would have had.
	from := dispatch.LeadAgentID
	if d.lead != nil {
		from = d.lead.id
	}
	message := proto.AgentMessage{
		ID:            d.m.ids.Next(),
		Kind:          proto.MessageKindReport,
		FromSessionID: d.id,
		FromAgentID:   &from,
		ToSessionID:   dispatch.ParentSessionID,
		ToAgentID:     &dispatch.AgentID,
		Body:          body,
		InReplyTo:     &dispatch.MessageID,
		TS:            nowMS(),
	}
	text := briefing.ReportText(d.title, string(status), body, d.reportedBranches(d.repos))
	sent, err := d.append(byAgent(&from, &proto.EventMessageSent{Message: message}, d.turn.cause))
	if err != nil {
		return err
	}
	if err := d.deliver(delivery{message: message, cause: sent.ID, text: text, ended: &ended}); err != nil {
		slog.Warn("could not hand a report over", "session", d.id, "err", err)
	}
	return nil
}

// reportedBranches are a session's branches as a report describes them: where each stands against
// the commit it started from. A count git cannot give is left out; the report still goes.
func (d *driver) reportedBranches(repos []proto.SessionRepo) []briefing.ReportedBranch {
	var branches []briefing.ReportedBranch
	for _, repo := range repos {
		if repo.Branch == nil || repo.BaseRef == nil {
			continue
		}
		branch := briefing.ReportedBranch{Repo: repo.Name, Branch: *repo.Branch}
		if ahead, err := git.CommitsAhead(d.ctx, repo.Path, *repo.BaseRef, *repo.Branch); err == nil {
			branch.Ahead = &ahead
		}
		if dirty, err := git.IsDirty(d.ctx, repo.Path); err == nil {
			branch.Dirty = dirty
		}
		branches = append(branches, branch)
	}
	return branches
}

// unheardReports are those that reached this session after its lead agent was last handed an input,
// so that no agent ever read them: they arrived while the session was over, or before a restart cut
// the turn they waited for (reportRestart). The log is the only place they are kept, so a new
// driver looks there; they go with the agent's next input, as notes.
func (d *driver) unheardReports() ([]string, error) {
	sessions, err := d.m.store.Sessions(d.ctx)
	if err != nil {
		return nil, err
	}
	// Only a session that dispatched has reports; the log is read only then.
	if !slices.ContainsFunc(sessions, func(session proto.Session) bool { return samePtr(session.ParentSessionID, &d.id) }) {
		return nil, nil
	}
	events, err := d.m.backlog(d.ctx, d.id)
	if err != nil {
		return nil, err
	}
	since := events[d.lastHanded(events)+1:]
	// Read during a turn, after that turn began.
	read := map[string]bool{}
	for _, event := range since {
		if handed, ok := event.Body.(*proto.EventInputHanded); ok {
			read[handed.InputID] = true
		}
	}
	var notes []string
	for _, event := range since {
		if note := d.reportNote(event); note != "" && !read[event.ID] {
			notes = append(notes, note)
		}
	}
	return notes, nil
}

// lastHanded is where the lead was last handed an input, or -1: a turn begins with the lead's
// `running` (or its spawn), and what it was handed is on record before that.
func (d *driver) lastHanded(events []*proto.Event) int {
	lead := d.leadID()
	if lead == nil {
		return -1
	}
	for at, event := range slices.Backward(events) {
		if status, ok := event.Body.(*proto.EventAgentStatus); ok && status.Status == proto.AgentStatusRunning && samePtr(event.AgentID, lead) {
			return at
		}
		if spawned, ok := event.Body.(*proto.EventAgentSpawned); ok && spawned.Agent.ID == *lead {
			return at
		}
	}
	return -1
}

// reportNote is the note for the lead of the report an event received; empty when it is none, or
// when its child can no longer be read.
func (d *driver) reportNote(event *proto.Event) string {
	received, ok := event.Body.(*proto.EventMessageReceived)
	if !ok || received.Message.Kind != proto.MessageKindReport {
		return ""
	}
	child, err := d.m.store.Session(d.ctx, received.Message.FromSessionID)
	if err != nil {
		return ""
	}
	return briefing.ReportText(child.Session.Title, string(child.Session.Status), received.Message.Body, d.reportedBranches(child.Repos))
}
