package store

import (
	"math"

	"calin/internal/core"
	"calin/internal/proto"
)

// indexEvent indexes one logged event and brings the projections up to date. Bytes offset to end
// of the log are the event's line. Call it inside a transaction.
func indexEvent(db *database, event *proto.Event, offset, end int64) error {
	key, tool := conversationKeys(event)
	err := db.exec(`INSERT INTO events (session_id, seq, id, agent_id, parent_id, kind, log_offset, ts, 
         label, conversation_key, tool_item_id, item_kind) 
         VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12)`,
		text(event.SessionID), integer(event.Seq), text(event.ID), optionalText(event.AgentID),
		optionalText(event.ParentID), text(eventKind(event.Body)), integer(offset), integer(event.TS),
		textOrNull(inputLabel(event.Body)), textOrNull(key), optionalText(tool),
		textOrNull(itemKind(event.Body)))
	if err != nil {
		return err
	}
	if err := project(db, event); err != nil {
		return err
	}
	return db.exec("UPDATE sessions SET head_seq = ?1, updated_at = ?2, log_len = ?3 WHERE id = ?4",
		integer(event.Seq), integer(event.TS), integer(end), text(event.SessionID))
}

func textOrNull(s string) value {
	if s == "" {
		return nil
	}
	return text(s)
}

func project(db *database, event *proto.Event) error {
	session := text(event.SessionID)
	switch body := event.Body.(type) {
	case *proto.EventSessionStatus:
		return indexSessionStatus(db, event, body)
	case *proto.EventAgentSpawned:
		return indexAgentSpawned(db, event, &body.Agent)
	case *proto.EventAgentSession:
		return indexAgentSession(db, event, body)
	case *proto.EventRepoAttached:
		return indexRepoAttached(db, event, &body.Repo)
	case *proto.EventPermissionRequested:
		return indexPermissionRequested(db, event, &body.Request)
	case *proto.EventPermissionResolved:
		return indexPermissionResolved(db, event, body)
	case *proto.EventAgentStatus:
		return indexAgentStatus(db, event, body.Status)
	case *proto.EventUsage:
		return indexUsage(db, event, body)
	case *proto.EventPullRequestOpened:
		return indexPullRequest(db, event, &body.PullRequest)
	case *proto.EventPullRequestUpdated:
		return indexPullRequest(db, event, &body.PullRequest)
	case *proto.EventWorkLinked:
		return indexLinked(db, event, &body.Link)
	case *proto.EventWorkUnlinked:
		return indexUnlinked(db, event, &body.Item)
	case *proto.EventItemStarted:
		return indexItemStarted(db, event, &body.Item)
	case *proto.EventItemCompleted:
		return indexItemCompleted(db, event, &body.Item)
	case *proto.EventMessageSent:
		return indexMessage(db, event, &body.Message, true)
	case *proto.EventMessageReceived:
		return indexMessage(db, event, &body.Message, false)
	case *proto.EventQuestionAsked:
		return db.exec(`INSERT OR REPLACE INTO questions (session_id, question_id, 
             agent_id, event_id, answered) VALUES (?1, ?2, ?3, ?4, 0)`,
			session, text(body.Question.ID), optionalText(event.AgentID), text(event.ID))
	case *proto.EventQuestionAnswered:
		return db.exec("UPDATE questions SET answered = 1 WHERE session_id = ?1 AND question_id = ?2",
			session, text(body.QuestionID))
	case *proto.EventFileChanged:
		return db.exec(`INSERT OR REPLACE INTO file_changes (session_id, seq, agent_id, 
             session_repo_id, path, ts) VALUES (?1, ?2, ?3, ?4, ?5, ?6)`,
			session, integer(event.Seq), optionalText(event.AgentID), optionalText(body.SessionRepoID),
			text(body.Path), integer(event.TS))
	case *proto.EventWorkflowStarted:
		return indexWorkflowStarted(db, event, body)
	case *proto.EventWorkflowNode:
		return indexWorkflowNode(db, event, body)
	case *proto.EventWorkflowFinished:
		return indexWorkflowFinished(db, event, body)
	case *proto.EventSessionArchived:
		return db.exec("UPDATE sessions SET archived = ?1 WHERE id = ?2", boolean(body.Archived), session)
	case *proto.EventModelChanged:
		return db.exec("UPDATE sessions SET selected_model = ?1 WHERE id = ?2",
			optionalText(body.Model), session)
	case *proto.EventEffortChanged:
		return indexEffortChanged(db, event, body.Effort)
	case *proto.EventAutoResumeChanged:
		return db.exec("UPDATE sessions SET auto_resume = ?1 WHERE id = ?2", boolean(body.Enabled), session)
	case *proto.EventAdvisorChanged:
		return db.exec("UPDATE sessions SET advisor = ?1 WHERE id = ?2", boolean(body.Enabled), session)
	case *proto.EventStepsSet:
		return indexStepsSet(db, event, body.Steps)
	case *proto.EventTodoChanged:
		return indexTodoChanged(db, event, body)
	case *proto.EventSessionRenamed:
		return db.exec("UPDATE sessions SET title = ?1 WHERE id = ?2", text(body.Title), session)
	case *proto.EventSessionPinned:
		return db.exec("UPDATE sessions SET pinned = ?1 WHERE id = ?2", boolean(body.Pinned), session)
	case *proto.EventContextUsage:
		return observeUsage(db, event, "context", &body.UsedTokens, nil)
	case *proto.EventCompaction:
		return observeUsage(db, event, string(body.Action), nil, nil)
	case *proto.EventToolOutputMeasured:
		return indexToolOutput(db, event, body)
	case *proto.EventUserMessage, *proto.EventIdleReturn, *proto.EventInputQueued,
		*proto.EventInputHanded, *proto.EventInputWithdrawn, *proto.EventItemDelta,
		*proto.EventPlanUpdated, *proto.EventLimits, *proto.EventAutoResumeArmed,
		*proto.EventAttachmentsDeleted, *proto.EventWorktreeRemoved, *proto.EventWorktreeRestored,
		*proto.EventBranchDeleted, *proto.EventBuildFoldersFreed, *proto.EventRepoCommandsProposed,
		*proto.EventError, *proto.EventIgnored:
	}
	return nil
}

func indexSessionStatus(db *database, event *proto.Event, body *proto.EventSessionStatus) error {
	session, status := text(event.SessionID), text(body.Status)
	if err := db.exec("UPDATE sessions SET status = ?1 WHERE id = ?2", status, session); err != nil {
		return err
	}
	err := db.exec(`INSERT OR REPLACE INTO session_states (session_id, seq, ts, status) 
         VALUES (?1, ?2, ?3, ?4)`, session, integer(event.Seq), integer(event.TS), status)
	if err != nil {
		return err
	}
	var reason value
	waiting := body.Status == proto.SessionStatusWaiting
	if waiting {
		reason = optionalText(body.Reason)
	}
	if err := db.exec("UPDATE sessions SET wait_reason = ?1 WHERE id = ?2", reason, session); err != nil {
		return err
	}
	// Whatever the session moved to, it is no longer the waiting it was in.
	err = db.exec(`UPDATE spans SET end_ts = ?1 
         WHERE session_id = ?2 AND kind = 'waiting' AND end_ts IS NULL`, integer(event.TS), session)
	if err != nil || !waiting {
		return err
	}
	lead, err := leadAgent(db, event.SessionID)
	if err != nil || lead == nil {
		return err
	}
	return openSpan(db, event, "wait", *lead, "waiting", waitingTitle(body.Reason), event.TS)
}

func waitingTitle(reason *string) string {
	if reason != nil {
		switch *reason {
		case WaitingForPermission:
			return "Waiting for permission"
		case WaitingForAnswer:
			return "Waiting for an answer"
		case WaitingAtGate:
			return "Waiting at a gate"
		}
	}
	return "Waiting"
}

func indexAgentSpawned(db *database, event *proto.Event, agent *proto.Agent) error {
	label, err := subagentLabel(db, event, agent)
	if err != nil {
		return err
	}
	err = db.exec(`INSERT OR REPLACE INTO agents (id, session_id, parent_agent_id, kind, role, 
         runner, model, status, cost_usd, tokens_in, tokens_out, spawned_seq, 
         native_session_id, spawned_ts, label, effort, team_role) 
         VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, ?14, ?15, ?16, ?17)`,
		text(agent.ID), text(event.SessionID), optionalText(agent.ParentAgentID), text(agent.Kind),
		text(agent.Role), text(agent.Runner), optionalText(agent.Model), text(agent.Status),
		double(agent.CostUSD), integer(agent.TokensIn), integer(agent.TokensOut), integer(event.Seq),
		optionalText(agent.NativeSessionID), integer(event.TS), optionalText(label),
		optionalText(agent.Effort), optionalText(agent.TeamRole))
	if err != nil {
		return err
	}
	if err := recordAgentStatus(db, event, agent.ID, agent.Status); err != nil {
		return err
	}
	if isLead(agent) {
		// A new lead takes the session over: the list shows what runs it.
		err := db.exec("UPDATE sessions SET runner = ?1, model = ?2 WHERE id = ?3",
			text(agent.Runner), optionalText(agent.Model), text(event.SessionID))
		if err != nil {
			return err
		}
	}
	if AgentEnded(agent.Status) {
		return nil
	}
	if agent.Kind == proto.AgentKindProcess {
		return openCausedTurn(db, event, agent.ID)
	}
	title := agent.Role
	if label != nil {
		title = *label
	}
	return openTurn(db, event, agent.ID, title, event.TS)
}

// subagentLabel describes a subagent by the tool call that started it.
func subagentLabel(db *database, event *proto.Event, agent *proto.Agent) (*string, error) {
	if agent.Kind != proto.AgentKindSubagent || event.ParentID == nil {
		return nil, nil
	}
	return db.queryText("SELECT title FROM spans WHERE session_id = ?1 AND id = ?2",
		text(event.SessionID), text("tool:"+*event.ParentID))
}

func isLead(agent *proto.Agent) bool {
	return agent.Kind == proto.AgentKindProcess && agent.Role == "lead" && agent.ParentAgentID == nil
}

func AgentEnded(status proto.AgentStatus) bool {
	return status == proto.AgentStatusDone || status == proto.AgentStatusFailed ||
		status == proto.AgentStatusStopped
}

func indexAgentSession(db *database, event *proto.Event, body *proto.EventAgentSession) error {
	if event.AgentID == nil {
		return nil
	}
	model, agent, session := optionalText(body.Model), text(*event.AgentID), text(event.SessionID)
	// A report without a model keeps the one already known.
	err := db.exec(`UPDATE agents SET native_session_id = ?1, model = COALESCE(?2, model) 
         WHERE id = ?3 AND session_id = ?4`, text(body.NativeSessionID), model, agent, session)
	if err != nil {
		return err
	}
	return db.exec(`UPDATE sessions SET model = COALESCE(?1, model) WHERE id = ?2 AND EXISTS 
         (SELECT 1 FROM agents WHERE id = ?3 AND session_id = ?2 AND kind = 'process' 
          AND role = 'lead' AND parent_agent_id IS NULL)`, model, session, agent)
}

func indexRepoAttached(db *database, event *proto.Event, repo *proto.SessionRepo) error {
	session, repoID, id := text(event.SessionID), text(repo.RepoID), text(repo.ID)
	// A repo attached again, from `read` to `write`, replaces its read row and keeps its place in
	// the repo set.
	err := db.exec(`INSERT OR REPLACE INTO session_repos (id, session_id, repo_id, name, mode, 
         path, branch, base_ref, is_primary, attached_seq, attached_ts) 
         VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, 
         COALESCE((SELECT attached_seq FROM session_repos 
                   WHERE session_id = ?2 AND repo_id = ?3 AND id != ?1), ?10), 
         COALESCE((SELECT attached_ts FROM session_repos 
                   WHERE session_id = ?2 AND repo_id = ?3 AND id != ?1), ?11))`,
		id, session, repoID, text(repo.Name), text(repo.Mode), text(repo.Path), optionalText(repo.Branch),
		optionalText(repo.BaseRef), boolean(repo.Primary), integer(event.Seq), integer(event.TS))
	if err != nil {
		return err
	}
	err = db.exec("DELETE FROM session_repos WHERE session_id = ?1 AND repo_id = ?2 AND id != ?3",
		session, repoID, id)
	if err != nil {
		return err
	}
	// The session's branch is the one of the first repo that has one.
	return db.exec("UPDATE sessions SET branch = ?1 WHERE id = ?2 AND branch IS NULL",
		optionalText(repo.Branch), session)
}

func indexPermissionRequested(db *database, event *proto.Event, request *proto.PermissionRequest) error {
	session, id := text(event.SessionID), text(request.ID)
	err := db.exec(`INSERT OR REPLACE INTO permissions (session_id, request_id, 
         agent_id, event_id, resolved) VALUES (?1, ?2, ?3, ?4, 0)`,
		session, id, optionalText(event.AgentID), text(event.ID))
	if err != nil {
		return err
	}
	return db.exec("UPDATE permissions SET tool_name = ?1 WHERE session_id = ?2 AND request_id = ?3",
		text(request.ToolName), session, id)
}

func indexPermissionResolved(db *database, event *proto.Event, body *proto.EventPermissionResolved) error {
	session, id := text(event.SessionID), text(body.RequestID)
	err := db.exec("UPDATE permissions SET resolved = 1 WHERE session_id = ?1 AND request_id = ?2", session, id)
	if err != nil {
		return err
	}
	return db.exec("UPDATE permissions SET decision = ?1 WHERE session_id = ?2 AND request_id = ?3",
		text(body.Decision), session, id)
}

func indexAgentStatus(db *database, event *proto.Event, status proto.AgentStatus) error {
	if event.AgentID == nil {
		return nil
	}
	err := db.exec("UPDATE agents SET status = ?1 WHERE id = ?2 AND session_id = ?3",
		text(status), text(*event.AgentID), text(event.SessionID))
	if err != nil {
		return err
	}
	if err := recordAgentStatus(db, event, *event.AgentID, status); err != nil {
		return err
	}
	switch status {
	case proto.AgentStatusRunning:
		return openCausedTurn(db, event, *event.AgentID)
	case proto.AgentStatusStarting:
		return nil
	case proto.AgentStatusIdle, proto.AgentStatusDone,
		proto.AgentStatusFailed, proto.AgentStatusStopped:
	}
	return closeTurn(db, event, *event.AgentID)
}

func indexEffortChanged(db *database, event *proto.Event, effort *proto.Effort) error {
	err := db.exec("UPDATE sessions SET effort = ?1 WHERE id = ?2", optionalText(effort), text(event.SessionID))
	if err != nil {
		return err
	}
	return db.exec("UPDATE agents SET effort = ?1 WHERE id = ?2 AND session_id = ?3",
		optionalText(effort), optionalText(event.AgentID), text(event.SessionID))
}

func indexToolOutput(db *database, event *proto.Event, body *proto.EventToolOutputMeasured) error {
	var original *uint64
	if bound := body.Bound; bound != nil && bound.Kind == proto.OutputBoundKindSaved &&
		bound.Unit == proto.SizeUnitBytes {
		original = &bound.Full
	}
	kind := "tool_output"
	if body.ReadsBack != nil {
		kind = "tool_readback"
	}
	return observeUsage(db, event, kind, original, &body.ModelBytes)
}

func observeUsage(db *database, event *proto.Event, kind string, first, second *uint64) error {
	return db.exec(`INSERT OR REPLACE INTO usage_observations (session_id, seq, ts, agent_id, kind, value, secondary) 
         VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7)`,
		text(event.SessionID), integer(event.Seq), integer(event.TS), optionalText(event.AgentID), text(kind),
		inRange(first), inRange(second))
}

// inRange is NULL for a count that SQLite cannot hold.
func inRange(n *uint64) value {
	if n == nil || *n > math.MaxInt64 {
		return nil
	}
	return integer(*n)
}

func indexPullRequest(db *database, event *proto.Event, pull *proto.PullRequest) error {
	err := db.exec(`INSERT OR REPLACE INTO pull_requests (session_repo_id, session_id, number, 
         url, title, state, checks, review, updated_at) 
         VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9)`,
		text(pull.SessionRepoID), text(event.SessionID), integer(pull.Number), text(pull.URL),
		text(pull.Title), text(pull.State), text(pull.Checks), text(pull.Review), integer(pull.UpdatedAt))
	if err != nil {
		return err
	}
	return indexOpened(db, event, pull)
}

func noteOutput(db *database, event *proto.Event) error {
	return db.exec("UPDATE agents SET last_output_ts = ?1 WHERE id = ?2 AND session_id = ?3",
		integer(event.TS), optionalText(event.AgentID), text(event.SessionID))
}

// indexItemStarted opens a span for a tool call in the lane of the agent that made it. The
// orchestrator's own (a setup command) has no lane.
func indexItemStarted(db *database, event *proto.Event, item *proto.Item) error {
	if err := noteOutput(db, event); err != nil {
		return err
	}
	tool, ok := item.Content.(*proto.ContentTool)
	if !ok || event.AgentID == nil {
		return nil
	}
	if err := openSpan(db, event, "tool", *event.AgentID, "tool", tool.Title, event.TS); err != nil {
		return err
	}
	return db.exec(`UPDATE spans SET tool_kind = ?1, status = ?2, item_id = ?3 
         WHERE session_id = ?4 AND id = ?5`,
		text(tool.ToolKind), text(item.Status), text(item.ID), text(event.SessionID), text("tool:"+event.ID))
}

func indexItemCompleted(db *database, event *proto.Event, item *proto.Item) error {
	if err := noteOutput(db, event); err != nil {
		return err
	}
	tool, ok := item.Content.(*proto.ContentTool)
	if !ok {
		return nil
	}
	return db.exec(`UPDATE spans SET end_ts = ?1, status = ?2, title = ?3 
         WHERE session_id = ?4 AND item_id = ?5 AND end_ts IS NULL`,
		integer(event.TS), text(item.Status), text(tool.Title), text(event.SessionID), text(item.ID))
}

func indexWorkflowStarted(db *database, event *proto.Event, body *proto.EventWorkflowStarted) error {
	session := text(event.SessionID)
	// A session runs one workflow; a second start would replace it whole.
	for _, table := range []string{"workflow_nodes", "workflow_edges"} {
		if err := db.exec("DELETE FROM "+table+" WHERE session_id = ?1", session); err != nil {
			return err
		}
	}
	graph, err := proto.Marshal(&body.Graph)
	if err != nil {
		return core.EncodingFailure(err)
	}
	err = db.exec(`INSERT OR REPLACE INTO workflow_runs (session_id, workflow_id, name, graph, 
         budget_usd, status, reason) VALUES (?1, ?2, ?3, ?4, ?5, ?6, NULL)`,
		session, text(body.WorkflowID), text(body.Name), text(graph), optional(body.BudgetUSD, double),
		text(proto.WorkflowStatusRunning))
	if err != nil {
		return err
	}
	for position := range body.Graph.Nodes {
		node := &body.Graph.Nodes[position]
		err := db.exec(`INSERT INTO workflow_nodes (session_id, position, node_id, is_loop, max, 
             state, runs) VALUES (?1, ?2, ?3, ?4, ?5, ?6, 0)`,
			session, integer(position), text(node.ID), boolean(node.Kind == "loop"),
			optional(core.LoopMax(node), integer[uint32]), text(proto.NodeRunStateIdle))
		if err != nil {
			return err
		}
	}
	return nil
}

func indexWorkflowNode(db *database, event *proto.Event, body *proto.EventWorkflowNode) error {
	session, node := text(event.SessionID), text(body.NodeID)
	if body.Phase == proto.NodePhaseStarted {
		return db.exec(`UPDATE workflow_nodes SET state = ?1, runs = runs + 1 
             WHERE session_id = ?2 AND node_id = ?3`, text(proto.NodeRunStateActive), session, node)
	}
	// A node cut short finishes without a port and keeps its last one.
	err := db.exec(`UPDATE workflow_nodes SET state = ?1, last_port = COALESCE(?2, last_port), 
         outcome = ?3 WHERE session_id = ?4 AND node_id = ?5`,
		text(proto.NodeRunStateFinished), optionalText(body.Port), optionalText(body.Outcome), session, node)
	if err != nil {
		return err
	}
	edge, err := wiredEdge(db, event.SessionID, body)
	if err != nil || edge == nil {
		return err
	}
	return db.exec(`INSERT OR REPLACE INTO workflow_edges (session_id, seq, from_node, port, 
         to_node) VALUES (?1, ?2, ?3, ?4, ?5)`,
		session, integer(event.Seq), text(edge.From), text(edge.Port), text(edge.To))
}

// wiredEdge is the edge of the run's graph the node finished through, if one is there.
func wiredEdge(db *database, sessionID string, node *proto.EventWorkflowNode) (*proto.WorkflowEdge, error) {
	if node.Port == nil {
		return nil, nil
	}
	json, err := db.queryText("SELECT graph FROM workflow_runs WHERE session_id = ?1", text(sessionID))
	if err != nil || json == nil {
		return nil, err
	}
	graph, err := proto.Unmarshal[proto.WorkflowGraph]([]byte(*json))
	if err != nil {
		return nil, core.EncodingFailure(err)
	}
	for i := range graph.Edges {
		if edge := &graph.Edges[i]; edge.From == node.NodeID && edge.Port == *node.Port {
			return edge, nil
		}
	}
	return nil, nil
}

func indexWorkflowFinished(db *database, event *proto.Event, body *proto.EventWorkflowFinished) error {
	session := text(event.SessionID)
	err := db.exec("UPDATE workflow_runs SET status = ?1, reason = ?2 WHERE session_id = ?3",
		text(body.Status), optionalText(body.Reason), session)
	if err != nil {
		return err
	}
	// Nothing is at work in a run that is over.
	return db.exec("UPDATE workflow_nodes SET state = ?1 WHERE session_id = ?2 AND state = ?3",
		text(proto.NodeRunStateFinished), session, text(proto.NodeRunStateActive))
}

type counters struct {
	cost    float64
	in, out uint64
}

func countersAt(r *row) counters {
	return counters{r.double(0), uint64(max(r.integer(1), 0)), uint64(max(r.integer(2), 0))}
}

func (now counters) resetSince(before counters) bool {
	// Cost is a float the CLI rounds; a hair below is not a restart.
	const costEpsilon = 1e-9
	return now.cost < before.cost-costEpsilon || now.in < before.in || now.out < before.out
}

func (now counters) since(before counters) counters {
	if now.resetSince(before) {
		return counters{max(now.cost, 0), now.in, now.out}
	}
	return counters{max(now.cost-before.cost, 0), now.in - before.in, now.out - before.out}
}

// lastReport is what the agent's newest usage event before seq said.
func lastReport(db *database, session, agent, seq value) (said counters, cacheRead, cacheWrite *uint64, err error) {
	_, err = db.queryOne(`SELECT reported_cost, reported_in, reported_out, reported_read, reported_write 
         FROM usage WHERE session_id = ?1 AND agent_id = ?2 AND seq < ?3 ORDER BY seq DESC LIMIT 1`,
		func(r *row) {
			said = countersAt(r)
			cacheRead, cacheWrite = r.optionalUnsigned(3), r.optionalUnsigned(4)
		}, session, agent, seq)
	return said, cacheRead, cacheWrite, err
}

// TokenTotals are token counts as `usage` events carry them; the cache counts are nil when the
// runner did not say.
type TokenTotals struct {
	Input, Output         uint64
	CacheRead, CacheWrite *uint64
}

func reportedTokens(db *database, sessionID, agentID string) (TokenTotals, error) {
	said, read, written, err := lastReport(db, text(sessionID), text(agentID), integer(int64(math.MaxInt64)))
	return TokenTotals{said.in, said.out, read, written}, err
}

func indexUsage(db *database, event *proto.Event, body *proto.EventUsage) error {
	if event.AgentID == nil {
		return nil
	}
	session, agent := text(event.SessionID), text(*event.AgentID)
	totals, runner, model, err := totalsBefore(db, session, agent)
	if err != nil {
		return err
	}
	before, readBefore, writtenBefore, err := lastReport(db, session, agent, integer(event.Seq))
	if err != nil {
		return err
	}
	now := counters{body.CostUSD, body.TokensIn, body.TokensOut}
	reset, added := now.resetSince(before), now.since(before)
	cacheAdded := func(reported, prior *uint64) value {
		if reset || before.in == 0 {
			prior = new(uint64)
		}
		if reported == nil || prior == nil || *reported < *prior || *reported-*prior > added.in {
			return nil
		}
		return integer(*reported - *prior)
	}
	err = db.exec(`INSERT OR REPLACE INTO usage (session_id, seq, agent_id, ts, runner, model, cost_usd, 
         tokens_in, tokens_out, reported_cost, reported_in, reported_out, reported_read, 
         reported_write, cache_read, cache_write, counter_reset) 
         VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, ?14, ?15, ?16, ?17)`,
		session, integer(event.Seq), agent, integer(event.TS), text(runner), optionalText(model),
		double(added.cost), integer(added.in), integer(added.out), double(now.cost), integer(now.in),
		integer(now.out), optional(body.CacheRead, integer[uint64]), optional(body.CacheWrite, integer[uint64]),
		cacheAdded(body.CacheRead, readBefore), cacheAdded(body.CacheWrite, writtenBefore), boolean(reset))
	if err != nil {
		return err
	}
	totals = counters{totals.cost + added.cost, totals.in + added.in, totals.out + added.out}
	cost, in, out := double(totals.cost), integer(totals.in), integer(totals.out)
	err = db.exec(`UPDATE agents SET cost_usd = ?1, tokens_in = ?2, tokens_out = ?3 
         WHERE id = ?4 AND session_id = ?5`, cost, in, out, agent, session)
	if err != nil {
		return err
	}
	return recordAgentState(db, event, agent, nil, cost, in, out)
}

// totalsBefore is an agent's totals before an event, with the runner and the model it has. An
// agent the log never announced has what it last reported, on the session's runner.
func totalsBefore(db *database, session, agent value) (totals counters, runner string, model *string, err error) {
	known, err := db.queryOne(`SELECT cost_usd, tokens_in, tokens_out, runner, model FROM agents 
             WHERE id = ?1 AND session_id = ?2`, func(r *row) {
		totals, runner, model = countersAt(r), r.text(3), r.optionalText(4)
	}, agent, session)
	if err != nil || known {
		return totals, runner, model, err
	}
	_, err = db.queryOne(`SELECT cost_usd, tokens_in, tokens_out FROM agent_states 
             WHERE session_id = ?1 AND agent_id = ?2 AND cost_usd IS NOT NULL 
             ORDER BY seq DESC LIMIT 1`, func(r *row) { totals = countersAt(r) }, session, agent)
	if err != nil {
		return totals, "", nil, err
	}
	_, err = db.queryOne("SELECT runner FROM sessions WHERE id = ?1", func(r *row) { runner = r.text(0) }, session)
	return totals, runner, nil, err
}

// recordAgentStatus and recordAgentState keep every change of an agent's status or totals, so
// that the graph can say what they were at any moment.
func recordAgentStatus(db *database, event *proto.Event, agentID string, status proto.AgentStatus) error {
	return recordAgentState(db, event, text(agentID), text(status), nil, nil, nil)
}

func recordAgentState(db *database, event *proto.Event, agent, status, cost, in, out value) error {
	return db.exec(`INSERT OR REPLACE INTO agent_states (session_id, seq, agent_id, ts, status, cost_usd, 
         tokens_in, tokens_out) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8)`,
		text(event.SessionID), integer(event.Seq), agent, integer(event.TS), status, cost, in, out)
}

// inputLabel is the first line of an event that can start a turn; empty for any other.
func inputLabel(body proto.EventBody) string {
	if sent, ok := body.(*proto.EventUserMessage); ok {
		return core.Excerpt(sent.Text)
	}
	if received, ok := body.(*proto.EventMessageReceived); ok {
		return core.Excerpt(received.Message.Body)
	}
	if answered, ok := body.(*proto.EventQuestionAnswered); ok {
		return core.Excerpt(answered.Answer)
	}
	// A workflow's agent node starts a turn on its prompt, whose first line is what the node says
	// it started with.
	node, ok := body.(*proto.EventWorkflowNode)
	if ok && node.Phase == proto.NodePhaseStarted && node.Outcome != nil {
		return core.Excerpt(*node.Outcome)
	}
	return ""
}

func leadAgent(db *database, sessionID string) (*string, error) {
	return db.queryText(`SELECT id FROM agents WHERE session_id = ?1 AND kind = 'process' 
         ORDER BY spawned_seq, id LIMIT 1`, text(sessionID))
}

func openSpan(db *database, event *proto.Event, prefix, agentID, kind, title string, startTS int64) error {
	return db.exec(`INSERT OR REPLACE INTO spans (session_id, id, agent_id, kind, title, start_ts, seq) 
         VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7)`,
		text(event.SessionID), text(prefix+":"+event.ID), text(agentID), text(kind), text(title),
		integer(startTS), integer(event.Seq))
}

// openTurn opens a turn at startTS, or where the agent's previous turn ended when that is later:
// the input of a turn may have waited for it.
func openTurn(db *database, event *proto.Event, agentID, title string, startTS int64) error {
	// A turn the log never closed ends where the next one begins.
	if err := closeTurn(db, event, agentID); err != nil {
		return err
	}
	_, err := db.queryOne(`SELECT MAX(end_ts) FROM spans 
             WHERE session_id = ?1 AND id >= 'turn:' AND id < 'turn;' AND agent_id = ?2`, func(r *row) {
		if end := r.optionalInteger(0); end != nil {
			startTS = max(startTS, *end)
		}
	}, text(event.SessionID), text(agentID))
	if err != nil {
		return err
	}
	return openSpan(db, event, "turn", agentID, "turn", title, min(startTS, event.TS))
}

// openCausedTurn opens the turn this event starts for a process agent: from the input that caused
// it (the event's parent), titled with that input's first line.
func openCausedTurn(db *database, event *proto.Event, agentID string) error {
	startTS, title := event.TS, "Turn"
	if event.ParentID != nil {
		_, err := db.queryOne("SELECT ts, label FROM events WHERE id = ?1 AND session_id = ?2", func(r *row) {
			startTS = r.integer(0)
			if label := r.optionalText(1); label != nil {
				title = *label
			}
		}, text(*event.ParentID), text(event.SessionID))
		if err != nil {
			return err
		}
	}
	return openTurn(db, event, agentID, title, startTS)
}

// closeTurn ends the agent's turn, and the tool calls it never completed with it.
func closeTurn(db *database, event *proto.Event, agentID string) error {
	ts, session, agent := integer(event.TS), text(event.SessionID), text(agentID)
	err := db.exec(`UPDATE spans SET end_ts = ?1 
         WHERE session_id = ?2 AND kind = 'turn' AND agent_id = ?3 AND end_ts IS NULL`, ts, session, agent)
	if err != nil {
		return err
	}
	return db.exec(`UPDATE spans SET end_ts = ?1, 
         status = CASE status WHEN 'running' THEN 'failed' ELSE status END 
         WHERE session_id = ?2 AND kind = 'tool' AND agent_id = ?3 AND end_ts IS NULL`, ts, session, agent)
}

func indexMessage(db *database, event *proto.Event, message *proto.AgentMessage, sent bool) error {
	return db.exec(`INSERT OR REPLACE INTO messages (session_id, seq, id, sent, kind, from_session_id, 
         from_agent_id, to_session_id, to_agent_id, label, ts, event_id) 
         VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12)`,
		text(event.SessionID), integer(event.Seq), text(message.ID), boolean(sent), text(message.Kind),
		text(message.FromSessionID), optionalText(message.FromAgentID), text(message.ToSessionID),
		optionalText(message.ToAgentID), text(core.Excerpt(message.Body)), integer(event.TS), text(event.ID))
}

// eventKind is the event's `type` tag, as it appears on the wire.
func eventKind(body proto.EventBody) string {
	switch body.(type) {
	case *proto.EventSessionStatus:
		return "session_status"
	case *proto.EventUserMessage:
		return "user_message"
	case *proto.EventInputQueued:
		return "input_queued"
	case *proto.EventInputHanded:
		return "input_handed"
	case *proto.EventInputWithdrawn:
		return "input_withdrawn"
	case *proto.EventAgentSpawned:
		return "agent_spawned"
	case *proto.EventAgentStatus:
		return "agent_status"
	case *proto.EventAgentSession:
		return "agent_session"
	case *proto.EventItemStarted:
		return "item_started"
	case *proto.EventItemDelta:
		return "item_delta"
	case *proto.EventItemCompleted:
		return "item_completed"
	case *proto.EventPlanUpdated:
		return "plan_updated"
	case *proto.EventUsage:
		return "usage"
	case *proto.EventContextUsage:
		return "context_usage"
	case *proto.EventCompaction:
		return "compaction"
	case *proto.EventIdleReturn:
		return "idle_return"
	case *proto.EventToolOutputMeasured:
		return "tool_output_measured"
	case *proto.EventRepoAttached:
		return "repo_attached"
	case *proto.EventPermissionRequested:
		return "permission_requested"
	case *proto.EventPermissionResolved:
		return "permission_resolved"
	case *proto.EventFileChanged:
		return "file_changed"
	case *proto.EventPullRequestOpened:
		return "pull_request_opened"
	case *proto.EventPullRequestUpdated:
		return "pull_request_updated"
	case *proto.EventWorkLinked:
		return "work_linked"
	case *proto.EventWorkUnlinked:
		return "work_unlinked"
	case *proto.EventMessageSent:
		return "message_sent"
	case *proto.EventMessageReceived:
		return "message_received"
	case *proto.EventQuestionAsked:
		return "question_asked"
	case *proto.EventQuestionAnswered:
		return "question_answered"
	case *proto.EventWorkflowStarted:
		return "workflow_started"
	case *proto.EventWorkflowNode:
		return "workflow_node"
	case *proto.EventWorkflowFinished:
		return "workflow_finished"
	case *proto.EventLimits:
		return "limits"
	case *proto.EventSessionArchived:
		return "session_archived"
	case *proto.EventSessionPinned:
		return "session_pinned"
	case *proto.EventSessionRenamed:
		return "session_renamed"
	case *proto.EventStepsSet:
		return "steps_set"
	case *proto.EventTodoChanged:
		return "todo_changed"
	case *proto.EventModelChanged:
		return "model_changed"
	case *proto.EventEffortChanged:
		return "effort_changed"
	case *proto.EventAutoResumeChanged:
		return "auto_resume_changed"
	case *proto.EventAdvisorChanged:
		return "advisor_changed"
	case *proto.EventAutoResumeArmed:
		return "auto_resume_armed"
	case *proto.EventIgnored:
		return "ignored"
	case *proto.EventAttachmentsDeleted:
		return "attachments_deleted"
	case *proto.EventWorktreeRemoved:
		return "worktree_removed"
	case *proto.EventWorktreeRestored:
		return "worktree_restored"
	case *proto.EventBranchDeleted:
		return "branch_deleted"
	case *proto.EventBuildFoldersFreed:
		return "build_folders_freed"
	case *proto.EventRepoCommandsProposed:
		return "repo_commands_proposed"
	case *proto.EventError:
		return "error"
	}
	return ""
}
