package manager

import (
	"context"
	"log/slog"

	"calin/internal/core/briefing"
	"calin/internal/core/store"
	"calin/internal/proto"
)

// leftOpen is what a previous process left open in a session.
type leftOpen struct {
	sessionID string
	// lost is true for a session that was at work: its agent went with the process.
	lost bool
	// background is true for a session at rest with a subagent or a command left running.
	background bool
	requests   []store.OpenPermission
	questions  []store.OpenQuestion
	compaction *store.OpenCompaction
}

// recover settles the sessions a previous process left in the middle of their work: one that was
// queued, preparing, running or waiting lost its agent with that process, and a permission request
// left open has nobody waiting for its answer.
func (m *Manager) recover(ctx context.Context) error {
	open, err := m.store.OpenPermissions(ctx, nil)
	if err != nil {
		return err
	}
	asked, err := m.store.OpenQuestions(ctx, nil)
	if err != nil {
		return err
	}
	compactions, err := m.store.OpenCompactions(ctx)
	if err != nil {
		return err
	}
	sessions, err := m.store.Sessions(ctx)
	if err != nil {
		return err
	}
	requests := bySession(open, func(one store.OpenPermission) string { return one.SessionID })
	questions := bySession(asked, func(one store.OpenQuestion) string { return one.SessionID })
	for _, session := range sessions {
		if m.refuseImported(session.ID) != nil {
			continue
		}
		if err := m.rearmAfterRestart(ctx, &session); err != nil {
			slog.Warn("could not arm automatic resume", "session", session.ID, "err", err)
		}
		left := leftOpen{sessionID: session.ID, lost: lostByRestart(&session), requests: requests[session.ID]}
		// A question only outlives its agent with the session: one that is not lost keeps its question
		// for the user to answer.
		if left.lost {
			left.questions = questions[session.ID]
		}
		left.background = leavesBackgroundWork(&session)
		if compaction, found := compactions[session.ID]; found {
			left.compaction = &compaction
		}
		if !left.lost && !left.background && len(left.requests) == 0 && left.compaction == nil {
			continue
		}
		// One broken session must not keep the server from starting.
		if err := m.settleRestarted(ctx, &left); err != nil {
			slog.Error("could not recover the session", "session", session.ID, "err", err)
			continue
		}
		slog.Info("settled a session cut short by a restart", "session", session.ID)
	}
	return nil
}

// lostByRestart is false for a session that waits on a limit: nothing runs, no agent is lost, and
// the session goes on by itself or by the user's word.
func lostByRestart(session *proto.Session) bool {
	return atWork(session.Status) && !waitsOnLimit(session)
}

// leavesBackgroundWork is true for a session at rest that the index shows working: it has a
// subagent or a command left running, whose process dies with the server.
func leavesBackgroundWork(session *proto.Session) bool {
	return !lostByRestart(session) && session.Attention != nil &&
		(*session.Attention == proto.AttentionWorking || *session.Attention == proto.AttentionSilent)
}

func bySession[T any](items []T, sessionID func(T) string) map[string][]T {
	grouped := map[string][]T{}
	for _, item := range items {
		grouped[sessionID(item)] = append(grouped[sessionID(item)], item)
	}
	return grouped
}

// settleRestarted closes what a restart left open: the session's permission requests, and, when it
// was at work, its questions, its workflow run, its agents and the session itself.
func (m *Manager) settleRestarted(ctx context.Context, left *leftOpen) error {
	closing := func(body proto.EventBody, opened string, agentID *string) error {
		_, err := m.store.Append(ctx, left.sessionID, byAgent(agentID, body, &opened))
		return err
	}
	if err := m.settleCompaction(ctx, left, closing); err != nil {
		return err
	}
	for _, request := range left.requests {
		if err := closing(expired(request.RequestID), request.EventID, request.AgentID); err != nil {
			return err
		}
	}
	if !left.lost {
		// At rest, but background work may have been left running: it went with the agent's process, so
		// the task is not "working" for ever.
		if left.background {
			return m.failAgents(ctx, left.sessionID, true)
		}
		return nil
	}
	for _, question := range left.questions {
		if err := closing(unanswered(question.QuestionID), question.EventID, question.AgentID); err != nil {
			return err
		}
	}
	if err := m.cutWorkflowRun(ctx, left.sessionID); err != nil {
		return err
	}
	if err := m.failAgents(ctx, left.sessionID, false); err != nil {
		return err
	}
	ended := &proto.EventSessionStatus{Status: proto.SessionStatusFailed, Reason: new(restartReason)}
	failed, err := m.store.Append(ctx, left.sessionID, byCalin(ended, nil))
	if err != nil {
		return err
	}
	return m.reportRestart(ctx, left.sessionID, failed.ID)
}

func (m *Manager) settleCompaction(ctx context.Context, left *leftOpen, closing func(proto.EventBody, string, *string) error) error {
	request := left.compaction
	if request == nil {
		return nil
	}
	if !left.lost && request.AgentID != nil {
		detail, err := m.store.Session(ctx, left.sessionID)
		if err != nil {
			return err
		}
		for _, agent := range detail.Agents {
			if agent.ID != *request.AgentID || agent.Status != proto.AgentStatusRunning {
				continue
			}
			if err := closing(&proto.EventAgentStatus{Status: proto.AgentStatusIdle}, request.EventID, request.AgentID); err != nil {
				return err
			}
			break
		}
	}
	return closing(&proto.EventCompaction{Action: proto.CompactionActionFailed}, request.EventID, request.AgentID)
}

// cutWorkflowRun ends a run where the restart cut it: a run is not resumed, and its picture agrees
// with the session's.
func (m *Manager) cutWorkflowRun(ctx context.Context, sessionID string) error {
	run, err := m.store.WorkflowRun(ctx, sessionID)
	if err != nil || run == nil || run.Status != proto.WorkflowStatusRunning {
		return err
	}
	for _, node := range run.Nodes {
		if node.State != proto.NodeRunStateActive {
			continue
		}
		cut := &proto.EventWorkflowNode{
			NodeID:  node.ID,
			Phase:   proto.NodePhaseFinished,
			Outcome: new("stopped: " + restartReason),
		}
		if _, err := m.store.Append(ctx, sessionID, byCalin(cut, nil)); err != nil {
			return err
		}
	}
	finished := &proto.EventWorkflowFinished{Status: proto.WorkflowStatusFailed, Reason: new(restartReason)}
	_, err = m.store.Append(ctx, sessionID, byCalin(finished, nil))
	return err
}

// failAgents fails every agent of the session that had not ended, or only the subagents: a session
// at rest keeps its lead.
func (m *Manager) failAgents(ctx context.Context, sessionID string, subagentsOnly bool) error {
	detail, err := m.store.Session(ctx, sessionID)
	if err != nil {
		return err
	}
	for _, agent := range detail.Agents {
		if store.AgentEnded(agent.Status) || subagentsOnly && agent.Kind != proto.AgentKindSubagent {
			continue
		}
		failed := byAgent(&agent.ID, &proto.EventAgentStatus{Status: proto.AgentStatusFailed}, nil)
		if _, err := m.store.Append(ctx, sessionID, failed); err != nil {
			return err
		}
	}
	return nil
}

// reportRestart tells the agent that dispatched a child session the restart failed, as its report
// would have (the "Child sessions" semantics in `internal/proto/api.go`). Nobody runs to hand it
// over now: the parent's driver finds it in the log and hands it to its agent with the next input
// (unheardReports). Children are recovered before their parents (newest first), so the report
// precedes the parent's own closing events.
func (m *Manager) reportRestart(ctx context.Context, sessionID, failed string) error {
	setup, err := m.store.Setup(ctx, sessionID)
	if err != nil || setup.Dispatch == nil {
		return err
	}
	detail, err := m.store.Session(ctx, sessionID)
	if err != nil {
		return err
	}
	dispatch := setup.Dispatch
	from := dispatch.LeadAgentID
	if lead := leadOf(detail.Agents); lead != nil {
		from = lead.id
	}
	message := proto.AgentMessage{
		ID:            m.ids.Next(),
		Kind:          proto.MessageKindReport,
		FromSessionID: sessionID,
		FromAgentID:   &from,
		ToSessionID:   dispatch.ParentSessionID,
		ToAgentID:     &dispatch.AgentID,
		Body:          briefing.ChildFailedReport(restartReason, nil),
		InReplyTo:     &dispatch.MessageID,
		TS:            nowMS(),
	}
	sent, err := m.store.Append(ctx, sessionID, byAgent(&from, &proto.EventMessageSent{Message: message}, &failed))
	if err != nil {
		return err
	}
	if m.refuseImported(dispatch.ParentSessionID) != nil {
		return nil
	}
	_, err = m.store.Append(ctx, dispatch.ParentSessionID, byCalin(&proto.EventMessageReceived{Message: message}, &sent.ID))
	return err
}
