//! A session's pull requests in full, for the card of its row (GitHub work
//! spec, section 4): what it and the sessions it dispatched opened, each
//! once, as recorded, with `owner/repo` and the lines from what the watcher
//! last read. Never asks GitHub: the row's card must open at once.

use std::collections::HashMap;

use calin_proto::{LinkOrigin, LinkedSession, PullRequest, Session, WorkPullRequest};

use super::SessionManager;
use crate::error::Result;

impl SessionManager {
    /// The pull requests of the session and of the sessions under it, the
    /// session's own first. `NotFound` for an unknown session.
    pub async fn session_pull_requests(&self, session_id: &str) -> Result<Vec<WorkPullRequest>> {
        self.get(session_id).await?;
        let sessions = self.inner.store.sessions().await?;
        let mut found: Vec<WorkPullRequest> = Vec::new();
        let mut seen: HashMap<String, Vec<WorkPullRequest>> = HashMap::new();
        for session in tree_of(&sessions, session_id) {
            let detail = self.get(&session.id).await?;
            for pull in &detail.pull_requests {
                let Some(repo) = detail
                    .repos
                    .iter()
                    .find(|repo| repo.id == pull.session_repo_id)
                else {
                    continue;
                };
                if !seen.contains_key(&repo.repo_id) {
                    let listed = self.seen_pulls(&repo.repo_id).await;
                    seen.insert(repo.repo_id.clone(), listed);
                }
                let listed = seen.get(&repo.repo_id).map(Vec::as_slice);
                add(&mut found, session, &repo.repo_id, pull, listed);
            }
        }
        Ok(found)
    }

    /// What is known of a repo's pull requests without asking GitHub: the
    /// watcher's last list, or the made-up ones in dry run; none otherwise.
    async fn seen_pulls(&self, repo_id: &str) -> Vec<WorkPullRequest> {
        if !self.inner.registry.dry_run() {
            return self
                .inner
                .board
                .last_pulls(repo_id)
                .map(|fetched| fetched.items)
                .unwrap_or_default();
        }
        let samples = match self.issue_repo(repo_id).await {
            Ok(repo) => self.sample_pulls(&repo).await,
            Err(err) => Err(err),
        };
        samples.unwrap_or_else(|err| {
            tracing::debug!(repo = %repo_id, %err, "no made-up pull requests for the repo");
            Vec::new()
        })
    }
}

/// The session `root_id` and every session under it, the root first, then
/// each generation in the order `sessions` lists them. Empty for an unknown id.
pub(super) fn tree_of<'a>(sessions: &'a [Session], root_id: &str) -> Vec<&'a Session> {
    let mut tree: Vec<&Session> = sessions.iter().filter(|s| s.id == root_id).collect();
    let mut next = 0;
    while next < tree.len() {
        let parent = tree[next].id.as_str();
        tree.extend(
            sessions
                .iter()
                .filter(|s| s.parent_session_id.as_deref() == Some(parent)),
        );
        next += 1;
    }
    tree
}

/// Adds what `session` recorded of a pull request: a new entry, or one more
/// session on the entry of the same repo and number.
fn add(
    found: &mut Vec<WorkPullRequest>,
    session: &Session,
    repo_id: &str,
    pull: &PullRequest,
    listed: Option<&[WorkPullRequest]>,
) {
    let opened = LinkedSession {
        session_id: session.id.clone(),
        title: session.title.clone(),
        status: session.status,
        origin: LinkOrigin::Opened,
    };
    if let Some(known) = found
        .iter_mut()
        .find(|known| known.repo_id == repo_id && known.number == pull.number)
    {
        known.sessions.push(opened);
        return;
    }
    let seen = listed
        .unwrap_or_default()
        .iter()
        .find(|one| one.number == pull.number && one.url == pull.url);
    found.push(entry(repo_id, pull, seen, opened));
}

/// A recorded pull request as the card shows it. What the session recorded
/// wins, so the card agrees with the row; the list adds what only it knows.
pub(super) fn entry(
    repo_id: &str,
    pull: &PullRequest,
    seen: Option<&WorkPullRequest>,
    opened: LinkedSession,
) -> WorkPullRequest {
    WorkPullRequest {
        repo_id: repo_id.to_owned(),
        number: pull.number,
        title: pull.title.clone(),
        state: pull.state,
        author: seen.and_then(|one| one.author.clone()),
        updated_at: pull.updated_at,
        url: pull.url.clone(),
        branch: seen.and_then(|one| one.branch.clone()),
        base: seen.and_then(|one| one.base.clone()),
        checks: pull.checks,
        review: pull.review,
        sessions: vec![opened],
        repository: seen
            .and_then(|one| one.repository.clone())
            .or_else(|| calin_git::repository_of(&pull.url)),
        additions: seen.and_then(|one| one.additions),
        deletions: seen.and_then(|one| one.deletions),
    }
}

#[cfg(test)]
mod tests {
    use calin_proto::{CheckState, PullRequestState, ReviewState, SessionStatus};

    use super::*;

    fn session_named(id: &str) -> Session {
        Session {
            id: id.into(),
            title: id.into(),
            prompt: String::new(),
            status: SessionStatus::Queued,
            runner: "mock".into(),
            model: None,
            permission_mode: Default::default(),
            workflow: None,
            issue: None,
            automation_id: None,
            branch: None,
            attached_repos: Vec::new(),
            pull_requests: Vec::new(),
            linked_issues: Vec::new(),
            parent_session_id: None,
            root_session_id: id.into(),
            head_seq: 0,
            created_at: 0,
            updated_at: 0,
            budget: None,
            usage: None,
        }
    }

    fn pull(number: u32, url: &str) -> PullRequest {
        PullRequest {
            session_repo_id: "sr".into(),
            number,
            url: url.into(),
            title: format!("Recorded #{number}"),
            state: PullRequestState::Open,
            checks: CheckState::Failing,
            review: ReviewState::None,
            updated_at: 5,
        }
    }

    #[test]
    fn a_tree_is_its_root_then_each_generation() {
        let child = |id: &str, parent: &str| Session {
            parent_session_id: Some(parent.into()),
            ..session_named(id)
        };
        let sessions = [
            child("c2", "root"),
            session_named("other"),
            child("g1", "c1"),
            session_named("root"),
            child("c1", "root"),
        ];
        let ids = |root: &str| -> Vec<String> {
            tree_of(&sessions, root)
                .iter()
                .map(|s| s.id.clone())
                .collect()
        };
        assert_eq!(ids("root"), ["root", "c2", "c1", "g1"]);
        assert_eq!(ids("c1"), ["c1", "g1"]);
        assert!(ids("nobody").is_empty());
    }

    #[test]
    fn an_entry_keeps_the_recorded_state_and_adds_the_lines_of_the_list() {
        let url = "https://github.com/acme/api/pull/12";
        let seen = WorkPullRequest {
            state: PullRequestState::Merged,
            checks: CheckState::Passing,
            repository: Some("acme/api".into()),
            additions: Some(40),
            deletions: Some(7),
            author: Some("octocat".into()),
            ..entry("api", &pull(12, url), None, opened("root"))
        };
        let got = entry("api", &pull(12, url), Some(&seen), opened("root"));
        assert_eq!(
            (got.state, got.checks),
            (PullRequestState::Open, CheckState::Failing)
        );
        assert_eq!(got.title, "Recorded #12");
        assert_eq!((got.additions, got.deletions), (Some(40), Some(7)));
        assert_eq!(got.author.as_deref(), Some("octocat"));
        // Not read yet: the lines are unknown, `owner/repo` comes from the address.
        let bare = entry("api", &pull(12, url), None, opened("root"));
        assert_eq!(
            (bare.additions, bare.repository.as_deref()),
            (None, Some("acme/api"))
        );
    }

    #[test]
    fn one_pull_request_recorded_by_two_sessions_is_one_entry_naming_both() {
        let url = "https://github.com/acme/api/pull/12";
        let other = "https://github.com/acme/web/pull/12";
        let mut found = Vec::new();
        let (root, child) = (session_named("root"), session_named("child"));
        add(&mut found, &root, "api", &pull(12, url), None);
        add(&mut found, &child, "api", &pull(12, url), None);
        add(&mut found, &child, "web", &pull(12, other), None);
        // A listed pull request of the same number but another address is not this one.
        let stranger = WorkPullRequest {
            additions: Some(1),
            url: "https://github.com/fork/api/pull/3".into(),
            ..entry("api", &pull(3, url), None, opened("x"))
        };
        add(&mut found, &root, "api", &pull(3, url), Some(&[stranger]));
        let summary: Vec<_> = found
            .iter()
            .map(|one| {
                (
                    one.repo_id.as_str(),
                    one.number,
                    one.sessions.len(),
                    one.additions,
                )
            })
            .collect();
        assert_eq!(
            summary,
            [
                ("api", 12, 2, None),
                ("web", 12, 1, None),
                ("api", 3, 1, None)
            ]
        );
        assert_eq!(found[0].sessions[1].session_id, "child");
        assert_eq!(found[0].sessions[0].status, SessionStatus::Queued);
    }

    fn opened(session_id: &str) -> LinkedSession {
        LinkedSession {
            session_id: session_id.into(),
            title: String::new(),
            status: SessionStatus::Queued,
            origin: LinkOrigin::Opened,
        }
    }
}
