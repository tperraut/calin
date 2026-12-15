//! GitHub work: issues, pull requests and CI runs across the repos, and how
//! sessions link to them. The rules are in `docs/specs/2026-11-29-github-work.md`.

use serde::{Deserialize, Serialize};
use ts_rs::TS;

use crate::{
    ChangeStatus, CheckState, Issue, IssueState, PermissionMode, PullRequestState, ReviewState,
    SessionStatus,
};

/// What a link points at on GitHub.
#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, PartialEq, Eq, Hash)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum WorkKind {
    Issue,
    PullRequest,
}

/// How a session came to be linked to an issue or a pull request.
#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum LinkOrigin {
    /// The session was started from it.
    StartedFrom,
    /// The session opened it when it shipped.
    Opened,
    /// Its head branch is the session's branch in that repo.
    Branch,
    /// The user linked it.
    User,
    /// The session writes an impact report of it (section 6).
    Impact,
}

/// A session linked to an issue or a pull request of a repo. A session has
/// at most one link per item.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct WorkLink {
    pub session_id: String,
    pub repo_id: String,
    pub kind: WorkKind,
    pub number: u32,
    pub url: String,
    pub title: String,
    pub origin: LinkOrigin,
    /// For a pull request: its head branch, when known.
    #[serde(default)]
    pub branch: Option<String>,
    /// Unix milliseconds.
    #[ts(type = "number")]
    pub linked_at: i64,
}

/// An issue a session is linked to by hand, in short: what a list of
/// sessions shows.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct LinkedIssue {
    pub repo_id: String,
    pub number: u32,
    pub title: String,
}

/// Names an issue or a pull request of a repo.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq, Hash)]
#[ts(export)]
pub struct WorkRef {
    pub repo_id: String,
    pub kind: WorkKind,
    pub number: u32,
}

/// A CI run's or one check's state: GitHub's status and conclusion in one word.
#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum RunState {
    Queued,
    InProgress,
    Success,
    Failure,
    Cancelled,
    Skipped,
    Neutral,
}

/// A session linked to an item, as a row of the Work page names it.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct LinkedSession {
    pub session_id: String,
    pub title: String,
    pub status: SessionStatus,
    pub origin: LinkOrigin,
}

/// An issue a pull request refers to: its repository on GitHub and its number.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct IssueReference {
    /// `owner/name`.
    pub repository: String,
    pub number: u32,
}

/// A pull request of a repo, opened by Calin or not.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct WorkPullRequest {
    pub repo_id: String,
    pub number: u32,
    pub title: String,
    pub state: PullRequestState,
    pub author: Option<String>,
    /// Unix milliseconds; absent when GitHub did not say.
    #[serde(default)]
    #[ts(optional, type = "number")]
    pub created_at: Option<i64>,
    /// Logins of the people it is assigned to; absent when GitHub did not say.
    #[serde(default)]
    #[ts(optional)]
    pub assignees: Option<Vec<String>>,
    /// Label names; absent when GitHub did not say.
    #[serde(default)]
    #[ts(optional)]
    pub labels: Option<Vec<String>>,
    #[ts(type = "number")]
    pub updated_at: i64,
    pub url: String,
    /// The head branch, when it is the repo's own (not a fork's).
    pub branch: Option<String>,
    pub base: Option<String>,
    /// The head branch's last commit as GitHub last listed it: for a merged
    /// pull request, the last commit it merged. Absent when not listed.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub head_sha: Option<String>,
    pub checks: CheckState,
    pub review: ReviewState,
    pub sessions: Vec<LinkedSession>,
    /// `owner/repo` on GitHub, when known.
    #[serde(default)]
    #[ts(optional)]
    pub repository: Option<String>,
    /// Lines added and removed, as GitHub last listed them; absent until read.
    #[serde(default)]
    #[ts(optional)]
    pub additions: Option<u32>,
    #[serde(default)]
    #[ts(optional)]
    pub deletions: Option<u32>,
    /// The issues it refers to (closing references, closing words in its body,
    /// `#N` in its title); absent when there are none.
    #[serde(default)]
    #[ts(optional)]
    pub issues: Option<Vec<IssueReference>>,
    /// True for a pull request linked to a session that no list has shown
    /// yet (`GET /sessions/{id}/pull-requests`): its state, checks and review
    /// are not known, and the title is the link's.
    #[serde(default)]
    #[ts(optional)]
    pub unread: Option<bool>,
}

#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct WorkIssue {
    pub repo_id: String,
    pub issue: Issue,
    pub sessions: Vec<LinkedSession>,
    /// The iteration of the settings' GitHub project the issue is in; absent
    /// without a project, without a value, or when it could not be read.
    #[serde(default)]
    #[ts(optional)]
    pub sprint: Option<IssueSprint>,
    /// The issue's priority in that project; absent as `sprint` is.
    #[serde(default)]
    #[ts(optional)]
    pub priority: Option<IssueChoice>,
    /// The issue's status in that project (its `Status` field, the board's
    /// columns); absent as `sprint` is.
    #[serde(default)]
    #[ts(optional)]
    pub status: Option<IssueChoice>,
}

/// An iteration of a GitHub project (its `Sprint` field).
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct IssueSprint {
    pub title: String,
    /// `YYYY-MM-DD`: what the sprints sort by.
    pub start_date: String,
}

/// A choice of a GitHub project's single-select field (its `Priority` or `Status` field).
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct IssueChoice {
    pub name: String,
    /// Where the choice sits among the field's options, first is 0: what the
    /// choices sort by. Absent when the options could not be read.
    #[serde(default)]
    #[ts(optional)]
    pub rank: Option<u32>,
    /// The colour GitHub gives the choice. Absent when it has none or GitHub
    /// sent one this enum does not know.
    #[serde(default)]
    #[ts(optional)]
    pub color: Option<ChoiceColor>,
}

/// The colours of a GitHub project's single-select options, by GitHub's names
/// (`ProjectV2SingleSelectFieldOptionColor`).
#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum ChoiceColor {
    Gray,
    Blue,
    Green,
    Yellow,
    Orange,
    Red,
    Pink,
    Purple,
}

impl ChoiceColor {
    /// The colour GitHub's GraphQL names (`BLUE`); `None` for a name this enum lacks.
    pub fn from_github(name: &str) -> Option<Self> {
        Some(match name {
            "GRAY" => Self::Gray,
            "BLUE" => Self::Blue,
            "GREEN" => Self::Green,
            "YELLOW" => Self::Yellow,
            "ORANGE" => Self::Orange,
            "RED" => Self::Red,
            "PINK" => Self::Pink,
            "PURPLE" => Self::Purple,
            _ => return None,
        })
    }
}

/// A GitHub Actions run of a repo.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct CiRun {
    pub repo_id: String,
    #[ts(type = "number")]
    pub id: u64,
    pub workflow: String,
    pub title: String,
    pub branch: Option<String>,
    pub sha: String,
    /// What started it: `push`, `pull_request`, `schedule`…
    pub event: String,
    pub state: RunState,
    pub url: String,
    #[ts(type = "number")]
    pub updated_at: i64,
    /// The pull request of its branch, when there is one.
    pub pull_request: Option<u32>,
    /// That pull request's sessions.
    pub sessions: Vec<LinkedSession>,
}

/// Why a repo is missing from a list.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct RepoProblem {
    pub repo_id: String,
    pub name: String,
    pub problem: String,
}

/// GitHub's hourly request budget, when it keeps Calin from asking (GitHub work spec, section 4).
/// The lists then show what was read before, and say so once instead of one problem per repo.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct GithubLimit {
    /// True when GitHub refused a read and nothing is asked until `resumes_at`; false when the
    /// budget is nearly spent and what was read is kept until then, so that it does not run dry.
    pub reached: bool,
    /// When reads resume, in Unix milliseconds.
    #[ts(type = "number")]
    pub resumes_at: i64,
    /// The requests left in the window, when GitHub said.
    #[serde(default)]
    #[ts(optional)]
    pub remaining: Option<u32>,
    /// The requests the window allows, when GitHub said.
    #[serde(default)]
    #[ts(optional)]
    pub limit: Option<u32>,
}

/// `GET /work/pull-requests`.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct WorkPullRequests {
    pub items: Vec<WorkPullRequest>,
    pub problems: Vec<RepoProblem>,
    /// Set while GitHub's budget keeps Calin from asking.
    #[serde(default)]
    #[ts(optional)]
    pub github_limit: Option<GithubLimit>,
    /// The signed-in GitHub login, when known: what "mine" means.
    #[serde(default)]
    #[ts(optional)]
    pub viewer: Option<String>,
    /// When GitHub was asked, in Unix milliseconds.
    #[ts(type = "number")]
    pub updated_at: i64,
}

/// Why a configured GitHub project could not be read.
#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum ProjectProblemKind {
    /// The GitHub token cannot read projects.
    Scope,
    /// No project with that owner and number answers for this GitHub login.
    NotFound,
    /// Any other failure.
    Unreadable,
}

/// A configured project that could not be read: a muted explanation, not an error of the list.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct ProjectProblem {
    pub kind: ProjectProblemKind,
    pub message: String,
    /// What the user runs on the server's machine to fix it, when a command does.
    #[serde(default)]
    #[ts(optional)]
    pub command: Option<String>,
}

/// `GET /work/issues`.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct WorkIssues {
    pub items: Vec<WorkIssue>,
    pub problems: Vec<RepoProblem>,
    /// Set while GitHub's budget keeps Calin from asking.
    #[serde(default)]
    #[ts(optional)]
    pub github_limit: Option<GithubLimit>,
    /// The signed-in GitHub login, when known: what "mine" means.
    #[serde(default)]
    #[ts(optional)]
    pub viewer: Option<String>,
    /// True when the settings name a GitHub project and it could be read: the
    /// page shows the Sprint and Priority columns only then.
    #[serde(default)]
    #[ts(optional)]
    pub project_fields: Option<bool>,
    /// Why the project's columns are missing, when the settings name a project
    /// that could not be read. Set once for the listing, never per repo.
    #[serde(default)]
    #[ts(optional)]
    pub project_problem: Option<ProjectProblem>,
    #[ts(type = "number")]
    pub updated_at: i64,
}

/// `GET /work/runs`.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct WorkRuns {
    pub items: Vec<CiRun>,
    pub problems: Vec<RepoProblem>,
    /// Set while GitHub's budget keeps Calin from asking.
    #[serde(default)]
    #[ts(optional)]
    pub github_limit: Option<GithubLimit>,
    #[ts(type = "number")]
    pub updated_at: i64,
}

/// A comment on an issue or a pull request. `body` is Markdown from outside.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct WorkComment {
    pub author: Option<String>,
    pub body: String,
    #[ts(type = "number")]
    pub created_at: i64,
    pub url: Option<String>,
}

#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum WorkReviewState {
    Approved,
    ChangesRequested,
    Commented,
    Dismissed,
    Pending,
}

#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct WorkReview {
    pub author: Option<String>,
    pub state: WorkReviewState,
    pub body: String,
    #[ts(type = "number | null")]
    pub submitted_at: Option<i64>,
    /// GitHub's id of the review: what a [`ReviewThread::review_id`] names.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub id: Option<String>,
}

/// A conversation on lines of the diff, as a review left it (`calin-git`: at most
/// `MAX_REVIEW_THREADS` threads of `MAX_THREAD_COMMENTS` comments). The comments' bodies are
/// Markdown from outside.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct ReviewThread {
    pub path: String,
    /// Absent when the line is gone from the current diff.
    pub line: Option<u32>,
    pub resolved: bool,
    /// The code it was written on has changed since.
    pub outdated: bool,
    /// The review its first comment belongs to ([`WorkReview::id`]).
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub review_id: Option<String>,
    pub comments: Vec<WorkComment>,
}

/// One check of a pull request's head commit.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct CiCheck {
    pub name: String,
    pub workflow: Option<String>,
    pub state: RunState,
    /// Where it can be read: an `https` URL only.
    pub url: Option<String>,
}

#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct ChangedPath {
    pub path: String,
    pub additions: u32,
    pub deletions: u32,
}

/// One file of a pull request's diff, as `gh pr diff` gives it. The text is outside input: only
/// ever shown as text, never used as a path.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct PullRequestFileDiff {
    pub path: String,
    /// The previous path of a renamed file.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub old_path: Option<String>,
    pub status: ChangeStatus,
    pub added: u32,
    pub removed: u32,
    /// No lines to show: a binary file lists without content.
    pub binary: bool,
    /// The hunks in unified form, from the first `@@` line on; empty for a binary file or a change
    /// of mode only.
    pub patch: String,
}

/// `GET /repos/{id}/pull-requests/{number}/diff`: the changed files with their diffs, as far as
/// the limits allow (`calin-git`: `MAX_DIFF_FILES`, `MAX_DIFF_BYTES`).
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct PullRequestDiff {
    pub files: Vec<PullRequestFileDiff>,
    /// Files were left out because the diff is too large to show in full.
    pub truncated: bool,
}

/// `GET /repos/{id}/pull-requests/{number}`.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct PullRequestDetail {
    pub pull_request: WorkPullRequest,
    /// Markdown from outside.
    pub body: String,
    pub comments: Vec<WorkComment>,
    pub reviews: Vec<WorkReview>,
    /// Logins and team names asked to review.
    pub review_requests: Vec<String>,
    /// The line comments of the reviews, read with the pull request (section 3). Absent from a
    /// server older than it.
    #[serde(default)]
    #[ts(optional, as = "Option<Vec<ReviewThread>>")]
    pub review_threads: Vec<ReviewThread>,
    /// Why `review_threads` is empty although there may be threads: they could not be read.
    #[serde(default)]
    #[ts(optional)]
    pub review_threads_problem: Option<String>,
    pub checks: Vec<CiCheck>,
    pub files: Vec<ChangedPath>,
    pub additions: u32,
    pub deletions: u32,
    /// The head commit, which a merge is bound to (section 7). Absent from
    /// a server older than it.
    #[serde(default)]
    #[ts(optional)]
    pub head_sha: Option<String>,
    /// The merge methods its repository allows, in the order merge commit,
    /// squash, rebase; empty when they could not be read (section 3).
    #[serde(default)]
    #[ts(optional, as = "Option<Vec<MergeMethod>>")]
    pub allowed_merge_methods: Vec<MergeMethod>,
}

/// How a pull request is merged. Only ever by the user's explicit click.
#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum MergeMethod {
    Merge,
    Squash,
    Rebase,
}

/// `POST /repos/{id}/pull-requests/{number}/merge`.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct MergeRequest {
    pub method: MergeMethod,
    /// The number of the pull request the user confirmed. It must be the
    /// one in the path: a merge is refused unless the confirmation names it.
    pub confirm: u32,
    /// The head commit the dialog showed. Required: a merge without it is
    /// refused (optional on the wire only so that an old body still parses
    /// into a clear refusal).
    #[serde(default)]
    #[ts(optional)]
    pub head_sha: Option<String>,
}

/// A comment to post. Markdown, 1 to 65 536 characters.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct CommentRequest {
    pub body: String,
}

/// A login, or `org/team`, to ask for a review.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct ReviewerRequest {
    pub reviewer: String,
}

/// GitHub's own limit on the text of a comment, in characters: what Calin posts and what it reads.
pub const MAX_COMMENT_CHARS: usize = 65_536;

/// The `reviewer` that asks GitHub Copilot for a review: `gh pr edit --add-reviewer` takes it
/// as it is, and it is no login.
pub const COPILOT_REVIEWER: &str = "@copilot";

/// Close or reopen an issue.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct IssueStateRequest {
    pub state: IssueState,
}

/// What a session started from a pull request is asked to do.
#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum PullRequestPreset {
    /// Read it and report; change nothing.
    Review,
    /// Make its checks pass and answer the changes asked for, on its branch.
    Fix,
}

/// `POST /repos/{id}/pull-requests/{number}/sessions`.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct PullRequestSessionRequest {
    pub preset: PullRequestPreset,
    /// The settings' default permission mode when absent.
    #[serde(default)]
    #[ts(optional)]
    pub permission_mode: Option<PermissionMode>,
}

/// `POST /repos/{id}/pull-requests/{number}/send-ci`.
#[derive(Serialize, Deserialize, TS, Clone, Debug, Default, PartialEq)]
#[ts(export)]
pub struct SendCiRequest {
    /// A session linked to the pull request. The newest linked session that
    /// takes messages when absent, else a new session.
    #[serde(default)]
    #[ts(optional)]
    pub session_id: Option<String>,
}

/// Where the failing CI went.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct SentCi {
    pub session_id: String,
    /// True when a new session was started for it.
    pub started: bool,
    /// The run whose failed jobs were sent.
    #[ts(type = "number")]
    pub run_id: u64,
}

/// One status of a project: an option of its Status field, a column.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct ProjectStatus {
    pub id: String,
    pub name: String,
}

/// One item of the project.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct ProjectItem {
    pub id: String,
    pub title: String,
    /// Its status; absent when it has none.
    pub status_id: Option<String>,
    /// What it is; absent for a draft note.
    pub kind: Option<WorkKind>,
    /// `owner/name` on GitHub.
    pub repository: Option<String>,
    /// The catalog repo it belongs to, when one has that remote.
    pub repo_id: Option<String>,
    pub number: Option<u32>,
    pub url: Option<String>,
    pub sessions: Vec<LinkedSession>,
}

#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct ProjectBoard {
    pub title: String,
    pub url: String,
    /// In the project's order.
    pub statuses: Vec<ProjectStatus>,
    pub items: Vec<ProjectItem>,
}

/// `GET /project`. Nothing is set when the settings name no project.
#[derive(Serialize, Deserialize, TS, Clone, Debug, Default, PartialEq)]
#[ts(export)]
pub struct ProjectView {
    pub configured: bool,
    /// `owner/number`.
    pub project: Option<String>,
    pub board: Option<ProjectBoard>,
    /// Why the board could not be read.
    pub problem: Option<String>,
    /// The command that would fix it, for the user to run (Calin never does).
    pub command: Option<String>,
}

/// `POST /project/items/{item_id}/status`.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct ProjectMoveRequest {
    pub status_id: String,
}

/// `POST /repos/{id}/pull-requests/{number}/impact`.
#[derive(Serialize, Deserialize, TS, Clone, Debug, Default, PartialEq)]
#[ts(export)]
pub struct ImpactRequest {
    /// The settings' default permission mode when absent.
    #[serde(default)]
    #[ts(optional)]
    pub permission_mode: Option<PermissionMode>,
}

/// `GET /sessions/{id}/report`: the impact report a session wrote, once it has.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct ImpactReport {
    pub session_id: String,
    pub repo_id: String,
    /// The pull request it is about.
    pub number: u32,
    pub status: SessionStatus,
    /// Markdown: the lead agent's last finished text. Absent until there is one.
    pub markdown: Option<String>,
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_choice_colour_round_trips_by_its_lower_case_name_and_may_be_absent() {
        let all = [
            (ChoiceColor::Gray, "gray", "GRAY"),
            (ChoiceColor::Blue, "blue", "BLUE"),
            (ChoiceColor::Green, "green", "GREEN"),
            (ChoiceColor::Yellow, "yellow", "YELLOW"),
            (ChoiceColor::Orange, "orange", "ORANGE"),
            (ChoiceColor::Red, "red", "RED"),
            (ChoiceColor::Pink, "pink", "PINK"),
            (ChoiceColor::Purple, "purple", "PURPLE"),
        ];
        for (color, wire, github) in all {
            let json = serde_json::to_string(&color).unwrap();
            assert_eq!(json, format!("\"{wire}\""));
            assert_eq!(serde_json::from_str::<ChoiceColor>(&json).unwrap(), color);
            assert_eq!(ChoiceColor::from_github(github), Some(color));
        }
        assert_eq!(ChoiceColor::from_github("TEAL"), None);
        // An old log or server has no colour: the field is optional.
        let old: IssueChoice = serde_json::from_str(r#"{"name":"High"}"#).unwrap();
        assert_eq!(old.color, None);
    }
}
