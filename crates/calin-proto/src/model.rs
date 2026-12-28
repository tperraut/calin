use serde::{Deserialize, Serialize};
use ts_rs::TS;

use crate::{IssueRef, LinkedIssue, PullRequestBrief, SessionRepoSummary, WorkRef};

/// Where a session is in its lifecycle. See the lifecycle diagram in the design spec.
#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, PartialEq, Eq, Hash)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum SessionStatus {
    Queued,
    Preparing,
    Running,
    /// Parked on the user: a question, a permission request or a workflow gate.
    Waiting,
    /// The agent finished; the user reads the changes.
    Review,
    /// Pull requests are open and being watched.
    Shipping,
    Done,
    Failed,
    Cancelled,
}

impl SessionStatus {
    /// True while the session holds a queue slot.
    pub fn is_active(self) -> bool {
        matches!(self, Self::Preparing | Self::Running)
    }

    /// True once no agent will run again unless the user continues the session.
    pub fn is_settled(self) -> bool {
        matches!(
            self,
            Self::Review | Self::Shipping | Self::Done | Self::Failed | Self::Cancelled
        )
    }
}

/// What a session's row tells the user at a glance: whether it needs them
/// and why, without reading its events. `SessionStatus::Waiting` says only
/// that it waits; this says on what.
#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, PartialEq, Eq, Hash)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum Attention {
    /// An agent asked the user a question, or a workflow gate waits.
    Question,
    /// An agent waits for the user's permission to use a tool.
    Permission,
    /// The runner's plan allowance ran out: the session waits for its reset
    /// or for a resume on another runner.
    Limit,
    /// The session failed.
    Error,
    /// The agents are done; the user reads the result (`review`), or its
    /// pull requests are open (`shipping`).
    Review,
    /// Queued, preparing or running.
    Working,
    /// Every pull request merged or closed.
    Done,
    /// Stopped by the user (`cancelled`).
    Stopped,
}

/// How hard an agent thinks before it answers: Claude Code's `--effort`,
/// Codex's reasoning effort. Absent means the runner's own default.
#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, PartialEq, Eq, Hash)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum Effort {
    Low,
    Medium,
    High,
    Xhigh,
}

impl Effort {
    /// The word both CLIs take.
    pub fn as_str(self) -> &'static str {
        match self {
            Self::Low => "low",
            Self::Medium => "medium",
            Self::High => "high",
            Self::Xhigh => "xhigh",
        }
    }
}

/// Who answers when an agent asks to use a tool.
#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, Default, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum PermissionMode {
    /// Every request waits for the user.
    #[default]
    Ask,
    /// File edits inside the session's repos are allowed; everything else waits for the user.
    AcceptEdits,
    /// Every request is allowed by policy. Each one is still recorded.
    Autonomous,
}

/// Time in preparing or running, counting overlapping intervals once.
#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, Default, PartialEq, Eq)]
#[ts(export)]
pub struct ActiveTime {
    /// Milliseconds in completed intervals only.
    #[ts(type = "number")]
    pub spent_ms: i64,
    /// Start of the open interval in Unix milliseconds, or null while inactive.
    #[ts(type = "number | null")]
    pub running_since: Option<i64>,
    /// End of the last active interval in Unix milliseconds, absent while active or before work.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional, type = "number")]
    pub stopped_at: Option<i64>,
}

/// A unit of work started by the user (or dispatched by an agent).
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct Session {
    pub id: String,
    pub title: String,
    pub prompt: String,
    pub status: SessionStatus,
    /// Runner id of the lead agent, for example `mock` or `claude`. Follows
    /// the lead when another one takes over.
    pub runner: String,
    /// The lead agent's model: the one its runner reported, else the one it
    /// was started with; absent for the runner's default before it reports.
    #[serde(default)]
    #[ts(optional)]
    pub model: Option<String>,
    /// The requested model for the next turn, absent for the runner's default.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub selected_model: Option<String>,
    /// The lead agent's effort, as it was started or last changed; absent
    /// for the runner's default.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub effort: Option<Effort>,
    /// Whether the session continues by itself when a usage limit it waits
    /// on has reset (integrations spec, section 1). Absent means on.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub auto_resume: Option<bool>,
    /// Whether the lead agent may use its advisor, where its runner has one
    /// (root sessions only). Absent means off.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub advisor: Option<bool>,
    /// The role its lead was started in (`Settings::roles`), when it has one.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub role: Option<String>,
    /// How tool permission requests are answered. Absent in logs written before M1.
    #[serde(default)]
    pub permission_mode: PermissionMode,
    /// The workflow this session runs. Absent for the built-in `quick` behavior.
    #[serde(default)]
    pub workflow: Option<String>,
    /// The issue this session was started from, if any.
    #[serde(default)]
    pub issue: Option<IssueRef>,
    /// The automation that started this session, if one did.
    #[serde(default)]
    pub automation_id: Option<String>,
    /// Branch name used in every attached repo. Set once worktrees exist.
    pub branch: Option<String>,
    /// The repo set in short, the primary repo first, as `SessionDetail::repos`
    /// has it in full. Absent in session files written before it existed.
    // Not `repos`: `session.json` keeps the creation request's repos under that name.
    #[serde(default)]
    pub attached_repos: Vec<SessionRepoSummary>,
    /// The pull requests the session opened, in short, as last recorded:
    /// what a list of sessions shows. Filled in from the index.
    #[serde(default)]
    pub pull_requests: Vec<PullRequestBrief>,
    /// The issues the session is linked to by hand (GitHub work spec,
    /// section 1), oldest first; the one it started from is `issue`. Filled
    /// in from the index.
    #[serde(default)]
    pub linked_issues: Vec<LinkedIssue>,
    /// The pull requests the session is linked to and did not open: by hand,
    /// by branch, or for an impact report (GitHub work spec, section 4),
    /// oldest first. Their state is not stored. Filled in from the index.
    #[serde(default)]
    pub linked_pull_requests: Vec<WorkRef>,
    pub parent_session_id: Option<String>,
    /// Id of the root of the session tree; equals `id` for a root session.
    pub root_session_id: String,
    /// Sequence number of the newest event in this session's log.
    #[ts(type = "number")]
    pub head_seq: u64,
    /// Unix time in milliseconds.
    #[ts(type = "number")]
    pub created_at: i64,
    /// Unix time in milliseconds.
    #[ts(type = "number")]
    pub updated_at: i64,
    /// What this session's own agents used so far.
    #[serde(default)]
    #[ts(optional)]
    pub usage: Option<crate::SessionUsage>,
    /// Archived by the user: out of the list, whole, reachable by its
    /// address (workspace spec, section 5). False when absent.
    #[serde(default)]
    #[ts(optional, as = "Option<bool>")]
    pub archived: bool,
    /// Pinned by the user to the top of the task list. False when absent.
    #[serde(default)]
    #[ts(optional, as = "Option<bool>")]
    pub pinned: bool,
    /// Why the session needs the user, or what it does. For a root session
    /// it covers its whole team: a child that waits on the user (question,
    /// permission, limit) or still works shows here. Filled in from the
    /// index; absent in session files.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub attention: Option<Attention>,
    /// A root covers the whole task. A child counts only its own time.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub active_time: Option<Box<ActiveTime>>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub imported: Option<bool>,
}

/// How an agent exists: its own process, or a subagent reported by a parent process.
#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum AgentKind {
    Process,
    Subagent,
}

#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum AgentStatus {
    Starting,
    Running,
    /// Alive and waiting for the next message.
    Idle,
    Done,
    Failed,
    Stopped,
}

/// One agent taking part in a session. Agents are the nodes of the session graph.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct Agent {
    pub id: String,
    pub session_id: String,
    /// The agent that spawned this one, if any.
    pub parent_agent_id: Option<String>,
    pub kind: AgentKind,
    /// How the agent takes part: `lead` for a session's lead, or a
    /// subagent's type name. The team role is `team_role`.
    pub role: String,
    /// For a session's lead: the role from `Settings::roles` it was started
    /// in (`planner`, `coder`…), when it has one.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub team_role: Option<String>,
    pub runner: String,
    pub model: Option<String>,
    /// For a session's lead: its effort, as it was started or last changed;
    /// absent for the runner's default. Absent for a subagent.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub effort: Option<Effort>,
    /// The runner's own conversation id, used to resume the agent after a restart.
    #[serde(default)]
    pub native_session_id: Option<String>,
    pub status: AgentStatus,
    pub cost_usd: f64,
    #[ts(type = "number")]
    pub tokens_in: u64,
    #[ts(type = "number")]
    pub tokens_out: u64,
}
