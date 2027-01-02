package manager

import (
	"slices"
	"strings"
	"testing"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/proto"
)

func resolvedAs(requestID string, decision proto.PermissionDecision, by proto.DecisionSource, message *string) proto.EventBody {
	return &proto.EventPermissionResolved{RequestID: requestID, Decision: decision, By: by, Message: message}
}

func expiredAnswer(requestID string) proto.EventBody {
	return resolvedAs(requestID, proto.PermissionDecisionDeny, proto.DecisionSourceExpired, new("the turn ended before this request was answered"))
}

func decided(requestID string, decision proto.PermissionDecision, message *string) agents.Decision {
	return agents.Decision{RequestID: requestID, Decision: decision, Message: message}
}

func (f *fixture) allow(id, requestID string) {
	f.t.Helper()
	check(f.t, f.m.ResolvePermission(f.ctx, id, requestID, proto.PermissionDecisionAllow, nil))
}

// lateAnswer is what an answer to a request that is no longer open gets.
func (f *fixture) lateAnswer(id, requestID string) {
	f.t.Helper()
	err := f.m.ResolvePermission(f.ctx, id, requestID, proto.PermissionDecisionAllow, nil)
	refused(f.t, err, core.Conflict, "")
}

func (f *fixture) openPermissions() []string {
	f.t.Helper()
	open, err := f.m.store.OpenPermissions(f.ctx, nil)
	check(f.t, err)
	ids := []string{}
	for _, one := range open {
		ids = append(ids, one.RequestID)
	}
	return ids
}

func toolStatuses(events []*proto.Event) []proto.ItemStatus {
	var found []proto.ItemStatus
	for _, completed := range bodiesOf[*proto.EventItemCompleted](events) {
		if _, tool := completed.Item.Content.(*proto.ContentTool); tool {
			found = append(found, completed.Item.Status)
		}
	}
	return found
}

func anyLabel(events []*proto.Event, holds func(string) bool) bool {
	return slices.ContainsFunc(labels(events), holds)
}

func TestInAskModeEachRequestWaitsForTheUserAndAnAllowRunsTheCall(t *testing.T) {
	f := newFixture(t)
	id := f.create(requestIn(proto.PermissionModeAsk, "ask me", "")).Session.ID
	first, asked, request := f.waitingRequest(id, 0)
	lead := leadIn(t, first)
	equal(t, request.ToolKind, proto.ToolKindExecute)
	equal(t, asked.AgentID, &lead)
	// The request hangs off the tool call it is about.
	started := slices.IndexFunc(first, func(event *proto.Event) bool {
		body, ok := event.Body.(*proto.EventItemStarted)
		return ok && body.Item.ID == *request.ItemID
	})
	equal(t, asked.ParentID, &first[started].ID)
	detail := f.get(id)
	equal(t, detail.Session.Status, proto.SessionStatusWaiting)
	equal(t, detail.Agents[0].Status, proto.AgentStatusRunning)

	f.allow(id, request.ID)
	seen := uint64(len(first))
	second, askedAgain, edit := f.waitingRequest(id, seen)
	wantLabels(t, second[:2], "permission_resolved:allow:user", "session_status:running")
	equal(t, second[0].Body, resolvedAs(request.ID, proto.PermissionDecisionAllow, proto.DecisionSourceUser, nil))
	equal(t, second[0].ParentID, &asked.ID)
	equal(t, second[0].AgentID, &lead)
	equal(t, edit.ToolKind, proto.ToolKindEdit)
	equal(t, edit.ID != request.ID, true)

	// An answer comes once, and only to a request that exists.
	refused(t, f.m.ResolvePermission(f.ctx, id, request.ID, proto.PermissionDecisionDeny, nil), core.Conflict, "")
	refused(t, f.m.ResolvePermission(f.ctx, id, "nope", proto.PermissionDecisionAllow, nil), core.Missing, "")
	equal(t, f.get(id).Session.Status, proto.SessionStatusWaiting)

	f.allow(id, edit.ID)
	rest := f.until(id, seen+uint64(len(second)), proto.SessionStatusReview)
	equal(t, rest[0].ParentID, &askedAgain.ID)
	all := f.log(id)
	// The command, the subagent's read, the subagent's own call, the edit.
	done := proto.ItemStatusCompleted
	equal(t, toolStatuses(all), []proto.ItemStatus{done, done, done, done})
	waits := 0
	for _, one := range labels(all) {
		if one == "session_status:waiting" {
			waits++
		}
	}
	equal(t, waits, 2)
	equal(t, anyLabel(all, func(label string) bool { return strings.HasSuffix(label, ":expired") }), false)
	equal(t, f.openPermissions(), []string{})
}

func TestADeniedRequestDeclinesTheCallAndTheTurnGoesOn(t *testing.T) {
	f := newFixture(t)
	id := f.create(requestIn(proto.PermissionModeAsk, "deny it", "")).Session.ID
	first, _, request := f.waitingRequest(id, 0)
	reason := new("not on a Friday")
	check(t, f.m.ResolvePermission(f.ctx, id, request.ID, proto.PermissionDecisionDeny, reason))
	seen := uint64(len(first))
	second, _, edit := f.waitingRequest(id, seen)
	equal(t, second[0].Body, resolvedAs(request.ID, proto.PermissionDecisionDeny, proto.DecisionSourceUser, reason))
	// The agent was told, and says so in the declined call.
	var declined *proto.ContentTool
	for _, completed := range bodiesOf[*proto.EventItemCompleted](second) {
		if completed.Item.Status == proto.ItemStatusDeclined && declined == nil {
			declined = completed.Item.Content.(*proto.ContentTool)
		}
	}
	if declined == nil {
		t.Fatal("the denied call was not declined")
	}
	equal(t, declined.Output, reason)

	check(t, f.m.ResolvePermission(f.ctx, id, edit.ID, proto.PermissionDecisionDeny, nil))
	rest := f.until(id, seen+uint64(len(second)), proto.SessionStatusReview)
	// A declined edit changed no file.
	equal(t, len(bodiesOf[*proto.EventFileChanged](rest)), 0)
	wantLabels(t, rest[:2], "permission_resolved:deny:user", "session_status:running")
}

func TestAcceptEditsWaitsOnlyForWhatTheRunnerStillAsks(t *testing.T) {
	f := newFixture(t)
	id := f.create(requestIn(proto.PermissionModeAcceptEdits, "edits", "")).Session.ID
	first, _, request := f.waitingRequest(id, 0)
	equal(t, request.ToolKind, proto.ToolKindExecute)
	f.allow(id, request.ID)
	rest := f.until(id, uint64(len(first)), proto.SessionStatusReview)
	equal(t, len(bodiesOf[*proto.EventPermissionRequested](rest)), 0)
	equal(t, slices.Contains(labels(rest), "file_changed:edit"), true)
}

func TestInAutonomousModeThePolicyAllowsAtOnceAndRecordsIt(t *testing.T) {
	f := newFixture(t)
	id, agent := f.puppet("on your own")
	equal(t, agent.params.PermissionMode, proto.PermissionModeAutonomous)
	agent.event(t, &proto.EventItemStarted{Item: toolItem("t1", proto.ToolKindExecute, proto.ItemStatusRunning)})
	agent.emit(t, askFor("p1", "t1"))
	agent.wantInput(t, decided("p1", proto.PermissionDecisionAllow, nil))
	// A request that names no item is caused by the turn's message.
	agent.emit(t, askFor("p2", ""))
	agent.wantInput(t, decided("p2", proto.PermissionDecisionAllow, nil))
	agent.emit(t, agents.TurnEnded{})

	events := f.until(id, 0, proto.SessionStatusReview)
	wantLabels(t, events[4:],
		"item_started",
		"permission_requested:Bash", "permission_resolved:allow:policy",
		"permission_requested:Bash", "permission_resolved:allow:policy",
		"agent_status:idle", "session_status:review")
	lead := leadIn(t, events)
	for child, parent := range map[int]int{5: 4, 6: 5, 7: 1, 8: 7} {
		equal(t, events[child].ParentID, &events[parent].ID)
		equal(t, events[child].AgentID, &lead)
	}
	for _, asked := range bodiesOf[*proto.EventPermissionRequested](events) {
		equal(t, asked.Request.AsksUser, new(false))
	}
	// The session never waited, and the user has nothing left to answer.
	refused(t, f.m.ResolvePermission(f.ctx, id, "p1", proto.PermissionDecisionDeny, nil), core.Conflict, "")
}

func TestARequestStillOpenWhenItsTurnOrItsAgentEndsExpires(t *testing.T) {
	f := newFixture(t)
	id := f.create(requestIn(proto.PermissionModeAsk, "ask", "puppet")).Session.ID
	agent := f.agent()
	agent.emit(t, askFor("p1", ""), askFor("p2", ""))
	first, asked, _ := f.waitingRequest(id, 0)
	// The second request arrives while the session already waits.
	seen := uint64(len(first))
	f.events(id, seen, isLabel("permission_requested:Bash"))
	seen++

	// One answered: the other still holds the session.
	f.allow(id, "p2")
	agent.wantInput(t, decided("p2", proto.PermissionDecisionAllow, nil))
	equal(t, f.get(id).Session.Status, proto.SessionStatusWaiting)

	agent.emit(t, agents.TurnEnded{})
	ended := f.until(id, seen, proto.SessionStatusReview)
	wantLabels(t, ended, "permission_resolved:allow:user", "permission_resolved:deny:expired", "agent_status:idle", "session_status:review")
	equal(t, ended[1].Body, expiredAnswer("p1"))
	equal(t, ended[1].AgentID, new(leadIn(t, first)))
	equal(t, ended[1].ParentID, &asked.ID)
	// Nothing was sent to the agent for the request it had already dropped.
	agent.wantNoInput(t)
	f.lateAnswer(id, "p1")

	// The same when the agent exits instead of ending its turn.
	seen += uint64(len(ended))
	f.send(id, "again")
	agent.wantInput(t, agents.UserMessage("again"))
	agent.emit(t, askFor("p3", ""))
	second, _, _ := f.waitingRequest(id, seen)
	agent.emit(t, agents.Exited{})
	exited := f.until(id, seen+uint64(len(second)), proto.SessionStatusReview)
	wantLabels(t, exited, "permission_resolved:deny:expired", "agent_status:done", "session_status:review")
	equal(t, exited[0].Body, expiredAnswer("p3"))
	equal(t, f.openPermissions(), []string{})
}

// toldNoTurn is what an agent that asks between turns is told when its request would need the
// user.
const toldNoTurn = "No turn is running, so the user could not be asked. Say in your reply what you need and end your turn."

// betweenTurns is a session on the puppet whose first turn has ended, with a subagent `s1` left at
// work in the background, and how many events it has.
func (f *fixture) betweenTurns(mode proto.PermissionMode) (string, *puppetAgent, uint64) {
	f.t.Helper()
	id := f.create(requestIn(mode, "work in the background", "puppet")).Session.ID
	agent := f.agent()
	agent.emit(f.t, agents.SubagentStart{Key: "s1", Role: "general-purpose", Description: "look around"}, agents.TurnEnded{})
	return id, agent, uint64(len(f.until(id, 0, proto.SessionStatusReview)))
}

func subagentAsks(id string) agents.PermissionAsk {
	asking := askFor(id, "")
	asking.Subagent = new("s1")
	return asking
}

// untilResolved is the events up to the answer to the request they record.
func (f *fixture) untilResolved(id string, seen uint64) []*proto.Event {
	f.t.Helper()
	return f.events(id, seen, func(event *proto.Event) bool {
		_, ok := event.Body.(*proto.EventPermissionResolved)
		return ok
	})
}

func TestARequestBetweenTurnsThatThePolicyAllowsIsAllowedAndStartsNoTurn(t *testing.T) {
	f := newFixture(t)
	id, agent, seen := f.betweenTurns(proto.PermissionModeAutonomous)
	// A command it left running is over: the CLI goes on with no message.
	agent.emit(t, askFor("p1", ""))
	agent.wantInput(t, decided("p1", proto.PermissionDecisionAllow, nil))
	agent.emit(t, subagentAsks("p2"))
	agent.wantInput(t, decided("p2", proto.PermissionDecisionAllow, nil))
	lead := f.untilResolved(id, seen)
	subagent := f.untilResolved(id, seen+uint64(len(lead)))
	for _, events := range [][]*proto.Event{lead, subagent} {
		wantLabels(t, events, "permission_requested:Bash", "permission_resolved:allow:policy")
	}
	// The policy answers: the request says so, so no client draws a question for it.
	equal(t, lead[0].Body.(*proto.EventPermissionRequested).Request.AsksUser, new(false))
	equal(t, f.get(id).Session.Status, proto.SessionStatusReview)
	// No turn runs: a message starts the next one.
	f.send(id, "and then?")
	agent.wantInput(t, agents.UserMessage("and then?"))
}

func TestARequestBetweenTurnsThatNeedsTheUserIsRefusedAndTheAgentToldWhy(t *testing.T) {
	f := newFixture(t)
	id, agent, seen := f.betweenTurns(proto.PermissionModeAsk)
	agent.emit(t, askFor("p1", ""))
	agent.wantInput(t, decided("p1", proto.PermissionDecisionDeny, new(toldNoTurn)))
	agent.emit(t, subagentAsks("p2"))
	agent.wantInput(t, decided("p2", proto.PermissionDecisionDeny, new(toldNoTurn)))
	for _, requestID := range []string{"p1", "p2"} {
		events := f.untilResolved(id, seen)
		seen += uint64(len(events))
		wantLabels(t, events, "permission_requested:Bash", "permission_resolved:deny:expired")
		equal(t, events[1].Body, resolvedAs(requestID, proto.PermissionDecisionDeny, proto.DecisionSourceExpired, new(toldNoTurn)))
		equal(t, events[1].ParentID, &events[0].ID)
	}
	equal(t, f.get(id).Session.Status, proto.SessionStatusReview)
	equal(t, f.openPermissions(), []string{})
}

func TestARequestABackgroundSubagentStillWaitsOnWhenTheTurnEndsIsRefusedToIt(t *testing.T) {
	f := newFixture(t)
	id := f.create(requestIn(proto.PermissionModeAsk, "work in the background", "puppet")).Session.ID
	agent := f.agent()
	agent.emit(t, agents.SubagentStart{Key: "s1", Role: "general-purpose", Description: "look around"}, subagentAsks("p1"))
	waiting, _, _ := f.waitingRequest(id, 0)
	agent.emit(t, agents.TurnEnded{})
	ended := f.until(id, uint64(len(waiting)), proto.SessionStatusReview)
	wantLabels(t, ended, "permission_resolved:deny:expired", "agent_status:idle", "session_status:review")
	agent.wantInput(t, decided("p1", proto.PermissionDecisionDeny, new(toldNoTurn)))
	equal(t, f.openPermissions(), []string{})
}

func TestAnAnswerThatWaitsForASlotReachesTheBackgroundSubagentWhenTheTurnEnds(t *testing.T) {
	f := queueOf(t, 1)
	id, agent := f.createRunning("first")
	agent.emit(t, agents.SubagentStart{Key: "s1", Role: "general-purpose", Description: "look around"}, subagentAsks("p1"))
	f.until(id, 0, nowWaiting)
	// Another session has taken the slot: the answer waits for one.
	f.createRunning("second")
	f.allow(id, "p1")
	f.wantStatuses([]string{id}, nowQueued)
	agent.wantNoInput(t)
	agent.emit(t, agents.TurnEnded{})
	agent.wantInput(t, decided("p1", proto.PermissionDecisionAllow, nil))
	f.until(id, 0, nowReview)
}

func TestInterruptingAWaitingSessionExpiresItsRequestAndEndsTheTurn(t *testing.T) {
	f := newFixture(t)
	id := f.create(requestIn(proto.PermissionModeAsk, "interrupt me", "")).Session.ID
	first, asked, request := f.waitingRequest(id, 0)
	check(t, f.m.Interrupt(f.ctx, id))
	rest := f.until(id, uint64(len(first)), proto.SessionStatusReview)
	wantLabels(t, rest, "permission_resolved:deny:expired", "session_status:running", "item_completed", "agent_status:idle", "session_status:review")
	equal(t, rest[0].Body, expiredAnswer(request.ID))
	equal(t, rest[0].ParentID, &asked.ID)
	// The call that was waiting did not run.
	equal(t, rest[2].Body.(*proto.EventItemCompleted).Item.Status, proto.ItemStatusFailed)
	f.lateAnswer(id, request.ID)
	refused(t, f.m.Interrupt(f.ctx, id), core.Conflict, "")

	// The agent is alive and takes the next message.
	f.send(id, "and now?")
	_, _, next := f.waitingRequest(id, uint64(len(first)+len(rest)))
	equal(t, next.ID != request.ID, true)
}

func TestStoppingAWaitingSessionExpiresItsRequest(t *testing.T) {
	f := newFixture(t)
	id := f.create(requestIn(proto.PermissionModeAsk, "stop me", "")).Session.ID
	first, asked, request := f.waitingRequest(id, 0)
	check(t, f.m.Stop(f.ctx, id))
	rest := f.until(id, uint64(len(first)), proto.SessionStatusCancelled)
	wantLabels(t, rest, "permission_resolved:deny:expired", "item_completed", "agent_status:stopped", "session_status:cancelled")
	equal(t, rest[0].Body, expiredAnswer(request.ID))
	equal(t, rest[0].ParentID, &asked.ID)
	f.lateAnswer(id, request.ID)
	equal(t, f.openPermissions(), []string{})
}

func TestARestartExpiresTheRequestsACrashLeftOpen(t *testing.T) {
	f := newFixture(t)
	id := f.create(requestIn(proto.PermissionModeAsk, "crash", "")).Session.ID
	first, asked, request := f.waitingRequest(id, 0)
	lead := leadIn(t, first)
	// The process dies while the card is on screen.
	f = f.restart(options{})
	rest := f.until(id, uint64(len(first)), proto.SessionStatusFailed)
	wantLabels(t, rest, "permission_resolved:deny:expired", "agent_status:failed", "session_status:failed")
	equal(t, rest[0].Body, expiredAnswer(request.ID))
	equal(t, rest[0].ParentID, &asked.ID)
	equal(t, rest[0].AgentID, &lead)
	equal(t, rest[2].Body, proto.EventBody(&proto.EventSessionStatus{Status: proto.SessionStatusFailed, Reason: new("server restarted")}))
	equal(t, f.openPermissions(), []string{})
	f.lateAnswer(id, request.ID)

	// A second restart finds nothing left to settle.
	head := f.get(id).Session.HeadSeq
	f = f.restart(options{})
	equal(t, f.get(id).Session.HeadSeq, head)

	// The failed session is continued by a message, in the same conversation.
	f.send(id, "back again")
	resumed, _, next := f.waitingRequest(id, head)
	wantLabels(t, resumed[:3], "user_message:back again", "session_status:running", "agent_status:running")
	// The same conversation id as before, so it is not announced again.
	equal(t, slices.Contains(labels(resumed), "agent_session"), false)
	equal(t, next.ID != request.ID, true)
	equal(t, len(f.get(id).Agents), 1)
}

func TestAllowedForTheSessionAToolIsNotAskedAgain(t *testing.T) {
	f := newFixture(t)
	id := f.create(requestIn(proto.PermissionModeAsk, "go", "puppet")).Session.ID
	agent := f.agent()
	edit := askFor("r3", "")
	edit.Request.ToolName = "Edit"
	agent.emit(t, askFor("r1", ""), askFor("r2", ""), edit)
	f.events(id, 0, isLabel("permission_requested:Edit"))
	check(t, f.m.ResolvePermission(f.ctx, id, "r1", proto.PermissionDecisionAllowSession, nil))
	// The agent hears `allow` for r1, and for r2 too, which waited for the same tool.
	heard := map[string]proto.PermissionDecision{}
	for range 2 {
		answer := agent.input(t).(agents.Decision)
		heard[answer.RequestID] = answer.Decision
	}
	equal(t, heard, map[string]proto.PermissionDecision{"r1": proto.PermissionDecisionAllow, "r2": proto.PermissionDecisionAllow})
	// A later Bash request is allowed by policy; the Edit still waits.
	agent.emit(t, askFor("r4", ""))
	events := f.events(id, 0, func(event *proto.Event) bool {
		body, ok := event.Body.(*proto.EventPermissionResolved)
		return ok && body.RequestID == "r4"
	})
	equal(t, bodiesOf[*proto.EventPermissionResolved](events), []*proto.EventPermissionResolved{
		{RequestID: "r1", Decision: proto.PermissionDecisionAllowSession, By: proto.DecisionSourceUser},
		{RequestID: "r2", Decision: proto.PermissionDecisionAllow, By: proto.DecisionSourcePolicy},
		{RequestID: "r4", Decision: proto.PermissionDecisionAllow, By: proto.DecisionSourcePolicy},
	})
	session := f.get(id).Session
	equal(t, session.Status, proto.SessionStatusWaiting)
	equal(t, session.Attention, new(proto.AttentionPermission))

	// A new driver reads the rule from the index, which is rebuilt from the log.
	allowed, err := f.m.store.AllowedTools(f.ctx, id)
	check(t, err)
	equal(t, allowed, []string{"Bash"})
}

func TestASessionWideAllowStillAsksAboutAFileOutsideTheRepos(t *testing.T) {
	f := newFixture(t)
	id := f.create(requestIn(proto.PermissionModeAsk, "go", "puppet")).Session.ID
	agent := f.agent()
	edit := func(id, path string) agents.PermissionAsk {
		return agents.PermissionAsk{
			Request: proto.PermissionRequest{
				ID: id, ToolName: "Edit", ToolKind: proto.ToolKindEdit, Title: path, Input: []byte(`{"file_path":"` + path + `"}`),
			},
			Access: agents.ToolAccess{Kind: agents.Files, Paths: []string{path}, Write: true},
		}
	}
	agent.emit(t, edit("e1", "/nonexistent/calin/a.txt"))
	seen := len(f.events(id, 0, isLabel("permission_requested:Edit")))
	check(t, f.m.ResolvePermission(f.ctx, id, "e1", proto.PermissionDecisionAllowSession, nil))
	// The same tool, outside every repo of the session: asked again.
	agent.emit(t, edit("e2", "/home/someone/.ssh/authorized_keys"))
	events := f.events(id, uint64(seen), isLabel("permission_requested:Edit"))
	asked := events[len(events)-1].Body.(*proto.EventPermissionRequested)
	equal(t, asked.Request.ID, "e2")
	equal(t, asked.Request.AsksUser, new(true))
	equal(t, f.openPermissions(), []string{"e2"})
}

func TestTwoOpenRequestsWithOneIDAreAnsweredAndWithdrawnOneAtATime(t *testing.T) {
	f := newFixture(t)
	id := f.create(requestIn(proto.PermissionModeAsk, "twice", "puppet")).Session.ID
	agent := f.agent()
	first, second := askFor("same", ""), askFor("same", "")
	first.Request.ToolName, second.Request.ToolName = "First", "Second"
	for _, over := range []struct {
		first func()
		label string
	}{
		{func() { f.allow(id, "same"); agent.wantInput(t, decided("same", proto.PermissionDecisionAllow, nil)) }, "permission_resolved:allow:user"},
		{func() { agent.emit(t, agents.PermissionVoid("same")) }, "permission_resolved:deny:expired"},
	} {
		seen := f.headOf(id)
		agent.emit(t, first, second)
		asked := f.events(id, seen, isLabel("permission_requested:Second"))
		seen += uint64(len(asked))
		over.first()
		closed := f.untilResolved(id, seen)
		wantLabels(t, closed, over.label)
		equal(t, closed[0].ParentID, &asked[slices.IndexFunc(asked, isLabel("permission_requested:First"))].ID)
		equal(t, f.get(id).Session.Status, proto.SessionStatusWaiting)

		over.first()
		rest := f.until(id, seen+1, proto.SessionStatusRunning)
		wantLabels(t, rest, over.label, "session_status:running")
		equal(t, rest[0].ParentID, &asked[len(asked)-1].ID)
	}
}

func TestAnAllowOpensTheFirstRepoOfASessionAndDropsTheUsersWords(t *testing.T) {
	f := newFixture(t)
	id := f.createAsking("start")
	agent := f.spawned(id)
	added, err := f.attachTo(id, attach(f.register(t.TempDir(), "api")))
	check(t, err)
	words := new("go ahead")
	for _, step := range []agents.Decision{allowedOpening("w1", added), decided("w2", proto.PermissionDecisionAllow, words)} {
		seen := f.headOf(id)
		agent.emit(t, fileAccessAsk(step.RequestID, true, added.Path+"/README.md"))
		f.waitingRequest(id, seen)
		check(t, f.m.ResolvePermission(f.ctx, id, step.RequestID, proto.PermissionDecisionAllow, words))
		agent.wantInput(t, step)
	}
}

func TestAnAnswerThatLeavesTheSessionWaitingNeedsNoSlot(t *testing.T) {
	f := queueOf(t, 1)
	a, agentA := f.createRunning("a")
	agentA.emit(t, askFor("p1", ""), askFor("p2", ""))
	f.until(a, 0, nowWaiting)
	b, agentB := f.createRunning("b")
	eventually(t, "both requests wait", func() bool { return len(f.openPermissions()) == 2 })

	f.allow(a, "p1")
	agentA.wantInput(t, decided("p1", proto.PermissionDecisionAllow, nil))
	f.wantStatuses([]string{a, b}, nowWaiting, nowRunning)

	f.allow(a, "p2")
	agentA.wantNoInput(t)
	f.wantStatuses([]string{a, b}, nowQueued, nowRunning)
	f.settleTurn(agentB)
	agentA.wantInput(t, decided("p2", proto.PermissionDecisionAllow, nil))
}

func TestAnAnswerToARequestOnlyTheLogHasOpenIsCausedByThatRequest(t *testing.T) {
	f := newFixture(t)
	id := f.createAsking("ask")
	agent := f.spawned(id)
	f.settleTurn(agent)
	lead := leadIn(t, f.log(id))
	f = f.restart(options{})
	var asked []*proto.Event
	for _, requestID := range []string{"p1", "p2"} {
		event, err := f.m.store.Append(f.ctx, id, byAgent(&lead, &proto.EventPermissionRequested{Request: askFor(requestID, "").Request}, nil))
		check(t, err)
		asked = append(asked, event)
	}
	f.allow(id, "p2")
	closed := f.untilResolved(id, asked[1].Seq)
	equal(t, closed[0].Body, resolvedAs("p2", proto.PermissionDecisionAllow, proto.DecisionSourceUser, nil))
	equal(t, closed[0].ParentID, &asked[1].ID)
	equal(t, closed[0].AgentID, &lead)
	equal(t, f.openPermissions(), []string{"p1"})
}
