//! Links between sessions and GitHub issues and pull requests (GitHub work
//! spec, section 1). The links are events in the session's log; the index
//! projects them.

use calin_proto::{EventBody, LinkOrigin, WorkKind, WorkLink, WorkRef};

use super::SessionManager;
use crate::clock::now_ms;
use crate::error::{Error, Result};
use crate::store::{EventDraft, LinkFilter};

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
        self.get(session_id).await?;
        if self.linked(session_id, &item).await?.is_some() {
            return Err(Error::Conflict(format!(
                "the session is already linked to {}",
                item_words(&item)
            )));
        }
        let (url, title) = self
            .describe_item(&item)
            .await
            .map_err(unknown_is_invalid)?;
        let link = WorkLink {
            session_id: session_id.to_owned(),
            repo_id: item.repo_id,
            kind: item.kind,
            number: item.number,
            url,
            title,
            origin: LinkOrigin::User,
            branch: None,
            linked_at: now_ms(),
        };
        let event = EventBody::WorkLinked { link: link.clone() };
        self.inner
            .store
            .append(session_id, EventDraft::new(event))
            .await?;
        Ok(link)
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
        let item = WorkRef {
            repo_id: seen.repo_id.clone(),
            kind: WorkKind::PullRequest,
            number: seen.number,
        };
        let mut made = 0;
        for session_id in on_branch {
            if self.linked(&session_id, &item).await?.is_some() {
                continue;
            }
            let link = WorkLink {
                session_id: session_id.clone(),
                repo_id: seen.repo_id.clone(),
                kind: WorkKind::PullRequest,
                number: seen.number,
                url: seen.url.clone(),
                title: seen.title.clone(),
                origin: LinkOrigin::Branch,
                branch: Some(seen.branch.clone()),
                linked_at: now_ms(),
            };
            let event = EventBody::WorkLinked { link };
            store.append(&session_id, EventDraft::new(event)).await?;
            made += 1;
        }
        Ok(made)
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
