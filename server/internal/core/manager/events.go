package manager

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"

	"calin/internal/agents"
	"calin/internal/core/store"
	"calin/internal/core/workspace"
	"calin/internal/proto"
)

// nowMS is when something is said, by the same clock as the events of the log.
func nowMS() int64 { return time.Now().UnixMilli() }

// byCalin is an event of the user or the orchestrator, caused by parent.
func byCalin(body proto.EventBody, parent *string) store.EventDraft {
	return store.EventDraft{Body: body, ParentID: parent}
}

// byAgent is an event of that agent, when there is one.
func byAgent(agentID *string, body proto.EventBody, parent *string) store.EventDraft {
	return store.EventDraft{Body: body, ParentID: parent, AgentID: agentID}
}

// byLead is an event of the lead agent, when there is one.
func (d *driver) byLead(body proto.EventBody, parent *string) store.EventDraft {
	return byAgent(d.leadID(), body, parent)
}

func (d *driver) leadID() *string {
	if d.lead == nil {
		return nil
	}
	return new(d.lead.id)
}

// asker is the subagent the runner calls by that key, or the lead when it names none or one that is
// not open.
func (d *driver) asker(subagent *string) *string {
	if subagent != nil {
		if agentID, open := d.agent.subagents[*subagent]; open {
			return &agentID
		}
	}
	return d.leadID()
}

// record appends what the orchestrator itself says, caused by the input the current turn answers.
func (d *driver) record(body proto.EventBody) error {
	_, err := d.append(byCalin(body, d.turn.cause))
	return err
}

func (d *driver) setStatus(status proto.SessionStatus, reason *string) error {
	move := &proto.EventSessionStatus{Status: status, Reason: reason}
	if d.status == proto.SessionStatusDone || status == proto.SessionStatusDone {
		return d.moveDone(move, false, d.turn.cause)
	}
	return d.record(move)
}

// recordError says why the agent cannot go on, as the lead when there is one.
func (d *driver) recordError(message string) error {
	_, err := d.append(d.byLead(&proto.EventError{Message: message}, d.turn.cause))
	return err
}

// say writes a line of the orchestrator's own in the transcript.
func (d *driver) say(text string) error {
	item := proto.Item{
		ID:      "calin-" + d.m.ids.Next(),
		Status:  proto.ItemStatusCompleted,
		Content: &proto.ContentText{Text: text},
	}
	_, err := d.append(byCalin(&proto.EventItemCompleted{Item: item}, nil))
	return err
}

// append writes to the session's log and keeps the driver's view of the session in step with what
// it just wrote.
func (d *driver) append(draft store.EventDraft) (*proto.Event, error) {
	event, err := d.m.store.Append(d.ctx, d.id, draft)
	if err != nil {
		return nil, err
	}
	if d.lead != nil {
		d.lead.idleReadings.observe(event, d.lead.id, d.headSeq)
	}
	d.headSeq = event.Seq
	switch body := event.Body.(type) {
	case *proto.EventSessionStatus:
		d.statusRecorded(body.Status)
	case *proto.EventAgentStatus:
		if d.isLeads(event) {
			d.lead.status = body.Status
		}
	case *proto.EventAgentSession:
		if d.isLeads(event) {
			d.lead.nativeSessionID = &body.NativeSessionID
			if body.Model != nil {
				d.lead.model = body.Model
			}
		}
	case *proto.EventRepoAttached:
		d.repoAttached(body.Repo)
	case *proto.EventSessionArchived:
		d.archived = body.Archived
	case *proto.EventAdvisorChanged, *proto.EventAgentSpawned, *proto.EventAttachmentsDeleted,
		*proto.EventAutoResumeArmed, *proto.EventAutoResumeChanged, *proto.EventBranchDeleted,
		*proto.EventBuildFoldersFreed, *proto.EventCompaction, *proto.EventContextUsage,
		*proto.EventEffortChanged, *proto.EventError, *proto.EventFileChanged,
		*proto.EventIdleReturn, *proto.EventIgnored, *proto.EventInputHanded,
		*proto.EventInputQueued, *proto.EventInputWithdrawn, *proto.EventItemCompleted,
		*proto.EventItemDelta, *proto.EventItemStarted, *proto.EventLimits,
		*proto.EventMessageReceived, *proto.EventMessageSent, *proto.EventModelChanged,
		*proto.EventPermissionRequested, *proto.EventPermissionResolved, *proto.EventPlanUpdated,
		*proto.EventQuestionAnswered, *proto.EventQuestionAsked, *proto.EventRepoCommandsProposed,
		*proto.EventSessionPinned, *proto.EventSessionRenamed,
		*proto.EventStepsSet, *proto.EventTodoChanged, *proto.EventToolOutputMeasured,
		*proto.EventUsage, *proto.EventUserMessage, *proto.EventWorkLinked,
		*proto.EventWorkUnlinked, *proto.EventWorkflowFinished, *proto.EventWorkflowNode,
		*proto.EventWorkflowStarted, *proto.EventWorktreeRemoved, *proto.EventWorktreeRestored:
	}
	return event, nil
}

func (d *driver) isLeads(event *proto.Event) bool {
	return d.lead != nil && event.AgentID != nil && *event.AgentID == d.lead.id
}

// statusRecorded follows the session's new status. Only a session that prepares or runs holds a
// slot, and only a `queued` one waits for one.
func (d *driver) statusRecorded(status proto.SessionStatus) {
	d.status = status
	d.releaseOwed = status == proto.SessionStatusDone
	if !status.IsActive() && status != proto.SessionStatusQueued {
		d.leaveQueue()
		// What waited for a slot with the session is the agent's to have: its turn, if any, goes on.
		d.forwardHeld()
	}
}

// repoAttached keeps a repo that joined the session. One attached again, from `read` to `write`,
// takes the place of its read entry: the indexes open requests hold still name the same repo.
func (d *driver) repoAttached(repo proto.SessionRepo) {
	if read := attachedAs(d.repos, repo.RepoID); read != nil {
		*read = repo
		return
	}
	d.repos = append(d.repos, repo)
}

// setAgentStatus moves the lead to a status, unless it has none, is already there, or has ended for
// good. It gives the event's id when one was appended.
func (d *driver) setAgentStatus(status proto.AgentStatus) (*string, error) {
	restarting := status == proto.AgentStatusRunning
	if d.lead == nil || d.lead.status == status || (store.AgentEnded(d.lead.status) && !restarting) {
		return nil, nil
	}
	changed, err := d.append(d.byLead(&proto.EventAgentStatus{Status: status}, d.turn.cause))
	if err != nil {
		return nil, err
	}
	if !restarting && d.turn.calledSince != nil {
		since := *d.turn.calledSince
		d.turn.calledSince = nil
		d.m.turnEnded(since)
	}
	return &changed.ID, nil
}

// onOutput takes what the agent's runner says; nil is an agent that ended without a word.
func (d *driver) onOutput(output agents.Output) error {
	switch output := output.(type) {
	case agents.Retry:
		return d.retry(output)
	case agents.CompactionAvailable:
		return d.compactionAvailable(bool(output))
	case agents.Event:
		if compaction, ok := output.Body.(*proto.EventCompaction); ok && compaction.Action == proto.CompactionActionObserved {
			return d.compactionObserved()
		}
		return d.agentEvent(output.Body, nil)
	case agents.SubagentEvent:
		return d.agentEvent(output.Body, &output.Key)
	case agents.SubagentStart:
		return d.subagentStarted(output)
	case agents.SubagentEnded:
		return d.subagentEnded(output.Key, output.OK)
	case agents.PermissionAsk:
		return d.permissionRequested(output)
	case agents.PermissionVoid:
		return d.permissionVoid(string(output))
	case agents.NativeSession:
		return d.nativeSession(output.ID, output.Model)
	case agents.Limits:
		return d.reportLimits(output)
	case agents.LimitReached:
		if !d.turn.running {
			return d.ranOutAtRest(&output)
		}
		d.turn.limitHit = &output
		return nil
	case agents.InputTaken:
		return d.inputTaken()
	case agents.TurnEnded:
		if d.previousLead != nil {
			return d.fail("The replacement did not report a conversation.")
		}
		return d.turnEnded()
	case agents.Exited:
		if output.Error != nil {
			if !d.holdsTurn() {
				return d.fail(*output.Error)
			}
			if err := d.recordError(*output.Error); err != nil {
				return err
			}
		}
		return d.agentExited()
	}
	return d.fail("the agent ended without a result")
}

// agentEvent appends what the agent said (or, with subagent, what one of its subagents did), and
// what follows from it.
func (d *driver) agentEvent(body proto.EventBody, subagent *string) error {
	if d.turn.running && subagent == nil && isProgress(body) {
		d.overload.recordProgress()
	}
	event, err := d.append(byAgent(d.asker(subagent), body, d.turn.cause))
	if err != nil {
		return err
	}
	switch body := event.Body.(type) {
	case *proto.EventItemStarted:
		d.noteCall(event, &body.Item)
		d.itemStarted(event, body.Item)
		// What Calin held goes into the call that starts, if it is the lead's.
		return d.handWaiting()
	case *proto.EventItemCompleted:
		d.noteCall(event, &body.Item)
		return d.itemCompleted(event, &body.Item, subagent)
	case *proto.EventUsage:
		return d.spent()
	case *proto.EventContextUsage:
		if subagent != nil {
			return nil
		}
		used := body.UsedTokens
		if body.Estimated {
			used = 0
		}
		return d.checkContext(event.ID, used, body.MaxTokens)
	case *proto.EventAdvisorChanged, *proto.EventAgentSession, *proto.EventAgentSpawned,
		*proto.EventAgentStatus, *proto.EventAttachmentsDeleted, *proto.EventAutoResumeArmed,
		*proto.EventAutoResumeChanged, *proto.EventBranchDeleted, *proto.EventBuildFoldersFreed,
		*proto.EventCompaction, *proto.EventEffortChanged, *proto.EventError,
		*proto.EventFileChanged, *proto.EventIdleReturn, *proto.EventIgnored,
		*proto.EventInputHanded, *proto.EventInputQueued, *proto.EventInputWithdrawn,
		*proto.EventItemDelta, *proto.EventLimits, *proto.EventMessageReceived,
		*proto.EventMessageSent, *proto.EventModelChanged, *proto.EventPermissionRequested,
		*proto.EventPermissionResolved, *proto.EventPlanUpdated, *proto.EventQuestionAnswered, *proto.EventQuestionAsked,
		*proto.EventRepoAttached, *proto.EventRepoCommandsProposed, *proto.EventSessionArchived,
		*proto.EventSessionPinned, *proto.EventSessionRenamed, *proto.EventSessionStatus,
		*proto.EventStepsSet, *proto.EventTodoChanged, *proto.EventToolOutputMeasured,
		*proto.EventUserMessage, *proto.EventWorkLinked, *proto.EventWorkUnlinked,
		*proto.EventWorkflowFinished, *proto.EventWorkflowNode, *proto.EventWorkflowStarted,
		*proto.EventWorktreeRemoved, *proto.EventWorktreeRestored:
	}
	return nil
}

func (d *driver) noteCall(event *proto.Event, item *proto.Item) {
	if isCall(item) && d.turn.calledSince == nil {
		d.turn.calledSince = &event.TS
	}
}

// itemStarted keeps a running item of the turn, recorded by event.
func (d *driver) itemStarted(event *proto.Event, item proto.Item) {
	started := turnItem{eventID: event.ID, item: item, agentID: event.AgentID, startedAt: event.TS}
	if tool, ok := item.Content.(*proto.ContentTool); ok {
		started.tool = &tool.Name
	}
	d.turn.items[item.ID] = started
}

// itemCompleted ends an item of the turn. The lead's text is what it said last; an edit records the
// files it changed.
func (d *driver) itemCompleted(event *proto.Event, item *proto.Item, subagent *string) error {
	started, known := d.turn.items[item.ID]
	delete(d.turn.items, item.ID)
	if said, ok := item.Content.(*proto.ContentText); ok && subagent == nil && strings.TrimSpace(said.Text) != "" {
		d.child.lastText = &said.Text
		d.workflow.leadSaid(said.Text)
	}
	if err := d.fileChanges(event, item); err != nil {
		return err
	}
	if err := d.createdLinks(event, item); err != nil {
		return err
	}
	startedAt := event.TS
	if known {
		startedAt = started.startedAt
		if tool, ok := item.Content.(*proto.ContentTool); ok && tool.ToolKind == proto.ToolKindTask {
			d.agent.taskCalls[item.ID] = started.eventID
		}
	}
	d.m.callEnded(item, startedAt)
	if d.m.mayMerge(item) {
		d.agent.mergeCalls[item.ID] = true
		d.m.mergeEnded(d.id)
	}
	return nil
}

// closeTurnItems completes the items of the turn that the agent never completed, the way a runner
// completes those of a turn cut short.
func (d *driver) closeTurnItems() error {
	open := slices.Collect(maps.Values(d.turn.items))
	clear(d.turn.items)
	// Newest first, so that a call ends after what it started.
	slices.SortFunc(open, func(a, b turnItem) int { return cmp.Compare(b.eventID, a.eventID) })
	for _, cut := range open {
		cut.item.Status = agents.CutStatus(cut.item.Content)
		if _, err := d.append(byAgent(cut.agentID, &proto.EventItemCompleted{Item: cut.item}, d.turn.cause)); err != nil {
			return err
		}
	}
	return nil
}

// toolCause is the event that caused something an agent did through tool, one of Calin's own: the
// call of it that is running (a runner may prefix the name with its server's), else the input the
// turn answers.
func (d *driver) toolCause(tool string) *string {
	latest := ""
	for item := range maps.Values(d.turn.items) {
		if item.tool != nil && (*item.tool == tool || strings.HasSuffix(*item.tool, "__"+tool)) {
			latest = max(latest, item.eventID)
		}
	}
	if latest == "" {
		return d.turn.cause
	}
	return &latest
}

// fileChanges appends one `file_changed` per file a completed edit, delete or move touched, caused
// by the tool call: the link a graph view follows from a change back to what made it.
func (d *driver) fileChanges(completed *proto.Event, item *proto.Item) error {
	tool, isTool := item.Content.(*proto.ContentTool)
	if !isTool || item.Status != proto.ItemStatusCompleted {
		return nil
	}
	op, changes := fileOpOf(tool.ToolKind)
	if !changes {
		return nil
	}
	for _, location := range tool.Locations {
		if err := d.fileChanged(completed, location, op); err != nil {
			return err
		}
	}
	return nil
}

// fileOpOf is what a completed tool call of that kind did to the files it names, when it changed
// them.
func fileOpOf(kind proto.ToolKind) (proto.FileOp, bool) {
	ops := map[proto.ToolKind]proto.FileOp{
		proto.ToolKindEdit:   proto.FileOpEdit,
		proto.ToolKindDelete: proto.FileOpDelete,
		proto.ToolKindMove:   proto.FileOpRename,
	}
	op, changes := ops[kind]
	return op, changes
}

// fileChanged appends one `file_changed`, by whoever made the call: the lead or one of its
// subagents. The file is remembered as the call left it, so that the turn's end reports it again
// only if it changed after this.
func (d *driver) fileChanged(completed *proto.Event, location string, op proto.FileOp) error {
	sessionRepoID, path := workspace.Locate(d.repos, location)
	remember := d.reported(sessionRepoID, path)
	changed := &proto.EventFileChanged{SessionRepoID: sessionRepoID, Path: path, Op: op}
	if _, err := d.append(byAgent(completed.AgentID, changed, &completed.ID)); err != nil {
		return err
	}
	remember()
	return nil
}

// reported reads the state a tool call left a file in, and gives what remembers it. It does nothing
// outside the repos whose changes are followed.
func (d *driver) reported(sessionRepoID *string, path string) (remember func()) {
	tracker := d.m.trackers.find(d.id)
	at := slices.IndexFunc(d.repos, func(repo proto.SessionRepo) bool {
		return sessionRepoID != nil && repo.ID == *sessionRepoID
	})
	if tracker == nil || at < 0 || !isTracked(&d.repos[at]) {
		return func() {}
	}
	state, known := stateOf(&d.repos[at], path)
	if !known {
		return func() {}
	}
	return func() {
		tracker.mu.Lock()
		defer tracker.mu.Unlock()
		tracker.reported[repoPath{*sessionRepoID, path}] = state
	}
}

// subagentStarted follows a subagent the agent started inside its process: it becomes an agent of
// the session, spawned by the tool call that started it (the "Subagents" semantics in
// `internal/proto/api.go`).
func (d *driver) subagentStarted(start agents.SubagentStart) error {
	if d.lead == nil {
		return nil
	}
	spawned := proto.Agent{
		ID:            d.m.ids.Next(),
		SessionID:     d.id,
		ParentAgentID: d.asker(start.Parent),
		Kind:          proto.AgentKindSubagent,
		Role:          start.Role,
		// It runs in its parent's process; the model and the totals stay there.
		Runner: d.runnerID,
		Status: proto.AgentStatusRunning,
	}
	cause := d.turn.cause
	if start.ItemID != nil {
		cause = cmp.Or(d.callOf(*start.ItemID), cause)
	}
	d.agent.subagents[start.Key] = spawned.ID
	_, err := d.append(byCalin(&proto.EventAgentSpawned{Agent: spawned}, cause))
	return err
}

// callOf is the `item_started` event of a call that starts a subagent: a call that left it running
// in the background may have returned before it starts.
func (d *driver) callOf(itemID string) *string {
	if running, found := d.turn.items[itemID]; found {
		return &running.eventID
	}
	if ended, found := d.agent.taskCalls[itemID]; found {
		return &ended
	}
	return nil
}

// subagentEnded closes a subagent, and with it what it asked for.
func (d *driver) subagentEnded(key string, ok bool) error {
	agentID, open := d.agent.subagents[key]
	if !open {
		return nil
	}
	delete(d.agent.subagents, key)
	if d.agent.mergeCalls[key] {
		delete(d.agent.mergeCalls, key)
		d.m.mergeEnded(d.id)
	}
	void := d.takeRequests(func(request *openRequest) bool { return samePtr(request.agentID, &agentID) })
	for _, request := range void {
		if err := d.expire(request); err != nil {
			return err
		}
	}
	status := proto.AgentStatusFailed
	if ok {
		status = proto.AgentStatusDone
	}
	if _, err := d.append(byAgent(&agentID, &proto.EventAgentStatus{Status: status}, d.turn.cause)); err != nil {
		return err
	}
	if len(void) == 0 {
		return nil
	}
	return d.resumeIfWaiting()
}

// closeSubagents closes the subagents the runner never closed: their process is gone.
func (d *driver) closeSubagents(status proto.AgentStatus) error {
	open := slices.Sorted(maps.Values(d.agent.subagents))
	clear(d.agent.subagents)
	// Newest first, so that a subagent ends before the one that started it.
	for _, agentID := range slices.Backward(open) {
		if _, err := d.append(byAgent(&agentID, &proto.EventAgentStatus{Status: status}, d.turn.cause)); err != nil {
			return err
		}
	}
	return nil
}
