//! Setting up the home repo and adding repos from the web app (workspace
//! spec, section 6).

use serde::{Deserialize, Serialize};
use ts_rs::TS;

use crate::Settings;

/// `GET /folders`: the sub-folders of one folder on the server's machine.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct FolderListing {
    /// The folder, absolute and resolved.
    pub path: String,
    /// Its parent; absent at the root.
    pub parent: Option<String>,
    /// The user's home folder, where the picker starts.
    pub home: String,
    /// The folder itself holds `.git`.
    pub git: bool,
    /// By name.
    pub folders: Vec<FolderEntry>,
    /// More folders than are listed.
    pub truncated: bool,
}

#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct FolderEntry {
    pub name: String,
    /// It holds `.git`: a clone, or a linked worktree.
    pub git: bool,
}

/// A folder on the server's machine, absolute.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct FolderRequest {
    pub path: String,
}

/// `POST /home/preview`: what setting up a home repo in a folder would do.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct HomeSetupPlan {
    pub path: String,
    pub exists: bool,
    /// `git init` would run: the folder is not a repository yet.
    pub git_init: bool,
    /// Paths relative to the folder, in the order they would be written.
    pub create: Vec<String>,
    /// What is there already and would be kept as it is.
    pub keep: Vec<String>,
}

/// `POST /home/init`: what was done, and the settings with the new home repo.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct HomeSetup {
    pub path: String,
    pub initialized: bool,
    pub created: Vec<String>,
    pub kept: Vec<String>,
    pub settings: Settings,
}

/// `POST /home/scan`: the clones directly under a folder.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct FolderScan {
    pub path: String,
    pub repos: Vec<FoundRepo>,
    /// Folders that were skipped, and why.
    pub notes: Vec<String>,
}

#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct FoundRepo {
    /// Its folder's name.
    pub name: String,
    /// Absolute and resolved.
    pub path: String,
    /// Its `origin` remote, without a password or token.
    pub url: Option<String>,
    /// The home repo's `.calin/repos.yaml` declares it already.
    pub declared: bool,
}

/// `POST /home/repos`.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct AddReposRequest {
    /// The folder that was scanned; it becomes a scan root.
    pub folder: String,
    /// The clones to add, as the scan named them.
    pub paths: Vec<String>,
}

/// What `POST /home/repos` added, and where the home repo stands.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct AddedRepos {
    /// The names they were declared under.
    pub added: Vec<String>,
    pub status: HomeStatus,
}

/// `GET /home/status`.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct HomeStatus {
    pub home_repo: Option<String>,
    /// `.calin/repos.yaml` has changes that are not committed.
    pub repos_file_uncommitted: bool,
}

/// `POST /home/commit`.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct HomeCommit {
    /// The new commit; absent when there was nothing to commit.
    pub commit: Option<String>,
    pub status: HomeStatus,
}
