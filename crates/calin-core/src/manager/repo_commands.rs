//! A repo's `setup`, `checks` and `clean` commands: edited from Settings, or
//! proposed by an agent and accepted by the user (workspace spec, section 6,
//! "Repo commands"). Both write `repos.yaml` through `home_init`'s writer.

use std::path::PathBuf;

use calin_proto::{EventBody, Repo, RepoCommandKey, RepoCommands, RepoCommandsSaved, RepoProposal};
use serde::{Deserialize, Serialize};
use ulid::Ulid;

use super::SessionManager;
use super::home_setup::status_of;
use crate::error::{Error, Result};
use crate::home_init;
use crate::json_file;
use crate::repos::blocking;
use crate::store::EventDraft;

/// The longest reason kept with a proposal.
const MAX_REASON: usize = 2000;

#[derive(Serialize, Deserialize, Default)]
struct ProposalFile {
    #[serde(default)]
    proposals: Vec<RepoProposal>,
}

impl SessionManager {
    /// Sets the commands of a repo the home repo declares, as `commands`
    /// says, in its `repos.yaml`; never commits. `Missing` for an unknown
    /// repo, `Conflict` for one `repos.yaml` does not declare.
    pub async fn set_repo_commands(
        &self,
        repo_id: &str,
        commands: RepoCommands,
    ) -> Result<RepoCommandsSaved> {
        let edits = vec![
            (RepoCommandKey::Setup, commands.setup.into_iter().collect()),
            (RepoCommandKey::Checks, commands.checks),
            (RepoCommandKey::Clean, commands.clean.into_iter().collect()),
        ];
        self.write_commands(repo_id, edits).await
    }

    /// The proposals waiting for the user, oldest first.
    pub async fn repo_proposals(&self) -> Result<Vec<RepoProposal>> {
        let _held = self.inner.proposals_lock.lock().await;
        Ok(read_proposals(self.proposals_path()).await?.proposals)
    }

    /// Keeps what the agent proposes for the repo `name`, one proposal per
    /// key, each replacing an older one for the same repo and key, and says
    /// so in the agent's transcript. Never writes `repos.yaml`.
    pub async fn agent_propose_repo_commands(
        &self,
        agent: &super::AgentRef,
        name: &str,
        edits: Vec<(RepoCommandKey, Vec<String>)>,
        reason: &str,
    ) -> Result<()> {
        let reason = reason.trim();
        if reason.is_empty() || reason.chars().count() > MAX_REASON {
            return Err(Error::Invalid(format!(
                "`reason` must say why, in at most {MAX_REASON} characters"
            )));
        }
        if edits.is_empty() {
            return Err(Error::Invalid(
                "propose at least one of `setup`, `checks` or `clean`".to_owned(),
            ));
        }
        let edits = edits
            .into_iter()
            .map(|(key, values)| Ok((key, home_init::check_commands(key, &values)?)))
            .collect::<Result<Vec<_>>>()?;
        let repo = self.declared_repo_named(name).await?;
        let now = self.inner.config.clock.now_ms();
        {
            let _held = self.inner.proposals_lock.lock().await;
            let path = self.proposals_path();
            let mut file = read_proposals(path.clone()).await?;
            for (key, value) in &edits {
                file.proposals
                    .retain(|old| !(old.repo_id == repo.id && old.key == *key));
                file.proposals.push(RepoProposal {
                    id: Ulid::generate().to_string(),
                    repo_id: repo.id.clone(),
                    repo_name: repo.name.clone(),
                    key: *key,
                    value: value.clone(),
                    reason: reason.to_owned(),
                    session_id: agent.session_id.clone(),
                    proposed_at: now,
                });
            }
            blocking(move || json_file::write(&path, &file)).await?;
        }
        let event = EventBody::RepoCommandsProposed {
            repo_name: repo.name,
            keys: edits.iter().map(|(key, _)| *key).collect(),
            reason: reason.to_owned(),
        };
        let event = EventDraft::new(event).agent(agent.agent_id.clone());
        self.inner.store.append(&agent.session_id, event).await?;
        Ok(())
    }

    /// Writes a proposal to `repos.yaml`, then forgets it; never commits.
    /// No agent tool reaches this: the user accepts from Settings.
    pub async fn accept_repo_proposal(&self, id: &str) -> Result<RepoCommandsSaved> {
        let _held = self.inner.proposals_lock.lock().await;
        let (mut file, at) = self.find_proposal(id).await?;
        let proposal = file.proposals.remove(at);
        let edits = vec![(proposal.key, proposal.value)];
        let saved = self.write_commands(&proposal.repo_id, edits).await?;
        let path = self.proposals_path();
        blocking(move || json_file::write(&path, &file)).await?;
        Ok(saved)
    }

    /// Forgets a proposal without writing anything.
    pub async fn reject_repo_proposal(&self, id: &str) -> Result<()> {
        let _held = self.inner.proposals_lock.lock().await;
        let (mut file, at) = self.find_proposal(id).await?;
        file.proposals.remove(at);
        let path = self.proposals_path();
        blocking(move || json_file::write(&path, &file)).await
    }

    /// The proposals file and where the proposal `id` is in it; the caller
    /// holds the lock. `Missing` when there is none: decided or replaced.
    async fn find_proposal(&self, id: &str) -> Result<(ProposalFile, usize)> {
        let file = read_proposals(self.proposals_path()).await?;
        let at = file.proposals.iter().position(|p| p.id == id);
        let at = at.ok_or_else(|| {
            Error::Missing(format!(
                "no proposal {id}: it was decided or replaced already"
            ))
        })?;
        Ok((file, at))
    }

    /// Writes `edits` to the repo's entry in `repos.yaml`, then reads the
    /// file again so the commands apply at once, as adding repos does.
    async fn write_commands(
        &self,
        repo_id: &str,
        edits: Vec<(RepoCommandKey, Vec<String>)>,
    ) -> Result<RepoCommandsSaved> {
        let repo = self
            .inner
            .repos
            .get(repo_id)
            .await
            .ok_or_else(|| Error::Missing(format!("no repo {repo_id}")))?;
        let repo = declared(repo)?;
        let home = self.home_repo_path().await?;
        let at = home.clone();
        blocking(move || home_init::set_commands(&at, &repo.name, &edits)).await?;
        let repos = self.refresh_repos().await?;
        Ok(RepoCommandsSaved {
            repos,
            status: status_of(home).await?,
        })
    }

    async fn declared_repo_named(&self, name: &str) -> Result<Repo> {
        let repos = self.inner.repos.list().await;
        let repo = repos.into_iter().find(|repo| repo.name == name);
        let repo = repo.ok_or_else(|| {
            Error::Missing(format!(
                "no repository is named {name}; call list_repos to see the names"
            ))
        })?;
        declared(repo)
    }

    fn proposals_path(&self) -> PathBuf {
        self.inner.store.home().repo_proposals_path()
    }
}

/// The repo, when the home repo's `repos.yaml` declares it: the only place
/// its commands live.
fn declared(repo: Repo) -> Result<Repo> {
    if repo.declared {
        return Ok(repo);
    }
    Err(Error::Conflict(format!(
        "{} is not declared in the home repo's .calin/repos.yaml, so it has no commands to \
         set: add it there first",
        repo.name
    )))
}

async fn read_proposals(path: PathBuf) -> Result<ProposalFile> {
    blocking(move || match std::fs::read(&path) {
        Ok(bytes) => Ok(serde_json::from_slice(&bytes)?),
        Err(err) if err.kind() == std::io::ErrorKind::NotFound => Ok(ProposalFile::default()),
        Err(err) => Err(err.into()),
    })
    .await
}
