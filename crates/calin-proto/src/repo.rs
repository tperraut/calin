use serde::{Deserialize, Serialize};
use ts_rs::TS;

/// A local git clone Calin knows about.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct Repo {
    pub id: String,
    /// Unique, and used as the folder name of the repo inside a session.
    pub name: String,
    /// Absolute path of the clone on this machine.
    pub path: String,
    pub default_branch: Option<String>,
    pub remote_url: Option<String>,
    /// False when the home repo declares this repo but no clone of it was found
    /// on this machine. `path` is empty then, and the repo cannot be attached
    /// until it is cloned.
    #[serde(default = "yes")]
    pub available: bool,
    /// True when the home repo's `.calin/repos.yaml` lists this repo.
    #[serde(default)]
    pub declared: bool,
    /// True for the home repo itself.
    #[serde(default)]
    pub home: bool,
    /// The git URL the home repo declares for it.
    #[serde(default)]
    pub url: Option<String>,
    /// Shell command run in a new worktree of this repo before the agent starts.
    #[serde(default)]
    pub setup: Option<String>,
    /// Shell commands that validate a change in this repo.
    #[serde(default)]
    pub checks: Vec<String>,
    /// Shell command run in a worktree of this repo when its task is
    /// archived, before its build folders are freed.
    #[serde(default)]
    pub clean: Option<String>,
    /// True while a clone started with `POST /repos/{id}/clone` is running.
    #[serde(default)]
    pub cloning: bool,
    /// Why the last clone or resolution attempt failed, when it did.
    #[serde(default)]
    pub problem: Option<String>,
}

fn yes() -> bool {
    true
}

/// How a repo takes part in a session.
#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, Default, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum RepoMode {
    /// A git worktree on the session's branch, inside the session folder.
    #[default]
    Write,
    /// The clone itself, with edits denied.
    Read,
    /// The clone itself, edited in place on whatever branch it is on.
    Live,
}

/// One repo of a session's repo set.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct SessionRepo {
    pub id: String,
    pub session_id: String,
    pub repo_id: String,
    /// The repo's name, unique within the session.
    pub name: String,
    pub mode: RepoMode,
    /// Absolute path the agent works in: the worktree, or the clone itself.
    pub path: String,
    /// The session's branch in this repo. Absent for `read` and `live`.
    pub branch: Option<String>,
    /// The commit the session's worktree started from. Changes are measured against the branch
    /// a pull request targets instead when it is known (`RepoChanges::target`).
    pub base_ref: Option<String>,
    /// True for the repo the agent's working directory is in.
    pub primary: bool,
}

/// One repo of a session's repo set, in short: what a list of sessions shows.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct SessionRepoSummary {
    /// The `SessionRepo` id: what the routes under `/sessions/{id}/repos/` take.
    pub id: String,
    /// The registry repo's id.
    pub repo_id: String,
    pub name: String,
    pub mode: RepoMode,
    pub primary: bool,
}

impl From<&SessionRepo> for SessionRepoSummary {
    fn from(repo: &SessionRepo) -> Self {
        Self {
            id: repo.id.clone(),
            repo_id: repo.repo_id.clone(),
            name: repo.name.clone(),
            mode: repo.mode,
            primary: repo.primary,
        }
    }
}

/// What happened to a file.
#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum FileOp {
    Create,
    Edit,
    Delete,
    Rename,
}

#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct RegisterRepoRequest {
    /// Absolute path of a git clone on the server's machine.
    pub path: String,
    /// Defaults to the folder name.
    #[serde(default)]
    #[ts(optional)]
    pub name: Option<String>,
}

/// A repo to attach when a session is created.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct AttachRepoRequest {
    pub repo_id: String,
    /// `write` when absent.
    #[serde(default)]
    #[ts(optional)]
    pub mode: Option<RepoMode>,
}

/// How a path differs from the session's base in one repo.
#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum ChangeStatus {
    Added,
    Modified,
    Deleted,
    Renamed,
    /// New and not yet known to git.
    Untracked,
}

#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct ChangedFile {
    /// Relative to the repo root, with `/` separators.
    pub path: String,
    /// The previous path of a renamed file.
    pub old_path: Option<String>,
    pub status: ChangeStatus,
    pub added: u32,
    pub removed: u32,
    pub binary: bool,
}

/// Everything a session changed in one repo: committed on its branch,
/// staged, unstaged and untracked, all measured against `base_ref`: the
/// merge base of the branch the pull request targets (`target`) and the
/// session's branch, or the commit the session started from when no target
/// is known (see `SessionRepo::base_ref`).
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct RepoChanges {
    pub session_repo_id: String,
    pub name: String,
    pub branch: Option<String>,
    /// The commit the changes below are measured against.
    pub base_ref: Option<String>,
    /// The branch the changes are measured against: the base of the session's
    /// pull request, or the one it would open against. Absent when they are
    /// measured against the commit the session started from.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub target: Option<String>,
    /// The number of the session's pull request in this repo, when it has one.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub pull_request: Option<u32>,
    /// The worktree and the session's branch are both gone from the clone:
    /// nothing is left to compare, and `files` is empty (workspace spec,
    /// section 2, "Cleaning up merged work").
    #[serde(default, skip_serializing_if = "std::ops::Not::not")]
    #[ts(optional, as = "Option<bool>")]
    pub branch_deleted: bool,
    pub files: Vec<ChangedFile>,
    pub added: u32,
    pub removed: u32,
}

/// Both sides of one changed file, for a side-by-side or inline diff view.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct FileDiff {
    pub path: String,
    pub old_path: Option<String>,
    /// Content at the base; absent for a new file, a binary file or one that is too large.
    pub old: Option<String>,
    /// Content in the working tree; absent for a deleted file, a binary file or one that is too large.
    pub new: Option<String>,
    pub binary: bool,
    /// True when a side was left out because it exceeds the size limit.
    pub too_large: bool,
}

#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum EntryKind {
    File,
    Dir,
    Symlink,
}

/// One entry of a directory listing.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct TreeEntry {
    pub name: String,
    /// Relative to the repo root, with `/` separators.
    pub path: String,
    pub kind: EntryKind,
    /// Bytes, for files.
    #[ts(type = "number | null")]
    pub size: Option<u64>,
    /// True when git ignores the entry.
    pub ignored: bool,
}

#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct FileContent {
    pub path: String,
    /// Absent for a binary file or one that is too large to edit.
    pub text: Option<String>,
    pub binary: bool,
    pub too_large: bool,
    #[ts(type = "number")]
    pub size: u64,
    /// Identifies this exact content. Send it back as `expected_hash` when saving.
    pub hash: String,
}

#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct WriteFileRequest {
    pub text: String,
    /// The `hash` of the content the edit started from. When it no longer
    /// matches the file on disk the save is refused with 409, so an agent's
    /// concurrent edit is never overwritten silently. Absent when creating a file.
    #[serde(default)]
    #[ts(optional)]
    pub expected_hash: Option<String>,
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_repo_in_the_older_shape_parses_as_an_available_clone() {
        let repo: Repo = serde_json::from_str(
            r#"{"id":"r1","name":"api","path":"/src/api","default_branch":"main","remote_url":null}"#,
        )
        .unwrap();
        assert!(repo.available);
        assert!(!repo.declared && !repo.home && !repo.cloning);
        assert_eq!(repo.url, None);
        assert_eq!(repo.setup, None);
        assert!(repo.checks.is_empty());
        assert_eq!(repo.problem, None);
    }
}

/// One of the commands a repo declares in the home repo's `repos.yaml`.
#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, PartialEq, Eq, Hash, PartialOrd, Ord)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum RepoCommandKey {
    Setup,
    Checks,
    Clean,
}

/// `PUT /repos/{id}/commands`: a declared repo's commands as they should be.
/// An absent or blank `setup` or `clean`, and an empty `checks`, remove the key.
#[derive(Serialize, Deserialize, TS, Clone, Debug, Default, PartialEq, Eq)]
#[ts(export)]
pub struct RepoCommands {
    #[serde(default)]
    pub setup: Option<String>,
    #[serde(default)]
    pub checks: Vec<String>,
    #[serde(default)]
    pub clean: Option<String>,
}

/// `PUT /repos/{id}/commands` and `POST /repo-proposals/{id}/accept`: the
/// repo list after `repos.yaml` was written, and whether it is committed.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct RepoCommandsSaved {
    pub repos: Vec<Repo>,
    pub status: crate::HomeStatus,
}

/// A command an agent proposed for a repo with `propose_repo_commands`
/// (workspace spec, section 6, "Repo commands"). Only the user's Accept
/// writes it to `repos.yaml`. A newer proposal for the same repo and key
/// replaces it.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct RepoProposal {
    pub id: String,
    pub repo_id: String,
    pub repo_name: String,
    pub key: RepoCommandKey,
    /// The proposed value: one command at most for `setup` and `clean`,
    /// the list for `checks`. Empty proposes removing the key.
    pub value: Vec<String>,
    /// Why the agent proposes it, in its words.
    pub reason: String,
    /// The session whose agent proposed it.
    pub session_id: String,
    /// Unix milliseconds.
    #[ts(type = "number")]
    pub proposed_at: i64,
}
