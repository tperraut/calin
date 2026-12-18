use std::collections::BTreeMap;

use serde::{Deserialize, Serialize};
use ts_rs::TS;

use crate::{Effort, PermissionMode};

#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum IdleMode {
    Off,
    Observe,
    Ask,
    Fresh,
}

#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, Default, PartialEq, Eq)]
#[ts(export)]
pub struct TaskPreferences {
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub idle_handoff: Option<IdleMode>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub check_output: Option<bool>,
}

/// Machine-local settings, stored in the data directory.
#[derive(Serialize, Deserialize, TS, Clone, Debug, Default, PartialEq)]
#[ts(export)]
pub struct Settings {
    /// Absolute path of the home repo: the repo sessions are launched from,
    /// which lists the other repos in `.calin/repos.yaml`. Absent until set.
    #[serde(default)]
    pub home_repo: Option<String>,
    /// Directories searched for local clones of the repos the home repo declares.
    #[serde(default)]
    pub scan_roots: Vec<String>,
    /// Where a declared repo with no local clone is cloned to. The server
    /// fills in its default (`<data dir>/repos`) when this is absent.
    #[serde(default)]
    pub clone_root: Option<String>,
    /// How many root sessions may be preparing or running at once. Others wait
    /// as `queued`, oldest first. The server fills in its default (4) when
    /// this is absent. Child sessions do not count: they have their own limit.
    #[serde(default)]
    pub max_parallel: Option<u32>,
    /// The runner of a session that names none. Absent, or a runner this
    /// server does not have, leaves the server's own default.
    #[serde(default)]
    pub default_runner: Option<String>,
    /// The model of a session that names none, by runner id. A runner that
    /// is not listed uses its CLI's own default.
    #[serde(default)]
    pub default_models: BTreeMap<String, String>,
    /// The effort of a session that names none, by runner id. A runner
    /// that is not listed uses its CLI's own default.
    #[serde(default)]
    #[ts(optional, as = "Option<BTreeMap<String, Effort>>")]
    pub default_efforts: BTreeMap<String, Effort>,
    /// The permission mode of a session that names none, however it starts
    /// (composer, automation, pull request or impact session, API). The server
    /// fills in its default (`autonomous`) when this is absent.
    #[serde(default)]
    #[ts(optional)]
    pub default_permission_mode: Option<PermissionMode>,
    /// How often, in minutes, pull requests and CI runs are read again from
    /// GitHub outside shipping, for linked sessions and the Work page. 0
    /// turns that off. The server fills in its default (5) when absent.
    /// Never in dry run.
    #[serde(default)]
    #[ts(optional)]
    pub github_refresh_minutes: Option<u32>,
    /// Pull the home repo every 5 minutes (workspace spec, section 8).
    /// Absent means on. Never in dry run.
    #[serde(default)]
    #[ts(optional)]
    pub home_pull: Option<bool>,
    /// The one GitHub project of the home repo, as `owner/number` or its URL.
    /// Optional: without it nothing of projects shows.
    #[serde(default)]
    #[ts(optional)]
    pub github_project: Option<String>,
    /// Move the project's items when a session's pull request opens or
    /// merges. Off by default.
    #[serde(default)]
    #[ts(optional)]
    pub project_auto_move: Option<bool>,
    /// The roles an agent can be started in: the lead of a new session
    /// (`planner` unless the request names another) and the children it
    /// dispatches. The server fills in four (planner, coder, reviewer,
    /// tester) when this is absent; an empty list means no roles.
    #[serde(default)]
    #[ts(optional)]
    pub roles: Option<Vec<Role>>,
    /// The role of a new task's lead when its request names none. The server
    /// fills in `planner` when this is absent.
    #[serde(default)]
    #[ts(optional)]
    pub lead_role: Option<String>,
    /// How many child sessions of one session may run at once. The server
    /// fills in its default (4) when this is absent.
    #[serde(default)]
    #[ts(optional)]
    pub max_children: Option<u32>,
    /// How many levels of child sessions may lie below a task: a session at
    /// the last level cannot dispatch. The server fills in its default (3).
    #[serde(default)]
    #[ts(optional)]
    pub max_depth: Option<u32>,
    #[serde(default)]
    #[ts(optional)]
    pub compaction_threshold_percent: Option<u32>,
    /// How long worktrees and archived sessions are kept. Stored only: no
    /// job reclaims anything yet. Absent means no limit at all.
    #[serde(default)]
    #[ts(optional)]
    pub worktree_retention: Option<WorktreeRetention>,
    /// Where a session goes on when its lead's plan allowance runs out
    /// (integrations spec, section 1). Off by default.
    #[serde(default)]
    pub fallback: Fallback,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub task_preferences: Option<TaskPreferences>,
}

/// What an agent started in a role runs on and is told. Each absent field
/// leaves the choice to what the request names, else the settings' defaults.
#[derive(Serialize, Deserialize, TS, Clone, Debug, Default, PartialEq, Eq)]
#[ts(export)]
pub struct Role {
    /// Unique, one line, for example `reviewer`.
    pub name: String,
    #[serde(default)]
    #[ts(optional)]
    pub runner: Option<String>,
    /// Applies only when the agent runs on the role's runner.
    #[serde(default)]
    #[ts(optional)]
    pub model: Option<String>,
    /// Applies only when the agent runs on the role's runner.
    #[serde(default)]
    #[ts(optional)]
    pub effort: Option<Effort>,
    /// The Claude Code agent this role runs as (`CatalogKind::Agent`): its
    /// name as `GET /catalog` lists it. Absent runs the role as before.
    /// Applies only when the agent runs on Claude.
    #[serde(default)]
    #[ts(optional)]
    pub agent: Option<String>,
    /// Added to the agent's system prompt.
    #[serde(default)]
    pub instructions: String,
    /// When to dispatch this role, in a sentence: what a lead reads to choose it.
    #[serde(default)]
    pub description: String,
    /// The kind of model and effort that suit the role: advice a lead weighs when it
    /// chooses them for a dispatch. A `runner`, `model` or `effort` set above decides instead.
    #[serde(default)]
    pub hint: String,
    /// Whether a child session in this role may dispatch children of its own. Absent
    /// means only the lead role may (`Settings::lead_role`); the server fills it in.
    #[serde(default)]
    #[ts(optional)]
    pub can_dispatch: Option<bool>,
}

/// Limits on what is kept on disk; 0 means no limit.
#[derive(Serialize, Deserialize, TS, Clone, Debug, Default, PartialEq, Eq)]
#[ts(export)]
pub struct WorktreeRetention {
    /// Keep the worktrees of at most this many finished sessions.
    #[serde(default)]
    pub keep_finished: u32,
    /// Reclaim a worktree nobody used for this many days.
    #[serde(default)]
    pub idle_days: u32,
    /// Delete an archived session after this many days.
    #[serde(default)]
    pub archived_days: u32,
}

/// A runner and one of its models.
#[derive(Serialize, Deserialize, TS, Clone, Debug, Default, PartialEq, Eq)]
#[ts(export)]
pub struct RunnerModel {
    pub runner: String,
    /// The runner's own default when absent.
    #[serde(default)]
    pub model: Option<String>,
}

/// The runners and models a session may continue on, in the user's order.
/// Off, or an empty order, means a session that runs out waits instead.
#[derive(Serialize, Deserialize, TS, Clone, Debug, Default, PartialEq, Eq)]
#[ts(export)]
pub struct Fallback {
    #[serde(default)]
    pub enabled: bool,
    #[serde(default)]
    pub order: Vec<RunnerModel>,
}

/// A named group of repos from the home repo's `.calin/repos.yaml`.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct RepoSet {
    pub name: String,
    /// In the order the home repo lists them. Unknown names are dropped.
    pub repo_ids: Vec<String>,
}

/// Whom a role's prompt is previewed for (`GET /roles/{name}/prompt?as=`).
#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, Default, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum PromptFor {
    /// The lead of a task the user starts.
    #[default]
    Lead,
    /// A child session another agent dispatched.
    Child,
}

/// The whole system prompt an agent started in a role is given, before any
/// repo is attached (`GET /roles/{name}/prompt`).
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct RolePrompt {
    pub text: String,
}
