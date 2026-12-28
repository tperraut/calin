//! A session's pull requests in full, for the card of its row (GitHub work
//! spec, section 4): what it and the sessions it dispatched opened or are
//! linked to, each once, with `owner/repo` and the lines from
//! what the watcher last read. Never asks GitHub: the row's card must open
//! at once.

use std::collections::HashMap;

use calin_proto::{
    CheckState, LinkOrigin, LinkedSession, PullRequest, PullRequestState, ReviewState, Session,
    WorkKind, WorkLink, WorkPullRequest,
};

use super::SessionManager;
use crate::error::Result;
use crate::store::LinkFilter;

/// What the watcher last listed of each repo's pull requests, read once per repo.
type Lists = HashMap<String, Vec<WorkPullRequest>>;

impl SessionManager {
    /// The pull requests of the session and of the sessions under it: the
    /// ones they opened, then the ones they are otherwise linked to, the
    /// session's own first. `NotFound` for an unknown session.
    pub async fn session_pull_requests(&self, session_id: &str) -> Result<Vec<WorkPullRequest>> {
        let root = self.get(session_id).await?.session;
        let tree: Vec<Session> = std::iter::once(root)
            .chain(self.descendants(session_id).await?)
            .collect();
        let mut found: Vec<WorkPullRequest> = Vec::new();
        let mut lists = Lists::new();
        for session in &tree {
            let detail = self.get(&session.id).await?;
            for pull in &detail.pull_requests {
                let Some(repo) = detail
                    .repos
                    .iter()
                    .find(|repo| repo.id == pull.session_repo_id)
                else {
                    continue;
                };
                let listed = self.listed(&mut lists, &repo.repo_id).await;
                add(&mut found, session, &repo.repo_id, pull, listed);
            }
        }
        for session in &tree {
            let filter = LinkFilter {
                kind: Some(WorkKind::PullRequest),
                ..LinkFilter::session(&session.id)
            };
            for link in self.links(filter).await? {
                // What Calin shipped is its record, above. A pull request the
                // agent opened itself has the link only.
                let recorded = found.iter().any(|known| {
                    known.repo_id == link.repo_id
                        && known.number == link.number
                        && known.sessions.iter().any(|one| {
                            one.session_id == session.id && one.origin == LinkOrigin::Opened
                        })
                });
                if !recorded {
                    let listed = self.listed(&mut lists, &link.repo_id).await;
                    add_linked(&mut found, session, &link, listed);
                }
            }
        }
        Ok(found)
    }

    /// The repo's pull requests as last listed, read once per call.
    async fn listed<'a>(&self, lists: &'a mut Lists, repo_id: &str) -> &'a [WorkPullRequest] {
        if !lists.contains_key(repo_id) {
            let listed = self.seen_pulls(repo_id).await;
            lists.insert(repo_id.to_owned(), listed);
        }
        lists.get(repo_id).map(Vec::as_slice).unwrap_or_default()
    }

    /// What is known of a repo's pull requests without asking GitHub: the
    /// watcher's last list, or the made-up ones in dry run; none otherwise.
    pub(crate) async fn seen_pulls(&self, repo_id: &str) -> Vec<WorkPullRequest> {
        if !self.inner.registry.dry_run() {
            return self.inner.board.seen_pulls(repo_id);
        }
        self.known_pulls(repo_id).await.unwrap_or_default()
    }

    /// [`Self::seen_pulls`], and `None` when nothing was listed since the
    /// server started: then an open pull request cannot be ruled out.
    pub(crate) async fn known_pulls(&self, repo_id: &str) -> Option<Vec<WorkPullRequest>> {
        if !self.inner.registry.dry_run() {
            return self.inner.board.last_pulls(repo_id);
        }
        let samples = match self.issue_repo(repo_id).await {
            Ok(repo) => self.sample_pulls(&repo).await,
            Err(err) => Err(err),
        };
        Some(samples.unwrap_or_else(|err| {
            tracing::debug!(repo = %repo_id, %err, "no made-up pull requests for the repo");
            Vec::new()
        }))
    }
}

/// `session` as an entry names it, with how it is linked.
fn by(session: &Session, origin: LinkOrigin) -> LinkedSession {
    LinkedSession {
        session_id: session.id.clone(),
        title: session.title.clone(),
        status: session.status,
        origin,
    }
}

/// One more session on the entry of the same repo and number, else a new entry.
fn add_to(
    found: &mut Vec<WorkPullRequest>,
    (repo_id, number): (&str, u32),
    session: LinkedSession,
    new: impl FnOnce(LinkedSession) -> WorkPullRequest,
) {
    match found
        .iter_mut()
        .find(|known| known.repo_id == repo_id && known.number == number)
    {
        Some(known) => known.sessions.push(session),
        None => found.push(new(session)),
    }
}

/// Adds what `session` recorded of a pull request it opened.
fn add(
    found: &mut Vec<WorkPullRequest>,
    session: &Session,
    repo_id: &str,
    pull: &PullRequest,
    listed: &[WorkPullRequest],
) {
    let seen = listed
        .iter()
        .find(|one| one.number == pull.number && one.url == pull.url);
    let opened = by(session, LinkOrigin::Opened);
    add_to(found, (repo_id, pull.number), opened, |opened| {
        entry(repo_id, pull, seen, opened)
    });
}

/// Adds a pull request `session` is linked to and did not open.
fn add_linked(
    found: &mut Vec<WorkPullRequest>,
    session: &Session,
    link: &WorkLink,
    listed: &[WorkPullRequest],
) {
    let seen = listed.iter().find(|one| one.number == link.number);
    let linked = by(session, link.origin);
    add_to(found, (&link.repo_id, link.number), linked, |linked| {
        linked_entry(link, seen, linked)
    });
}

/// A linked pull request as the card shows it: as last listed, else what
/// the link knows, `unread`: its state is not stored anywhere.
fn linked_entry(
    link: &WorkLink,
    seen: Option<&WorkPullRequest>,
    linked: LinkedSession,
) -> WorkPullRequest {
    if let Some(seen) = seen {
        return listed_entry(&link.repo_id, seen, linked);
    }
    WorkPullRequest {
        repo_id: link.repo_id.clone(),
        number: link.number,
        title: link.title.clone(),
        state: PullRequestState::Open,
        author: None,
        created_at: None,
        assignees: None,
        labels: None,
        updated_at: link.linked_at,
        url: link.url.clone(),
        branch: link.branch.clone(),
        base: None,
        head_sha: None,
        checks: CheckState::None,
        review: ReviewState::None,
        sessions: vec![linked],
        repository: calin_git::repository_of(&link.url),
        additions: None,
        deletions: None,
        issues: None,
        unread: Some(true),
    }
}

fn listed_entry(repo_id: &str, seen: &WorkPullRequest, session: LinkedSession) -> WorkPullRequest {
    WorkPullRequest {
        repo_id: repo_id.to_owned(),
        sessions: vec![session],
        repository: seen
            .repository
            .clone()
            .or_else(|| calin_git::repository_of(&seen.url)),
        ..seen.clone()
    }
}

pub(super) fn refreshed(pull: &PullRequest, seen: &WorkPullRequest) -> PullRequest {
    PullRequest {
        session_repo_id: pull.session_repo_id.clone(),
        number: pull.number,
        url: pull.url.clone(),
        title: seen.title.clone(),
        state: seen.state,
        checks: seen.checks,
        review: seen.review,
        updated_at: seen.updated_at,
    }
}

pub(super) fn entry(
    repo_id: &str,
    pull: &PullRequest,
    seen: Option<&WorkPullRequest>,
    opened: LinkedSession,
) -> WorkPullRequest {
    if let Some(now) = seen.filter(|now| super::watch::supersedes(now, pull.state, pull.updated_at))
    {
        return listed_entry(repo_id, now, opened);
    }
    WorkPullRequest {
        repo_id: repo_id.to_owned(),
        number: pull.number,
        title: pull.title.clone(),
        state: pull.state,
        author: seen.and_then(|one| one.author.clone()),
        created_at: seen.and_then(|one| one.created_at),
        assignees: seen.and_then(|one| one.assignees.clone()),
        labels: seen.and_then(|one| one.labels.clone()),
        updated_at: pull.updated_at,
        url: pull.url.clone(),
        branch: seen.and_then(|one| one.branch.clone()),
        base: seen.and_then(|one| one.base.clone()),
        head_sha: seen.and_then(|one| one.head_sha.clone()),
        checks: pull.checks,
        review: pull.review,
        sessions: vec![opened],
        repository: seen
            .and_then(|one| one.repository.clone())
            .or_else(|| calin_git::repository_of(&pull.url)),
        additions: seen.and_then(|one| one.additions),
        deletions: seen.and_then(|one| one.deletions),
        issues: seen.and_then(|one| one.issues.clone()),
        unread: None,
    }
}

#[cfg(test)]
mod tests {
    use calin_proto::SessionStatus;

    use super::*;

    fn session_named(id: &str) -> Session {
        Session {
            id: id.into(),
            title: id.into(),
            prompt: String::new(),
            status: SessionStatus::Queued,
            runner: "mock".into(),
            model: None,
            selected_model: None,
            permission_mode: Default::default(),
            workflow: None,
            issue: None,
            automation_id: None,
            branch: None,
            attached_repos: Vec::new(),
            pull_requests: Vec::new(),
            linked_issues: Vec::new(),
            linked_pull_requests: Vec::new(),
            parent_session_id: None,
            root_session_id: id.into(),
            head_seq: 0,
            created_at: 0,
            updated_at: 0,
            usage: None,
            archived: false,
            pinned: false,
            effort: None,
            auto_resume: None,
            advisor: None,
            role: None,
            attention: None,
            active_time: None,
            imported: None,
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
    fn an_entry_uses_a_newer_github_observation_for_a_recorded_pull() {
        let url = "https://github.com/acme/api/pull/12";
        let seen = WorkPullRequest {
            state: PullRequestState::Merged,
            checks: CheckState::Passing,
            updated_at: 6,
            repository: Some("acme/api".into()),
            additions: Some(40),
            deletions: Some(7),
            author: Some("octocat".into()),
            ..entry("api", &pull(12, url), None, opened("root"))
        };
        let got = entry("api", &pull(12, url), Some(&seen), opened("root"));
        assert_eq!(
            (got.state, got.checks),
            (PullRequestState::Merged, CheckState::Passing)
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
    fn a_recorded_merge_survives_a_late_open_observation() {
        let url = "https://github.com/acme/api/pull/12";
        let mut recorded = pull(12, url);
        let mut stale = entry("api", &recorded, None, opened("root"));
        stale.updated_at += 1;
        recorded.state = PullRequestState::Merged;
        let got = entry("api", &recorded, Some(&stale), opened("root"));
        assert_eq!(got.state, PullRequestState::Merged);
    }

    #[test]
    fn one_pull_request_recorded_by_two_sessions_is_one_entry_naming_both() {
        let url = "https://github.com/acme/api/pull/12";
        let other = "https://github.com/acme/web/pull/12";
        let mut found = Vec::new();
        let (root, child) = (session_named("root"), session_named("child"));
        add(&mut found, &root, "api", &pull(12, url), &[]);
        add(&mut found, &child, "api", &pull(12, url), &[]);
        add(&mut found, &child, "web", &pull(12, other), &[]);
        // A listed pull request of the same number but another address is not this one.
        let stranger = WorkPullRequest {
            additions: Some(1),
            url: "https://github.com/fork/api/pull/3".into(),
            ..entry("api", &pull(3, url), None, opened("x"))
        };
        add(&mut found, &root, "api", &pull(3, url), &[stranger]);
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

    fn link(number: u32, origin: LinkOrigin) -> WorkLink {
        WorkLink {
            session_id: "root".into(),
            repo_id: "api".into(),
            kind: WorkKind::PullRequest,
            number,
            url: format!("https://github.com/acme/api/pull/{number}"),
            title: format!("Linked #{number}"),
            origin,
            branch: None,
            linked_at: 7,
        }
    }

    #[test]
    fn a_linked_pull_request_is_as_last_listed_and_names_how_it_is_linked() {
        let listed = WorkPullRequest {
            state: PullRequestState::Merged,
            title: "As listed".into(),
            additions: Some(3),
            sessions: vec![opened("someone else")],
            ..entry(
                "api",
                &pull(5, "https://github.com/acme/api/pull/5"),
                None,
                opened("x"),
            )
        };
        let mut found = Vec::new();
        let root = session_named("root");
        add_linked(&mut found, &root, &link(5, LinkOrigin::User), &[listed]);
        let got = &found[0];
        assert_eq!(
            (got.state, got.title.as_str(), got.additions, got.unread),
            (PullRequestState::Merged, "As listed", Some(3), None)
        );
        // Only this tree's sessions, with how each is linked.
        let sessions: Vec<_> = got
            .sessions
            .iter()
            .map(|one| (one.session_id.as_str(), one.origin))
            .collect();
        assert_eq!(sessions, [("root", LinkOrigin::User)]);
        assert_eq!(got.repository.as_deref(), Some("acme/api"));
    }

    #[test]
    fn a_linked_pull_request_no_list_has_shown_is_unread_with_the_links_words() {
        let mut found = Vec::new();
        let root = session_named("root");
        add_linked(&mut found, &root, &link(8, LinkOrigin::Branch), &[]);
        let got = &found[0];
        assert_eq!(got.unread, Some(true));
        assert_eq!((got.title.as_str(), got.number), ("Linked #8", 8));
        assert_eq!(
            (got.checks, got.review, got.additions),
            (CheckState::None, ReviewState::None, None)
        );
        assert_eq!(got.repository.as_deref(), Some("acme/api"));
    }

    #[test]
    fn a_pull_request_one_session_opened_and_another_linked_is_one_entry() {
        let url = "https://github.com/acme/api/pull/12";
        let mut found = Vec::new();
        let (root, child) = (session_named("root"), session_named("child"));
        add(&mut found, &child, "api", &pull(12, url), &[]);
        add_linked(&mut found, &root, &link(12, LinkOrigin::User), &[]);
        assert_eq!(found.len(), 1);
        // The record of the session that opened it wins: it is not unread.
        assert_eq!(
            (found[0].title.as_str(), found[0].unread),
            ("Recorded #12", None)
        );
        let origins: Vec<_> = found[0].sessions.iter().map(|one| one.origin).collect();
        assert_eq!(origins, [LinkOrigin::Opened, LinkOrigin::User]);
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
