package proto

// The orchestration views: who spawned whom, who said what to whom, who
// changed which repo. Both views cover a whole session tree (a root session
// and every session dispatched from it), whichever session of the tree is asked.

// A message between two participants of a session tree. A participant is an
// agent, or the user when the agent id is absent.
type AgentMessage struct {
	// Unique across sessions. The same id appears in the sender's
	// `message_sent` and the recipient's `message_received`.
	ID            string      `json:"id"`
	Kind          MessageKind `json:"kind"`
	FromSessionID string      `json:"from_session_id"`

	// Absent when the user sent it.
	FromAgentID *string `json:"from_agent_id"`
	ToSessionID string  `json:"to_session_id"`

	// Absent when it is addressed to the user.
	ToAgentID *string `json:"to_agent_id"`
	Body      string  `json:"body"`

	// The message this one answers, when there is one.
	InReplyTo *string `json:"in_reply_to"`

	// Unix time in milliseconds.
	TS int64 `json:"ts"`
}

type MessageKind string

const (

	// The brief that starts a child session.
	MessageKindDispatch MessageKind = "dispatch"

	// Free-form text between agents, or from an agent to the user.
	MessageKindNote MessageKind = "note"

	// A child session's result, delivered to the agent that dispatched it.
	MessageKindReport MessageKind = "report"

	// A question from one agent to another of the same team; the answer
	// comes back as a note.
	MessageKindQuestion MessageKind = "question"
)

// A question an agent put to the user. The session waits until it is answered.
type Question struct {
	// Unique within the session.
	ID   string `json:"id"`
	Text string `json:"text"`

	// Suggested answers. The user may still answer in free text.
	Options []string `json:"options" wire:"default"`

	// True when a workflow gate asks: the answer must be `approve` or
	// `reject` (the two `options`), with an optional comment.
	Gate bool `json:"gate" wire:"default"`
}

type AnswerQuestionRequest struct {
	// Must not be blank. For a gate: `approve` or `reject`.
	Answer string `json:"answer"`

	// For a gate: an optional note that goes with the decision.
	Comment *string `json:"comment" ts:"optional"`
}

// The oldest tool call an agent has open.
type RunningTool struct {
	Kind ToolKind `json:"kind"`

	// The call's title, as the conversation shows it, cut to 120 characters.
	Title string `json:"title"`

	// Unix time in milliseconds.
	StartedAt int64 `json:"started_at"`
}

// A session an agent dispatched that is still active.
type WaitedOn struct {
	SessionID string  `json:"session_id"`
	Role      *string `json:"role"`

	// The session's title, cut to 120 characters.
	Title string `json:"title"`
}

// What an agent is doing right now, from the index (the newest events).
type AgentActivity struct {
	// The oldest tool call still open.
	Running *RunningTool `json:"running"`

	// How many tool calls are open; `running` is one of them.
	OpenTools uint32 `json:"open_tools"`

	// When the agent last produced anything (text, reasoning, a tool call
	// starting or ending), in Unix milliseconds.
	LastOutputAt *int64 `json:"last_output_at"`

	// When the turn that runs now began; absent between turns.
	TurnStartedAt *int64 `json:"turn_started_at"`

	// When the newest turn that is over ended, in Unix milliseconds; absent
	// before a first turn ended, and from an old server.
	LastTurnEndedAt *int64 `json:"last_turn_ended_at,omitzero"`

	// When the agent failed, in Unix milliseconds; absent unless it has
	// failed now, and from an old server.
	FailedAt *int64 `json:"failed_at,omitzero"`

	// For a session's lead whose own turn ended: the sessions it dispatched
	// that are still active.
	WaitingFor []WaitedOn `json:"waiting_for"`
}

// One agent of a team, as `GET /sessions/{id}/team` lists it: a session of
// the tree and its lead agent.
type TeamMember struct {
	SessionID string `json:"session_id"`

	// The session's lead agent; absent before it started.
	AgentID *string `json:"agent_id"`

	// The session's title: what the agent was asked to do.
	Name string `json:"name"`

	// The role from the settings it was started in, if any.
	Role   *string `json:"role"`
	Runner string  `json:"runner"`
	Model  *string `json:"model"`

	// The requested model for the next turn, absent for the runner's default.
	SelectedModel *string `json:"selected_model,omitzero"`
	Effort        *Effort `json:"effort"`

	// The session's own state (not its team's).
	State Attention `json:"state"`

	// When the session failed, in Unix milliseconds; absent unless it has
	// failed now, and from an old server.
	FailedAt *int64 `json:"failed_at,omitzero"`

	// The messages its lead sent or received: briefs, notes, questions, reports.
	MessageCount uint32 `json:"message_count"`

	// What the session's agents (its lead and their subagents) reported spending.
	CostUSD float64 `json:"cost_usd"`
	Tokens  uint64  `json:"tokens"`

	// What the agent does now; absent from an old server.
	Activity *AgentActivity `json:"activity,omitzero"`

	// This session's own active time, even for the lead.
	ActiveTime *ActiveTime `json:"active_time,omitzero"`
}

type NodeKind string

const (
	NodeKindUser  NodeKind = "user"
	NodeKindAgent NodeKind = "agent"
	NodeKindRepo  NodeKind = "repo"
)

// A participant in the session graph.
type GraphNode struct {
	// Stable across requests: `user`, `agent:<agent id>` or `repo:<repo id>`.
	ID    string   `json:"id"`
	Kind  NodeKind `json:"kind"`
	Label string   `json:"label"`

	// The node this one hangs under in the spawn tree: the user for a root
	// session's lead agent, the dispatching agent for a child session's lead,
	// the parent agent for a subagent. Absent for the user and for repos.
	ParentID *string `json:"parent_id"`

	// Set for agent nodes.
	Agent *Agent `json:"agent"`

	// The agent's session.
	SessionID *string `json:"session_id"`

	// The status and title of the agent's session, for a session's lead agent.
	SessionStatus *SessionStatus `json:"session_status"`
	SessionTitle  *string        `json:"session_title"`

	// Set for repo nodes: the repo's registry id. One node per repo, however
	// many sessions of the tree attach it.
	RepoID *string `json:"repo_id"`

	// For repo nodes: the strongest mode any session attached it with.
	RepoMode *RepoMode `json:"repo_mode"`

	// For agent nodes: the messages it sent or received by then (briefs,
	// notes, questions, reports).
	MessageCount *uint32 `json:"message_count,omitzero"`

	// For agent nodes: the tool calls it started by then.
	ToolCallCount *uint32 `json:"tool_call_count,omitzero"`

	// For agent nodes of the newest moment: what the agent does now.
	Activity *AgentActivity `json:"activity,omitzero"`
}

type EdgeKind string

const (

	// An agent started a subagent inside its own process.
	EdgeKindSpawned EdgeKind = "spawned"

	// An agent started a child session.
	EdgeKindDispatched EdgeKind = "dispatched"

	// Notes between two participants, in this direction.
	EdgeKindMessage EdgeKind = "message"

	// A child session's report to the agent that dispatched it.
	EdgeKindReport EdgeKind = "report"

	// An agent, or the user, changed files in a repo.
	EdgeKindChanged EdgeKind = "changed"

	// Questions from one agent to another, in this direction.
	EdgeKindQuestion EdgeKind = "question"
)

// A relation between two nodes. All events of one kind in one direction
// between the same two nodes are one edge with a count.
type GraphEdge struct {
	// Stable across requests: `<kind>:<from>:<to>`.
	ID   string   `json:"id"`
	From string   `json:"from"`
	To   string   `json:"to"`
	Kind EdgeKind `json:"kind"`

	// How many events the edge stands for (messages sent, files changed).
	Count uint32 `json:"count"`

	// Unix time in milliseconds of the newest of them.
	LastTS int64 `json:"last_ts"`

	// A short excerpt of the newest one: the message's first line, or the file path.
	Label *string `json:"label"`
}

type Graph struct {
	RootSessionID string      `json:"root_session_id"`
	Nodes         []GraphNode `json:"nodes"`
	Edges         []GraphEdge `json:"edges"`

	// Time of the tree's first event, in Unix milliseconds.
	FromTS int64 `json:"from_ts"`

	// Time of the tree's newest event.
	ToTS int64 `json:"to_ts"`

	// The moment this graph describes: the `at` that was asked for, or `to_ts`.
	At int64 `json:"at"`
}

type SpanKind string

const (

	// From a user message (or the start of the agent) to the end of the turn.
	SpanKindTurn SpanKind = "turn"

	// One tool call.
	SpanKindTool SpanKind = "tool"

	// The agent's session was waiting on the user: a permission request or a question.
	SpanKindWaiting SpanKind = "waiting"
)

type TimelineSpan struct {
	ID    string   `json:"id"`
	Kind  SpanKind `json:"kind"`
	Title string   `json:"title"`

	// For tool spans.
	ToolKind *ToolKind `json:"tool_kind"`

	// For tool spans.
	Status *ItemStatus `json:"status"`

	// Unix time in milliseconds.
	Start int64 `json:"start"`

	// Absent while the span is still open.
	End *int64 `json:"end"`
}

// One agent's activity over time.
type TimelineLane struct {
	Agent     Agent  `json:"agent"`
	SessionID string `json:"session_id"`

	// The graph node id of the agent's parent, as in [`GraphNode::parent_id`].
	ParentID *string `json:"parent_id"`

	// Sorted by `start`. Tool and waiting spans lie inside turn spans.
	Spans []TimelineSpan `json:"spans"`
}

// Something that crossed from one lane to another at a moment.
type TimelineArrow struct {
	ID   string   `json:"id"`
	Kind EdgeKind `json:"kind"`

	// Absent when the user is the origin.
	FromAgentID *string `json:"from_agent_id"`

	// Absent when the user is the target.
	ToAgentID *string `json:"to_agent_id"`
	TS        int64   `json:"ts"`
	Label     *string `json:"label"`
}

type Timeline struct {
	RootSessionID string `json:"root_session_id"`

	// In spawn-tree order: a parent before its children, siblings by start time.
	Lanes []TimelineLane `json:"lanes"`

	// Sorted by `ts`.
	Arrows []TimelineArrow `json:"arrows"`
	FromTS int64           `json:"from_ts"`
	ToTS   int64           `json:"to_ts"`
}
