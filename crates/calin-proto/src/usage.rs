//! Usage, plan limits, issues and automations. The rules are in
//! `docs/specs/2026-11-28-integrations.md`.

use serde::{Deserialize, Serialize};
use ts_rs::TS;

use crate::{AttachRepoRequest, Effort, PermissionMode, SessionStatus, WorkComment};

#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, Default, PartialEq)]
#[ts(export)]
pub struct UsageTotals {
    pub cost_usd: f64,
    #[ts(type = "number")]
    pub tokens_in: u64,
    #[ts(type = "number")]
    pub tokens_out: u64,
    /// Root sessions that used anything in the range.
    pub sessions: u32,
}

/// What a session's own agents used: running totals.
#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, Default, PartialEq)]
#[ts(export)]
pub struct SessionUsage {
    pub cost_usd: f64,
    #[ts(type = "number")]
    pub tokens: u64,
}

#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, Default, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum UsageBy {
    #[default]
    Day,
    Session,
    Repo,
    Runner,
    Model,
    /// By the role of the session's lead (empty for a session without one).
    Role,
}

/// How long one point of a `by=day` breakdown and of the series is: the
/// server picks it from the length of the range so a chart stays readable.
#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum UsageBucket {
    Day,
    /// From Monday.
    Week,
    Month,
}

#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct UsageRow {
    /// What the row is about: the first local date `YYYY-MM-DD` of a day,
    /// week or month, a session id, a repo id (empty for sessions without a
    /// repo), a runner id, a model name or a role (empty for none).
    pub key: String,
    /// The same, for display: the date, the session's title, the repo's name.
    pub label: String,
    pub totals: UsageTotals,
}

/// `GET /api/v1/usage`.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct Usage {
    /// Unix milliseconds, as applied after defaults and clamping.
    #[ts(type = "number")]
    pub from: i64,
    #[ts(type = "number")]
    pub to: i64,
    pub by: UsageBy,
    pub totals: UsageTotals,
    pub rows: Vec<UsageRow>,
    /// What the same range's length before `from` used, with the same
    /// filters. Absent when the range starts at the first record (`from=0`).
    #[serde(default)]
    #[ts(optional)]
    pub previous: Option<UsageTotals>,
    /// The grouping over time, for a chart.
    #[serde(default)]
    #[ts(optional)]
    pub series: Option<UsageSeries>,
    /// The values each filter can take in the range, whatever the filters.
    #[serde(default)]
    #[ts(optional)]
    pub options: Option<UsageOptions>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub analytics: Option<UsageAnalytics>,
}

#[derive(Serialize, Deserialize, TS, Clone, Debug, Default, PartialEq)]
#[ts(export)]
pub struct UsageAnalytics {
    pub current: TaskMetrics,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub previous: Option<TaskMetrics>,
    pub tasks: Vec<TaskUsage>,
}

#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct TaskUsage {
    pub id: String,
    pub title: String,
    pub metrics: TaskMetrics,
}

#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, Default, PartialEq)]
#[ts(export)]
pub struct TaskMetrics {
    #[ts(type = "number")]
    pub tasks: u64,
    #[ts(type = "number")]
    pub sessions: u64,
    #[ts(type = "number")]
    pub tokens_in: u64,
    #[ts(type = "number")]
    pub tokens_out: u64,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional, type = "number")]
    pub uncached_input: Option<u64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional, type = "number")]
    pub cache_read: Option<u64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional, type = "number")]
    pub cache_write: Option<u64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub cost_usd: Option<f64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub median_tokens: Option<f64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub median_cost_usd: Option<f64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub median_duration_ms: Option<f64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub context_mean: Option<f64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional, type = "number")]
    pub context_peak: Option<u64>,
    #[ts(type = "number")]
    pub failed_sessions: u64,
    #[ts(type = "number")]
    pub resumes: u64,
    #[ts(type = "number")]
    pub counter_resets: u64,
    #[ts(type = "number")]
    pub suggestions: u64,
    #[ts(type = "number")]
    pub accepted: u64,
    #[ts(type = "number")]
    pub declined: u64,
    #[serde(default)]
    #[ts(type = "number")]
    pub deferred: u64,
    #[serde(default)]
    #[ts(type = "number")]
    pub completed: u64,
    #[serde(default)]
    #[ts(type = "number")]
    pub failed_compactions: u64,
    #[serde(default)]
    #[ts(type = "number")]
    pub observed: u64,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional, type = "number")]
    pub tool_bytes_before: Option<u64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional, type = "number")]
    pub tool_bytes_after: Option<u64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional, type = "number")]
    pub retrievals: Option<u64>,
}

/// One value a filter offers: what to send and what to show.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct UsageOption {
    /// The value to send back; `~` stands for "none" (no repo, no role, no model).
    pub value: String,
    pub label: String,
}

/// The values that exist in the range, for each filter.
#[derive(Serialize, Deserialize, TS, Clone, Debug, Default, PartialEq)]
#[ts(export)]
pub struct UsageOptions {
    pub repos: Vec<UsageOption>,
    pub runners: Vec<UsageOption>,
    pub models: Vec<UsageOption>,
    pub roles: Vec<UsageOption>,
}

/// A group of the chart: one of the biggest ones, or the rest.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct UsageSeriesKey {
    pub key: String,
    pub label: String,
    /// True for the one group that adds up everything not in the top.
    pub other: bool,
}

#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct UsageGroup {
    pub key: String,
    pub cost_usd: f64,
    #[ts(type = "number")]
    pub tokens_in: u64,
    #[ts(type = "number")]
    pub tokens_out: u64,
}

/// One bucket of the range: its first local date and what each group used
/// in it. A group that used nothing is left out.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct UsagePoint {
    pub date: String,
    pub groups: Vec<UsageGroup>,
}

/// The range over time, split by the grouping: the biggest groups first,
/// the rest as one "Other". For `by=day` there is one group, `all`.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct UsageSeries {
    pub bucket: UsageBucket,
    pub keys: Vec<UsageSeriesKey>,
    /// Every bucket of the range in order, the empty ones included.
    pub points: Vec<UsagePoint>,
}

/// One agent's use inside a task, in the range.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct UsageAgent {
    pub agent_id: String,
    pub session_id: String,
    pub session_title: String,
    /// The agent's own role: `lead` for the one that talks to the user.
    pub agent_role: String,
    pub runner: String,
    pub model: Option<String>,
    pub totals: UsageTotals,
}

/// What one role of a task used, with the agents behind it, the most
/// expensive first.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct UsageRole {
    /// Empty for sessions without a role.
    pub role: String,
    pub totals: UsageTotals,
    pub agents: Vec<UsageAgent>,
}

/// `GET /api/v1/usage/sessions/{id}`. Subagents are not listed: their use
/// is in the totals of the agent that ran them.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct UsageSession {
    pub id: String,
    pub title: String,
    pub totals: UsageTotals,
    pub roles: Vec<UsageRole>,
}

/// One window of the agent plan's limits, as the agent CLI reports it.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct LimitWindow {
    /// The CLI's name for it, for example `five_hour` or `seven_day`.
    pub name: String,
    /// The share of the window already used, from 0 to 1.
    pub used: f64,
    /// When the window resets, in Unix milliseconds, when the CLI says.
    #[ts(type = "number | null")]
    pub resets_at: Option<i64>,
    /// True while requests are refused because of this window.
    pub refused: bool,
}

/// The newest limits a runner reported. `GET /api/v1/usage/limits` returns one per runner.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct RunnerLimits {
    pub runner: String,
    pub windows: Vec<LimitWindow>,
    #[ts(type = "number")]
    pub reported_at: i64,
}

#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum IssueState {
    Open,
    Closed,
}

/// Why a closed issue was closed, as GitHub says (`stateReason`).
#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum IssueStateReason {
    Completed,
    NotPlanned,
}

/// A GitHub issue of a repo, as listed.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct Issue {
    pub number: u32,
    pub title: String,
    pub state: IssueState,
    /// Why it was closed; absent while open, and when GitHub did not say.
    #[serde(default)]
    #[ts(optional)]
    pub state_reason: Option<IssueStateReason>,
    pub labels: Vec<String>,
    pub author: Option<String>,
    /// Unix milliseconds; absent when GitHub did not say.
    #[serde(default)]
    #[ts(optional, type = "number")]
    pub created_at: Option<i64>,
    /// Logins of the people it is assigned to; absent when GitHub did not say.
    #[serde(default)]
    #[ts(optional)]
    pub assignees: Option<Vec<String>>,
    #[ts(type = "number")]
    pub updated_at: i64,
    pub url: String,
}

#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct IssueDetail {
    pub issue: Issue,
    /// Markdown.
    pub body: String,
    /// Oldest first. Filled in when one issue is asked for; empty in lists.
    #[serde(default)]
    pub comments: Vec<WorkComment>,
}

/// The issue a session was started from.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct IssueRef {
    pub repo_id: String,
    pub number: u32,
    pub title: String,
    pub url: String,
}

/// Names the issue to start a session from.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct FromIssue {
    pub repo_id: String,
    pub number: u32,
}

/// What starts an automation.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[serde(tag = "kind", rename_all = "snake_case")]
#[ts(export)]
pub enum AutomationTrigger {
    /// A five-field cron expression in the server's local time.
    Schedule { cron: String },
    /// A new open issue in a repo, with this label when one is given.
    Issue {
        repo_id: String,
        label: Option<String>,
    },
    /// A new open pull request in a repo.
    PullRequest { repo_id: String },
}

/// The session an automation starts. `prompt` is a template.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct AutomationSession {
    pub prompt: String,
    #[serde(default)]
    pub workflow: Option<String>,
    #[serde(default)]
    pub repos: Vec<AttachRepoRequest>,
    #[serde(default)]
    pub runner: Option<String>,
    #[serde(default)]
    pub model: Option<String>,
    /// `autonomous` or `accept_edits`. `ask` is refused.
    pub permission_mode: PermissionMode,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub effort: Option<Effort>,
}

/// The body of `POST /automations` and `PUT /automations/{id}`.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct AutomationRequest {
    /// 1 to 80 characters.
    pub name: String,
    pub enabled: bool,
    pub trigger: AutomationTrigger,
    pub session: AutomationSession,
    /// Archive each session it started once that session finishes its work
    /// (review or done). Off when left out.
    #[serde(default)]
    pub auto_archive: bool,
    /// Switch off after the first scheduled run that starts a session. Off
    /// when left out.
    #[serde(default)]
    pub once: bool,
}

#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum AutomationOutcome {
    /// A session was started.
    Started,
    /// Nothing was started: the previous session of this automation is still active.
    Skipped,
    /// The session could not be created.
    Failed,
}

/// One time an automation fired.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct AutomationRun {
    pub id: String,
    #[ts(type = "number")]
    pub at: i64,
    /// What fired it, in words: `schedule`, `issue #12`, `pull request #7` or `manual`.
    pub cause: String,
    pub outcome: AutomationOutcome,
    pub session_id: Option<String>,
    /// The started session's status now.
    pub session_status: Option<SessionStatus>,
    /// Why it was skipped or failed.
    pub detail: Option<String>,
}

#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct Automation {
    pub id: String,
    pub name: String,
    pub enabled: bool,
    pub trigger: AutomationTrigger,
    pub session: AutomationSession,
    pub auto_archive: bool,
    pub once: bool,
    /// The trigger in words, for example "Every weekday at 08:00".
    pub trigger_text: String,
    /// For a schedule that is enabled: the next time it will fire.
    #[ts(type = "number | null")]
    pub next_run_at: Option<i64>,
    /// For an issue or pull request trigger: when GitHub was last asked.
    #[ts(type = "number | null")]
    pub last_poll_at: Option<i64>,
    /// Why the last poll failed, when it did.
    pub last_poll_problem: Option<String>,
    pub last_run: Option<AutomationRun>,
    /// Set when Calin switched the automation off after repeated failures.
    pub disabled_reason: Option<String>,
    #[ts(type = "number")]
    pub created_at: i64,
}

/// The body of `POST /automations/{id}/run`.
#[derive(Serialize, Deserialize, TS, Clone, Debug, Default, PartialEq)]
#[ts(export)]
pub struct RunAutomationRequest {
    /// For an issue or pull request trigger: the item to run on. Required there.
    #[serde(default)]
    #[ts(optional)]
    pub number: Option<u32>,
}

/// `GET /automations/cron?expr=`: what a cron expression means.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct CronPreview {
    /// The expression in words. Absent when it is not valid.
    pub text: Option<String>,
    /// The next five times it would fire, in Unix milliseconds.
    #[ts(type = "Array<number>")]
    pub next: Vec<i64>,
    /// Why the expression is not valid.
    pub problem: Option<String>,
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    #[test]
    fn usage_preserves_reported_zeroes_and_omits_unavailable_metrics() {
        let mut reply = json!({
            "from": 0, "to": 1, "by": "session", "rows": [],
            "totals": UsageTotals::default()
        });
        let old: Usage = serde_json::from_value(reply.clone()).unwrap();
        assert!(
            serde_json::to_value(old)
                .unwrap()
                .get("analytics")
                .is_none()
        );
        reply["analytics"] = json!({
            "current": {
                "tasks": 1, "sessions": 2, "tokens_in": 20, "tokens_out": 4,
                "cache_read": 0, "median_tokens": 24.0, "resumes": 0,
                "failed_sessions": 0, "counter_resets": 1, "suggestions": 9,
                "accepted": 5, "declined": 1, "deferred": 3, "completed": 4,
                "failed_compactions": 1, "observed": 2
            },
            "tasks": []
        });
        let usage: Usage = serde_json::from_value(reply.clone()).unwrap();
        assert_eq!(
            serde_json::to_value(usage).unwrap()["analytics"],
            reply["analytics"]
        );
    }
}
