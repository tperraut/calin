package manager

import (
	"context"
	"log/slog"
	"strings"

	"calin/internal/core"
	"calin/internal/core/settings"
	"calin/internal/proto"
)

// SendMessage sends user text to the session's lead agent, with staged uploads (workspace spec,
// section 1); the text may be blank when at least one file goes with it. It starts a turn right
// away, or after the current one when the agent is busy. On a `failed` or `cancelled` session the
// agent is started again and continues its conversation.
//
// The offer, when there is one, asks the user to choose first what becomes of a long-rested
// conversation: nothing was sent then. A nil choice never offers.
func (m *Manager) SendMessage(ctx context.Context, sessionID, text string, attachmentIDs []string, choice proto.IdleChoice) (*proto.IdleOffer, error) {
	if isBlank(text) && len(attachmentIDs) == 0 {
		return nil, invalid("the message must not be blank")
	}
	if _, err := m.unarchived(ctx, sessionID); err != nil {
		return nil, err
	}
	attachments, err := m.staged(attachmentIDs)
	if err != nil {
		return nil, err
	}
	return ask(ctx, m, sessionID, func(d *driver) (*proto.IdleOffer, error) { return d.message(text, attachments, choice) })
}

func (m *Manager) unarchived(ctx context.Context, sessionID string) (*proto.Session, error) {
	detail, err := m.Get(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if detail.Session.Archived {
		return nil, archivedError()
	}
	return &detail.Session, nil
}

// ResumeOn is Resume, or with a runner named, goes on with a lead on that runner (and model): from
// the turn held for a limit, or after the session failed or was stopped. A new runner gets a new
// lead in the same worktrees, handed a summary; the same runner keeps its conversation. Conflict in
// any other state and for a runner this server does not have, Invalid for a model that cannot be
// one.
func (m *Manager) ResumeOn(ctx context.Context, sessionID string, request proto.ResumeRequest) error {
	runner, model := settings.Filled(request.Runner), settings.Filled(request.Model)
	if runner == nil {
		return m.Resume(ctx, sessionID)
	}
	if model != nil {
		if err := settings.CheckModel(*model); err != nil {
			return err
		}
	}
	session, err := m.unarchived(ctx, sessionID)
	if err != nil {
		return err
	}
	if session.Status != proto.SessionStatusWaiting && !isCutShort(session.Status) {
		return conflict("the session is %s: only a waiting, failed or stopped session resumes", session.Status)
	}
	if session.Status == proto.SessionStatusFailed && session.Workflow != nil {
		run, err := m.store.WorkflowRun(ctx, sessionID)
		if err != nil {
			return err
		}
		if run == nil {
			return conflict("The workflow %s never started. Start a new task with that workflow to run its steps.", *session.Workflow)
		}
	}
	m.disarmAutoResume(sessionID)
	return m.tell(ctx, sessionID, func(d *driver) error { return d.resumeOn(*runner, model) })
}

// Resume runs the turn the session holds because its lead's allowance ran out (integrations spec,
// section 1). Conflict unless it waits on that.
func (m *Manager) Resume(ctx context.Context, sessionID string) error {
	// The user got there first: nothing is left for the timer to do.
	m.disarmAutoResume(sessionID)
	return m.resumeWith(ctx, sessionID, false)
}

// resumeWith is Resume, also for the timer of automatic resume.
func (m *Manager) resumeWith(ctx context.Context, sessionID string, automatic bool) error {
	session, err := m.unarchived(ctx, sessionID)
	if err != nil {
		return err
	}
	if session.Status != proto.SessionStatusWaiting {
		return conflict("the session is %s: only a waiting session resumes", session.Status)
	}
	return m.tell(ctx, sessionID, func(d *driver) error { return d.resume(automatic) })
}

// SetArchived archives the session, or unarchives it (workspace spec, section 5): a
// `session_archived` event. Archiving one whose agent may still act is a Conflict; asking for what
// already is changes nothing. An archived session is `done`, an unarchived one is in `review`
// (section 10).
func (m *Manager) SetArchived(ctx context.Context, sessionID string, archived bool) error {
	return m.tellExisting(ctx, sessionID, func(d *driver) error { return d.setArchived(archived) })
}

// tellExisting is tell, refused for a session that does not exist.
func (m *Manager) tellExisting(ctx context.Context, sessionID string, do func(*driver) error) error {
	if !m.hasDriver(sessionID) {
		if _, err := m.Get(ctx, sessionID); err != nil {
			return err
		}
	}
	return m.tell(ctx, sessionID, do)
}

func (d *driver) setArchived(archived bool) error {
	needed, err := d.m.archiveChangeNeeded(d.ctx, d.id, archived)
	if err != nil || !needed {
		return err
	}
	if _, err := d.append(byCalin(&proto.EventSessionArchived{Archived: archived}, nil)); err != nil {
		return err
	}
	d.m.releaseAgentsBelow(d.ctx, d.id, archived)
	if archived {
		d.m.freeBuildFoldersLater(d.id)
		if d.status == proto.SessionStatusDone {
			return nil
		}
		return d.moveDone(&proto.EventSessionStatus{Status: proto.SessionStatusDone}, true, nil)
	}
	if d.status != proto.SessionStatusReview {
		if err := d.moveDone(&proto.EventSessionStatus{Status: proto.SessionStatusReview}, false, nil); err != nil {
			return err
		}
	}
	d.m.setUpFreedLater(d.id)
	return nil
}

// releaseAgentsBelow has every session below this one, which was just archived or unarchived, release
// its agent once it rests, or keep it. It waits for none of them.
func (m *Manager) releaseAgentsBelow(ctx context.Context, sessionID string, archived bool) {
	below, err := m.descendants(ctx, sessionID)
	if err != nil {
		slog.Warn("could not look for the agents below the session", "session", sessionID, "err", err)
		return
	}
	hidden := map[string]bool{sessionID: archived}
	for _, session := range below {
		release := session.Archived || hidden[*session.ParentSessionID]
		hidden[session.ID] = release
		if !m.hasDriver(session.ID) {
			continue
		}
		err := m.notify(session.ID, "could not release the agent of an archived task", func(d *driver) error {
			d.releaseOwed = release
			return nil
		})
		if err != nil {
			slog.Warn("could not release the agent of an archived task", "session", session.ID, "err", err)
		}
	}
}

func (m *Manager) archiveChangeNeeded(ctx context.Context, sessionID string, archived bool) (bool, error) {
	detail, err := m.Get(ctx, sessionID)
	if err != nil {
		return false, err
	}
	session := &detail.Session
	if session.Archived == archived {
		return false, nil
	}
	if !archived {
		return true, nil
	}
	if !session.Status.IsSettled() {
		return false, conflict("the session is %s: stop it or let it finish before archiving it", session.Status)
	}
	// A child still at work would report into the archived session and wake it out of sight: the whole
	// tree must be over.
	below, err := m.descendants(ctx, sessionID)
	if err != nil {
		return false, err
	}
	for _, child := range below {
		if !child.Status.IsSettled() {
			return false, conflict("its child session \"%s\" is %s: let it finish before archiving", child.Title, child.Status)
		}
	}
	return true, nil
}

// SetModel sets the model for the lead's next turn. Nil restores the runner's default.
func (m *Manager) SetModel(ctx context.Context, sessionID string, model *string) error {
	if model != nil {
		if err := settings.CheckModel(*model); err != nil {
			return err
		}
	}
	if _, err := m.unarchived(ctx, sessionID); err != nil {
		return err
	}
	model = core.ClonePtr(model)
	return m.tell(ctx, sessionID, func(d *driver) error { return d.setModel(model) })
}

// SetEffort sets the effort for the lead's next turn. Nil restores the runner's default.
func (m *Manager) SetEffort(ctx context.Context, sessionID string, effort *proto.Effort) error {
	if _, err := m.unarchived(ctx, sessionID); err != nil {
		return err
	}
	effort = core.ClonePtr(effort)
	return m.tell(ctx, sessionID, func(d *driver) error { return d.setEffort(effort) })
}

// SetAdvisor lets the lead of a root session use its advisor, or not, from its next start; a
// running agent is not restarted. An `advisor_changed` event unless unchanged. Conflict for a child
// session, which never has one.
func (m *Manager) SetAdvisor(ctx context.Context, sessionID string, enabled bool) error {
	detail, err := m.Get(ctx, sessionID)
	if err != nil {
		return err
	}
	if detail.Session.ParentSessionID != nil {
		return conflict("a child session never has an advisor: it is the task's option")
	}
	return m.tell(ctx, sessionID, func(d *driver) error { return d.setAdvisor(enabled) })
}

// Rename is a `session_renamed` event. Invalid unless the title is one line, not blank, at most 200
// characters.
func (m *Manager) Rename(ctx context.Context, sessionID, title string) error {
	title = strings.TrimSpace(title)
	if !isOneLine(title) || isLongerThan(title, maxTitle) {
		return invalid("the title must be one line of at most %d characters", maxTitle)
	}
	detail, err := m.Get(ctx, sessionID)
	if err != nil {
		return err
	}
	if detail.Session.Title == title {
		return m.refuseImported(sessionID)
	}
	return m.appendDirectly(ctx, sessionID, nil, &proto.EventSessionRenamed{Title: title})
}

// SetPinned pins the session to the top of the task list, or unpins it: a `session_pinned` event.
// Any state, archived included; asking for what already is changes nothing.
func (m *Manager) SetPinned(ctx context.Context, sessionID string, pinned bool) error {
	detail, err := m.Get(ctx, sessionID)
	if err != nil {
		return err
	}
	if detail.Session.Pinned == pinned {
		return m.refuseImported(sessionID)
	}
	return m.appendDirectly(ctx, sessionID, nil, &proto.EventSessionPinned{Pinned: pinned})
}

// appendDirectly records what does not concern the session's driver.
func (m *Manager) appendDirectly(ctx context.Context, sessionID string, agentID *string, body proto.EventBody) error {
	if err := m.refuseImported(sessionID); err != nil {
		return err
	}
	_, err := m.store.Append(ctx, sessionID, byAgent(agentID, body, nil))
	return err
}
