package store

import (
	"cmp"
	"math"
	"slices"
	"strings"

	"calin/internal/core"
	"calin/internal/proto"
)

// The graph and the timeline are read from the index alone, never from a log: a few small queries
// per session of the tree, however long the logs are.

const (
	userNode  = "user"
	userLabel = "You"
)

func agentNode(agentID string) string { return "agent:" + agentID }

func repoNode(repoID string) string { return "repo:" + repoID }

// participant is the node of an agent, or the user's when there is none.
func participant(agentID *string) string {
	if agentID == nil {
		return userNode
	}
	return agentNode(*agentID)
}

type treeSession struct {
	id, title string
	parent    *string
}

// tree is the sessions that share a root, oldest first, and the time they span.
type tree struct {
	root     string
	sessions []treeSession
	from, to int64
}

type treeAgent struct {
	proto.Agent
	spawnedAt int64
	// spawnEvent is the id of the `agent_spawned` event. Event ids sort in the order they were
	// written, which orders what happened within one millisecond.
	spawnEvent string
	// label is what a subagent was asked to do.
	label *string
	// under is the agent it hangs under; nil for the user.
	under *string
}

// sentMessage is a message as its sender's log has it.
type sentMessage struct {
	id          string
	kind        proto.MessageKind
	from        *string
	toSessionID string
	to          *string
	label       string
	ts          int64
	eventID     string
}

func readTree(db *database, sessionID string) (*tree, error) {
	var t tree
	var createdAt int64
	found, err := db.queryOne("SELECT root_session_id, created_at FROM sessions WHERE id = ?1",
		func(r *row) { t.root, createdAt = r.text(0), r.integer(1) }, text(sessionID))
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, core.SessionNotFound(sessionID)
	}
	var from, to *int64
	err = db.query(`SELECT s.id, s.title, s.parent_session_id, s.updated_at, s.head_seq, 
         (SELECT ts FROM events WHERE session_id = s.id AND seq = 1) 
         FROM sessions s WHERE s.root_session_id = ?1 ORDER BY s.created_at, s.id`, func(r *row) bool {
		t.sessions = append(t.sessions, treeSession{r.text(0), r.text(1), r.optionalText(2)})
		if r.unsigned(4) == 0 {
			return true
		}
		if first := r.optionalInteger(5); first != nil && (from == nil || *first < *from) {
			from = first
		}
		if last := r.integer(3); to == nil || last > *to {
			to = &last
		}
		return true
	}, text(t.root))
	// A tree without a single event spans the moment its root was created.
	t.from = createdAt
	if from != nil {
		t.from = *from
	}
	t.to = t.from
	if to != nil {
		t.to = max(*to, t.from)
	}
	return &t, err
}

// perSession is what the query finds for each session of the tree, one session after the other.
// ?1 is the session and ?2 is until.
func perSession[T any](db *database, t *tree, sql string, until int64, read func(*row) T) ([]T, error) {
	var all []T
	for i := range t.sessions {
		err := db.query(sql, func(r *row) bool {
			all = append(all, read(r))
			return true
		}, text(t.sessions[i].id), integer(until))
		if err != nil {
			return nil, err
		}
	}
	return all, nil
}

// treeAgents are the agents spawned by until, as the index has them now.
func treeAgents(db *database, t *tree, until int64) ([]treeAgent, error) {
	return perSession(db, t, `SELECT a.id, a.session_id, a.parent_agent_id, a.kind, a.role, a.runner, a.model, 
         a.status, a.cost_usd, a.tokens_in, a.tokens_out, a.native_session_id, a.effort, 
         a.team_role, a.spawned_ts, a.label, e.id FROM agents a 
         LEFT JOIN events e ON e.session_id = a.session_id AND e.seq = a.spawned_seq 
         WHERE a.session_id = ?1 AND a.spawned_ts <= ?2 ORDER BY a.spawned_seq, a.id`, until,
		func(r *row) treeAgent {
			agent := treeAgent{Agent: agentFromRow(r), spawnedAt: r.integer(14), label: r.optionalText(15)}
			if event := r.optionalText(16); event != nil {
				agent.spawnEvent = *event
			}
			return agent
		})
}

// rewindAgents sets each agent's status and totals to what they were at until.
func rewindAgents(db *database, t *tree, until int64, agents []treeAgent) error {
	byID := make(map[string]*treeAgent, len(agents))
	for i := range agents {
		agent := &agents[i]
		byID[agent.ID] = agent
		// Totals only ever come from events: an agent that reported none has none.
		agent.CostUSD, agent.TokensIn, agent.TokensOut = 0, 0, 0
	}
	for i := range t.sessions {
		err := db.query(`SELECT agent_id, status, cost_usd, tokens_in, tokens_out FROM agent_states 
             WHERE session_id = ?1 AND ts <= ?2 ORDER BY seq`, func(r *row) bool {
			agent := byID[r.text(0)]
			if agent == nil {
				return true
			}
			if status := optionalWireName[proto.AgentStatus](r, 1); status != nil {
				agent.Status = *status
			}
			if !r.isNull(2) {
				agent.CostUSD, agent.TokensIn, agent.TokensOut = r.double(2), r.unsigned(3), r.unsigned(4)
			}
			return true
		}, text(t.sessions[i].id), integer(until))
		if err != nil {
			return err
		}
	}
	return nil
}

// sentMessages are what the tree's agents sent by until, per session in log order.
func sentMessages(db *database, t *tree, until int64) ([]sentMessage, error) {
	return perSession(db, t, `SELECT id, kind, from_agent_id, to_session_id, to_agent_id, label, ts, event_id 
         FROM messages WHERE session_id = ?1 AND sent = 1 AND ts <= ?2 ORDER BY seq`, until,
		func(r *row) sentMessage {
			return sentMessage{
				r.text(0), proto.MessageKind(r.text(1)), r.optionalText(2), r.text(3), r.optionalText(4),
				r.text(5), r.integer(6), r.text(7),
			}
		})
}

// spawnOrder puts a parent before its children and siblings by start time.
func spawnOrder(t *tree, agents []treeAgent, messages []sentMessage) []treeAgent {
	hang(t, agents, messages)
	children := make(map[string][]*treeAgent)
	for i := range agents {
		parent := participant(agents[i].under)
		children[parent] = append(children[parent], &agents[i])
	}
	for _, siblings := range children {
		slices.SortFunc(siblings, func(a, b *treeAgent) int {
			return cmp.Or(cmp.Compare(a.spawnedAt, b.spawnedAt), strings.Compare(a.spawnEvent, b.spawnEvent),
				strings.Compare(a.ID, b.ID))
		})
	}
	ordered := make([]treeAgent, 0, len(agents))
	var visit func(node string)
	visit = func(node string) {
		for _, agent := range children[node] {
			ordered = append(ordered, *agent)
			visit(agentNode(agent.ID))
		}
	}
	visit(userNode)
	return ordered
}

// hang finds the agent each agent hangs under. A session's lead hangs under the agent that
// dispatched the session, or else the lead of the parent session; any other agent under its
// parent, or else its lead.
func hang(t *tree, agents []treeAgent, messages []sentMessage) {
	known := make(map[string]bool, len(agents))
	for i := range agents {
		known[agents[i].ID] = true
	}
	leads := leadsOf(agents)
	dispatchers := make(map[string]*string)
	for i := range messages {
		message := &messages[i]
		if message.kind == proto.MessageKindDispatch && message.from != nil && dispatchers[message.toSessionID] == nil {
			dispatchers[message.toSessionID] = message.from
		}
	}
	parentSessions := make(map[string]*string, len(t.sessions))
	for _, session := range t.sessions {
		parentSessions[session.id] = session.parent
	}
	for i := range agents {
		agent := &agents[i]
		candidates := [2]*string{agent.ParentAgentID, leads[agent.SessionID]}
		if lead := leads[agent.SessionID]; lead != nil && *lead == agent.ID {
			candidates = [2]*string{dispatchers[agent.SessionID]}
			if parent := parentSessions[agent.SessionID]; parent != nil {
				candidates[1] = leads[*parent]
			}
		}
		for _, id := range candidates {
			if id != nil && *id != agent.ID && known[*id] {
				agent.under = id
				break
			}
		}
	}
}

// leadsOf gives each session's lead: its first agent, in the order given, with a process of its
// own.
func leadsOf(agents []treeAgent) map[string]*string {
	leads := make(map[string]*string)
	for i := range agents {
		agent := &agents[i]
		if agent.Kind == proto.AgentKindProcess && leads[agent.SessionID] == nil {
			leads[agent.SessionID] = new(agent.ID)
		}
	}
	return leads
}

// graphEdges holds one edge per kind and direction between two nodes, counting what it stands for.
type graphEdges map[string]*proto.GraphEdge

func (edges graphEdges) add(kind proto.EdgeKind, from, to string, ts int64, label string) {
	id := string(kind) + ":" + from + ":" + to
	edge := edges[id]
	if edge == nil {
		edge = &proto.GraphEdge{ID: id, From: from, To: to, Kind: kind, LastTS: ts}
		edges[id] = edge
	}
	edge.Count++
	if ts >= edge.LastTS {
		edge.LastTS, edge.Label = ts, nonEmpty(label)
	}
}

func (edges graphEdges) sorted() []proto.GraphEdge {
	all := make([]proto.GraphEdge, 0, len(edges))
	for _, edge := range edges {
		all = append(all, *edge)
	}
	slices.SortFunc(all, func(a, b proto.GraphEdge) int { return strings.Compare(a.ID, b.ID) })
	return all
}

func nonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func messageEdge(kind proto.MessageKind) proto.EdgeKind {
	switch kind {
	case proto.MessageKindDispatch:
		return proto.EdgeKindDispatched
	case proto.MessageKindNote:
		return proto.EdgeKindMessage
	case proto.MessageKindReport:
		return proto.EdgeKindReport
	case proto.MessageKindQuestion:
		return proto.EdgeKindQuestion
	}
	return proto.EdgeKindMessage
}

// readGraph is the graph of the session's tree as of at, clamped to the tree's time range, or as
// of now.
func readGraph(db *database, sessionID string, at *int64) (*proto.Graph, error) {
	t, err := readTree(db, sessionID)
	if err != nil {
		return nil, err
	}
	graph := &proto.Graph{RootSessionID: t.root, FromTS: t.from, ToTS: t.to, At: t.to}
	if at != nil {
		graph.At = min(max(*at, t.from), t.to)
	}
	agents, err := treeAgents(db, t, graph.At)
	if err != nil {
		return nil, err
	}
	if err := rewindAgents(db, t, graph.At, agents); err != nil {
		return nil, err
	}
	messages, err := sentMessages(db, t, graph.At)
	if err != nil {
		return nil, err
	}
	edges := make(graphEdges)
	graph.Nodes, err = agentNodes(db, t, graph.At, spawnOrder(t, agents, messages), messages, edges)
	if err != nil {
		return nil, err
	}
	repos, err := repoNodes(db, t, graph.At)
	if err != nil {
		return nil, err
	}
	graph.Nodes = append(graph.Nodes, repos...)

	// An edge needs both its ends: a message to an agent that had not started by then shows once
	// that agent does.
	present := make(map[string]bool, len(graph.Nodes))
	for i := range graph.Nodes {
		present[graph.Nodes[i].ID] = true
	}
	join := func(kind proto.EdgeKind, from *string, to string, ts int64, label string) {
		if from := participant(from); present[from] && present[to] {
			edges.add(kind, from, to, ts, label)
		}
	}
	for i := range messages {
		message := &messages[i]
		join(messageEdge(message.kind), message.from, participant(message.to), message.ts, message.label)
	}
	for i := range t.sessions {
		err := db.query(`SELECT f.agent_id, r.repo_id, f.path, f.ts FROM file_changes f 
             JOIN session_repos r ON r.id = f.session_repo_id AND r.session_id = f.session_id 
             WHERE f.session_id = ?1 AND f.ts <= ?2 ORDER BY f.seq`, func(r *row) bool {
			join(proto.EdgeKindChanged, r.optionalText(0), repoNode(r.text(1)), r.integer(3), r.text(2))
			return true
		}, text(t.sessions[i].id), integer(graph.At))
		if err != nil {
			return nil, err
		}
	}
	graph.Edges = edges.sorted()
	return graph, nil
}

// agentNodes is the user's node, then one per agent, and adds the edge of each subagent's spawn.
func agentNodes(db *database, t *tree, at int64, ordered []treeAgent, messages []sentMessage, edges graphEdges) ([]proto.GraphNode, error) {
	statuses, titles := make(map[string]proto.SessionStatus), make(map[string]string)
	for _, session := range t.sessions {
		statuses[session.id], titles[session.id] = proto.SessionStatusQueued, session.title
		_, err := db.queryOne(`SELECT status FROM session_states WHERE session_id = ?1 AND ts <= ?2 
             ORDER BY seq DESC LIMIT 1`, func(r *row) { statuses[session.id] = proto.SessionStatus(r.text(0)) },
			text(session.id), integer(at))
		if err != nil {
			return nil, err
		}
	}
	messageCounts := countMessages(messages)
	toolCalls := make(map[string]uint32)
	for i := range t.sessions {
		err := db.query(`SELECT agent_id, COUNT(*) FROM spans WHERE session_id = ?1 AND kind = 'tool' 
             AND start_ts <= ?2 GROUP BY agent_id`, func(r *row) bool {
			toolCalls[r.text(0)] = r.number(1)
			return true
		}, text(t.sessions[i].id), integer(at))
		if err != nil {
			return nil, err
		}
	}
	// What an agent does now says nothing about a moment in the past.
	var activity map[string]*proto.AgentActivity
	if at >= t.to {
		var err error
		if activity, err = activityOfTree(db, t.root); err != nil {
			return nil, err
		}
	}

	leads := leadsOf(ordered)
	nodes := make([]proto.GraphNode, 1, len(ordered)+1)
	nodes[0] = proto.GraphNode{ID: userNode, Kind: proto.NodeKindUser, Label: userLabel}
	for i := range ordered {
		agent := &ordered[i]
		node := proto.GraphNode{
			ID: agentNode(agent.ID), Kind: proto.NodeKindAgent, Label: agent.Role,
			ParentID: new(participant(agent.under)), Agent: &agent.Agent, SessionID: &agent.SessionID,
			MessageCount: new(messageCounts[agent.ID]), ToolCallCount: new(toolCalls[agent.ID]),
			Activity: activity[agent.ID],
		}
		if agent.label != nil && *agent.label != "" {
			node.Label = *agent.label
		}
		if lead := leads[agent.SessionID]; lead != nil && *lead == agent.ID {
			node.SessionStatus, node.SessionTitle = new(statuses[agent.SessionID]), new(titles[agent.SessionID])
			if *node.SessionTitle != "" {
				node.Label = *node.SessionTitle
			}
		}
		if agent.Kind == proto.AgentKindSubagent && agent.under != nil {
			edges.add(proto.EdgeKindSpawned, agentNode(*agent.under), node.ID, agent.spawnedAt, agent.task())
		}
		nodes = append(nodes, node)
	}
	return nodes, nil
}

// task is what a subagent was asked to do, or its role when it has no label.
func (agent *treeAgent) task() string {
	if agent.label != nil {
		return *agent.label
	}
	return agent.Role
}

// countMessages counts what each agent sent or received; a message to oneself counts once.
func countMessages(messages []sentMessage) map[string]uint32 {
	counts := make(map[string]uint32)
	for i := range messages {
		from, to := messages[i].from, messages[i].to
		if from != nil {
			counts[*from]++
		}
		if to != nil && (from == nil || *from != *to) {
			counts[*to]++
		}
	}
	return counts
}

// strength orders the modes: `live` edits the user's own checkout, `write` a private worktree,
// `read` nothing.
func strength(mode proto.RepoMode) int {
	switch mode {
	case proto.RepoModeRead:
		return 0
	case proto.RepoModeWrite:
		return 1
	case proto.RepoModeLive:
		return 2
	}
	return 0
}

// repoNodes is one node per registry repo, by name, however many sessions attach it, with the
// strongest mode any of them has.
func repoNodes(db *database, t *tree, at int64) ([]proto.GraphNode, error) {
	type attachment struct {
		repoID, name string
		mode         proto.RepoMode
	}
	attached, err := perSession(db, t, `SELECT repo_id, name, mode FROM session_repos 
         WHERE session_id = ?1 AND attached_ts <= ?2 ORDER BY attached_seq, id`, at,
		func(r *row) attachment { return attachment{r.text(0), r.text(1), proto.RepoMode(r.text(2))} })
	if err != nil {
		return nil, err
	}
	var nodes []proto.GraphNode
	known := make(map[string]int)
	for _, repo := range attached {
		i, found := known[repo.repoID]
		if !found {
			known[repo.repoID] = len(nodes)
			nodes = append(nodes, proto.GraphNode{
				ID: repoNode(repo.repoID), Kind: proto.NodeKindRepo, Label: repo.name,
				RepoID: &repo.repoID, RepoMode: &repo.mode,
			})
		} else if strength(repo.mode) > strength(*nodes[i].RepoMode) {
			nodes[i].RepoMode = &repo.mode
		}
	}
	slices.SortFunc(nodes, func(a, b proto.GraphNode) int {
		return cmp.Or(strings.Compare(a.Label, b.Label), strings.Compare(a.ID, b.ID))
	})
	return nodes, nil
}

func readTimeline(db *database, sessionID string) (*proto.Timeline, error) {
	t, err := readTree(db, sessionID)
	if err != nil {
		return nil, err
	}
	agents, err := treeAgents(db, t, math.MaxInt64)
	if err != nil {
		return nil, err
	}
	messages, err := sentMessages(db, t, math.MaxInt64)
	if err != nil {
		return nil, err
	}
	ordered := spawnOrder(t, agents, messages)
	spans := make(map[string][]proto.TimelineSpan)
	for i := range t.sessions {
		err := db.query(`SELECT id, agent_id, kind, title, tool_kind, status, start_ts, end_ts FROM spans 
             WHERE session_id = ?1 ORDER BY seq`, func(r *row) bool {
			agent := r.text(1)
			spans[agent] = append(spans[agent], proto.TimelineSpan{
				ID: r.text(0), Kind: proto.SpanKind(r.text(2)), Title: r.text(3),
				ToolKind: optionalWireName[proto.ToolKind](r, 4), Status: optionalWireName[proto.ItemStatus](r, 5),
				Start: r.integer(6), End: r.optionalInteger(7),
			})
			return true
		}, text(t.sessions[i].id))
		if err != nil {
			return nil, err
		}
	}
	lanes := make([]proto.TimelineLane, len(ordered))
	for i := range ordered {
		agent := &ordered[i]
		slices.SortStableFunc(spans[agent.ID], func(a, b proto.TimelineSpan) int { return cmp.Compare(a.Start, b.Start) })
		lanes[i] = proto.TimelineLane{
			Agent: agent.Agent, SessionID: agent.SessionID, ParentID: new(participant(agent.under)),
			Spans: spans[agent.ID],
		}
	}
	return &proto.Timeline{
		RootSessionID: t.root, Lanes: lanes, Arrows: timelineArrows(ordered, messages), FromTS: t.from, ToTS: t.to,
	}, nil
}

// timelineArrows are in the order they happened: by time, then by the event each stands for.
func timelineArrows(ordered []treeAgent, messages []sentMessage) []proto.TimelineArrow {
	type happened struct {
		eventID string
		arrow   proto.TimelineArrow
	}
	var all []happened
	lanes := make(map[string]bool, len(ordered))
	for i := range ordered {
		agent := &ordered[i]
		lanes[agent.ID] = true
		if agent.Kind == proto.AgentKindSubagent && agent.under != nil {
			all = append(all, happened{agent.spawnEvent, proto.TimelineArrow{
				ID: "spawned:" + agent.ID, Kind: proto.EdgeKindSpawned, FromAgentID: agent.under,
				ToAgentID: &agent.ID, TS: agent.spawnedAt, Label: new(agent.task()),
			}})
		}
	}
	// An arrow joins two lanes, or a lane and the user: one that names an agent without a lane (a
	// child that has not started) shows once it has one.
	hasLane := func(agentID *string) bool { return agentID == nil || lanes[*agentID] }
	for i := range messages {
		if message := &messages[i]; hasLane(message.from) && hasLane(message.to) {
			all = append(all, happened{message.eventID, proto.TimelineArrow{
				ID: "message:" + message.id, Kind: messageEdge(message.kind), FromAgentID: message.from,
				ToAgentID: message.to, TS: message.ts, Label: nonEmpty(message.label),
			}})
		}
	}
	slices.SortFunc(all, func(a, b happened) int {
		return cmp.Or(cmp.Compare(a.arrow.TS, b.arrow.TS), strings.Compare(a.eventID, b.eventID),
			strings.Compare(a.arrow.ID, b.arrow.ID))
	})
	arrows := make([]proto.TimelineArrow, len(all))
	for i := range all {
		arrows[i] = all[i].arrow
	}
	return arrows
}
