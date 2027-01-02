package manager

import (
	"slices"
	"testing"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/core/store"
	"calin/internal/proto"
)

func subagentStart(key string, parent *string, role, itemID string) agents.SubagentStart {
	return agents.SubagentStart{Key: key, Parent: parent, Role: role, Description: "work of " + key, ItemID: &itemID}
}

func bySubagent(key string, body proto.EventBody) agents.SubagentEvent {
	return agents.SubagentEvent{Key: key, Body: body}
}

func startedCall(id string, kind proto.ToolKind, locations ...string) proto.EventBody {
	return &proto.EventItemStarted{Item: toolItem(id, kind, proto.ItemStatusRunning, locations...)}
}

func itemStartedIn(t *testing.T, events []*proto.Event, id string) *proto.Event {
	t.Helper()
	return eventWith(t, events, "the start of item "+id, func(body proto.EventBody) bool {
		started, ok := body.(*proto.EventItemStarted)
		return ok && started.Item.ID == id
	})
}

func itemCompletedIn(t *testing.T, events []*proto.Event, id string) *proto.Event {
	t.Helper()
	return eventWith(t, events, "the end of item "+id, func(body proto.EventBody) bool {
		completed, ok := body.(*proto.EventItemCompleted)
		return ok && completed.Item.ID == id
	})
}

func eventWith(t *testing.T, events []*proto.Event, what string, holds func(proto.EventBody) bool) *proto.Event {
	t.Helper()
	at := slices.IndexFunc(events, func(event *proto.Event) bool { return holds(event.Body) })
	if at < 0 {
		t.Fatalf("no event is %s", what)
	}
	return events[at]
}

func spawnsIn(events []*proto.Event) (found []*proto.Event) {
	for _, event := range events {
		if _, ok := event.Body.(*proto.EventAgentSpawned); ok {
			found = append(found, event)
		}
	}
	return found
}

func spawnedAgent(event *proto.Event) proto.Agent {
	return event.Body.(*proto.EventAgentSpawned).Agent
}

// agentEnd is an agent and the status it is in.
type agentEnd struct {
	id     string
	status proto.AgentStatus
}

func TestSubagentsAreAgentsOfTheirOwnAndTheirEventsAreTheirs(t *testing.T) {
	f := newTree(t)
	root := f.root
	lead := root.ref.AgentID
	api := f.repoNamed(root.id, "api")
	edited := inDir(api.Path, "src/x.rs")
	const running, completed, failed = proto.ItemStatusRunning, proto.ItemStatusCompleted, proto.ItemStatusFailed

	root.event(t, startedCall("task-1", proto.ToolKindTask))
	root.emit(t,
		subagentStart("k1", nil, "explorer", "task-1"),
		bySubagent("k1", startedCall("e1", proto.ToolKindEdit, edited)),
		bySubagent("k1", completedTool("e1", proto.ToolKindEdit, completed, edited)),
	)
	// The subagent asks; in `autonomous` mode the policy answers at once.
	asking := askFor("p1", "")
	asking.Subagent = new("k1")
	root.emit(t, asking)
	root.wantInput(t, decided("p1", proto.PermissionDecisionAllow, nil))
	usage := &proto.EventUsage{CostUSD: 0.5, TokensIn: 100, TokensOut: 10}
	root.emit(t,
		// It starts a subagent of its own, which fails.
		bySubagent("k1", startedCall("task-2", proto.ToolKindTask)),
		subagentStart("k2", new("k1"), "reviewer", "task-2"),
		bySubagent("k2", &proto.EventItemStarted{Item: textItem("t2")}),
		bySubagent("k2", &proto.EventItemCompleted{Item: saidItem("t2", "nested")}),
		agents.SubagentEnded{Key: "k2", OK: false},
		bySubagent("k1", completedTool("task-2", proto.ToolKindTask, failed)),
		agents.SubagentEnded{Key: "k1", OK: true},
		agents.Event{Body: completedTool("task-1", proto.ToolKindTask, completed)},
		// Output that names a subagent that is not running is the lead's.
		bySubagent("k1", &proto.EventItemStarted{Item: textItem("late")}),
		bySubagent("nobody", &proto.EventItemCompleted{Item: saidItem("late", "late")}),
		agents.Event{Body: usage},
		agents.TurnEnded{},
	)
	events := f.until(root.id, 0, proto.SessionStatusReview)

	spawns := spawnsIn(events)
	equal(t, len(spawns), 3)
	first, second := spawnedAgent(spawns[1]), spawnedAgent(spawns[2])
	equal(t, first, proto.Agent{
		ID: first.ID, SessionID: root.id, ParentAgentID: &lead, Kind: proto.AgentKindSubagent,
		Role: "explorer", Runner: "puppet", Status: proto.AgentStatusRunning,
	})
	// Spawned by the tool call that started it; recorded by the orchestrator.
	call := itemStartedIn(t, events, "task-1")
	equal(t, spawns[1].ParentID, &call.ID)
	equal(t, spawns[1].AgentID, (*string)(nil))
	equal(t, call.AgentID, &lead)
	// A subagent's subagent hangs under it.
	equal(t, second.Kind, proto.AgentKindSubagent)
	equal(t, second.ParentAgentID, &first.ID)
	equal(t, second.Role, "reviewer")
	nested := itemStartedIn(t, events, "task-2")
	equal(t, spawns[2].ParentID, &nested.ID)
	equal(t, nested.AgentID, &first.ID)

	for item, author := range map[string]string{"e1": first.ID, "task-2": first.ID, "t2": second.ID, "task-1": lead, "late": lead} {
		equal(t, itemStartedIn(t, events, item).AgentID, &author)
		equal(t, itemCompletedIn(t, events, item).AgentID, &author)
	}
	var ends []agentEnd
	for _, event := range events {
		if body, ok := event.Body.(*proto.EventAgentStatus); ok {
			ends = append(ends, agentEnd{*event.AgentID, body.Status})
		}
	}
	authors := func(kind string) (authors []string) {
		for _, event := range events {
			if typeName(event) == kind {
				authors = append(authors, *event.AgentID)
			}
		}
		return authors
	}
	// The file is the subagent's change, caused by its call.
	equal(t, authors("file_changed"), []string{first.ID})
	changed := eventWith(t, events, "a changed file", func(body proto.EventBody) bool {
		_, ok := body.(*proto.EventFileChanged)
		return ok
	})
	equal(t, changed.ParentID, &itemCompletedIn(t, events, "e1").ID)
	equal(t, changed.Body, proto.EventBody(&proto.EventFileChanged{SessionRepoID: &api.ID, Path: "src/x.rs", Op: proto.FileOpEdit}))
	equal(t, authors("permission_requested"), []string{first.ID})
	equal(t, authors("permission_resolved"), []string{first.ID})
	// The totals are the process's: they stay on the lead.
	equal(t, authors("usage"), []string{lead})
	equal(t, ends, []agentEnd{{second.ID, proto.AgentStatusFailed}, {first.ID, proto.AgentStatusDone}, {lead, proto.AgentStatusIdle}})

	type agentTotal struct {
		agentEnd
		tokensIn uint64
	}
	var totals []agentTotal
	for _, agent := range f.get(root.id).Agents {
		totals = append(totals, agentTotal{agentEnd{agent.ID, agent.Status}, agent.TokensIn})
	}
	equal(t, totals, []agentTotal{
		{agentEnd{lead, proto.AgentStatusIdle}, 100},
		{agentEnd{first.ID, proto.AgentStatusDone}, 0},
		{agentEnd{second.ID, proto.AgentStatusFailed}, 0},
	})
	f.wantSubagentsDrawn(lead, first.ID, second.ID)
}

// wantSubagentsDrawn checks that the root's graph and timeline have the lead's subagent, and that
// one's own.
func (f *tree) wantSubagentsDrawn(lead, first, second string) {
	t := f.t
	t.Helper()
	graph := f.graph(f.root.id)
	repo := *graph.Nodes[len(graph.Nodes)-1].RepoID
	for _, id := range []string{
		"spawned:agent:" + lead + ":agent:" + first,
		"spawned:agent:" + first + ":agent:" + second,
		"changed:agent:" + first + ":repo:" + repo,
	} {
		equal(t, edgeCount(graph, id) > 0, true)
	}
	// Named by the call that started it.
	equal(t, nodeByID(t, graph, "agent:"+first).Label, "task-1")
	equal(t, nodeByID(t, graph, "agent:"+second).ParentID, new("agent:"+first))
	timeline := f.timeline(f.root.id)
	equal(t, lanesOf(timeline), []string{lead, first, second})
	for _, lane := range timeline.Lanes {
		for _, span := range lane.Spans {
			equal(t, span.End != nil, true)
		}
	}
	equal(t, arrowsOf(timeline), []proto.EdgeKind{proto.EdgeKindSpawned, proto.EdgeKindSpawned})
}

func TestSubagentsStillRunningEndWithTheirProcess(t *testing.T) {
	f := newTree(t)
	root := f.root
	root.event(t, startedCall("task-1", proto.ToolKindTask))
	root.emit(t, subagentStart("k1", nil, "explorer", "task-1"))
	f.events(root.id, 0, func(event *proto.Event) bool {
		body, ok := event.Body.(*proto.EventAgentSpawned)
		return ok && body.Agent.Kind == proto.AgentKindSubagent
	})
	f.stopObeyed(root.id, root)
	all := f.get(root.id).Agents
	equal(t, len(all), 2)
	equal(t, all[1].Kind, proto.AgentKindSubagent)
	equal(t, all[1].Status, proto.AgentStatusStopped)
	// The subagent first, then the agent whose process it lived in.
	events := f.log(root.id)
	last := events[len(events)-3:]
	wantLabels(t, last, "agent_status:stopped", "agent_status:stopped", "session_status:cancelled")
	equal(t, last[0].AgentID, &all[1].ID)
}

// subagentLabel is the label the graph gives the one subagent of the session.
func subagentLabel(t *testing.T, s *store.Store, id string) string {
	t.Helper()
	graph, err := s.Graph(t.Context(), id, nil)
	check(t, err)
	at := slices.IndexFunc(graph.Nodes, func(node proto.GraphNode) bool {
		return node.Agent != nil && node.Agent.Kind == proto.AgentKindSubagent
	})
	if at < 0 {
		t.Fatal("no subagent in the graph")
	}
	return graph.Nodes[at].Label
}

func TestASubagentThatStartsAfterItsCallReturnedIsNamedAfterIt(t *testing.T) {
	f := newTree(t)
	id := f.root.id
	f.root.event(t, startedCall("quick", proto.ToolKindTask), completedTool("quick", proto.ToolKindTask, proto.ItemStatusCompleted))
	f.root.emit(t, subagentStart("k1", nil, "subagent", "quick"), agents.TurnEnded{})
	events := f.until(id, 0, proto.SessionStatusReview)
	spawns := spawnsIn(events)
	equal(t, len(spawns), 2)
	equal(t, spawnedAgent(spawns[1]).Kind, proto.AgentKindSubagent)
	equal(t, spawns[1].ParentID, &itemStartedIn(t, events, "quick").ID)
	equal(t, subagentLabel(t, f.m.store, id), "quick")
	equal(t, subagentLabel(t, reindexed(t, f.dir), id), "quick")
}

func TestARequestTheRunnerVoidsClosesAloneAndCanNoLongerBeAllowed(t *testing.T) {
	f := newTreeIn(t, proto.PermissionModeAsk)
	root := f.root
	root.emit(t, askFor("gone", ""), askFor("kept", ""), agents.PermissionVoid("gone"))
	closed := f.untilResolved(root.id, 0)
	equal(t, closed[len(closed)-1].Body, expiredAnswer("gone"))
	f.wantStatus(root.id, proto.SessionStatusWaiting)

	late := f.m.ResolvePermission(f.ctx, root.id, "gone", proto.PermissionDecisionAllowSession, nil)
	refused(t, late, core.Conflict, "")
	root.emit(t, agents.PermissionVoid("kept"))
	seen := uint64(len(closed))
	wantLabels(t, f.until(root.id, seen, proto.SessionStatusRunning), "permission_resolved:deny:expired", "session_status:running")

	root.emit(t, askFor("next", ""), agents.PermissionVoid("next"))
	open := f.untilResolved(root.id, seen+2)
	equal(t, open[len(open)-1].Body, expiredAnswer("next"))
	root.wantNoInput(t)
}

func TestASubagentThatEndsTakesItsOpenRequestsWithItAndNoOthers(t *testing.T) {
	f := newTreeIn(t, proto.PermissionModeAsk)
	root := f.root
	ended := agents.SubagentEnded{Key: "s1", OK: false}
	root.emit(t, subagentStart("s1", nil, "subagent", "call"), askFor("lead", ""), subagentAsks("p1"), ended)
	events := f.untilLabel(root.id, 0, "agent_status:failed")
	expired, failed := events[len(events)-2], events[len(events)-1]
	equal(t, expired.Body, expiredAnswer("p1"))
	equal(t, expired.AgentID, failed.AgentID)
	// The lead's own request still waits for the user.
	f.wantStatus(root.id, proto.SessionStatusWaiting)

	seen := uint64(len(events))
	f.allow(root.id, "lead")
	root.wantInput(t, decided("lead", proto.PermissionDecisionAllow, nil))
	seen += uint64(len(f.until(root.id, seen, proto.SessionStatusRunning)))

	root.emit(t, subagentStart("s1", nil, "subagent", "call"), subagentAsks("p2"), ended)
	rest := f.until(root.id, seen, proto.SessionStatusRunning)
	wantLabels(t, rest[len(rest)-3:], "permission_resolved:deny:expired", "agent_status:failed", "session_status:running")
	equal(t, f.openPermissions(), []string{})
}

func TestWhatAnAgentSaysWhileItStopsIsKeptAndWhatItAsksThenExpires(t *testing.T) {
	f := newFixture(t)
	id, agent := f.puppet("work")
	agent.event(t, startedCall("task-1", proto.ToolKindTask))
	before := f.untilLabel(id, 0, "item_started")
	taskStarted := before[len(before)-1]

	stopping := async(func() error { return f.m.Stop(f.ctx, id) })
	agent.wantInput(t, agents.Stop{})
	// The agent finishes what it was saying before it notices.
	agent.emit(t,
		subagentStart("k1", nil, "explorer", "task-1"),
		bySubagent("k1", &proto.EventItemStarted{Item: textItem("s1")}),
		agents.SubagentEnded{Key: "k1", OK: true},
		askFor("p1", "task-1"),
		agents.Limits{{Name: "five_hour", Used: 0.5}},
		agents.NativeSession{ID: "native-1", Model: new("model-2")},
		agents.TurnEnded{},
		agents.Event{Body: completedTool("task-1", proto.ToolKindTask, proto.ItemStatusCompleted)},
		agents.Exited{},
	)
	check(t, finish(t, stopping))

	after := f.log(id)[len(before):]
	wantLabels(t, after,
		"agent_spawned", "item_started", "agent_status:done", "permission_requested:Bash", "permission_resolved:deny:expired",
		"limits", "agent_session", "item_completed", "agent_status:stopped", "session_status:cancelled")
	detail := f.get(id)
	lead, sub := detail.Agents[0], detail.Agents[1]
	// The subagent was started by the tool call, and its item is its own.
	equal(t, after[0].ParentID, &taskStarted.ID)
	equal(t, after[1].AgentID, &sub.ID)
	equal(t, sub.Status, proto.AgentStatusDone)
	// Nobody will answer a request asked while stopping.
	equal(t, after[3].ParentID, &taskStarted.ID)
	equal(t, after[4].Body, expiredAnswer("p1"))
	equal(t, after[4].ParentID, &after[3].ID)
	equal(t, lead.NativeSessionID, new("native-1"))
	equal(t, lead.Model, new("model-2"))
	equal(t, lead.Status, proto.AgentStatusStopped)
	equal(t, after[7].AgentID, &lead.ID)
}

// inReviewWithACommandRunning is a session in review with a background `shell` row running, as the
// turn left it.
func (f *fixture) inReviewWithACommandRunning() *played {
	f.t.Helper()
	f.session("background", "puppet")
	root := f.play()
	root.emit(f.t, agents.SubagentStart{Key: "cmd-1", Role: agents.CommandRole, Description: "sleep 600"})
	root.endLastTurn()
	session := f.get(root.id).Session
	equal(f.t, session.Status, proto.SessionStatusReview)
	equal(f.t, session.Attention, new(proto.AttentionWorking))
	return root
}

func TestARestartEndsTheBackgroundWorkOfASessionInReview(t *testing.T) {
	f := newFixture(t)
	root := f.inReviewWithACommandRunning()
	before := f.head(root.id)
	f = f.restart(options{})
	wantLabels(t, f.log(root.id)[before:], "agent_status:failed")
	after := f.get(root.id)
	// Only the background row ends: the session and its lead stay as they were.
	equal(t, after.Session.Status, proto.SessionStatusReview)
	equal(t, after.Session.Attention, new(proto.AttentionReview))
	wantNoneRunning(t, after)
	equal(t, after.Agents[0].Role, "lead")
	equal(t, after.Agents[0].Status, proto.AgentStatusIdle)
}

func TestARestartEndsTheBackgroundWorkOfASessionThatWaitsOnALimit(t *testing.T) {
	f := newFixture(t)
	root := f.inReviewWithACommandRunning()
	root.emit(t, agents.LimitReached{})
	f.events(root.id, 0, func(event *proto.Event) bool {
		_, armed := event.Body.(*proto.EventAutoResumeArmed)
		return armed
	})
	stopped, err := f.m.TasksARestartStops(f.ctx)
	check(t, err)
	equal(t, stopped, 1)
	f.crash()
	f = f.restart(options{})
	after := f.get(root.id)
	equal(t, after.Session.Attention, new(proto.AttentionLimit))
	wantNoneRunning(t, after)
	check(t, f.m.Resume(f.ctx, root.id))
	again := f.agentOf(root.id)
	again.emit(t, agents.TurnEnded{})
	f.until(root.id, again.params.StartSeq, proto.SessionStatusReview)
	equal(t, f.get(root.id).Session.Attention, new(proto.AttentionReview))
}

func TestALeadThatExitsBetweenTurnsEndsItsBackgroundCommand(t *testing.T) {
	f := newFixture(t)
	root := f.inReviewWithACommandRunning()
	after := f.head(root.id)
	root.emit(t, agents.Exited{})
	f.untilLabel(root.id, after, "agent_status:done")
	ended := f.get(root.id)
	equal(t, ended.Session.Attention, new(proto.AttentionReview))
	wantNoneRunning(t, ended)
}
