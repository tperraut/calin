//! GitHub work: issues, pull requests and CI runs across the repos, and how
//! sessions link to them. The rules are in `docs/specs/2026-11-29-github-work.md`.

use serde::{Deserialize, Serialize};
use ts_rs::TS;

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

/// Names an issue or a pull request of a repo.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq, Hash)]
#[ts(export)]
pub struct WorkRef {
    pub repo_id: String,
    pub kind: WorkKind,
    pub number: u32,
}
