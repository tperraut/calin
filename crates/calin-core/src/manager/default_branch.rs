//! Reading a repo's default branch again from its remote, and choosing
//! another (workspace spec, section 6, "A repo's default branch").

use std::time::Duration;

use calin_proto::Repo;

use super::SessionManager;
use crate::error::Result;
use crate::repos::blocking;

const REMOTE: &str = "origin";

/// How long asking the remote and fetching one branch may take.
const REFRESH_LIMIT: Duration = Duration::from_secs(2 * 60);

impl SessionManager {
    /// The branches a repo's default can be set to, by name: those its clone
    /// has fetched from the remote.
    pub async fn repo_branches(&self, repo_id: &str) -> Result<Vec<String>> {
        let clone = self.inner.repos.clone_of(repo_id).await?;
        blocking(move || {
            let branches = calin_git::remote_branches(&clone, REMOTE)?;
            Ok(branches.into_iter().collect())
        })
        .await
    }

    /// Takes the default branch of the repo's remote for its clone, and
    /// returns the repo list after it. In dry run, which reaches no network,
    /// only the list is read again.
    pub async fn refresh_default_branch(&self, repo_id: &str) -> Result<Vec<Repo>> {
        let clone = self.inner.repos.clone_of(repo_id).await?;
        if !self.inner.registry.dry_run() {
            blocking(move || {
                calin_git::refresh_default_branch(&clone, REMOTE, REFRESH_LIMIT)?;
                Ok(())
            })
            .await?;
        }
        self.reread_repos().await
    }

    /// Makes `branch` the default branch in the repo's clone, until the next
    /// refresh, and returns the repo list after it. `Missing` for a branch
    /// [`Self::repo_branches`] does not list.
    pub async fn set_default_branch(&self, repo_id: &str, branch: String) -> Result<Vec<Repo>> {
        let clone = self.inner.repos.clone_of(repo_id).await?;
        blocking(move || Ok(calin_git::set_default_branch(&clone, REMOTE, &branch)?)).await?;
        self.reread_repos().await
    }

    async fn reread_repos(&self) -> Result<Vec<Repo>> {
        self.inner.repos.refresh(&self.settings().await).await?;
        Ok(self.list_repos().await)
    }
}
