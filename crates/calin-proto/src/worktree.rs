use serde::{Deserialize, Serialize};
use ts_rs::TS;

use crate::{PullRequest, SessionStatus};

/// A worktree Calin created for a session, as the clean-up page lists it
/// (workspace spec, section 2).
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct WorktreeInfo {
    pub session_id: String,
    pub session_title: String,
    pub session_status: SessionStatus,
    /// When the session last changed, Unix milliseconds.
    #[ts(type = "number")]
    pub last_activity: i64,
    pub session_repo_id: String,
    /// The registry repo's id.
    pub repo_id: String,
    pub repo_name: String,
    pub branch: String,
    pub path: String,
    /// Bytes on disk as last measured; absent while unknown: listing never
    /// waits for a walk of the files (workspace spec, section 2).
    #[serde(default)]
    #[ts(type = "number | null")]
    pub size_bytes: Option<u64>,
    /// Paths with staged, unstaged or untracked changes.
    pub uncommitted: u32,
    /// Commits of the branch that no remote branch has.
    pub unpushed: u32,
    /// The branch has its own branch on `origin`: without a pull request,
    /// what makes a worktree safe to delete (workspace spec, section 2).
    #[serde(default)]
    pub upstream: bool,
    /// The session's pull requests for this repo, as last recorded.
    pub pull_requests: Vec<PullRequest>,
}

/// One worktree, by its session and its session repo.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct WorktreeRef {
    pub session_id: String,
    pub session_repo_id: String,
}

#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct RemoveWorktreesRequest {
    pub worktrees: Vec<WorktreeRef>,
    /// Remove worktrees with uncommitted paths or unpushed commits too.
    #[serde(default)]
    #[ts(optional, as = "Option<bool>")]
    pub discard_unsaved: bool,
    /// Also delete every attachment of the sessions whose worktrees go.
    #[serde(default)]
    #[ts(optional, as = "Option<bool>")]
    pub delete_attachments: bool,
}

/// A worktree that was not removed, and why.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct WorktreeRefusal {
    pub worktree: WorktreeRef,
    pub reason: String,
}

#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct RemoveWorktreesResult {
    pub removed: Vec<WorktreeRef>,
    pub refused: Vec<WorktreeRefusal>,
}
