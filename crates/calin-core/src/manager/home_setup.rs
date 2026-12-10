//! The home repo and its repos from the web app (workspace spec, section 6):
//! the routes' side of `home_init`, which `calin home init` uses too.

use std::path::{Path, PathBuf};
use std::time::Duration;

use calin_proto::{
    AddReposRequest, AddedRepos, FolderListing, FolderScan, FoundRepo, HomeCommit, HomeSetup,
    HomeSetupPlan, HomeStatus,
};

use super::SessionManager;
use crate::error::{Error, Result};
use crate::folders;
use crate::home_init::{self, Found, Options, REPOS_FILE};
use crate::repos::{blocking, read_home_file};

/// How long the commit of `repos.yaml`, hooks included, may take.
const COMMIT_LIMIT: Duration = Duration::from_secs(60);
const COMMIT_MESSAGE: &str = "chore(home): add repos";

impl SessionManager {
    /// The sub-folders of `path`, or of the user's home.
    pub async fn list_folders(&self, path: Option<String>, hidden: bool) -> Result<FolderListing> {
        blocking(move || folders::list_folders(path.as_deref().map(Path::new), hidden)).await
    }

    /// What setting up a home repo in `path` would write. Writes nothing.
    pub async fn preview_home(&self, path: &str) -> Result<HomeSetupPlan> {
        let path = PathBuf::from(path);
        let plan = blocking(move || home_init::plan(&path)).await?;
        Ok(HomeSetupPlan {
            path: text(&plan.dir),
            exists: plan.exists,
            git_init: plan.git_init,
            create: plan.create,
            keep: plan.keep,
        })
    }

    /// Scaffolds a home repo in `path` as `calin home init` does, then makes
    /// it the home repo. Never overwrites a file, never commits.
    pub async fn set_up_home(&self, path: &str) -> Result<HomeSetup> {
        let options = Options {
            dir: PathBuf::from(path),
            scan: Vec::new(),
        };
        let report = blocking(move || home_init::init(&options)).await?;
        let home = text(&report.root);
        let settings = self
            .modify_settings(|settings| settings.home_repo = Some(home))
            .await?;
        Ok(HomeSetup {
            path: text(&report.root),
            initialized: report.initialized,
            created: report.created,
            kept: report.kept,
            settings,
        })
    }

    /// The clones directly under `path`, and whether the home repo declares each.
    pub async fn scan_folder(&self, path: &str) -> Result<FolderScan> {
        let home = self.settings().await.home_repo.map(PathBuf::from);
        let path = PathBuf::from(path);
        blocking(move || {
            let (root, found, notes) = scanned(&path, home.as_deref())?;
            let declared = declared_repos(home.as_deref());
            let repos = found
                .iter()
                .map(|repo| FoundRepo {
                    name: repo.name.clone(),
                    path: text(&repo.path),
                    url: repo.url.clone(),
                    declared: home_init::is_declared(repo, &declared),
                })
                .collect();
            Ok(FolderScan {
                path: text(&root),
                repos,
                notes,
            })
        })
        .await
    }

    /// Adds the clones at `request.paths`, found again by scanning
    /// `request.folder`, to the home repo's `repos.yaml`, and the folder to
    /// the scan roots. A clone declared already is left out. Never commits.
    pub async fn add_repos(&self, request: AddReposRequest) -> Result<AddedRepos> {
        let home = self.home_repo_path().await?;
        let folder = PathBuf::from(&request.folder);
        let wanted = request.paths;
        let at = home.clone();
        let (root, added) = blocking(move || add_found(&at, &folder, &wanted)).await?;
        let root = text(&root);
        // Saving re-reads the home repo's list and rescans.
        self.modify_settings(|settings| {
            if !settings.scan_roots.contains(&root) {
                settings.scan_roots.push(root);
            }
        })
        .await?;
        Ok(AddedRepos {
            added,
            status: status_of(home).await?,
        })
    }

    /// Whether the home repo's `repos.yaml` has uncommitted changes.
    pub async fn home_status(&self) -> Result<HomeStatus> {
        match self.settings().await.home_repo {
            Some(home) => status_of(PathBuf::from(home)).await,
            None => Ok(HomeStatus {
                home_repo: None,
                repos_file_uncommitted: false,
            }),
        }
    }

    /// Commits the home repo's `repos.yaml` alone, as `chore(home): add repos`.
    pub async fn commit_home_repos(&self) -> Result<HomeCommit> {
        let home = self.home_repo_path().await?;
        let at = home.clone();
        let outcome = blocking(move || {
            Ok(calin_git::commit_file(
                &at,
                REPOS_FILE,
                COMMIT_MESSAGE,
                COMMIT_LIMIT,
            )?)
        })
        .await?;
        let commit = match outcome {
            calin_git::CommitOutcome::Committed(id) => Some(id),
            calin_git::CommitOutcome::NothingToCommit => None,
        };
        Ok(HomeCommit {
            commit,
            status: status_of(home).await?,
        })
    }

    /// Where the home terminal starts (workspace spec, section 9): the home repo's root, read now
    /// so a change in Settings applies to the next terminal. The path was resolved to the clone's
    /// root when the settings were saved; here it only has to be a folder still.
    pub async fn home_terminal_dir(&self) -> Result<PathBuf> {
        let home = self.home_repo_path().await?;
        let folder = home.clone();
        if blocking(move || Ok(folder.is_dir())).await? {
            return Ok(home);
        }
        Err(Error::Missing(format!(
            "the home repo {} is not a folder any more",
            home.display()
        )))
    }

    pub(super) async fn home_repo_path(&self) -> Result<PathBuf> {
        self.settings()
            .await
            .home_repo
            .map(PathBuf::from)
            .ok_or_else(|| {
                Error::Conflict("no home repo is set: set one up in Settings first".to_owned())
            })
    }
}

/// Blocking. Scans `folder` again and adds the clones at `wanted` that the
/// home repo does not declare yet; the folder, resolved, and the names added.
fn add_found(home: &Path, folder: &Path, wanted: &[String]) -> Result<(PathBuf, Vec<String>)> {
    let (root, found, _) = scanned(folder, Some(home))?;
    let declared = declared_repos(Some(home));
    let chosen: Vec<Found> = chosen(found, wanted)?
        .into_iter()
        .filter(|repo| !home_init::is_declared(repo, &declared))
        .collect();
    if chosen.is_empty() {
        return Ok((root, Vec::new()));
    }
    let added = home_init::add_to_file(home, &chosen, std::slice::from_ref(&root))?;
    Ok((root, added))
}

/// Blocking. `folder`, resolved, and the clones directly under it.
fn scanned(folder: &Path, home: Option<&Path>) -> Result<(PathBuf, Vec<Found>, Vec<String>)> {
    let folder = home_init::absolute(folder)?;
    let root = std::fs::canonicalize(&folder)
        .ok()
        .filter(|root| root.is_dir())
        .ok_or_else(|| {
            Error::Invalid(format!(
                "{} does not exist or is not a folder.",
                folder.display()
            ))
        })?;
    let mut notes = Vec::new();
    // The home repo is never one of its own repos.
    let home = home.and_then(|home| std::fs::canonicalize(home).ok());
    let found = home_init::scan(
        std::slice::from_ref(&root),
        home.as_deref().unwrap_or(Path::new("")),
        &mut notes,
    )?;
    Ok((root, found, notes))
}

/// The clones of `found` at `paths`; a path the scan did not find is refused.
fn chosen(found: Vec<Found>, paths: &[String]) -> Result<Vec<Found>> {
    for path in paths {
        if !found.iter().any(|repo| text(&repo.path) == *path) {
            return Err(Error::Invalid(format!(
                "{path} is not a git clone directly under the scanned folder."
            )));
        }
    }
    Ok(found
        .into_iter()
        .filter(|repo| paths.contains(&text(&repo.path)))
        .collect())
}

/// What the home repo declares; nothing when it has no readable list.
fn declared_repos(home: Option<&Path>) -> Vec<crate::repos::declared::Declared> {
    home.and_then(|home| read_home_file(home).ok())
        .map(|file| file.repos)
        .unwrap_or_default()
}

pub(super) async fn status_of(home: PathBuf) -> Result<HomeStatus> {
    let at = home.clone();
    let uncommitted = blocking(move || Ok(calin_git::has_uncommitted(&at, REPOS_FILE)?)).await?;
    Ok(HomeStatus {
        home_repo: Some(text(&home)),
        repos_file_uncommitted: uncommitted,
    })
}

fn text(path: &Path) -> String {
    path.to_string_lossy().into_owned()
}
