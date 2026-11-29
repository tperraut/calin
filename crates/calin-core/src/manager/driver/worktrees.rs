//! Removing and recreating a session's worktrees (workspace spec, section 2).
//! In the driver, so that no turn starts while one is going away.

use super::*;

/// The session repo `id` of the session, if it has a worktree to manage:
/// attached `write`, on a branch.
fn worktree_repo<'a>(repos: &'a [SessionRepo], id: &str) -> Result<(&'a SessionRepo, String)> {
    let repo = repos
        .iter()
        .find(|repo| repo.id == id)
        .ok_or_else(|| Error::Missing(format!("this session has no repo {id}")))?;
    match (&repo.branch, repo.mode) {
        (Some(branch), RepoMode::Write) => Ok((repo, branch.clone())),
        _ => Err(Error::Conflict(format!(
            "{} is not attached with a worktree of its own",
            repo.name
        ))),
    }
}

/// What deleting a worktree that holds these would lose, in words.
fn unsaved_words(status: &calin_git::WorktreeStatus) -> Option<String> {
    let mut lost = Vec::new();
    if status.uncommitted > 0 {
        lost.push(format!("{} uncommitted paths", status.uncommitted));
    }
    if status.unpushed > 0 {
        lost.push(format!("{} unpushed commits", status.unpushed));
    }
    (!lost.is_empty()).then(|| lost.join(" and "))
}

/// True for a folder Calin made in the session's `work` folder: never a
/// link, nor what a link there points to.
fn own_folder(path: &Path, work: &Path) -> bool {
    let linked = std::fs::symlink_metadata(path).is_ok_and(|meta| meta.file_type().is_symlink());
    // The stored path is canonical; the data directory may not be.
    let inside = path.starts_with(work)
        || std::fs::canonicalize(work).is_ok_and(|real| path.starts_with(real));
    !linked && inside
}

/// Puts the worktree back at `path` on `branch`, which must still exist.
fn recreate(clone: &Path, path: &Path, branch: &str) -> Result<()> {
    let status = calin_git::worktree_status(clone, path, branch, None)?;
    if !status.branch_exists {
        return Err(Error::Conflict(format!(
            "the branch {branch} is gone: the worktree cannot come back"
        )));
    }
    calin_git::create_worktree(clone, path, branch, None)?;
    Ok(())
}

impl Driver {
    /// Refuses while an agent may be in the worktrees: by its status, or by
    /// a ship, a turn or a preparation at work in them whatever the status says.
    fn refuse_if_busy(&self) -> Result<()> {
        if matches!(
            self.status,
            SessionStatus::Queued
                | SessionStatus::Preparing
                | SessionStatus::Running
                | SessionStatus::Waiting
        ) {
            return Err(Error::Conflict(format!(
                "the session is {}: stop it or let it finish first",
                crate::manager::status_name(self.status)
            )));
        }
        if self.in_turn || self.shipping.is_some() || self.preparation.is_some() {
            return Err(Error::Conflict(
                "the session is working in its worktrees: wait until it is done".to_owned(),
            ));
        }
        Ok(())
    }

    /// The clone a repo of the session was checked out from.
    async fn clone_of(&self, repo: &SessionRepo) -> Result<PathBuf> {
        match self.inner.repos.get(&repo.repo_id).await {
            Some(clone) => Ok(PathBuf::from(clone.path)),
            None => Err(Error::Conflict(format!(
                "{} is no longer a registered repo",
                repo.name
            ))),
        }
    }

    /// Deletes the worktree of one repo, never its branch. Refused while an
    /// agent may be in it, and, unless `discard_unsaved`, when it holds
    /// work no commit or no remote has.
    pub(super) async fn remove_worktree(
        &mut self,
        session_repo_id: &str,
        discard_unsaved: bool,
    ) -> Result<()> {
        self.refuse_if_busy()?;
        let (repo, branch) = worktree_repo(&self.repos, session_repo_id)?;
        let (path, name) = (PathBuf::from(&repo.path), repo.name.clone());
        let work = self.inner.store.home().work_dir(&self.session_id);
        if !own_folder(&path, &work) {
            return Err(Error::Conflict(format!(
                "the worktree of {name} is not a folder of this session"
            )));
        }
        let base = repo.base_ref.clone();
        let clone = self.clone_of(repo).await?;
        let (inspect_clone, inspect_path) = (clone.clone(), path.clone());
        let status = blocking(move || {
            Ok(calin_git::worktree_status(
                &inspect_clone,
                &inspect_path,
                &branch,
                base.as_deref(),
            )?)
        })
        .await?;
        if !status.exists {
            return Err(Error::Conflict(format!(
                "the worktree of {name} is already gone"
            )));
        }
        if let Some(lost) = unsaved_words(&status).filter(|_| !discard_unsaved) {
            return Err(Error::Conflict(format!(
                "the worktree of {name} holds {lost}"
            )));
        }
        self.inner.worktree_sizes.forget(&path);
        blocking(move || Ok(calin_git::remove_worktree(&clone, &path)?)).await?;
        self.record(EventBody::WorktreeRemoved {
            session_repo_id: session_repo_id.to_owned(),
        })
        .await?;
        Ok(())
    }

    /// Puts a deleted worktree back on its branch, at the same path.
    pub(super) async fn restore_worktree(&mut self, session_repo_id: &str) -> Result<SessionRepo> {
        let (repo, branch) = worktree_repo(&self.repos, session_repo_id)?;
        let repo = repo.clone();
        let path = PathBuf::from(&repo.path);
        if path.join(".git").exists() {
            return Err(Error::Conflict(format!(
                "{} already has its worktree",
                repo.name
            )));
        }
        let clone = self.clone_of(&repo).await?;
        blocking(move || recreate(&clone, &path, &branch)).await?;
        self.record(EventBody::WorktreeRestored {
            session_repo_id: session_repo_id.to_owned(),
        })
        .await?;
        self.inner.worktree_sizes.forget(Path::new(&repo.path));
        self.setup_restored(&repo).await?;
        Ok(repo)
    }

    /// A recreated worktree is a new one: the repo's setup command runs in it
    /// again, as on a first attach (design spec, section 3), shown the same
    /// way. A failure is said and the session goes on.
    async fn setup_restored(&mut self, repo: &SessionRepo) -> Result<()> {
        let registered = self.inner.repos.get(&repo.repo_id).await;
        let Some(command) = registered.and_then(|clone| clone.setup) else {
            return Ok(());
        };
        let item = tool_item("setup", &repo.name, &command);
        self.setup_started(item.clone()).await?;
        let (dir, limit) = (PathBuf::from(&repo.path), self.inner.config.setup_limit);
        let stop = Arc::new(AtomicBool::new(false));
        let (item, failure) = setup_run(item, &repo.name, dir, command, limit, stop).await;
        self.setup_ended(item, failure).await
    }

    /// Recreates every worktree of the session that was deleted, before a
    /// turn needs them.
    pub(super) async fn restore_missing(&mut self) -> Result<()> {
        let missing: Vec<String> = self
            .repos
            .iter()
            .filter(|repo| repo.mode == RepoMode::Write && repo.branch.is_some())
            .filter(|repo| !Path::new(&repo.path).exists())
            .map(|repo| repo.id.clone())
            .collect();
        for id in missing {
            self.restore_worktree(&id).await?;
        }
        Ok(())
    }
}
