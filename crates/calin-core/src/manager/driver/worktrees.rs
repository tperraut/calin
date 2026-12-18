//! Removing and recreating a session's worktrees, and deleting a merged
//! branch (workspace spec, section 2). In the driver, so that no turn starts
//! while one is going away.

use calin_proto::{CleanEnd, CleanOutcome};

use super::*;
use crate::cleanup::Unsaved;
use crate::manager::FreedWorktree;

/// The remote a session's branch is pushed to.
const REMOTE: &str = "origin";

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

/// True for a folder Calin made for the session: in the repo's own
/// `.worktrees/`, or, for one made before 2026-11-30, in the session's
/// `work` folder of the data directory (workspace spec, section 2). Never a
/// link, nor what a link there points to.
fn own_folder(path: &Path, work: &Path, clone: &Path, session_id: &str) -> bool {
    let linked = std::fs::symlink_metadata(path).is_ok_and(|meta| meta.file_type().is_symlink());
    // The stored path is canonical; the data directory and the clone may not be.
    let real = |dir: &Path| std::fs::canonicalize(dir).ok();
    let in_work = path.starts_with(work) || real(work).is_some_and(|real| path.starts_with(real));
    // In the repo's `.worktrees/`, only a folder named for this session.
    let suffix = calin_git::session_folder_suffix(session_id);
    let named = path
        .file_name()
        .and_then(|name| name.to_str())
        .is_some_and(|name| !suffix.is_empty() && name.ends_with(&suffix));
    !linked && (in_work || (named && in_repo_worktrees(clone, path)))
}

fn in_repo_worktrees(clone: &Path, path: &Path) -> bool {
    calin_git::in_worktrees_dir(clone, path)
        || std::fs::canonicalize(clone).is_ok_and(|real| calin_git::in_worktrees_dir(&real, path))
}

pub(super) enum Restore {
    ExistingBranch,
    Continue,
}

impl Restore {
    fn allows_new_branch(&self, driver: &Driver, repo: &SessionRepo, branch: &str) -> bool {
        matches!(self, Self::Continue)
            && !driver.setup.branches.contains_key(&repo.repo_id)
            && calin_git::is_session_branch(branch, &driver.session_id)
    }
}

fn recreate(
    clone: &Path,
    path: &Path,
    branch: &str,
    allow_fresh_branch: bool,
) -> Result<calin_git::WorktreeOutcome> {
    let status = calin_git::worktree_status(clone, path, branch, None)?;
    let start = if status.branch_exists {
        None
    } else if allow_fresh_branch {
        Some(
            calin_git::default_branch_tip(clone, REMOTE)?.ok_or_else(|| {
                Error::Conflict(format!(
                    "cannot recreate {branch}: the default branch is unknown"
                ))
            })?,
        )
    } else {
        return Err(Error::Conflict(format!(
            "the branch {branch} is gone: the worktree cannot come back"
        )));
    };
    if in_repo_worktrees(clone, path) {
        calin_git::prepare_worktrees_dir(clone)?;
    }
    Ok(calin_git::create_worktree(clone, path, branch, start.as_deref())?.outcome)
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

    pub(super) async fn remove_worktree(
        &mut self,
        session_repo_id: &str,
        discard: Unsaved,
        commits_kept: bool,
    ) -> Result<()> {
        self.refuse_if_busy()?;
        let (repo, branch) = worktree_repo(&self.repos, session_repo_id)?;
        let (path, name) = (PathBuf::from(&repo.path), repo.name.clone());
        let work = self.inner.store.home().work_dir(&self.session_id);
        let base = repo.base_ref.clone();
        let clone = self.clone_of(repo).await?;
        if !own_folder(&path, &work, &clone, &self.session_id) {
            return Err(Error::Conflict(format!(
                "the worktree of {name} is not a folder of this session"
            )));
        }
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
        let mut unsaved = Unsaved::in_worktree(status.uncommitted, status.stray);
        if !commits_kept {
            unsaved.commits = unsaved.commits.saturating_add(status.unpushed);
        }
        if let Some(lost) = unsaved.words_if_over_limit(&discard) {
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

    /// Deletes the session's branch of one repo at `tip`, and on `origin` at
    /// `remote_tip` when given, then records `branch_deleted`. The manager
    /// decided that it is merged and the user confirmed these commits; this
    /// refuses while an agent may work, while the worktree is still there,
    /// and whatever `calin_git::delete_session_branch` refuses.
    pub(super) async fn delete_branch(
        &mut self,
        session_repo_id: &str,
        tip: String,
        remote_tip: Option<String>,
    ) -> Result<calin_git::RemoteDeletion> {
        self.refuse_if_busy()?;
        let (repo, branch) = worktree_repo(&self.repos, session_repo_id)?;
        if !calin_git::is_session_branch(&branch, &self.session_id) {
            return Err(Error::Conflict(format!(
                "{branch} is not a branch Calin created for this task"
            )));
        }
        if Path::new(&repo.path).join(".git").exists() {
            return Err(Error::Conflict(format!(
                "the worktree of {} is still there",
                repo.name
            )));
        }
        let clone = self.clone_of(repo).await?;
        let limit = self.inner.config.push_timeout;
        let (name, at, remote_at) = (branch.clone(), tip.clone(), remote_tip.clone());
        let remote = blocking(move || {
            Ok(calin_git::delete_session_branch(
                &clone,
                REMOTE,
                &name,
                &at,
                remote_at.as_deref(),
                limit,
            )?)
        })
        .await?;
        self.record(EventBody::BranchDeleted {
            session_repo_id: session_repo_id.to_owned(),
            branch,
            tip,
            local: true,
            remote: remote == calin_git::RemoteDeletion::Deleted,
        })
        .await?;
        Ok(remote)
    }

    pub(super) async fn restore_worktree(
        &mut self,
        session_repo_id: &str,
        restore: Restore,
    ) -> Result<SessionRepo> {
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
        let allow_fresh_branch = restore.allows_new_branch(self, &repo, &branch);
        let outcome =
            blocking(move || recreate(&clone, &path, &branch, allow_fresh_branch)).await?;
        self.record(EventBody::WorktreeRestored {
            session_repo_id: session_repo_id.to_owned(),
        })
        .await?;
        self.inner.worktree_sizes.forget(Path::new(&repo.path));
        self.setup_restored(&repo).await?;
        if outcome == calin_git::WorktreeOutcome::Created {
            self.notes.push(format!(
                "[Calin] The previous branch for {} was gone. Its new worktree at {} starts from the default branch. Use the handoff if available. Otherwise review the task history and current code before continuing.",
                repo.name, repo.path
            ));
        }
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
        self.setup_with_progress(repo, command).await
    }

    /// Runs `command` as the setup of `repo`, blocking the session, with what
    /// it prints recorded as it comes (workspace spec, section 2: setup
    /// progress).
    async fn setup_with_progress(&mut self, repo: &SessionRepo, command: String) -> Result<()> {
        let item = tool_item("setup", &repo.name, &command);
        self.setup_started(item.clone()).await?;
        let (dir, limit) = (PathBuf::from(&repo.path), self.inner.config.setup_limit);
        let stop = Arc::new(AtomicBool::new(false));
        let (live, mut heard) = mpsc::unbounded_channel();
        let item_id = item.id.clone();
        let run = setup_run(item, &repo.name, dir, command, limit, stop, Some(live));
        tokio::pin!(run);
        let mut tick = tokio::time::interval(LIVE_EVERY);
        let mut pending = LiveTail::default();
        let (item, failure) = loop {
            tokio::select! {
                ended = &mut run => break ended,
                Some(bytes) = heard.recv() => pending.push(&bytes),
                _ = tick.tick(), if !pending.is_empty() => {
                    let delta = calin_proto::ItemDelta::Output { text: pending.take() };
                    let item_id = item_id.clone();
                    self.record(EventBody::ItemDelta { item_id, delta }).await?;
                }
            }
        };
        self.setup_ended(item, failure).await
    }

    /// Runs the setup command of a repo again in its worktree: the Retry of
    /// a setup that failed (workspace spec, section 2).
    pub(super) async fn rerun_setup(&mut self, session_repo_id: &str) -> Result<()> {
        let (repo, _) = worktree_repo(&self.repos, session_repo_id)?;
        let repo = repo.clone();
        if !Path::new(&repo.path).join(".git").exists() {
            return Err(Error::Conflict(format!(
                "the worktree of {} is gone: recreate it first",
                repo.name
            )));
        }
        let registered = self.inner.repos.get(&repo.repo_id).await;
        let Some(command) = registered.and_then(|clone| clone.setup) else {
            return Err(Error::Conflict(format!(
                "{} has no setup command",
                repo.name
            )));
        };
        self.setup_with_progress(&repo, command).await
    }

    /// Deletes the build folders of one repo's worktree, as
    /// `calin_git::free_build_folders` decides (workspace spec, section 5,
    /// "Freeing build folders"). Refused while an agent may be in it, and
    /// for a folder that is not the session's own worktree.
    pub(super) async fn free_build_folders(
        &mut self,
        session_repo_id: &str,
    ) -> Result<FreedWorktree> {
        self.refuse_if_busy()?;
        let (repo, _) = worktree_repo(&self.repos, session_repo_id)?;
        let (path, name) = (PathBuf::from(&repo.path), repo.name.clone());
        let work = self.inner.store.home().work_dir(&self.session_id);
        let clone = self.clone_of(repo).await?;
        if !own_folder(&path, &work, &clone, &self.session_id) {
            return Err(Error::Conflict(format!(
                "the worktree of {name} is not a folder of this session"
            )));
        }
        if !path.join(".git").exists() {
            return Ok(FreedWorktree::default());
        }
        self.inner.worktree_sizes.forget(&path);
        let command = self.inner.repos.get(&repo.repo_id).await;
        let command = command.and_then(|registered| registered.clean);
        let limit = self.inner.config.clean_limit;
        // A git failure is this worktree's, not the driver's: said as a refusal.
        blocking(move || {
            let clean = command.map(|command| clean(&path, &name, command, limit));
            let folders = calin_git::free_build_folders(&path)
                .map_err(|err| Error::Conflict(format!("{name}: {err}")))?;
            Ok(FreedWorktree { clean, folders })
        })
        .await
    }

    pub(super) async fn restore_missing(&mut self) -> Result<()> {
        let missing: Vec<_> = self
            .repos
            .iter()
            .filter(|repo| repo.mode == RepoMode::Write && repo.branch.is_some())
            .filter(|repo| !Path::new(&repo.path).exists())
            .map(|repo| repo.id.clone())
            .collect();
        if missing.is_empty() {
            return Ok(());
        }
        for id in missing {
            self.restore_worktree(&id, Restore::Continue).await?;
        }
        if self.handle.is_none()
            && let Some(lead) = &self.lead
            && lead.native_session_id.is_none()
        {
            let context = self.restored_context(lead).await;
            self.notes.push(context);
        }
        Ok(())
    }
}

/// How often what a setup printed is recorded while it runs.
const LIVE_EVERY: Duration = Duration::from_millis(500);
/// The most one of those records carries: the end of what came.
const LIVE_CAP: usize = 8 * 1024;

/// What a running setup printed since it was last recorded, its last
/// [`LIVE_CAP`] bytes.
#[derive(Default)]
struct LiveTail(Vec<u8>);

impl LiveTail {
    fn push(&mut self, bytes: &[u8]) {
        self.0.extend_from_slice(bytes);
        let over = self.0.len().saturating_sub(LIVE_CAP);
        self.0.drain(..over);
    }

    fn is_empty(&self) -> bool {
        self.0.is_empty()
    }

    fn take(&mut self) -> String {
        String::from_utf8_lossy(&std::mem::take(&mut self.0)).into_owned()
    }
}

/// Blocking. Runs a repo's clean command in its worktree `path`. Its failure is
/// logged and recorded, never the job's: the folder rule runs after it all the same.
fn clean(path: &Path, name: &str, command: String, limit: Duration) -> CleanOutcome {
    let (end, detail, changed_tracked) = match calin_git::run_clean(path, &command, limit) {
        Ok(ran) => {
            let (end, detail) = match ran.end {
                calin_git::SetupEnd::Succeeded => (CleanEnd::Succeeded, None),
                calin_git::SetupEnd::Failed(how) => (CleanEnd::Failed, Some(how)),
                calin_git::SetupEnd::TimedOut | calin_git::SetupEnd::Cancelled => {
                    (CleanEnd::TimedOut, None)
                }
            };
            if end != CleanEnd::Succeeded {
                tracing::warn!(repo = %name, ?end, output = %ran.output, "the clean command did not succeed");
            }
            (end, detail, ran.changed_tracked)
        }
        Err(err) => {
            tracing::warn!(repo = %name, %err, "the clean command could not run");
            (CleanEnd::Failed, Some(err.to_string()), Vec::new())
        }
    };
    CleanOutcome {
        command,
        end,
        detail,
        changed_tracked,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_session_owns_its_folder_in_the_repo_and_one_made_before_in_the_data_directory() {
        let dir = tempfile::TempDir::new().unwrap();
        let (work, clone) = (
            dir.path().join("sessions/s1/work"),
            dir.path().join("cocon"),
        );
        let new = clone.join(".worktrees/fix-s1");
        let old = work.join("cocon");
        for path in [&new, &old] {
            std::fs::create_dir_all(path).unwrap();
            assert!(own_folder(path, &work, &clone, "s1"), "{}", path.display());
        }
        // Not Calin's: the checkout itself, a folder nested deeper, elsewhere.
        // Another session's folder in the same repo is not this one's.
        let theirs = clone.join(".worktrees/fix-s2");
        std::fs::create_dir_all(&theirs).unwrap();
        for path in [
            clone.clone(),
            new.join("src"),
            theirs,
            dir.path().join("elsewhere"),
        ] {
            assert!(
                !own_folder(&path, &work, &clone, "s1"),
                "{}",
                path.display()
            );
        }
        // A link there is never followed to what it points to.
        #[cfg(unix)]
        {
            let link = clone.join(".worktrees/linked");
            std::os::unix::fs::symlink(dir.path(), &link).unwrap();
            assert!(!own_folder(&link, &work, &clone, "s1"));
        }
    }

    #[test]
    fn a_live_tail_keeps_the_end_of_what_came_and_empties_when_taken() {
        let mut tail = LiveTail::default();
        assert!(tail.is_empty());
        tail.push(b"one\n");
        tail.push(&vec![b'x'; LIVE_CAP]);
        let text = tail.take();
        assert_eq!(text.len(), LIVE_CAP);
        assert!(text.bytes().all(|b| b == b'x'));
        assert!(tail.is_empty());
    }
}
