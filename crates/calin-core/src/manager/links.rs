//! Links between sessions and GitHub issues and pull requests (GitHub work
//! spec, section 1). The links are events in the session's log; the index
//! projects them.

use std::collections::HashMap;
use std::num::NonZeroU32;

use calin_proto::{
    EventBody, Item, ItemContent, ItemStatus, LinkOrigin, SessionDetail, ToolKind, WorkKind,
    WorkLink, WorkRef,
};

use super::projects::repo_slug;
use super::{AgentRef, SessionManager};
use crate::clock::now_ms;
use crate::error::{Error, Result};
use crate::store::{EventDraft, LinkFilter};

#[derive(serde::Deserialize)]
#[serde(untagged, deny_unknown_fields)]
pub enum ReviewTarget {
    Url { url: String },
    Number { repo: String, number: NonZeroU32 },
}

/// A pull request Calin saw on GitHub, for linking it by its head branch.
#[derive(Clone, Debug, PartialEq, Eq)]
pub(crate) struct SeenPullRequest {
    pub repo_id: String,
    pub number: u32,
    pub url: String,
    pub title: String,
    pub branch: String,
}

impl SessionManager {
    /// The links `filter` admits, oldest first.
    pub async fn links(&self, filter: LinkFilter) -> Result<Vec<WorkLink>> {
        self.inner.store.links(filter).await
    }

    /// Links the session to an issue or a pull request, as the user asked.
    /// `NotFound` for an unknown session; `Invalid` for an unknown repo or
    /// item; `Conflict` when it is linked already or GitHub cannot answer.
    pub async fn link(&self, session_id: &str, item: WorkRef) -> Result<WorkLink> {
        self.link_item(self.get(session_id).await?, item, None)
            .await
    }

    pub async fn agent_link_pull_request(
        &self,
        agent: &AgentRef,
        target: ReviewTarget,
    ) -> Result<WorkLink> {
        let detail = self
            .root_session(agent, "links pull requests for review")
            .await?;
        if !self.inner.tokens.is_live(agent) {
            return Err(Error::Conflict("the lead is no longer running".to_owned()));
        }
        let (repo, number) = match target {
            ReviewTarget::Url { url } => {
                let Some((WorkKind::PullRequest, repo, number)) =
                    calin_git::parse_work_url(url.trim())
                else {
                    return Err(Error::Invalid(
                        "Use https://github.com/owner/repo/pull/number for the pull request URL."
                            .into(),
                    ));
                };
                (repo, number)
            }
            ReviewTarget::Number { repo, number } => (repo, number.get()),
        };
        let repo = repo.trim();
        let repo_id = if repo.contains('/') {
            self.catalog_id(repo).await?
        } else {
            self.repo_named(repo).await?.id
        };
        let item = WorkRef {
            repo_id,
            kind: WorkKind::PullRequest,
            number,
        };
        self.link_item(detail, item, Some(&agent.agent_id)).await
    }

    async fn link_item(
        &self,
        detail: SessionDetail,
        item: WorkRef,
        agent_id: Option<&str>,
    ) -> Result<WorkLink> {
        let existing = |link| {
            if agent_id.is_some() {
                return Ok(link);
            }
            Err(Error::Conflict(format!(
                "the session is already linked to {}",
                item_words(&item)
            )))
        };
        let session_id = &detail.session.id;
        let filter = LinkFilter::item(&item);
        if let Some(link) = detail.links.into_iter().find(|link| filter.admits(link)) {
            return existing(link);
        }
        let (url, title) = self
            .describe_item(&item)
            .await
            .map_err(unknown_is_invalid)?;
        let link = WorkLink {
            session_id: session_id.to_owned(),
            repo_id: item.repo_id.clone(),
            kind: item.kind,
            number: item.number,
            url,
            title,
            origin: LinkOrigin::User,
            branch: None,
            linked_at: now_ms(),
        };
        let agent_id = agent_id.map(str::to_owned);
        match self.record_link(link.clone(), agent_id, None).await? {
            Some(before) => existing(before),
            None => Ok(link),
        }
    }

    /// Records `link`, unless its session is linked to the item already: then nothing is
    /// written, and that link is the answer.
    pub(super) async fn record_link(
        &self,
        link: WorkLink,
        agent_id: Option<String>,
        cause: Option<String>,
    ) -> Result<Option<WorkLink>> {
        let item = WorkRef {
            repo_id: link.repo_id.clone(),
            kind: link.kind,
            number: link.number,
        };
        let session_id = link.session_id.clone();
        let _held = self.inner.links_lock.lock().await;
        let before = self.linked(&session_id, &item).await?;
        if before.is_none() {
            let mut draft = EventDraft::new(EventBody::WorkLinked { link }).parent(cause);
            draft.agent_id = agent_id;
            self.inner.store.append(&session_id, draft).await?;
        }
        Ok(before)
    }

    /// Removes a link the user or a branch made. `NotFound` for an unknown
    /// session; `Missing` when there is no such link; `Conflict` for the
    /// session's own issue and the pull requests it opened.
    pub async fn unlink(&self, session_id: &str, item: WorkRef) -> Result<()> {
        self.get(session_id).await?;
        let Some(link) = self.linked(session_id, &item).await? else {
            return Err(Error::Missing(format!(
                "the session is not linked to {}",
                item_words(&item)
            )));
        };
        if !matches!(link.origin, LinkOrigin::User | LinkOrigin::Branch) {
            return Err(Error::Conflict(format!(
                "{} is where the session comes from or what it delivered, and stays linked",
                item_words(&item)
            )));
        }
        let event = EventBody::WorkUnlinked { item };
        self.inner
            .store
            .append(session_id, EventDraft::new(event))
            .await?;
        Ok(())
    }

    /// Links each session whose worktree of the repo is on the pull
    /// request's head branch, unless it is linked already. Called whenever
    /// Calin lists a repo's pull requests. Returns how many links it made.
    pub(crate) async fn link_by_branch(&self, seen: &SeenPullRequest) -> Result<usize> {
        let store = &self.inner.store;
        let on_branch = store
            .sessions_on_branch(&seen.repo_id, &seen.branch)
            .await?;
        let mut made = 0;
        for session_id in on_branch {
            let link = WorkLink {
                session_id,
                repo_id: seen.repo_id.clone(),
                kind: WorkKind::PullRequest,
                number: seen.number,
                url: seen.url.clone(),
                title: seen.title.clone(),
                origin: LinkOrigin::Branch,
                branch: Some(seen.branch.clone()),
                linked_at: now_ms(),
            };
            made += usize::from(self.record_link(link, None, None).await?.is_none());
        }
        Ok(made)
    }

    /// The links a completed tool call of the session makes: the pull request
    /// or the issue its shell command created, as `gh` printed it, when the
    /// repo of the address is in the catalog and the session is not linked to
    /// it yet. Asks nobody: what is known is in the call (section 1 of the
    /// GitHub work spec). The caller records them, so that they are in the
    /// log of the session whose agent ran the call.
    pub(crate) async fn links_created_by(
        &self,
        session_id: &str,
        item: &Item,
    ) -> Result<Vec<WorkLink>> {
        let ItemContent::Tool {
            tool_kind: ToolKind::Execute,
            input,
            output: Some(output),
            ..
        } = &item.content
        else {
            return Ok(Vec::new());
        };
        let Some(command) = input.get("command").and_then(|command| command.as_str()) else {
            return Ok(Vec::new());
        };
        if item.status != ItemStatus::Completed {
            return Ok(Vec::new());
        }
        let created = calin_git::created_by_command(command, output);
        if created.is_empty() {
            return Ok(Vec::new());
        }
        let slugs = self.catalog_slugs().await;
        let mut links = Vec::new();
        for one in created {
            let Some(repo_id) = slugs.get(&one.repository.to_ascii_lowercase()) else {
                tracing::debug!(repository = %one.repository, "created on GitHub, in no repo of the catalog");
                continue;
            };
            let work = WorkRef {
                repo_id: repo_id.clone(),
                kind: one.kind,
                number: one.number,
            };
            if self.linked(session_id, &work).await?.is_some() {
                continue;
            }
            links.push(WorkLink {
                session_id: session_id.to_owned(),
                repo_id: work.repo_id,
                kind: one.kind,
                number: one.number,
                url: one.url,
                // Until a listing says what it is called: shown as its number.
                title: one.title.unwrap_or_else(|| format!("#{}", one.number)),
                origin: LinkOrigin::Opened,
                branch: None,
                linked_at: now_ms(),
            });
        }
        Ok(links)
    }

    /// The catalog id of each repo with a GitHub-like remote, by its lowercase `owner/name`.
    pub(super) async fn catalog_slugs(&self) -> HashMap<String, String> {
        let repos = self.inner.repos.list().await;
        repos
            .iter()
            .filter_map(|repo| Some((repo_slug(repo)?, repo.id.clone())))
            .collect()
    }

    /// The session's link to `item`, if it has one.
    async fn linked(&self, session_id: &str, item: &WorkRef) -> Result<Option<WorkLink>> {
        let filter = LinkFilter {
            session_id: Some(session_id.to_owned()),
            ..LinkFilter::item(item)
        };
        Ok(self.inner.store.links(filter).await?.into_iter().next())
    }

    /// The URL and title of an item, from GitHub or, in dry run, the samples.
    async fn describe_item(&self, item: &WorkRef) -> Result<(String, String)> {
        match item.kind {
            WorkKind::Issue => {
                let detail = self.issue(&item.repo_id, item.number).await?;
                Ok((detail.issue.url, detail.issue.title))
            }
            WorkKind::PullRequest => {
                let found = self.pull_request_item(&item.repo_id, item.number).await?;
                Ok((found.url, found.title))
            }
        }
    }
}

/// "issue #12" or "pull request #7".
fn item_words(item: &WorkRef) -> String {
    match item.kind {
        WorkKind::Issue => format!("issue #{}", item.number),
        WorkKind::PullRequest => format!("pull request #{}", item.number),
    }
}

/// What the request names does not exist: the request is wrong, not the server.
fn unknown_is_invalid(err: Error) -> Error {
    match err {
        Error::Missing(what) => Error::Invalid(what),
        other => other,
    }
}
