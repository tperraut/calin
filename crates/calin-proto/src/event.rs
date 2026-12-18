use serde::{Deserialize, Serialize};
use ts_rs::TS;

use crate::{
    Agent, AgentMessage, AgentStatus, Attachment, DecisionSource, FileOp, LimitWindow, NodePhase,
    PermissionDecision, PermissionRequest, PullRequest, Question, SessionRepo, SessionStatus,
    WorkLink, WorkRef, WorkflowGraph, WorkflowStatus,
};

/// One entry in a session's append-only log.
///
/// `seq` starts at 1 and increases by one per event within a session. Clients
/// remember the last `seq` they applied and ask for everything after it.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct Event {
    /// ULID, unique across sessions and sortable by time.
    pub id: String,
    pub session_id: String,
    #[ts(type = "number")]
    pub seq: u64,
    /// Unix time in milliseconds.
    #[ts(type = "number")]
    pub ts: i64,
    /// The agent that emitted the event; `None` for the user and the orchestrator.
    pub agent_id: Option<String>,
    /// The event that caused this one, when there is one. This is what the
    /// graph views are drawn from.
    pub parent_id: Option<String>,
    pub body: EventBody,
}

#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[serde(tag = "type", rename_all = "snake_case")]
#[ts(export)]
pub enum EventBody {
    /// The session moved to another lifecycle state.
    SessionStatus {
        status: SessionStatus,
        reason: Option<String>,
    },
    /// The user sent text to the session's lead agent, with the files
    /// attached to it, if any (workspace spec, section 1).
    UserMessage {
        text: String,
        #[serde(default, skip_serializing_if = "Vec::is_empty")]
        #[ts(optional, as = "Option<Vec<Attachment>>")]
        attachments: Vec<Attachment>,
    },
    /// A new agent joined the session.
    AgentSpawned {
        agent: Agent,
    },
    AgentStatus {
        status: AgentStatus,
    },
    /// The runner reported its own conversation id (and the model in use) for
    /// the emitting agent. Recorded so the agent can be resumed after a restart.
    AgentSession {
        native_session_id: String,
        model: Option<String>,
    },
    /// An item (text, reasoning or tool call) began. Deltas for it follow.
    ItemStarted {
        item: Item,
    },
    ItemDelta {
        item_id: String,
        delta: ItemDelta,
    },
    /// The final state of an item. It replaces whatever the client accumulated.
    ItemCompleted {
        item: Item,
    },
    /// The agent's plan. Always the full list, never a patch.
    PlanUpdated {
        entries: Vec<PlanEntry>,
    },
    /// Running totals for the emitting agent.
    Usage {
        cost_usd: f64,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        #[ts(optional, type = "number")]
        cache_read: Option<u64>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        #[ts(optional, type = "number")]
        cache_write: Option<u64>,
        #[ts(type = "number")]
        tokens_in: u64,
        #[ts(type = "number")]
        tokens_out: u64,
    },
    /// How full the emitting agent's context window is and what fills it. The
    /// newest one replaces the one before. Not every runner can report it.
    ContextUsage {
        #[ts(type = "number")]
        used_tokens: u64,
        #[ts(type = "number")]
        max_tokens: u64,
        /// Empty when the runner reports only the two totals.
        categories: Vec<ContextCategory>,
        /// Finer rows for some categories, for example the messages by tool.
        details: Vec<ContextDetail>,
        /// True when Calin computed the figures itself rather than the runner.
        estimated: bool,
    },
    Compaction {
        action: CompactionAction,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        #[ts(optional)]
        context: Option<CompactionContext>,
    },
    /// Tool result sizes after `item_completed` (tool output spec, section 3).
    ToolOutputMeasured {
        item_id: String,
        /// The tool's own name, for example `Bash` or `mcp__calin__list_repos`.
        tool: String,
        /// UTF-8 bytes of the result text the model received.
        #[ts(type = "number")]
        model_bytes: u64,
        /// Set when the CLI kept the whole output from the model.
        #[serde(default, skip_serializing_if = "Option::is_none")]
        #[ts(optional)]
        bound: Option<OutputBound>,
        /// The `item_id` of an earlier call of this agent whose saved output
        /// this call reads back.
        #[serde(default, skip_serializing_if = "Option::is_none")]
        #[ts(optional)]
        reads_back: Option<String>,
    },
    /// A repo joined the session's repo set.
    RepoAttached {
        repo: SessionRepo,
    },
    /// An agent asked to use a tool and waits for a decision.
    PermissionRequested {
        request: PermissionRequest,
    },
    /// A permission request was answered. `agent_id` is the agent that asked.
    PermissionResolved {
        request_id: String,
        decision: PermissionDecision,
        by: DecisionSource,
        message: Option<String>,
    },
    /// A file in one of the session's repos changed. Emitted when an edit tool
    /// call completes (`agent_id` is the agent) and when the user saves a file
    /// in the editor (`agent_id` is absent).
    FileChanged {
        /// Absent when the path is outside every attached repo.
        session_repo_id: Option<String>,
        /// Relative to the repo root when `session_repo_id` is set, absolute otherwise.
        path: String,
        op: FileOp,
    },
    /// A pull request was opened for one of the session's repos, or an
    /// existing one for its branch was found.
    PullRequestOpened {
        pull_request: PullRequest,
    },
    /// The pull request changed: its state, checks or review. Always the full value.
    PullRequestUpdated {
        pull_request: PullRequest,
    },
    /// The session was linked to an issue or a pull request: by the user, or
    /// because a pull request's head branch is the session's branch. Links
    /// that come from `pull_request_opened` and from the session's issue are
    /// not recorded again.
    WorkLinked {
        link: WorkLink,
    },
    /// The user removed a link that a `work_linked` event made.
    WorkUnlinked {
        item: WorkRef,
    },
    /// The emitting agent (or the user, when `agent_id` is absent) sent a
    /// message. Appended to the sender's session.
    MessageSent {
        message: AgentMessage,
    },
    /// A message arrived for an agent of this session, or for the user.
    /// Appended to the recipient's session.
    MessageReceived {
        message: AgentMessage,
    },
    /// The emitting agent asked the user a question and the session waits.
    QuestionAsked {
        question: Question,
    },
    /// The user answered. `agent_id` is the agent that asked. `by` is `user`,
    /// or `expired` with an empty answer when the session ended first.
    QuestionAnswered {
        question_id: String,
        answer: String,
        by: DecisionSource,
    },
    /// A workflow run began in this session.
    WorkflowStarted {
        workflow_id: String,
        name: String,
        graph: WorkflowGraph,
        budget_usd: Option<f64>,
    },
    /// A workflow node started, or finished through `port`.
    WorkflowNode {
        node_id: String,
        phase: NodePhase,
        port: Option<String>,
        outcome: Option<String>,
    },
    /// The workflow run ended. `status` is never `running`.
    WorkflowFinished {
        status: WorkflowStatus,
        reason: Option<String>,
    },
    /// The emitting agent's runner reported the plan's limit windows.
    Limits {
        windows: Vec<LimitWindow>,
    },
    /// The user deleted attachments of this session. The messages that
    /// carried them stay; their files are gone.
    AttachmentsDeleted {
        attachment_ids: Vec<String>,
    },
    /// The worktree of this session repo was deleted (workspace spec,
    /// section 2). Its branch stays.
    WorktreeRemoved {
        session_repo_id: String,
    },
    /// The worktree of this session repo was put back on its branch.
    WorktreeRestored {
        session_repo_id: String,
    },
    /// The session's merged branch in this repo was deleted, as the user
    /// confirmed it (workspace spec, section 2, "Cleaning up merged work"):
    /// in the clone (`local`) and on `origin` (`remote`), at `tip`.
    BranchDeleted {
        session_repo_id: String,
        branch: String,
        tip: String,
        #[serde(default)]
        local: bool,
        #[serde(default)]
        remote: bool,
    },
    /// The user archived the session, or unarchived it (workspace spec,
    /// section 5).
    SessionArchived {
        archived: bool,
    },
    /// Build folders of a worktree of this archived session's tree were
    /// deleted (workspace spec, section 5, "Freeing build folders"): the
    /// worktree of `session_repo_id` of the session `worktree_session_id`
    /// (this one or a descendant). `folders` are relative to the worktree;
    /// `bytes` is what they held. `clean` is the repo's clean command, run
    /// first, when it has one.
    BuildFoldersFreed {
        worktree_session_id: String,
        session_repo_id: String,
        repo_name: String,
        folders: Vec<String>,
        #[ts(type = "number")]
        bytes: u64,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        #[ts(optional)]
        clean: Option<CleanOutcome>,
    },
    /// The agent proposed commands for a repo with `propose_repo_commands`
    /// (workspace spec, section 6, "Repo commands"). They wait in Settings →
    /// Projects for the user to accept or reject; nothing was written.
    RepoCommandsProposed {
        repo_name: String,
        keys: Vec<crate::RepoCommandKey>,
        reason: String,
    },
    /// The lead's choice for the next turn. Null restores the runner's default.
    ModelChanged {
        model: Option<String>,
    },
    /// The lead's effort changed (`PUT /sessions/{id}/effort`); it applies
    /// from the lead's next message. `agent_id` is the lead, when it has
    /// started.
    EffortChanged {
        effort: Option<crate::Effort>,
    },
    /// The user turned automatic resume after a usage limit on or off
    /// (`PUT /sessions/{id}/auto-resume`; integrations spec, section 1).
    AutoResumeChanged {
        enabled: bool,
    },
    /// The user turned the lead's advisor on or off (`PUT
    /// /sessions/{id}/advisor`); it applies from the lead's next start.
    AdvisorChanged {
        enabled: bool,
    },
    /// A session that waits on a usage limit will continue by itself at
    /// this time, Unix milliseconds. Follows the `waiting` status it is for;
    /// a later status, or the setting turned off, ends it.
    AutoResumeArmed {
        #[ts(type = "number")]
        at: i64,
    },
    /// The lead declared the task's steps (`set_steps`). Always the full
    /// list, in order.
    StepsSet {
        steps: Vec<Step>,
    },
    TodoChanged {
        todo: crate::SetTodoRequest,
        resumed: bool,
    },
    /// The session got another title: the user's, or with an agent id the
    /// lead's summary of the request (`name_task`).
    SessionRenamed {
        title: String,
    },
    /// The user pinned the session to the top of the task list, or unpinned it.
    SessionPinned {
        pinned: bool,
    },
    /// An input for the lead agent (a `user_message`, a `message_received`
    /// or a `question_answered`, the event `input_id`) is not the agent's
    /// yet: it is handed over `until` says when. `input_handed` follows.
    /// An input with neither event was handed over at once. A later
    /// `input_queued` for the same input says it waits for something else now.
    InputQueued {
        input_id: String,
        until: InputWait,
        /// True once Calin wrote the input to the agent, which reads it at
        /// its next step: it can no longer be taken back. Absent while
        /// Calin holds it.
        #[serde(default, skip_serializing_if = "Option::is_none")]
        #[ts(optional)]
        written: Option<bool>,
    },
    /// The lead agent has the input `input_id` that an `input_queued` said
    /// waited. `agent_id` is that agent.
    InputHanded {
        input_id: String,
    },
    /// The user took back the message `input_id` while it still waited in
    /// Calin: the agent never gets it (the "Messages" semantics in `api.rs`).
    InputWithdrawn {
        input_id: String,
    },
    IdleReturn {
        #[serde(default, skip_serializing_if = "Option::is_none")]
        #[ts(optional)]
        reason: Option<IdleResumeReason>,
        #[ts(type = "number | null")]
        idle_ms: Option<i64>,
        #[ts(type = "number | null")]
        used_tokens: Option<u64>,
        checkpoint_bytes: Option<u32>,
        eligible: bool,
        fresh: bool,
    },
    /// Something went wrong that the user should see in the transcript.
    Error {
        message: String,
    },
    /// An event of a type this build does not know, such as `budget_set` of
    /// the session budgets removed on 2026-11-30 (integrations spec, section
    /// 1): a log is never rewritten, so old types still parse, and every
    /// reader skips this one.
    #[serde(other)]
    Ignored,
}

#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum IdleResumeReason {
    Recent,
    SmallContext,
    MissingContext,
    Interrupted,
    Stale,
    PriorAttachment,
    IncompleteHistory,
    MissingResult,
    UnsafeText,
    TooLarge,
    ObserveOnly,
    ResumeRequested,
}

/// What an input for the lead agent waits for (`input_queued`).
#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum InputWait {
    /// The session's repos to be ready.
    Preparing,
    /// The ship in progress to end: it commits and pushes the worktrees.
    Shipping,
    /// A free slot: the session is queued.
    Slot,
    /// The agent's turn to end: its runner cannot take input mid-turn, or
    /// the turn was interrupted or ran out of the plan's allowance.
    TurnEnd,
    /// The agent to read it, at its next step (the end of its current tool
    /// call) in the turn that runs. Calin holds it until a tool call of the
    /// agent runs, then writes it (`written`).
    NextStep,
    /// A workflow node that is not the lead's to end.
    Workflow,
}

#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum ItemStatus {
    Running,
    Completed,
    Failed,
    /// A tool call the user or the policy refused.
    Declined,
}

#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct CompactionContext {
    pub threshold_percent: u32,
    #[ts(type = "number")]
    pub used_tokens: u64,
    #[ts(type = "number")]
    pub max_tokens: u64,
}

#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum CompactionAction {
    Suggested,
    Deferred,
    Declined,
    Requested,
    Completed,
    Failed,
    Observed,
}

/// A piece of an agent's turn with a stable id and a lifecycle.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct Item {
    pub id: String,
    pub status: ItemStatus,
    pub content: ItemContent,
}

#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[serde(tag = "kind", rename_all = "snake_case")]
#[ts(export)]
pub enum ItemContent {
    Text {
        text: String,
    },
    Reasoning {
        text: String,
    },
    Tool {
        /// The tool's own name, for example `Bash` or `Edit`.
        name: String,
        tool_kind: ToolKind,
        /// One line describing this call, for example the command or the file path.
        title: String,
        input: serde_json::Value,
        output: Option<String>,
        /// Absolute paths of the files this call reads or writes, when known.
        #[serde(default)]
        locations: Vec<String>,
    },
}

/// What a tool does, in the vocabulary of the Agent Client Protocol.
#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum ToolKind {
    Read,
    Edit,
    Delete,
    Move,
    Search,
    Execute,
    Think,
    Fetch,
    /// Delegation to another agent.
    Task,
    Other,
}

/// A chunk appended to a running item.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[serde(tag = "kind", rename_all = "snake_case")]
#[ts(export)]
pub enum ItemDelta {
    /// Appends to a `Text` item.
    Text { text: String },
    /// Appends to a `Reasoning` item.
    Reasoning { text: String },
    /// Appends to a `Tool` item's output.
    Output { text: String },
}

/// Where a step of the task stands, as the lead declares it.
#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum StepState {
    Pending,
    Running,
    Done,
    Failed,
    /// The step waits on the user.
    NeedsUser,
}

/// A repo's `clean` command as it ran in a worktree before its build folders
/// were freed (workspace spec, section 5, "Freeing build folders").
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct CleanOutcome {
    pub command: String,
    pub end: CleanEnd,
    /// How it failed, for example `exit status: 1`.
    #[serde(default)]
    #[ts(optional)]
    pub detail: Option<String>,
    /// Tracked files it changed, relative to the worktree. Never restored.
    #[serde(default)]
    pub changed_tracked: Vec<String>,
}

#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum CleanEnd {
    Succeeded,
    Failed,
    /// Still running at the limit, and killed with what it started.
    TimedOut,
}

/// One step of the task, as the lead declares it with `set_steps`.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct Step {
    /// One line; it is also how the step is known from one list to the next.
    pub title: String,
    pub state: StepState,
    #[serde(default)]
    #[ts(optional)]
    pub detail: Option<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    #[ts(optional, as = "Option<Vec<StepTodo>>")]
    pub todos: Vec<StepTodo>,
}

#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[serde(tag = "kind", rename_all = "snake_case", deny_unknown_fields)]
#[ts(export)]
pub enum StepTodo {
    Agent {
        id: String,
        text: String,
        done: bool,
    },
    Manual {
        id: String,
        text: String,
        blocking: bool,
    },
}

#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[serde(tag = "kind", rename_all = "snake_case")]
#[ts(export)]
pub enum TaskTodo {
    Agent {
        id: String,
        text: String,
        done: bool,
    },
    Manual {
        id: String,
        text: String,
        blocking: bool,
        done: bool,
    },
}

/// A step with when it ran, as `SessionDetail::steps` serves it.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct TaskStep {
    pub title: String,
    pub state: StepState,
    #[serde(default)]
    #[ts(optional)]
    pub detail: Option<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    #[ts(optional, as = "Option<Vec<TaskTodo>>")]
    pub todos: Vec<TaskTodo>,
    /// Unix milliseconds: when it first ran (or was declared finished).
    #[ts(type = "number | null")]
    pub started_at: Option<i64>,
    /// Unix milliseconds: when it turned done or failed.
    #[ts(type = "number | null")]
    pub finished_at: Option<i64>,
    /// For a finished step: the time from its start to its end.
    #[ts(type = "number | null")]
    pub spent_ms: Option<i64>,
}

#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum PlanStatus {
    Pending,
    InProgress,
    Completed,
}

/// Whether a context category fills the window, could be loaded on demand, is
/// kept back for compaction, or is still free.
#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum ContextKind {
    Used,
    Deferred,
    Buffer,
    Free,
}

/// One part of the context window, for example the system prompt or the messages.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct ContextCategory {
    /// The runner's own id; an id Calin does not know is shown by its `name`.
    pub id: String,
    pub name: String,
    #[ts(type = "number")]
    pub tokens: u64,
    pub kind: ContextKind,
}

/// A finer row under a category: one tool's calls and results, the user's messages.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct ContextDetail {
    /// The `id` of the category it belongs to.
    pub category: String,
    pub name: String,
    #[ts(type = "number")]
    pub tokens: u64,
}

/// How a CLI kept a tool's whole output from the model.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct OutputBound {
    pub kind: OutputBoundKind,
    /// The whole output's size, in `unit`, as the CLI reported it.
    #[ts(type = "number")]
    pub full: u64,
    pub unit: SizeUnit,
}

#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum OutputBoundKind {
    /// The model got a preview and the path of a file that holds the whole.
    Saved,
    /// The model got none of it, only an error that asks for a smaller part.
    Refused,
}

#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum SizeUnit {
    Bytes,
    Chars,
    Tokens,
}

#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct PlanEntry {
    pub content: String,
    pub status: PlanStatus,
}

#[cfg(test)]
mod old_logs {
    use super::*;

    #[test]
    fn an_event_of_a_type_this_build_does_not_know_parses_as_ignored() {
        // A line of a log written while session budgets existed.
        let line = r#"{"type":"budget_set","budget":{"tokens":1000,"cost_usd":null}}"#;
        let body: EventBody = serde_json::from_str(line).unwrap();
        assert_eq!(body, EventBody::Ignored);
        let line = r#"{"type":"from_a_later_build"}"#;
        assert_eq!(
            serde_json::from_str::<EventBody>(line).unwrap(),
            EventBody::Ignored
        );
    }

    #[test]
    fn a_tool_output_measure_leaves_out_what_it_does_not_know() {
        let plain = EventBody::ToolOutputMeasured {
            item_id: "toolu_1".into(),
            tool: "Read".into(),
            model_bytes: 12,
            bound: None,
            reads_back: Some("toolu_0".into()),
        };
        assert_eq!(
            serde_json::to_string(&plain).unwrap(),
            r#"{"type":"tool_output_measured","item_id":"toolu_1","tool":"Read","model_bytes":12,"reads_back":"toolu_0"}"#
        );
        let line = r#"{"type":"tool_output_measured","item_id":"toolu_0","tool":"Bash","model_bytes":2300,"bound":{"kind":"saved","full":113858,"unit":"bytes"}}"#;
        let saved: EventBody = serde_json::from_str(line).unwrap();
        assert_eq!(
            saved,
            EventBody::ToolOutputMeasured {
                item_id: "toolu_0".into(),
                tool: "Bash".into(),
                model_bytes: 2300,
                bound: Some(OutputBound {
                    kind: OutputBoundKind::Saved,
                    full: 113_858,
                    unit: SizeUnit::Bytes,
                }),
                reads_back: None,
            }
        );
    }
}
