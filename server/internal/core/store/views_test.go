package store

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"calin/internal/core"
	"calin/internal/proto"
)

func viewRepo(id, sessionID, repoID string, mode proto.RepoMode) proto.EventBody {
	return attached(proto.SessionRepo{
		ID: id, SessionID: sessionID, RepoID: repoID, Name: strings.TrimPrefix(repoID, "repo-"), Mode: mode,
		Path: "/work/" + id,
	})
}

func changed(sessionRepoID, path string) proto.EventBody {
	return &proto.EventFileChanged{SessionRepoID: &sessionRepoID, Path: path, Op: proto.FileOpEdit}
}

// end is one side of a message; its agent is empty for the user.
type end struct{ sessionID, agentID string }

func letter(id string, kind proto.MessageKind, from, to end, body string) proto.AgentMessage {
	return proto.AgentMessage{
		ID: id, Kind: kind, FromSessionID: from.sessionID, FromAgentID: nonEmpty(from.agentID),
		ToSessionID: to.sessionID, ToAgentID: nonEmpty(to.agentID), Body: body,
	}
}

// send appends `message_sent` to the sender's log and `message_received` to the recipient's, as
// the manager does, and returns the received event.
func send(s *Store, message proto.AgentMessage) *proto.Event {
	sent := add(s, message.FromSessionID, *message.FromAgentID, &proto.EventMessageSent{Message: message})
	return addAfter(s, message.ToSessionID, "", sent.ID, &proto.EventMessageReceived{Message: message})
}

// scene is a root session with a lead (L), a subagent of it (S) and a child session whose lead
// (CL) it dispatched, and the moments in between.
type scene struct {
	root, child string
	// moments are the times of the newest event at five points: the lead's first change, the
	// subagent done, the dispatch sent, the child's lead started, and everything.
	moments [5]int64
	// prompt is the user's, brief is the child's as it received it, leadIdle ends the lead's turn.
	prompt, brief, leadIdle *proto.Event
}

const longNote = "This second note is deliberately much longer than eighty characters so that its excerpt has to be cut"

func dispatched(parent, title, agentID, leadID, messageID string) *NewSession {
	child := newSession(title)
	child.Title = title
	child.Dispatch = &Dispatch{
		ParentSessionID: parent, RootSessionID: parent, AgentID: agentID, LeadAgentID: leadID, MessageID: messageID,
	}
	return child
}

func newScene(s *Store) *scene {
	first := newSession("Build it")
	first.Title = "Root task"
	r := must(s.CreateSession(ctx, first)).ID
	sc := &scene{root: r}
	add(s, r, "", status(proto.SessionStatusQueued))
	sc.prompt = add(s, r, "", message("message 1"))
	tick()
	add(s, r, "", status(proto.SessionStatusRunning))
	add(s, r, "", viewRepo("r-api", r, "repo-api", proto.RepoModeWrite))
	add(s, r, "", viewRepo("r-docs", r, "repo-docs", proto.RepoModeRead))
	addAfter(s, r, "", sc.prompt.ID, spawned(agent("L", r)))
	add(s, r, "L", started("i1", proto.ToolKindEdit, "src/a.rs"))
	tick()
	add(s, r, "L", completed("i1", proto.ToolKindEdit, "src/a.rs"))
	sc.moments[0] = add(s, r, "L", changed("r-api", "src/a.rs")).TS
	tick()

	call := add(s, r, "L", started("task-1", proto.ToolKindTask, "Explore the code"))
	addAfter(s, r, "", call.ID, helper("S", r, "L", "explorer"))
	add(s, r, "S", started("i2", proto.ToolKindRead, "src/b.rs"))
	tick()
	add(s, r, "S", failed("i2", proto.ToolKindRead, "src/b.rs"))
	add(s, r, "S", changed("r-api", "src/b.rs"))
	add(s, r, "S", agentStatus(proto.AgentStatusDone))
	sc.moments[1] = add(s, r, "L", completed("task-1", proto.ToolKindTask, "Explore the code")).TS
	tick()

	c := must(s.CreateSession(ctx, dispatched(r, "Docs child", "L", "CL", "m-dispatch"))).ID
	sc.child = c
	lead, childLead := end{r, "L"}, end{c, "CL"}
	add(s, c, "", status(proto.SessionStatusQueued))
	sc.brief = send(s, letter("m-dispatch", proto.MessageKindDispatch, lead, childLead, "\n  Write the docs  \nand more"))
	sc.moments[2] = sc.brief.TS
	tick()

	add(s, c, "", status(proto.SessionStatusRunning))
	add(s, c, "", viewRepo("c-api", c, "repo-api", proto.RepoModeWrite))
	// Attached for writing here and for reading in the root.
	add(s, c, "", viewRepo("c-docs", c, "repo-docs", proto.RepoModeWrite))
	sc.moments[3] = addAfter(s, c, "", sc.brief.ID, spawned(agent("CL", c))).TS
	tick()

	add(s, c, "CL", changed("c-docs", "guide.md"))
	add(s, c, "CL", changed("c-docs", "index.md"))
	send(s, letter("m-up", proto.MessageKindNote, childLead, lead, "Half way"))
	send(s, letter("m-user", proto.MessageKindNote, lead, end{r, ""}, "FYI"))
	send(s, letter("m-down-1", proto.MessageKindNote, lead, childLead, "First note"))
	tick()
	send(s, letter("m-down-2", proto.MessageKindNote, lead, childLead, longNote))
	add(s, c, "CL", agentStatus(proto.AgentStatusIdle))
	add(s, c, "", status(proto.SessionStatusReview))
	send(s, letter("m-report", proto.MessageKindReport, childLead, lead, "Done.\nDetails"))
	// The user saves a file in the editor.
	add(s, r, "", changed("r-api", "README.md"))
	add(s, r, "", waiting("question"))
	tick()
	add(s, r, "", status(proto.SessionStatusRunning))
	sc.leadIdle = add(s, r, "L", agentStatus(proto.AgentStatusIdle))
	sc.moments[4] = add(s, r, "", status(proto.SessionStatusReview)).TS
	return sc
}

func graphOf(s *Store, sessionID string) *proto.Graph { return must(s.Graph(ctx, sessionID, nil)) }

func graphAt(s *Store, sessionID string, at int64) *proto.Graph {
	return must(s.Graph(ctx, sessionID, &at))
}

func nodeIDs(graph *proto.Graph) (ids []string) {
	for i := range graph.Nodes {
		ids = append(ids, graph.Nodes[i].ID)
	}
	return ids
}

func edgeIDs(graph *proto.Graph) (ids []string) {
	for i := range graph.Edges {
		ids = append(ids, graph.Edges[i].ID)
	}
	return ids
}

func nodeOf(t *testing.T, graph *proto.Graph, id string) *proto.GraphNode {
	t.Helper()
	i := slices.Index(nodeIDs(graph), id)
	if i < 0 {
		t.Fatalf("no node %s among %v", id, nodeIDs(graph))
	}
	return &graph.Nodes[i]
}

func edgeOf(t *testing.T, graph *proto.Graph, id string) *proto.GraphEdge {
	t.Helper()
	i := slices.Index(edgeIDs(graph), id)
	if i < 0 {
		t.Fatalf("no edge %s among %v", id, edgeIDs(graph))
	}
	return &graph.Edges[i]
}

func TestTheGraphHasStableIDsOneNodePerRepoAndOneEdgePerRelation(t *testing.T) {
	s := open(t, t.TempDir())
	sc := newScene(s)
	graph := graphOf(s, sc.root)
	// Whichever session of the tree is asked.
	same(t, graphOf(s, sc.child), graph)
	if graph.RootSessionID != sc.root || graph.At != graph.ToTS || graph.FromTS > sc.prompt.TS || graph.ToTS != sc.moments[4] {
		t.Errorf("root %s, from %d to %d at %d", graph.RootSessionID, graph.FromTS, graph.ToTS, graph.At)
	}
	// The user, the agents in spawn-tree order, the repos by name.
	same(t, nodeIDs(graph), []string{"user", "agent:L", "agent:S", "agent:CL", "repo:repo-api", "repo:repo-docs"})

	agentOf := func(sessionID, agentID string) *proto.Agent {
		for _, agent := range detailOf(s, sessionID).Agents {
			if agent.ID == agentID {
				return &agent
			}
		}
		t.Fatalf("no agent %s", agentID)
		return nil
	}
	lead, sub, child := agentOf(sc.root, "L"), agentOf(sc.root, "S"), agentOf(sc.child, "CL")
	if lead.Status != proto.AgentStatusIdle || sub.Status != proto.AgentStatusDone || sub.Role != "explorer" {
		t.Errorf("lead %s, subagent %s %s", lead.Status, sub.Status, sub.Role)
	}
	review, write := proto.SessionStatusReview, proto.RepoModeWrite
	for _, want := range []proto.GraphNode{
		{ID: "user", Kind: proto.NodeKindUser, Label: "You"},
		{
			ID: "agent:L", Kind: proto.NodeKindAgent, Label: "Root task", ParentID: new("user"), Agent: lead,
			SessionID: &sc.root, SessionStatus: &review, SessionTitle: new("Root task"),
			MessageCount: new(uint32(6)), ToolCallCount: new(uint32(2)),
		},
		{
			// Only a session's lead carries the session.
			ID: "agent:S", Kind: proto.NodeKindAgent, Label: "Explore the code", ParentID: new("agent:L"),
			Agent: sub, SessionID: &sc.root, MessageCount: new(uint32(0)), ToolCallCount: new(uint32(1)),
		},
		{
			ID: "agent:CL", Kind: proto.NodeKindAgent, Label: "Docs child", ParentID: new("agent:L"), Agent: child,
			SessionID: &sc.child, SessionStatus: &review, SessionTitle: new("Docs child"),
			MessageCount: new(uint32(5)), ToolCallCount: new(uint32(0)),
		},
		// One node per registry repo, with the strongest mode it was attached in.
		{ID: "repo:repo-api", Kind: proto.NodeKindRepo, Label: "api", RepoID: new("repo-api"), RepoMode: &write},
		{ID: "repo:repo-docs", Kind: proto.NodeKindRepo, Label: "docs", RepoID: new("repo-docs"), RepoMode: &write},
	} {
		got := *nodeOf(t, graph, want.ID)
		if (got.Activity != nil) != (got.Agent != nil) {
			t.Errorf("%s has the activity %v", got.ID, got.Activity)
		}
		got.Activity = nil
		same(t, got, want)
	}

	type shape struct {
		id    string
		kind  proto.EdgeKind
		count uint32
		label string
	}
	var shapes []shape
	for _, edge := range graph.Edges {
		if edge.ID != string(edge.Kind)+":"+edge.From+":"+edge.To {
			t.Errorf("%s goes from %s to %s", edge.ID, edge.From, edge.To)
		}
		nodeOf(t, graph, edge.From)
		nodeOf(t, graph, edge.To)
		if edge.LastTS < graph.FromTS || edge.LastTS > graph.ToTS {
			t.Errorf("%s is out of range", edge.ID)
		}
		shapes = append(shapes, shape{edge.ID, edge.Kind, edge.Count, *edge.Label})
	}
	if want := []shape{
		// Files changed: counted, labelled with the newest path.
		{"changed:agent:CL:repo:repo-docs", proto.EdgeKindChanged, 2, "index.md"},
		{"changed:agent:L:repo:repo-api", proto.EdgeKindChanged, 1, "src/a.rs"},
		{"changed:agent:S:repo:repo-api", proto.EdgeKindChanged, 1, "src/b.rs"},
		{"changed:user:repo:repo-api", proto.EdgeKindChanged, 1, "README.md"},
		// The first line that says something.
		{"dispatched:agent:L:agent:CL", proto.EdgeKindDispatched, 1, "Write the docs"},
		{"message:agent:CL:agent:L", proto.EdgeKindMessage, 1, "Half way"},
		// Two notes one way are one edge: its label is the newest, cut to fit.
		{"message:agent:L:agent:CL", proto.EdgeKindMessage, 2, longNote[:79] + "…"},
		{"message:agent:L:user", proto.EdgeKindMessage, 1, "FYI"},
		{"report:agent:CL:agent:L", proto.EdgeKindReport, 1, "Done."},
		{"spawned:agent:L:agent:S", proto.EdgeKindSpawned, 1, "Explore the code"},
	}; !slices.Equal(shapes, want) {
		t.Errorf("got  %+v\nwant %+v", shapes, want)
	}
	if sent := edgeOf(t, graph, "dispatched:agent:L:agent:CL").LastTS; sent <= sc.moments[1] || sent > sc.moments[2] {
		t.Errorf("dispatched at %d, not in %v", sent, sc.moments)
	}
	_, err := s.Graph(ctx, unknownID, nil)
	wantKind(t, err, core.NotFound)
}

func TestAGraphInThePastHoldsOnlyWhatHadHappenedByThen(t *testing.T) {
	s := open(t, t.TempDir())
	sc := newScene(s)
	at := func(moment int) *proto.Graph { return graphAt(s, sc.root, sc.moments[moment]) }
	isRunning := func(graph *proto.Graph, id string) {
		t.Helper()
		node := nodeOf(t, graph, id)
		if node.Agent.Status != proto.AgentStatusRunning || *node.SessionStatus != proto.SessionStatusRunning {
			t.Errorf("%s is %s in a session %s", id, node.Agent.Status, *node.SessionStatus)
		}
	}

	// The lead made its first change; nobody else exists yet.
	first := at(0)
	same(t, first.At, sc.moments[0])
	same(t, nodeIDs(first), []string{"user", "agent:L", "repo:repo-api", "repo:repo-docs"})
	same(t, edgeIDs(first), []string{"changed:agent:L:repo:repo-api"})
	isRunning(first, "agent:L")
	// Read-only then: the child that writes to it comes later.
	same(t, nodeOf(t, first, "repo:repo-docs").RepoMode, proto.RepoModeRead)

	// The subagent came and went.
	second := at(1)
	same(t, nodeIDs(second)[:3], []string{"user", "agent:L", "agent:S"})
	if sub := nodeOf(t, second, "agent:S"); sub.Agent.Status != proto.AgentStatusDone || sub.SessionStatus != nil {
		t.Errorf("the subagent is %s, its session %v", sub.Agent.Status, sub.SessionStatus)
	}
	same(t, edgeIDs(second), []string{
		"changed:agent:L:repo:repo-api", "changed:agent:S:repo:repo-api", "spawned:agent:L:agent:S",
	})

	// The brief is sent, but the child's agent has not started: an edge needs both its ends.
	third := at(2)
	same(t, nodeIDs(third), nodeIDs(second))
	same(t, edgeIDs(third), edgeIDs(second))

	// Now it has, and the dispatch shows; its session is running.
	fourth := at(3)
	isRunning(fourth, "agent:CL")
	isRunning(fourth, "agent:L")
	edgeOf(t, fourth, "dispatched:agent:L:agent:CL")
	if slices.ContainsFunc(edgeIDs(fourth), func(id string) bool { return strings.HasPrefix(id, "message:") }) {
		t.Errorf("a message shows too early: %v", edgeIDs(fourth))
	}
	same(t, nodeOf(t, fourth, "repo:repo-docs").RepoMode, proto.RepoModeWrite)
	same(t, []int64{fourth.FromTS, fourth.ToTS}, []int64{first.FromTS, first.ToTS})

	// The newest moment is the present; outside the tree's range the moment is clamped.
	now := graphOf(s, sc.root)
	same(t, at(4), now)
	same(t, graphAt(s, sc.root, math.MaxInt64), now)
	earliest := graphAt(s, sc.root, now.FromTS)
	for _, before := range []int64{0, -5, now.FromTS - 1} {
		clamped := graphAt(s, sc.root, before)
		same(t, clamped.At, now.FromTS)
		same(t, clamped, earliest)
	}
	if earliest.Nodes[0].ID != "user" || len(earliest.Edges) != 0 {
		t.Errorf("at the very start: %v %v", nodeIDs(earliest), edgeIDs(earliest))
	}
}

// spanShape is a span without its times; status is empty for none.
type spanShape struct {
	kind   proto.SpanKind
	title  string
	status proto.ItemStatus
	ended  bool
}

func spansOf(t *testing.T, timeline *proto.Timeline, agentID string) []proto.TimelineSpan {
	t.Helper()
	for i := range timeline.Lanes {
		if timeline.Lanes[i].Agent.ID == agentID {
			return timeline.Lanes[i].Spans
		}
	}
	t.Fatalf("no lane of %s", agentID)
	return nil
}

func wantSpans(t *testing.T, spans []proto.TimelineSpan, want ...spanShape) {
	t.Helper()
	var got []spanShape
	for _, span := range spans {
		shape := spanShape{kind: span.Kind, title: span.Title, ended: span.End != nil}
		if span.Status != nil {
			shape.status = *span.Status
		}
		got = append(got, shape)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}

func TestTheTimelineHasALanePerAgentSpansThatNestAndArrowsBetweenLanes(t *testing.T) {
	s := open(t, t.TempDir())
	sc := newScene(s)
	timeline := must(s.Timeline(ctx, sc.child))
	same(t, must(s.Timeline(ctx, sc.root)), timeline)
	graph := graphOf(s, sc.root)
	same(t, []any{timeline.RootSessionID, timeline.FromTS, timeline.ToTS}, []any{sc.root, graph.FromTS, graph.ToTS})

	// A parent before its children, siblings by start time.
	var lanes [][3]string
	for _, lane := range timeline.Lanes {
		lanes = append(lanes, [3]string{lane.Agent.ID, *lane.ParentID, lane.SessionID})
	}
	same(t, lanes, [][3]string{{"L", "user", sc.root}, {"S", "agent:L", sc.root}, {"CL", "agent:L", sc.child}})

	lead := spansOf(t, timeline, "L")
	wantSpans(t, lead,
		spanShape{proto.SpanKindTurn, "message 1", "", true},
		spanShape{proto.SpanKindTool, "src/a.rs", proto.ItemStatusCompleted, true},
		spanShape{proto.SpanKindTool, "Explore the code", proto.ItemStatusCompleted, true},
		spanShape{proto.SpanKindWaiting, "Waiting for an answer", "", true})
	// A turn runs from the input that started it to the end of the turn.
	same(t, []int64{lead[0].Start, *lead[0].End}, []int64{sc.prompt.TS, sc.leadIdle.TS})
	if lead[0].ToolKind != nil || *lead[1].ToolKind != proto.ToolKindEdit {
		t.Errorf("tool kinds %v and %v", lead[0].ToolKind, lead[1].ToolKind)
	}
	for _, lane := range timeline.Lanes {
		ids := make(map[string]bool)
		for i, span := range lane.Spans {
			ids[span.ID] = true
			if i > 0 && span.Start < lane.Spans[i-1].Start {
				t.Errorf("%s starts before the span it follows", span.Title)
			}
			if span.Kind == proto.SpanKindTurn {
				continue
			}
			if *span.End <= span.Start {
				t.Errorf("%s is empty", span.Title)
			}
			if !slices.ContainsFunc(lane.Spans, func(turn proto.TimelineSpan) bool {
				return turn.Kind == proto.SpanKindTurn && turn.Start <= span.Start && *span.End <= *turn.End
			}) {
				t.Errorf("%s is outside every turn", span.Title)
			}
		}
		if len(ids) != len(lane.Spans) {
			t.Errorf("%d ids for %d spans", len(ids), len(lane.Spans))
		}
	}

	// A subagent's one turn is its whole life, named by what it was asked.
	sub := spansOf(t, timeline, "S")
	wantSpans(t, sub,
		spanShape{proto.SpanKindTurn, "Explore the code", "", true},
		spanShape{proto.SpanKindTool, "src/b.rs", proto.ItemStatusFailed, true})
	if lead[2].Start > sub[0].Start || *sub[0].End > *lead[2].End {
		t.Error("the subagent's turn is outside the call that ran it")
	}
	// A child's first turn starts with its brief.
	child := spansOf(t, timeline, "CL")
	wantSpans(t, child, spanShape{proto.SpanKindTurn, "Write the docs", "", true})
	same(t, child[0].Start, sc.brief.TS)

	l, sID, cl := new("L"), new("S"), new("CL")
	arrows := slices.Clone(timeline.Arrows)
	for i := range arrows {
		if i > 0 && arrows[i].TS < timeline.Arrows[i-1].TS {
			t.Errorf("%s comes before the arrow it follows", arrows[i].ID)
		}
		arrows[i].TS = 0
	}
	same(t, arrows, []proto.TimelineArrow{
		{ID: "spawned:S", Kind: proto.EdgeKindSpawned, FromAgentID: l, ToAgentID: sID, Label: new("Explore the code")},
		{ID: "message:m-dispatch", Kind: proto.EdgeKindDispatched, FromAgentID: l, ToAgentID: cl, Label: new("Write the docs")},
		{ID: "message:m-up", Kind: proto.EdgeKindMessage, FromAgentID: cl, ToAgentID: l, Label: new("Half way")},
		{ID: "message:m-user", Kind: proto.EdgeKindMessage, FromAgentID: l, Label: new("FYI")},
		{ID: "message:m-down-1", Kind: proto.EdgeKindMessage, FromAgentID: l, ToAgentID: cl, Label: new("First note")},
		{ID: "message:m-down-2", Kind: proto.EdgeKindMessage, FromAgentID: l, ToAgentID: cl, Label: new(longNote[:79] + "…")},
		{ID: "message:m-report", Kind: proto.EdgeKindReport, FromAgentID: cl, ToAgentID: l, Label: new("Done.")},
	})
	if sent := timeline.Arrows[1].TS; sent <= sc.moments[1] || sent > sc.moments[2] {
		t.Errorf("dispatched at %d, not in %v", sent, sc.moments)
	}
	_, err := s.Timeline(ctx, unknownID)
	wantKind(t, err, core.NotFound)
}

func TestOpenSpansHaveNoEndAndAQueuedInputStartsItsTurnWhereTheLastOneEnded(t *testing.T) {
	s := open(t, t.TempDir())
	id := create(s, "p").ID
	first := add(s, id, "", message("message 1"))
	add(s, id, "", status(proto.SessionStatusRunning))
	// The setup command of a repo: nobody's tool call, so in nobody's lane.
	add(s, id, "", started("setup-1", proto.ToolKindExecute, "make deps"))
	// Nothing to show before an agent exists.
	if empty := must(s.Timeline(ctx, id)); len(empty.Lanes)+len(empty.Arrows) != 0 {
		t.Errorf("a timeline without agents: %s", wire(empty))
	}
	same(t, nodeIDs(graphOf(s, id)), []string{"user"})

	addAfter(s, id, "", first.ID, spawned(agent("L", id)))
	add(s, id, "L", started("i1", proto.ToolKindExecute, "cargo test"))
	add(s, id, "", waiting("permission"))
	// A message sent while the turn runs waits for it.
	queued := add(s, id, "", message("message 2"))
	wantSpans(t, spansOf(t, must(s.Timeline(ctx, id)), "L"),
		spanShape{proto.SpanKindTurn, "message 1", "", false},
		spanShape{proto.SpanKindTool, "cargo test", proto.ItemStatusRunning, false},
		spanShape{proto.SpanKindWaiting, "Waiting for permission", "", false})

	tick()
	add(s, id, "", status(proto.SessionStatusRunning))
	// The turn ends with a call the agent never completed: it ends with it.
	ended := add(s, id, "L", agentStatus(proto.AgentStatusIdle))
	addAfter(s, id, "L", queued.ID, agentStatus(proto.AgentStatusRunning))
	tick()
	lead := spansOf(t, must(s.Timeline(ctx, id)), "L")
	wantSpans(t, lead,
		spanShape{proto.SpanKindTurn, "message 1", "", true},
		spanShape{proto.SpanKindTool, "cargo test", proto.ItemStatusFailed, true},
		spanShape{proto.SpanKindWaiting, "Waiting for permission", "", true},
		spanShape{proto.SpanKindTurn, "message 2", "", false})
	// The second turn does not start where the message was sent: the agent was busy until then.
	same(t, []int64{*lead[0].End, *lead[1].End, lead[3].Start}, []int64{ended.TS, ended.TS, ended.TS})
	if queued.TS >= ended.TS || !strings.HasPrefix(lead[3].ID, "turn:") {
		t.Errorf("queued at %d, ended at %d, span %s", queued.TS, ended.TS, lead[3].ID)
	}
}

func TestAStartingAgentKeepsItsTurnAndAWaitWithoutAReasonIsPlainWaiting(t *testing.T) {
	s := open(t, t.TempDir())
	id := create(s, "w").ID
	first := add(s, id, "", message("message 1"))
	addAfter(s, id, "", first.ID, spawned(agent("L", id)))
	add(s, id, "L", agentStatus(proto.AgentStatusStarting))
	add(s, id, "", status(proto.SessionStatusWaiting))
	wantSpans(t, spansOf(t, must(s.Timeline(ctx, id)), "L"),
		spanShape{proto.SpanKindTurn, "message 1", "", false}, spanShape{proto.SpanKindWaiting, "Waiting", "", false})
}

const toolCalls = 21

// largeTree is 20 sessions and 5,000 events, shaped like real ones: turns of streamed text, tool
// calls, file changes, a subagent and messages.
func largeTree(s *Store) (root string) {
	root = create(s, "root").ID
	sessions := []string{root}
	for i := 1; i < 20; i++ {
		child := dispatched(root, fmt.Sprintf("child %d", i), "lead-0", fmt.Sprintf("lead-%d", i), fmt.Sprintf("dispatch-%d", i))
		sessions = append(sessions, must(s.CreateSession(ctx, child)).ID)
	}
	for i, id := range sessions {
		lead, sub := fmt.Sprintf("lead-%d", i), fmt.Sprintf("sub-%d", i)
		top, own := end{root, "lead-0"}, end{id, lead}
		add(s, id, "", status(proto.SessionStatusQueued))
		var prompt *proto.Event
		if i == 0 {
			prompt = add(s, id, "", message("message 0"))
		} else {
			prompt = send(s, letter(fmt.Sprintf("dispatch-%d", i), proto.MessageKindDispatch, top, own, "do it"))
		}
		add(s, id, "", status(proto.SessionStatusRunning))
		add(s, id, "", viewRepo(id+"-api", id, "repo-api", proto.RepoModeWrite))
		addAfter(s, id, "", prompt.ID, spawned(agent(lead, id)))
		call := add(s, id, lead, started("task", proto.ToolKindTask, "Look around"))
		addAfter(s, id, "", call.ID, helper(sub, id, lead, "explorer"))
		add(s, id, sub, agentStatus(proto.AgentStatusDone))
		add(s, id, lead, completed("task", proto.ToolKindTask, "Look around"))
		// Twelve events a tool call: with the dozen around them, over 250 a session.
		for step := range toolCalls {
			item, path := fmt.Sprintf("item-%d", step), fmt.Sprintf("src/file%d.rs", step)
			add(s, id, lead, started(item, proto.ToolKindEdit, path))
			for chunk := range 9 {
				add(s, id, lead, outputDelta(item, fmt.Sprintf("chunk %d\n", chunk)))
			}
			add(s, id, lead, completed(item, proto.ToolKindEdit, path))
			add(s, id, lead, changed(id+"-api", path))
		}
		add(s, id, lead, agentStatus(proto.AgentStatusIdle))
		add(s, id, "", status(proto.SessionStatusReview))
		if i > 0 {
			send(s, letter(fmt.Sprintf("report-%d", i), proto.MessageKindReport, own, top, "done"))
		}
	}
	return root
}

func TestTheGraphAndTheTimelineOfALargeTreeAreReadQuickly(t *testing.T) {
	s := open(t, t.TempDir())
	root := largeTree(s)
	sessions := must(s.Sessions(ctx))
	events := uint64(0)
	for i := range sessions {
		events += sessions[i].HeadSeq
	}
	if len(sessions) != 20 || events < 5000 {
		t.Fatalf("%d sessions, %d events", len(sessions), events)
	}
	graph, timeline := graphOf(s, root), must(s.Timeline(ctx, root))
	changes, spans := uint32(0), 0
	for _, edge := range graph.Edges {
		if edge.Kind == proto.EdgeKindChanged {
			changes += edge.Count
		}
	}
	for _, lane := range timeline.Lanes {
		spans += len(lane.Spans)
	}
	same(t, []int{len(graph.Nodes), len(graph.Edges), int(changes), len(timeline.Lanes), len(timeline.Arrows), spans},
		[]int{
			// The user, 20 leads, 20 subagents and the one repo they all share.
			42, 20 + 19 + 19 + 20, 20 * toolCalls, 40, 20 + 19 + 19,
			// Per session: the lead's turn, its calls and the one that ran the subagent, and the
			// subagent's turn.
			20*(2+toolCalls) + 20,
		})

	// The target is 50 ms a request (the "Graph and timeline" task of M3). The bound is ten times
	// that, so that only a change of order fails it, not a slow machine.
	const bound, rounds = 500 * time.Millisecond, 10
	middle := (graph.FromTS + graph.ToTS) / 2
	start := time.Now()
	for range rounds {
		graphOf(s, root)
		graphAt(s, root, middle)
	}
	perGraph := time.Since(start) / (2 * rounds)
	start = time.Now()
	for range rounds {
		must(s.Timeline(ctx, root))
	}
	perTimeline := time.Since(start) / rounds
	t.Logf("graph: %v a request, timeline: %v a request, over %d events", perGraph, perTimeline, events)
	if perGraph > bound || perTimeline > bound {
		t.Errorf("too slow: a graph took %v, a timeline %v", perGraph, perTimeline)
	}
}

func TestTheViewsAreTheSameAfterTheIndexIsRebuiltFromTheLogs(t *testing.T) {
	s := open(t, t.TempDir())
	sc := newScene(s)
	views := func(s *Store) (all []any) {
		for _, moment := range sc.moments {
			all = append(all, graphAt(s, sc.root, moment))
		}
		return append(all, graphOf(s, sc.child), must(s.Timeline(ctx, sc.root)), must(s.Timeline(ctx, sc.child)))
	}
	before := views(s)
	if open := must(s.OpenQuestions(ctx, nil)); len(open) != 0 {
		t.Errorf("open questions: %+v", open)
	}
	s = rebuilt(t, s)
	same(t, views(s), before)
	// The child is still a child.
	child := detailOf(s, sc.child).Session
	same(t, []any{child.ParentSessionID, child.RootSessionID}, []string{sc.root, sc.root})
	same(t, must(s.Setup(ctx, sc.child)).Dispatch.LeadAgentID, "CL")
}

func TestQuestionsAreProjectedAsOpenUntilTheyAreAnswered(t *testing.T) {
	s := open(t, t.TempDir())
	id := create(s, "p").ID
	asked := add(s, id, "L", &proto.EventQuestionAsked{
		Question: proto.Question{ID: "q1", Text: "Which color?", Options: []string{"blue"}},
	})
	wantAnswered := func(question string, answered, found bool) {
		t.Helper()
		gotAnswered, gotFound, err := s.QuestionAnswered(ctx, id, question)
		check(t, err)
		if gotAnswered != answered || gotFound != found {
			t.Errorf("%s: answered %v, found %v", question, gotAnswered, gotFound)
		}
	}
	wantAnswered("q1", false, true)
	wantAnswered("q2", false, false)
	want := []OpenQuestion{{SessionID: id, QuestionID: "q1", AgentID: new("L"), EventID: asked.ID}}
	same(t, must(s.OpenQuestions(ctx, &id)), want)
	same(t, must(s.OpenQuestions(ctx, nil)), want)

	add(s, id, "L", &proto.EventQuestionAnswered{QuestionID: "q1", Answer: "blue", By: proto.DecisionSourceUser})
	wantAnswered("q1", true, true)
	if open := must(s.OpenQuestions(ctx, nil)); len(open) != 0 {
		t.Errorf("still open: %+v", open)
	}
}

func leadActivity(t *testing.T, s *Store, sessionID string) *proto.AgentActivity {
	t.Helper()
	for _, member := range must(s.Team(ctx, sessionID, DisplayCost)) {
		if member.SessionID == sessionID && member.Activity != nil {
			return member.Activity
		}
	}
	t.Fatal("the lead has no activity")
	return nil
}

func TestAnAgentActivityHasItsOpenToolsItsLastOutputAndTheSessionsItWaitsFor(t *testing.T) {
	s := open(t, t.TempDir())
	root := create(s, "plan").ID
	first := add(s, root, "", message("message 1"))
	add(s, root, "", status(proto.SessionStatusRunning))
	addAfter(s, root, "", first.ID, spawned(agent("L", root)))

	// Two open calls: the oldest one shows, with how many are open.
	test := add(s, root, "L", started("i1", proto.ToolKindExecute, "cargo test"))
	tick()
	long := add(s, root, "L", started("i2", proto.ToolKindSearch, strings.Repeat("é", 300)))
	same(t, leadActivity(t, s, root), proto.AgentActivity{
		Running:   &proto.RunningTool{Kind: proto.ToolKindExecute, Title: "cargo test", StartedAt: test.TS},
		OpenTools: 2, LastOutputAt: &long.TS, TurnStartedAt: &first.TS,
	})

	// The oldest ends: the next one shows, its title cut.
	tick()
	ended := add(s, root, "L", completed("i1", proto.ToolKindExecute, "cargo test"))
	one := proto.AgentActivity{
		Running:   &proto.RunningTool{Kind: proto.ToolKindSearch, Title: strings.Repeat("é", 120) + "…", StartedAt: long.TS},
		OpenTools: 1, LastOutputAt: &ended.TS, TurnStartedAt: &first.TS,
	}
	same(t, leadActivity(t, s, root), one)
	// The graph carries the same thing on the agent's node.
	same(t, nodeOf(t, graphOf(s, root), "agent:L").Activity, one)

	// A child session is dispatched while the lead works: no waiting yet.
	docs := dispatched(root, "Write the docs", "L", "CL", "m-dispatch")
	docs.Role = new("coder")
	child := must(s.CreateSession(ctx, docs)).ID
	add(s, child, "", status(proto.SessionStatusRunning))
	same(t, leadActivity(t, s, root).WaitingFor, []proto.WaitedOn{})

	// The lead's turn ends: it waits for the running child.
	tick()
	add(s, root, "L", agentStatus(proto.AgentStatusIdle))
	add(s, root, "", status(proto.SessionStatusReview))
	idle := leadActivity(t, s, root)
	if idle.OpenTools != 0 || idle.TurnStartedAt != nil {
		t.Errorf("an idle lead: %s", wire(idle))
	}
	same(t, idle.WaitingFor, []proto.WaitedOn{{SessionID: child, Role: new("coder"), Title: "Write the docs"}})

	// The child reached its own end: nothing is left to wait for.
	add(s, child, "", status(proto.SessionStatusReview))
	same(t, leadActivity(t, s, root).WaitingFor, []proto.WaitedOn{})

	// A graph in the past says nothing about what happens now.
	for _, node := range graphAt(s, root, first.TS).Nodes {
		if node.Activity != nil {
			t.Errorf("%s has an activity", node.ID)
		}
	}
}

func TestAFailureAndTheEndOfATurnAreDatedAndSurviveAReindex(t *testing.T) {
	s := open(t, t.TempDir())
	root := create(s, "plan")
	r := root.ID
	turnsTo := func(id string, to proto.AgentStatus) int64 {
		tick()
		return add(s, r, id, agentStatus(to)).TS
	}
	add(s, r, "", status(proto.SessionStatusRunning))
	add(s, r, "", spawned(agent("L", r)))
	for _, id := range []string{"cmd", "retried"} {
		add(s, r, "", helper(id, r, "L", "shell"))
	}
	child := must(s.CreateSession(ctx, newChild(root))).ID
	add(s, child, "", status(proto.SessionStatusRunning))
	sessionFailures := func() map[string]*int64 {
		failures := make(map[string]*int64)
		for _, member := range must(s.Team(ctx, r, DisplayCost)) {
			failures[member.SessionID] = member.FailedAt
		}
		return failures
	}
	none := map[string]*int64{r: nil, child: nil}
	same(t, sessionFailures(), none)
	same(t, leadActivity(t, s, r).LastTurnEndedAt, nil)

	// A command has no output: only its own end says when it failed.
	ended := turnsTo("L", proto.AgentStatusIdle)
	commandFailed := turnsTo("cmd", proto.AgentStatusFailed)
	turnsTo("retried", proto.AgentStatusFailed)
	turnsTo("retried", proto.AgentStatusRunning)
	childFailed := add(s, child, "", status(proto.SessionStatusFailed)).TS
	// The next turn runs: the last one that ended is still the first.
	turnsTo("L", proto.AgentStatusRunning)

	wantDates := func() {
		t.Helper()
		same(t, sessionFailures(), map[string]*int64{r: nil, child: &childFailed})
		lead := leadActivity(t, s, r)
		if lead.TurnStartedAt == nil {
			t.Error("the lead's turn does not run")
		}
		graph := graphOf(s, r)
		command, retried := nodeOf(t, graph, "agent:cmd").Activity, nodeOf(t, graph, "agent:retried").Activity
		same(t, []*int64{lead.LastTurnEndedAt, lead.FailedAt, command.LastTurnEndedAt, command.FailedAt, retried.FailedAt},
			[]*int64{&ended, nil, &commandFailed, &commandFailed, nil})
	}
	wantDates()
	s = rebuilt(t, s)
	wantDates()

	// Continued, the child has no failure any more.
	add(s, child, "", status(proto.SessionStatusRunning))
	same(t, sessionFailures(), none)
}
