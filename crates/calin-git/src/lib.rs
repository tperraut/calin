//! Everything in Calin that runs `git` or touches a checkout.
//!
//! # Model
//!
//! - A **clone** is a repository the user registered: the root of an ordinary
//!   (non-bare) work tree. [`inspect_clone`] validates and describes it.
//!   [`clone_repo`] makes one from a URL.
//! - A **worktree** is a `git worktree` of a clone, on the session's branch
//!   ([`session_branch_name`]). [`create_worktree`] and [`remove_worktree`]
//!   manage it; the branch outlives the worktree, which is how a session
//!   resumes. [`run_setup`] runs a repo's setup command in a new one, and
//!   [`run_check`] a command that checks the work in one.
//! - A **work directory** is where a session's files are: a worktree, or the
//!   clone itself for a repo attached `read` or `live`. The functions that
//!   take a `dir` want the root of one. They do not search parent
//!   directories for a repository.
//! - The **base** is the commit a session's changes are measured against: the
//!   commit its worktree started at ([`Worktree::base_ref`]), or
//!   [`head_commit`] at attach time for a repo edited in place. [`changes`]
//!   and [`file_diff`] compare the base with the files on disk, so commits,
//!   staged, unstaged and untracked work all count.
//!
//! - **Delivery** is what follows the review: [`commit_all`] records what is
//!   uncommitted, [`push_branch`] publishes the session's branch, and
//!   [`GitHub`] opens and reads its pull request through the `gh` CLI.
//!
//! # Blocking
//!
//! Every function here blocks: it runs `git` and waits, or reads and writes
//! files. Call them from `tokio::task::spawn_blocking`, never directly on the
//! runtime.
//!
//! # Paths
//!
//! A path that comes from outside (`path` and `old_path` parameters) is
//! relative to the root, uses `/`, and goes through [`resolve_path`] before
//! anything touches the disk. Paths in results have the same form.
//!
//! # What this crate never does
//!
//! Force-push, push to a default branch, amend or merge a commit, or reset
//! or clean a checkout, beyond the ignored build folders [`free_build_folders`]
//! deletes once a task is archived (workspace spec, section 5). It deletes a
//! branch in one place only,
//! [`delete_session_branch`]: the session branch a user confirmed, at the
//! commit the confirmation named, never the default branch nor one checked
//! out anywhere; deciding that the branch is merged is the caller's
//! (workspace spec, section 2, "Cleaning up merged work"). Read-only git
//! commands take no optional locks, so they do not get in the way of an
//! agent's own git in the same work tree.
//!
//! # Errors
//!
//! One [`Error`], whose variants map to HTTP statuses: `InvalidPath` and
//! `NotARepository` to 400, `NotFound` to 404, `Conflict` to 409, `Git` (which
//! is also how a failing `gh` is reported) and `Io` to 500.
//!
//! # Example
//!
//! ```no_run
//! use std::path::Path;
//!
//! # fn main() -> calin_git::Result<()> {
//! let clone = calin_git::inspect_clone(Path::new("/home/me/code/api"))?;
//! let branch = calin_git::session_branch_name("Fix the login bug", "01KB2M5S7Q9ZC4X8HVTPA3DWEN");
//! let session_dir = Path::new("/home/me/.calin/sessions/01KB2M5S7Q9ZC4X8HVTPA3DWEN/api");
//! let worktree = calin_git::create_worktree(&clone.root, session_dir, &branch, None)?;
//!
//! // The agent works in `worktree.path`. Store `worktree.base_ref` with the session.
//! for file in calin_git::changes(&worktree.path, &worktree.base_ref)? {
//!     let diff = calin_git::file_diff(
//!         &worktree.path,
//!         &worktree.base_ref,
//!         &file.path,
//!         file.old_path.as_deref(),
//!         1024 * 1024,
//!     )?;
//!     println!("{} +{} -{} binary={}", file.path, file.added, file.removed, diff.binary);
//! }
//!
//! // The branch stays; `create_worktree` with the same arguments brings the worktree back.
//! calin_git::remove_worktree(&clone.root, &worktree.path)?;
//! # Ok(())
//! # }
//! ```

mod artifacts;
mod branch;
mod build_folders;
mod changes;
mod clean;
mod cleanup;
mod clone;
mod cmd;
mod compare;
mod content;
mod delivery;
mod error;
mod files;
mod github;
mod inventory;
mod path;
mod pull;
mod remote_head;
mod repo;
mod setup;
mod state;
#[cfg(test)]
mod testing;
mod worktree;

pub use artifacts::{FoundArtifact, find_artifacts, keep_most_recent, read_artifact};
pub use branch::{
    is_session_branch, session_branch_name, session_folder_name, session_folder_suffix,
};
pub use build_folders::{
    BUILD_FOLDERS, BUILD_PATHS, BuildFolders, FreedFolder, KeptFolder, free_build_folders,
};
pub use changes::{changes, committed_changes, committed_file_diff, file_diff};
pub use clean::{CleanRun, run_clean};
pub use cleanup::{
    BranchState, ORIGIN_AHEAD, REMOTE_MESSAGE_CAP, RemoteDeletion, branch_state, commit_in_branch,
    commits_after, delete_session_branch, in_default,
};
pub use clone::clone_repo;
pub use compare::{
    Tip, comparison_branches, default_branch_tip, target_merge_base, task_start_point,
};
pub use delivery::{
    CommitOutcome, commit_all, commit_file, commits_ahead, current_branch, default_branch,
    fetch_branch, has_remote, has_unpushed_commits, is_dirty, push_branch,
};
pub use error::{Error, Result};
pub use files::{list_dir, read_file, write_file};
pub use github::{
    AttachmentId, CreatedItem, FailedJob, GitHub, IssueQuery, MINE_LIMIT, MISSING_SCOPE, Mine,
    MineIssue, MyPullRequest, NOT_FOUND_WORDS, Opening, ProjectFields, ProjectRead, ProjectRef,
    PullRequestCreation, PullRequestInfo, PullRequestItem, PullRequestStates, RateLimit,
    RateWindow, SCOPE_COMMAND, branches_printed, created_by_command, github_origin,
    issue_references, on_github, opening_of, parse_pull_request_diff, parse_work_url,
    pull_requests_in, repository_of, scope_command_in, visit_shell_commands,
};
pub use inventory::{
    WorktreeStatus, WorktreeSummary, has_uncommitted, size_within, worktree_status,
    worktree_summary,
};
pub use path::resolve_path;
pub use pull::{PullKind, PullOutcome, pull_home};
pub use remote_head::{refresh_default_branch, remote_branches, set_default_branch};
pub use repo::{CloneInfo, git_version, head_commit, init_repository, inspect_clone};
pub use setup::{
    CHECK_OUTPUT_CAP, CheckEnd, CheckRun, LiveOutput, SetupEnd, SetupRun, run_check,
    run_check_live, run_setup, run_setup_live,
};
pub use state::{FileState, file_states, open_no_follow};
pub use worktree::{
    WORKTREES_DIR, Worktree, WorktreeOutcome, create_worktree, in_worktrees_dir,
    prepare_worktrees_dir, remove_worktree, session_worktree_path,
};
