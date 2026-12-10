//! Freeing the build folders of an archived task's worktrees, and running
//! their setup again when it is unarchived (workspace spec, section 5,
//! "Freeing build folders"). The rule is `calin_git::free_build_folders`.

use std::sync::{Arc, PoisonError};

use calin_proto::{CleanOutcome, EventBody, RepoMode};

use super::{Command, SessionManager};
use crate::error::Result;
use crate::store::EventDraft;

/// What freeing one worktree did: its repo's clean command, when it has
/// one, then the folder rule.
#[derive(Debug, Default)]
pub(super) struct FreedWorktree {
    pub clean: Option<CleanOutcome>,
    pub folders: calin_git::BuildFolders,
}

/// Whether a session has a terminal open.
pub(super) type TerminalOpen = Arc<dyn Fn(&str) -> bool + Send + Sync>;

impl SessionManager {
    /// Tells the manager how to know whether a session has a terminal open:
    /// the server owns the terminals. Its worktrees are then not freed, as a
    /// shell in them may be building.
    pub fn set_terminal_check(&self, open: impl Fn(&str) -> bool + Send + Sync + 'static) {
        let slot = self.inner.terminal_open.lock();
        *slot.unwrap_or_else(PoisonError::into_inner) = Some(Arc::new(open));
    }

    fn terminal_open(&self, session_id: &str) -> bool {
        let slot = self.inner.terminal_open.lock();
        let check = slot.unwrap_or_else(PoisonError::into_inner).clone();
        check.is_some_and(|open| open(session_id))
    }

    /// Frees the build folders of the archived session's tree in the
    /// background: archiving answers at once and never fails because of it.
    pub(super) fn free_build_folders_later(&self, session_id: &str) {
        let (manager, session_id) = (self.clone(), session_id.to_owned());
        tokio::spawn(async move {
            if let Err(err) = manager.free_build_folders(&session_id).await {
                tracing::warn!(session = %session_id, %err, "could not free the build folders");
            }
        });
    }

    /// Each `write` worktree of `archived` and its descendants, one at a
    /// time, while `archived` stays archived.
    pub(super) async fn free_build_folders(&self, archived: &str) -> Result<()> {
        let mut tree = vec![self.get(archived).await?.session];
        tree.extend(self.descendants(archived).await?);
        for session in tree {
            if self.terminal_open(&session.id) {
                tracing::info!(session = %session.id, "a terminal is open: its build folders stay");
                continue;
            }
            let repos = self.get(&session.id).await?.repos;
            let worktrees = repos
                .iter()
                .filter(|repo| repo.mode == RepoMode::Write && repo.branch.is_some());
            for repo in worktrees {
                if !self.get(archived).await?.session.archived {
                    return Ok(());
                }
                let session_repo_id = repo.id.clone();
                let done = self
                    .command(&session.id, |reply| Command::FreeBuildFolders {
                        session_repo_id,
                        reply,
                    })
                    .await;
                let done = match done {
                    Ok(done) => done,
                    Err(err) => {
                        tracing::warn!(session = %session.id, repo = %repo.name, %err, "could not free the build folders");
                        continue;
                    }
                };
                for kept in &done.folders.kept {
                    tracing::info!(session = %session.id, repo = %repo.name, path = %kept.path, reason = %kept.reason, "a build folder stays");
                }
                // A clean that ran is said even when no folder was left to free.
                if done.folders.freed.is_empty() && done.clean.is_none() {
                    continue;
                }
                let freed = done.folders.freed;
                let event = EventBody::BuildFoldersFreed {
                    worktree_session_id: session.id.clone(),
                    session_repo_id: repo.id.clone(),
                    repo_name: repo.name.clone(),
                    bytes: freed.iter().map(|freed| freed.bytes).sum(),
                    folders: freed.into_iter().map(|freed| freed.path).collect(),
                    clean: done.clean,
                };
                self.inner
                    .store
                    .append(archived, EventDraft::new(event))
                    .await?;
                // Unarchived while this one was freed: its setup comes back now.
                if !self.get(archived).await?.session.archived {
                    self.set_up_again(&session.id, &repo.id).await;
                    return Ok(());
                }
            }
        }
        Ok(())
    }

    /// Runs the setup again, in the background, of each repo freed since
    /// the session was last archived.
    pub(super) fn set_up_freed_later(&self, session_id: &str) {
        let (manager, session_id) = (self.clone(), session_id.to_owned());
        tokio::spawn(async move {
            if let Err(err) = manager.set_up_freed(&session_id).await {
                tracing::warn!(session = %session_id, %err, "could not set the freed repos up again");
            }
        });
    }

    async fn set_up_freed(&self, session_id: &str) -> Result<()> {
        let backlog = self.inner.store.subscribe(session_id, 0).await?.backlog;
        let archived_at = backlog
            .iter()
            .rposition(|event| matches!(event.body, EventBody::SessionArchived { archived: true }));
        let Some(archived_at) = archived_at else {
            return Ok(());
        };
        let mut freed: Vec<(String, String)> = Vec::new();
        for event in &backlog[archived_at + 1..] {
            match &event.body {
                // What came after is the freeing job's own to set up.
                EventBody::SessionArchived { archived: false } => break,
                EventBody::BuildFoldersFreed {
                    worktree_session_id,
                    session_repo_id,
                    ..
                } => {
                    let one = (worktree_session_id.clone(), session_repo_id.clone());
                    if !freed.contains(&one) {
                        freed.push(one);
                    }
                }
                _ => {}
            }
        }
        for (session_id, session_repo_id) in freed {
            self.set_up_again(&session_id, &session_repo_id).await;
        }
        Ok(())
    }

    /// The repo's setup command again, as Retry runs it; nothing for a repo
    /// without one. A refusal (the worktree is gone) is logged.
    async fn set_up_again(&self, session_id: &str, session_repo_id: &str) {
        let Ok(detail) = self.get(session_id).await else {
            return;
        };
        let Some(repo) = detail.repos.iter().find(|repo| repo.id == session_repo_id) else {
            return;
        };
        let registered = self.inner.repos.get(&repo.repo_id).await;
        if registered.and_then(|clone| clone.setup).is_none() {
            return;
        }
        if let Err(err) = self.rerun_setup(session_id, session_repo_id).await {
            tracing::info!(session = %session_id, repo = %repo.name, %err, "the setup did not run again after unarchiving");
        }
    }
}
