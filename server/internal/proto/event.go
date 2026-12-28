package proto

import "encoding/json/jsontext"

// One entry in a session's append-only log.
//
// `seq` starts at 1 and increases by one per event within a session. Clients
// remember the last `seq` they applied and ask for everything after it.
type Event struct {
	// ULID, unique across sessions and sortable by time.
	ID        string `json:"id"`
	SessionID string `json:"session_id"`
	Seq       uint64 `json:"seq"`

	// Unix time in milliseconds.
	TS int64 `json:"ts"`

	// The agent that emitted the event; `None` for the user and the orchestrator.
	AgentID *string `json:"agent_id"`

	// The event that caused this one, when there is one. This is what the
	// graph views are drawn from.
	ParentID *string   `json:"parent_id"`
	Body     EventBody `json:"body"`
}

//wire:union tag=type
//sumtype:decl
type EventBody interface {
	Message
	isEventBody()
}

// The session moved to another lifecycle state.
//
//wire:variant EventBody session_status
type EventSessionStatus struct {
	Status SessionStatus `json:"status"`
	Reason *string       `json:"reason"`
}

// The user sent text to the session's lead agent, with the files
// attached to it, if any (workspace spec, section 1).
//
//wire:variant EventBody user_message
type EventUserMessage struct {
	Text        string       `json:"text"`
	Attachments []Attachment `json:"attachments,omitempty"`
}

// A new agent joined the session.
//
//wire:variant EventBody agent_spawned
type EventAgentSpawned struct {
	Agent Agent `json:"agent"`
}

//wire:variant EventBody agent_status
type EventAgentStatus struct {
	Status AgentStatus `json:"status"`
}

// The runner reported its own conversation id (and the model in use) for
// the emitting agent. Recorded so the agent can be resumed after a restart.
//
//wire:variant EventBody agent_session
type EventAgentSession struct {
	NativeSessionID string  `json:"native_session_id"`
	Model           *string `json:"model"`
}

// An item (text, reasoning or tool call) began. Deltas for it follow.
//
//wire:variant EventBody item_started
type EventItemStarted struct {
	Item Item `json:"item"`
}

//wire:variant EventBody item_delta
type EventItemDelta struct {
	ItemID string    `json:"item_id"`
	Delta  ItemDelta `json:"delta"`
}

// The final state of an item. It replaces whatever the client accumulated.
//
//wire:variant EventBody item_completed
type EventItemCompleted struct {
	Item Item `json:"item"`
}

// The agent's plan. Always the full list, never a patch.
//
//wire:variant EventBody plan_updated
type EventPlanUpdated struct {
	Entries []PlanEntry `json:"entries"`
}

// Running totals for the emitting agent.
//
//wire:variant EventBody usage
type EventUsage struct {
	CostUSD    float64 `json:"cost_usd"`
	CacheRead  *uint64 `json:"cache_read,omitzero"`
	CacheWrite *uint64 `json:"cache_write,omitzero"`
	TokensIn   uint64  `json:"tokens_in"`
	TokensOut  uint64  `json:"tokens_out"`
}

// How full the emitting agent's context window is and what fills it. The
// newest one replaces the one before. Not every runner can report it.
//
//wire:variant EventBody context_usage
type EventContextUsage struct {
	UsedTokens uint64 `json:"used_tokens"`
	MaxTokens  uint64 `json:"max_tokens"`

	// Empty when the runner reports only the two totals.
	Categories []ContextCategory `json:"categories"`

	// Finer rows for some categories, for example the messages by tool.
	Details []ContextDetail `json:"details"`

	// True when Calin computed the figures itself rather than the runner.
	Estimated bool `json:"estimated"`
}

//wire:variant EventBody compaction
type EventCompaction struct {
	Action  CompactionAction   `json:"action"`
	Context *CompactionContext `json:"context,omitzero"`
}

// Tool result sizes after `item_completed` (tool output spec, section 3).
//
//wire:variant EventBody tool_output_measured
type EventToolOutputMeasured struct {
	ItemID string `json:"item_id"`

	// The tool's own name, for example `Bash` or `mcp__calin__list_repos`.
	Tool string `json:"tool"`

	// UTF-8 bytes of the result text the model received.
	ModelBytes uint64 `json:"model_bytes"`

	// Set when the CLI kept the whole output from the model.
	Bound *OutputBound `json:"bound,omitzero"`

	// The `item_id` of an earlier call of this agent whose saved output
	// this call reads back.
	ReadsBack *string `json:"reads_back,omitzero"`
}

// A repo joined the session's repo set.
//
//wire:variant EventBody repo_attached
type EventRepoAttached struct {
	Repo SessionRepo `json:"repo"`
}

// An agent asked to use a tool and waits for a decision.
//
//wire:variant EventBody permission_requested
type EventPermissionRequested struct {
	Request PermissionRequest `json:"request"`
}

// A permission request was answered. `agent_id` is the agent that asked.
//
//wire:variant EventBody permission_resolved
type EventPermissionResolved struct {
	RequestID string             `json:"request_id"`
	Decision  PermissionDecision `json:"decision"`
	By        DecisionSource     `json:"by"`
	Message   *string            `json:"message"`
}

// A file in one of the session's repos changed. Emitted when an edit tool
// call completes (`agent_id` is the agent) and when the user saves a file
// in the editor (`agent_id` is absent).
//
//wire:variant EventBody file_changed
type EventFileChanged struct {
	// Absent when the path is outside every attached repo.
	SessionRepoID *string `json:"session_repo_id"`

	// Relative to the repo root when `session_repo_id` is set, absolute otherwise.
	Path string `json:"path"`
	Op   FileOp `json:"op"`
}

// A pull request was opened for one of the session's repos, or an
// existing one for its branch was found.
//
//wire:variant EventBody pull_request_opened
type EventPullRequestOpened struct {
	PullRequest PullRequest `json:"pull_request"`
}

// The pull request changed: its state, checks or review. Always the full value.
//
//wire:variant EventBody pull_request_updated
type EventPullRequestUpdated struct {
	PullRequest PullRequest `json:"pull_request"`
}

// The session was linked to an issue or a pull request: by the user, or
// because a pull request's head branch is the session's branch. Links
// that come from `pull_request_opened` and from the session's issue are
// not recorded again.
//
//wire:variant EventBody work_linked
type EventWorkLinked struct {
	Link WorkLink `json:"link"`
}

// The user removed a link that a `work_linked` event made.
//
//wire:variant EventBody work_unlinked
type EventWorkUnlinked struct {
	Item WorkRef `json:"item"`
}

// The emitting agent (or the user, when `agent_id` is absent) sent a
// message. Appended to the sender's session.
//
//wire:variant EventBody message_sent
type EventMessageSent struct {
	Message AgentMessage `json:"message"`
}

// A message arrived for an agent of this session, or for the user.
// Appended to the recipient's session.
//
//wire:variant EventBody message_received
type EventMessageReceived struct {
	Message AgentMessage `json:"message"`
}

// The emitting agent asked the user a question and the session waits.
//
//wire:variant EventBody question_asked
type EventQuestionAsked struct {
	Question Question `json:"question"`
}

// The user answered. `agent_id` is the agent that asked. `by` is `user`,
// or `expired` with an empty answer when the session ended first.
//
//wire:variant EventBody question_answered
type EventQuestionAnswered struct {
	QuestionID string         `json:"question_id"`
	Answer     string         `json:"answer"`
	By         DecisionSource `json:"by"`
}

// A workflow run began in this session.
//
//wire:variant EventBody workflow_started
type EventWorkflowStarted struct {
	WorkflowID string        `json:"workflow_id"`
	Name       string        `json:"name"`
	Graph      WorkflowGraph `json:"graph"`
	BudgetUSD  *float64      `json:"budget_usd"`
}

// A workflow node started, or finished through `port`.
//
//wire:variant EventBody workflow_node
type EventWorkflowNode struct {
	NodeID  string    `json:"node_id"`
	Phase   NodePhase `json:"phase"`
	Port    *string   `json:"port"`
	Outcome *string   `json:"outcome"`
}

// The workflow run ended. `status` is never `running`.
//
//wire:variant EventBody workflow_finished
type EventWorkflowFinished struct {
	Status WorkflowStatus `json:"status"`
	Reason *string        `json:"reason"`
}

// The emitting agent's runner reported the plan's limit windows.
//
//wire:variant EventBody limits
type EventLimits struct {
	Windows []LimitWindow `json:"windows"`
}

// The user deleted attachments of this session. The messages that
// carried them stay; their files are gone.
//
//wire:variant EventBody attachments_deleted
type EventAttachmentsDeleted struct {
	AttachmentIDs []string `json:"attachment_ids"`
}

// The worktree of this session repo was deleted (workspace spec,
// section 2). Its branch stays.
//
//wire:variant EventBody worktree_removed
type EventWorktreeRemoved struct {
	SessionRepoID string `json:"session_repo_id"`
}

// The worktree of this session repo was put back on its branch.
//
//wire:variant EventBody worktree_restored
type EventWorktreeRestored struct {
	SessionRepoID string `json:"session_repo_id"`
}

// The session's merged branch in this repo was deleted, as the user
// confirmed it (workspace spec, section 2, "Cleaning up merged work"):
// in the clone (`local`) and on `origin` (`remote`), at `tip`.
//
//wire:variant EventBody branch_deleted
type EventBranchDeleted struct {
	SessionRepoID string `json:"session_repo_id"`
	Branch        string `json:"branch"`
	Tip           string `json:"tip"`
	Local         bool   `json:"local" wire:"default"`
	Remote        bool   `json:"remote" wire:"default"`
}

// The user archived the session, or unarchived it (workspace spec,
// section 5).
//
//wire:variant EventBody session_archived
type EventSessionArchived struct {
	Archived bool `json:"archived"`
}

// Build folders of a worktree of this archived session's tree were
// deleted (workspace spec, section 5, "Freeing build folders"): the
// worktree of `session_repo_id` of the session `worktree_session_id`
// (this one or a descendant). `folders` are relative to the worktree;
// `bytes` is what they held. `clean` is the repo's clean command, run
// first, when it has one.
//
//wire:variant EventBody build_folders_freed
type EventBuildFoldersFreed struct {
	WorktreeSessionID string        `json:"worktree_session_id"`
	SessionRepoID     string        `json:"session_repo_id"`
	RepoName          string        `json:"repo_name"`
	Folders           []string      `json:"folders"`
	Bytes             uint64        `json:"bytes"`
	Clean             *CleanOutcome `json:"clean,omitzero"`
}

// The agent proposed commands for a repo with `propose_repo_commands`
// (workspace spec, section 6, "Repo commands"). They wait in Settings →
// Projects for the user to accept or reject; nothing was written.
//
//wire:variant EventBody repo_commands_proposed
type EventRepoCommandsProposed struct {
	RepoName string           `json:"repo_name"`
	Keys     []RepoCommandKey `json:"keys"`
	Reason   string           `json:"reason"`
}

// The lead's choice for the next turn. Null restores the runner's default.
//
//wire:variant EventBody model_changed
type EventModelChanged struct {
	Model *string `json:"model"`
}

// The lead's effort changed (`PUT /sessions/{id}/effort`); it applies
// from the lead's next message. `agent_id` is the lead, when it has
// started.
//
//wire:variant EventBody effort_changed
type EventEffortChanged struct {
	Effort *Effort `json:"effort"`
}

// The user turned automatic resume after a usage limit on or off
// (`PUT /sessions/{id}/auto-resume`; integrations spec, section 1).
//
//wire:variant EventBody auto_resume_changed
type EventAutoResumeChanged struct {
	Enabled bool `json:"enabled"`
}

// The user turned the lead's advisor on or off (`PUT
// /sessions/{id}/advisor`); it applies from the lead's next start.
//
//wire:variant EventBody advisor_changed
type EventAdvisorChanged struct {
	Enabled bool `json:"enabled"`
}

// A session that waits on a usage limit will continue by itself at
// this time, Unix milliseconds. Follows the `waiting` status it is for;
// a later status, or the setting turned off, ends it.
//
//wire:variant EventBody auto_resume_armed
type EventAutoResumeArmed struct {
	At int64 `json:"at"`
}

// The lead declared the task's steps (`set_steps`). Always the full
// list, in order.
//
//wire:variant EventBody steps_set
type EventStepsSet struct {
	Steps []Step `json:"steps"`
}

//wire:variant EventBody todo_changed
type EventTodoChanged struct {
	Todo    SetTodoRequest `json:"todo"`
	Resumed bool           `json:"resumed"`
}

// The session got another title: the user's, or with an agent id the
// lead's summary of the request (`name_task`).
//
//wire:variant EventBody session_renamed
type EventSessionRenamed struct {
	Title string `json:"title"`
}

// The user pinned the session to the top of the task list, or unpinned it.
//
//wire:variant EventBody session_pinned
type EventSessionPinned struct {
	Pinned bool `json:"pinned"`
}

// An input for the lead agent (a `user_message`, a `message_received`
// or a `question_answered`, the event `input_id`) is not the agent's
// yet: it is handed over `until` says when. `input_handed` follows.
// An input with neither event was handed over at once. A later
// `input_queued` for the same input says it waits for something else now.
//
//wire:variant EventBody input_queued
type EventInputQueued struct {
	InputID string    `json:"input_id"`
	Until   InputWait `json:"until"`

	// True once Calin wrote the input to the agent, which reads it at
	// its next step: it can no longer be taken back. Absent while
	// Calin holds it.
	Written *bool `json:"written,omitzero"`
}

// The lead agent has the input `input_id` that an `input_queued` said
// waited. `agent_id` is that agent.
//
//wire:variant EventBody input_handed
type EventInputHanded struct {
	InputID string `json:"input_id"`
}

// The user took back the message `input_id` while it still waited in
// Calin: the agent never gets it (the "Messages" semantics in `api.rs`).
//
//wire:variant EventBody input_withdrawn
type EventInputWithdrawn struct {
	InputID string `json:"input_id"`
}

//wire:variant EventBody idle_return
type EventIdleReturn struct {
	Reason          *IdleResumeReason `json:"reason,omitzero"`
	IdleMS          *int64            `json:"idle_ms"`
	UsedTokens      *uint64           `json:"used_tokens"`
	CheckpointBytes *uint32           `json:"checkpoint_bytes"`
	Eligible        bool              `json:"eligible"`
	Fresh           bool              `json:"fresh"`
}

// Something went wrong that the user should see in the transcript.
//
//wire:variant EventBody error
type EventError struct {
	Message string `json:"message"`
}

// An event of a type this build does not know, such as `budget_set` of
// the session budgets removed on 2026-11-30 (integrations spec, section
// 1): a log is never rewritten, so old types still parse, and every
// reader skips this one.
//
//wire:variant EventBody ignored other
type EventIgnored struct{}

type IdleResumeReason string

const (
	IdleResumeReasonRecent            IdleResumeReason = "recent"
	IdleResumeReasonSmallContext      IdleResumeReason = "small_context"
	IdleResumeReasonMissingContext    IdleResumeReason = "missing_context"
	IdleResumeReasonInterrupted       IdleResumeReason = "interrupted"
	IdleResumeReasonStale             IdleResumeReason = "stale"
	IdleResumeReasonPriorAttachment   IdleResumeReason = "prior_attachment"
	IdleResumeReasonIncompleteHistory IdleResumeReason = "incomplete_history"
	IdleResumeReasonMissingResult     IdleResumeReason = "missing_result"
	IdleResumeReasonUnsafeText        IdleResumeReason = "unsafe_text"
	IdleResumeReasonTooLarge          IdleResumeReason = "too_large"
	IdleResumeReasonObserveOnly       IdleResumeReason = "observe_only"
	IdleResumeReasonResumeRequested   IdleResumeReason = "resume_requested"
)

// What an input for the lead agent waits for (`input_queued`).
type InputWait string

const (

	// The session's repos to be ready.
	InputWaitPreparing InputWait = "preparing"

	// The ship in progress to end: it commits and pushes the worktrees.
	InputWaitShipping InputWait = "shipping"

	// A free slot: the session is queued.
	InputWaitSlot InputWait = "slot"

	// The agent's turn to end: its runner cannot take input mid-turn, or
	// the turn was interrupted or ran out of the plan's allowance.
	InputWaitTurnEnd InputWait = "turn_end"

	// The agent to read it, at its next step (the end of its current tool
	// call) in the turn that runs. Calin holds it until a tool call of the
	// agent runs, then writes it (`written`).
	InputWaitNextStep InputWait = "next_step"

	// A workflow node that is not the lead's to end.
	InputWaitWorkflow InputWait = "workflow"
)

type ItemStatus string

const (
	ItemStatusRunning   ItemStatus = "running"
	ItemStatusCompleted ItemStatus = "completed"
	ItemStatusFailed    ItemStatus = "failed"

	// A tool call the user or the policy refused.
	ItemStatusDeclined ItemStatus = "declined"
)

type CompactionContext struct {
	ThresholdPercent uint32 `json:"threshold_percent"`
	UsedTokens       uint64 `json:"used_tokens"`
	MaxTokens        uint64 `json:"max_tokens"`
}

type CompactionAction string

const (
	CompactionActionSuggested CompactionAction = "suggested"
	CompactionActionDeferred  CompactionAction = "deferred"
	CompactionActionDeclined  CompactionAction = "declined"
	CompactionActionRequested CompactionAction = "requested"
	CompactionActionCompleted CompactionAction = "completed"
	CompactionActionFailed    CompactionAction = "failed"
	CompactionActionObserved  CompactionAction = "observed"
)

// A piece of an agent's turn with a stable id and a lifecycle.
type Item struct {
	ID      string      `json:"id"`
	Status  ItemStatus  `json:"status"`
	Content ItemContent `json:"content"`
}

//wire:union tag=kind
//sumtype:decl
type ItemContent interface {
	Message
	isItemContent()
}

//wire:variant ItemContent text
type ContentText struct {
	Text string `json:"text"`
}

//wire:variant ItemContent reasoning
type ContentReasoning struct {
	Text string `json:"text"`
}

//wire:variant ItemContent tool
type ContentTool struct {
	// The tool's own name, for example `Bash` or `Edit`.
	Name     string   `json:"name"`
	ToolKind ToolKind `json:"tool_kind"`

	// One line describing this call, for example the command or the file path.
	Title  string         `json:"title"`
	Input  jsontext.Value `json:"input"`
	Output *string        `json:"output"`

	// Absolute paths of the files this call reads or writes, when known.
	Locations []string `json:"locations" wire:"default"`
}

// What a tool does, in the vocabulary of the Agent Client Protocol.
type ToolKind string

const (
	ToolKindRead    ToolKind = "read"
	ToolKindEdit    ToolKind = "edit"
	ToolKindDelete  ToolKind = "delete"
	ToolKindMove    ToolKind = "move"
	ToolKindSearch  ToolKind = "search"
	ToolKindExecute ToolKind = "execute"
	ToolKindThink   ToolKind = "think"
	ToolKindFetch   ToolKind = "fetch"

	// Delegation to another agent.
	ToolKindTask  ToolKind = "task"
	ToolKindOther ToolKind = "other"
)

// A chunk appended to a running item.
//
//wire:union tag=kind
//sumtype:decl
type ItemDelta interface {
	Message
	isItemDelta()
}

// Appends to a `Text` item.
//
//wire:variant ItemDelta text
type DeltaText struct {
	Text string `json:"text"`
}

// Appends to a `Reasoning` item.
//
//wire:variant ItemDelta reasoning
type DeltaReasoning struct {
	Text string `json:"text"`
}

// Appends to a `Tool` item's output.
//
//wire:variant ItemDelta output
type DeltaOutput struct {
	Text string `json:"text"`
}

// Where a step of the task stands, as the lead declares it.
type StepState string

const (
	StepStatePending StepState = "pending"
	StepStateRunning StepState = "running"
	StepStateDone    StepState = "done"
	StepStateFailed  StepState = "failed"

	// The step waits on the user.
	StepStateNeedsUser StepState = "needs_user"
)

// A repo's `clean` command as it ran in a worktree before its build folders
// were freed (workspace spec, section 5, "Freeing build folders").
type CleanOutcome struct {
	Command string   `json:"command"`
	End     CleanEnd `json:"end"`

	// How it failed, for example `exit status: 1`.
	Detail *string `json:"detail" ts:"optional"`

	// Tracked files it changed, relative to the worktree. Never restored.
	ChangedTracked []string `json:"changed_tracked" wire:"default"`
}

type CleanEnd string

const (
	CleanEndSucceeded CleanEnd = "succeeded"
	CleanEndFailed    CleanEnd = "failed"

	// Still running at the limit, and killed with what it started.
	CleanEndTimedOut CleanEnd = "timed_out"
)

// One step of the task, as the lead declares it with `set_steps`.
type Step struct {
	// One line; it is also how the step is known from one list to the next.
	Title  string     `json:"title"`
	State  StepState  `json:"state"`
	Detail *string    `json:"detail" ts:"optional"`
	Todos  []StepTodo `json:"todos,omitempty"`
}

//wire:union tag=kind deny-unknown
//sumtype:decl
type StepTodo interface {
	Message
	isStepTodo()
}

//wire:variant StepTodo agent
type StepTodoAgent struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	Done bool   `json:"done"`
}

//wire:variant StepTodo manual
type StepTodoManual struct {
	ID       string `json:"id"`
	Text     string `json:"text"`
	Blocking bool   `json:"blocking"`
}

//wire:union tag=kind
//sumtype:decl
type TaskTodo interface {
	Message
	isTaskTodo()
}

//wire:variant TaskTodo agent
type TaskTodoAgent struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	Done bool   `json:"done"`
}

//wire:variant TaskTodo manual
type TaskTodoManual struct {
	ID       string `json:"id"`
	Text     string `json:"text"`
	Blocking bool   `json:"blocking"`
	Done     bool   `json:"done"`
}

// A step with when it ran, as `SessionDetail::steps` serves it.
type TaskStep struct {
	Title  string     `json:"title"`
	State  StepState  `json:"state"`
	Detail *string    `json:"detail" ts:"optional"`
	Todos  []TaskTodo `json:"todos,omitempty"`

	// Unix milliseconds: when it first ran (or was declared finished).
	StartedAt *int64 `json:"started_at"`

	// Unix milliseconds: when it turned done or failed.
	FinishedAt *int64 `json:"finished_at"`

	// For a finished step: the time from its start to its end.
	SpentMS *int64 `json:"spent_ms"`
}

type PlanStatus string

const (
	PlanStatusPending    PlanStatus = "pending"
	PlanStatusInProgress PlanStatus = "in_progress"
	PlanStatusCompleted  PlanStatus = "completed"
)

// Whether a context category fills the window, could be loaded on demand, is
// kept back for compaction, or is still free.
type ContextKind string

const (
	ContextKindUsed     ContextKind = "used"
	ContextKindDeferred ContextKind = "deferred"
	ContextKindBuffer   ContextKind = "buffer"
	ContextKindFree     ContextKind = "free"
)

// One part of the context window, for example the system prompt or the messages.
type ContextCategory struct {
	// The runner's own id; an id Calin does not know is shown by its `name`.
	ID     string      `json:"id"`
	Name   string      `json:"name"`
	Tokens uint64      `json:"tokens"`
	Kind   ContextKind `json:"kind"`
}

// A finer row under a category: one tool's calls and results, the user's messages.
type ContextDetail struct {
	// The `id` of the category it belongs to.
	Category string `json:"category"`
	Name     string `json:"name"`
	Tokens   uint64 `json:"tokens"`
}

// How a CLI kept a tool's whole output from the model.
type OutputBound struct {
	Kind OutputBoundKind `json:"kind"`

	// The whole output's size, in `unit`, as the CLI reported it.
	Full uint64   `json:"full"`
	Unit SizeUnit `json:"unit"`
}

type OutputBoundKind string

const (

	// The model got a preview and the path of a file that holds the whole.
	OutputBoundKindSaved OutputBoundKind = "saved"

	// The model got none of it, only an error that asks for a smaller part.
	OutputBoundKindRefused OutputBoundKind = "refused"
)

type SizeUnit string

const (
	SizeUnitBytes  SizeUnit = "bytes"
	SizeUnitChars  SizeUnit = "chars"
	SizeUnitTokens SizeUnit = "tokens"
)

type PlanEntry struct {
	Content string     `json:"content"`
	Status  PlanStatus `json:"status"`
}
