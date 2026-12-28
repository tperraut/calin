package proto

// Where a session is in its lifecycle. See the lifecycle diagram in the design spec.
type SessionStatus string

const (
	SessionStatusQueued    SessionStatus = "queued"
	SessionStatusPreparing SessionStatus = "preparing"
	SessionStatusRunning   SessionStatus = "running"

	// Parked on the user: a question, a permission request or a workflow gate.
	SessionStatusWaiting SessionStatus = "waiting"

	// The agent finished; the user reads the changes.
	SessionStatusReview SessionStatus = "review"

	// Pull requests are open and being watched.
	SessionStatusShipping  SessionStatus = "shipping"
	SessionStatusDone      SessionStatus = "done"
	SessionStatusFailed    SessionStatus = "failed"
	SessionStatusCancelled SessionStatus = "cancelled"
)

// What a session's row tells the user at a glance: whether it needs them
// and why, without reading its events. `SessionStatus::Waiting` says only
// that it waits; this says on what.
type Attention string

const (

	// An agent asked the user a question, or a workflow gate waits.
	AttentionQuestion Attention = "question"

	// An agent waits for the user's permission to use a tool.
	AttentionPermission Attention = "permission"

	// The runner's plan allowance ran out: the session waits for its reset
	// or for a resume on another runner.
	AttentionLimit Attention = "limit"

	// The session failed.
	AttentionError Attention = "error"

	// The agents are done; the user reads the result (`review`), or its
	// pull requests are open (`shipping`).
	AttentionReview Attention = "review"

	// Queued, preparing or running.
	AttentionWorking Attention = "working"

	// Every pull request merged or closed.
	AttentionDone Attention = "done"

	// Stopped by the user (`cancelled`).
	AttentionStopped Attention = "stopped"
)

// How hard an agent thinks before it answers: Claude Code's `--effort`,
// Codex's reasoning effort. Absent means the runner's own default.
type Effort string

const (
	EffortLow    Effort = "low"
	EffortMedium Effort = "medium"
	EffortHigh   Effort = "high"
	EffortXhigh  Effort = "xhigh"
)

// Who answers when an agent asks to use a tool.
type PermissionMode string

const (

	// Every request waits for the user.
	PermissionModeAsk PermissionMode = "ask"

	// File edits inside the session's repos are allowed; everything else waits for the user.
	PermissionModeAcceptEdits PermissionMode = "accept_edits"

	// Every request is allowed by policy. Each one is still recorded.
	PermissionModeAutonomous PermissionMode = "autonomous"
)

// Time in preparing or running, counting overlapping intervals once.
type ActiveTime struct {
	// Milliseconds in completed intervals only.
	SpentMS int64 `json:"spent_ms"`

	// Start of the open interval in Unix milliseconds, or null while inactive.
	RunningSince *int64 `json:"running_since"`

	// End of the last active interval in Unix milliseconds, absent while active or before work.
	StoppedAt *int64 `json:"stopped_at,omitzero"`
}

// A unit of work started by the user (or dispatched by an agent).
type Session struct {
	ID     string        `json:"id"`
	Title  string        `json:"title"`
	Prompt string        `json:"prompt"`
	Status SessionStatus `json:"status"`

	// Runner id of the lead agent, for example `mock` or `claude`. Follows
	// the lead when another one takes over.
	Runner string `json:"runner"`

	// The lead agent's model: the one its runner reported, else the one it
	// was started with; absent for the runner's default before it reports.
	Model *string `json:"model" ts:"optional"`

	// The requested model for the next turn, absent for the runner's default.
	SelectedModel *string `json:"selected_model,omitzero"`

	// The lead agent's effort, as it was started or last changed; absent
	// for the runner's default.
	Effort *Effort `json:"effort,omitzero"`

	// Whether the session continues by itself when a usage limit it waits
	// on has reset (integrations spec, section 1). Absent means on.
	AutoResume *bool `json:"auto_resume,omitzero"`

	// Whether the lead agent may use its advisor, where its runner has one
	// (root sessions only). Absent means off.
	Advisor *bool `json:"advisor,omitzero"`

	// The role its lead was started in (`Settings::roles`), when it has one.
	Role *string `json:"role,omitzero"`

	// How tool permission requests are answered. Absent in logs written before M1.
	PermissionMode PermissionMode `json:"permission_mode" wire:"default=ask"`

	// The workflow this session runs. Absent for the built-in `quick` behavior.
	Workflow *string `json:"workflow"`

	// The issue this session was started from, if any.
	Issue *IssueRef `json:"issue"`

	// The automation that started this session, if one did.
	AutomationID *string `json:"automation_id"`

	// Branch name used in every attached repo. Set once worktrees exist.
	Branch *string `json:"branch"`

	// The repo set in short, the primary repo first, as `SessionDetail::repos`
	// has it in full. Absent in session files written before it existed.
	AttachedRepos []SessionRepoSummary `json:"attached_repos" wire:"default"` // `repos` in session.json is the creation request's

	// The pull requests the session opened, in short, as last recorded:
	// what a list of sessions shows. Filled in from the index.
	PullRequests []PullRequestBrief `json:"pull_requests" wire:"default"`

	// The issues the session is linked to by hand (GitHub work spec,
	// section 1), oldest first; the one it started from is `issue`. Filled
	// in from the index.
	LinkedIssues []LinkedIssue `json:"linked_issues" wire:"default"`

	// The pull requests the session is linked to and did not open: by hand,
	// by branch, or for an impact report (GitHub work spec, section 4),
	// oldest first. Their state is not stored. Filled in from the index.
	LinkedPullRequests []WorkRef `json:"linked_pull_requests" wire:"default"`
	ParentSessionID    *string   `json:"parent_session_id"`

	// Id of the root of the session tree; equals `id` for a root session.
	RootSessionID string `json:"root_session_id"`

	// Sequence number of the newest event in this session's log.
	HeadSeq uint64 `json:"head_seq"`

	// Unix time in milliseconds.
	CreatedAt int64 `json:"created_at"`

	// Unix time in milliseconds.
	UpdatedAt int64 `json:"updated_at"`

	// What this session's own agents used so far.
	Usage *SessionUsage `json:"usage" ts:"optional"`

	// Archived by the user: out of the list, whole, reachable by its
	// address (workspace spec, section 5). False when absent.
	Archived bool `json:"archived" wire:"default" ts:"optional"`

	// Pinned by the user to the top of the task list. False when absent.
	Pinned bool `json:"pinned" wire:"default" ts:"optional"`

	// Why the session needs the user, or what it does. For a root session
	// it covers its whole team: a child that waits on the user (question,
	// permission, limit) or still works shows here. Filled in from the
	// index; absent in session files.
	Attention *Attention `json:"attention,omitzero"`

	// A root covers the whole task. A child counts only its own time.
	ActiveTime *ActiveTime `json:"active_time,omitzero"`
	Imported   *bool       `json:"imported,omitzero"`
}

// How an agent exists: its own process, or a subagent reported by a parent process.
type AgentKind string

const (
	AgentKindProcess  AgentKind = "process"
	AgentKindSubagent AgentKind = "subagent"
)

type AgentStatus string

const (
	AgentStatusStarting AgentStatus = "starting"
	AgentStatusRunning  AgentStatus = "running"

	// Alive and waiting for the next message.
	AgentStatusIdle    AgentStatus = "idle"
	AgentStatusDone    AgentStatus = "done"
	AgentStatusFailed  AgentStatus = "failed"
	AgentStatusStopped AgentStatus = "stopped"
)

// One agent taking part in a session. Agents are the nodes of the session graph.
type Agent struct {
	ID        string `json:"id"`
	SessionID string `json:"session_id"`

	// The agent that spawned this one, if any.
	ParentAgentID *string   `json:"parent_agent_id"`
	Kind          AgentKind `json:"kind"`

	// How the agent takes part: `lead` for a session's lead, or a
	// subagent's type name. The team role is `team_role`.
	Role string `json:"role"`

	// For a session's lead: the role from `Settings::roles` it was started
	// in (`planner`, `coder`…), when it has one.
	TeamRole *string `json:"team_role,omitzero"`
	Runner   string  `json:"runner"`
	Model    *string `json:"model"`

	// For a session's lead: its effort, as it was started or last changed;
	// absent for the runner's default. Absent for a subagent.
	Effort *Effort `json:"effort,omitzero"`

	// The runner's own conversation id, used to resume the agent after a restart.
	NativeSessionID *string     `json:"native_session_id"`
	Status          AgentStatus `json:"status"`
	CostUSD         float64     `json:"cost_usd"`
	TokensIn        uint64      `json:"tokens_in"`
	TokensOut       uint64      `json:"tokens_out"`
}

// IsActive is true while the session holds a queue slot.
func (s SessionStatus) IsActive() bool {
	return s == SessionStatusPreparing || s == SessionStatusRunning
}

// IsSettled is true once no agent will run again unless the user continues the session.
func (s SessionStatus) IsSettled() bool {
	switch s {
	case SessionStatusReview, SessionStatusShipping, SessionStatusDone, SessionStatusFailed, SessionStatusCancelled:
		return true
	case SessionStatusQueued, SessionStatusPreparing, SessionStatusRunning, SessionStatusWaiting:
		return false
	}
	return false
}
