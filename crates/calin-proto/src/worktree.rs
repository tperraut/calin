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

/// What a clean-up of merged work covers (workspace spec, section 2,
/// "Cleaning up merged work").
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[serde(tag = "scope", rename_all = "snake_case")]
#[ts(export)]
pub enum CleanupScope {
    /// One task's whole tree: what archiving it offers.
    Task { session_id: String },
    /// Everything no active task uses: Settings → Worktrees.
    Unused,
}

/// Why a branch may be deleted.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[serde(tag = "kind", rename_all = "snake_case")]
#[ts(export)]
pub enum CleanupMerged {
    /// Its pull request is merged on GitHub.
    PullRequest { number: u32 },
    /// Its tip is in the branch its changes are measured against.
    Target { target: String },
    /// A child session's branch, in its parent's merged branch.
    Parent,
    /// No commit of its own and no pull request: nothing was delivered.
    Empty,
}

/// One repo of one session a clean-up would touch.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct CleanupItem {
    pub session_id: String,
    pub session_title: String,
    pub session_repo_id: String,
    /// The registry repo's id.
    pub repo_id: String,
    pub repo_name: String,
    pub branch: String,
    /// The worktree is on disk and goes.
    pub worktree: bool,
    /// Why the branch goes; absent when it stays.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub merged: Option<CleanupMerged>,
    /// Why the branch stays, when it does and still exists.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub branch_kept: Option<String>,
    /// The commit the branch is at in the clone; the one deleted.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub local_tip: Option<String>,
    /// The commit `origin/<branch>` was at when last fetched or pushed;
    /// present only when that branch is deleted on `origin` too.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub remote_tip: Option<String>,
    /// Why the branch on `origin` stays though the local one goes.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub remote_kept: Option<String>,
    /// Paths with uncommitted changes in the worktree, which would be lost.
    pub uncommitted: u32,
    /// Commits no remote and no branch that stays has, which would be lost.
    pub unsaved_commits: u32,
    /// Ignored paths in the worktree (a `.env`, a build folder), deleted with it.
    #[serde(default)]
    pub ignored: u32,
    /// The branch the worktree is on when it is not the session's: one an
    /// agent made itself. Never deleted; said so the user knows it remains.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub other_branch: Option<CleanupOtherBranch>,
}

/// A branch a clean-up never deletes, and what is known of its work.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct CleanupOtherBranch {
    pub branch: String,
    /// Its work is delivered, by the same rule as the session's branch.
    pub merged: bool,
    /// How, or why not, in words.
    pub state: String,
}

/// A repo a clean-up leaves as it is, and why.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct CleanupSkip {
    pub session_id: String,
    pub session_title: String,
    pub session_repo_id: String,
    pub repo_name: String,
    pub branch: String,
    pub reason: String,
}

/// `GET /worktrees/cleanup`: what a clean-up would do, and what it would not.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct CleanupPlan {
    pub items: Vec<CleanupItem>,
    pub skipped: Vec<CleanupSkip>,
    /// Every `write` repo of the scope has its branch merged, empty or gone:
    /// what makes archiving a task offer the clean-up.
    pub all_merged: bool,
}

/// One item of a clean-up as the dialog showed it: what the confirmation
/// binds. `local_tip` present deletes the branch at that commit, and
/// `remote_tip` present deletes it on `origin` at that commit.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct CleanupTarget {
    pub session_id: String,
    pub session_repo_id: String,
    pub branch: String,
    pub worktree: bool,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub local_tip: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub remote_tip: Option<String>,
    /// The unsaved work the dialog showed for this item: an item holding more
    /// by the time it runs is refused, and one shown clean is never deleted
    /// with unsaved work, whatever `discard_unsaved` says.
    #[serde(default)]
    pub uncommitted: u32,
    #[serde(default)]
    pub unsaved_commits: u32,
}

/// `POST /worktrees/cleanup`.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct CleanupRequest {
    pub scope: CleanupScope,
    pub items: Vec<CleanupTarget>,
    /// Also the items whose worktree or branch holds work nothing else has,
    /// up to what each item says the dialog showed.
    #[serde(default)]
    #[ts(optional, as = "Option<bool>")]
    pub discard_unsaved: bool,
}

/// What became of one item.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct CleanupOutcome {
    pub session_id: String,
    pub session_repo_id: String,
    pub branch: String,
    pub worktree_removed: bool,
    /// Deleted on this machine.
    pub local_deleted: bool,
    /// Deleted on `origin`.
    pub remote_deleted: bool,
    /// Why the item, or its remote part, was not done.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub refused: Option<String>,
}

#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct CleanupResult {
    pub items: Vec<CleanupOutcome>,
}
