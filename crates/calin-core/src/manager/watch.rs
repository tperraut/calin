//! Live GitHub state outside shipping (GitHub work spec, section 4): what
//! the Work page and linked sessions read is kept in one board, refreshed per
//! repo on a slow interval by the manager's one watcher, backing off on
//! errors and on GitHub's rate limit. Off in dry run.

use std::collections::{HashMap, HashSet};
use std::sync::{Mutex, MutexGuard, PoisonError};
use std::time::{Duration, Instant};

use calin_proto::{CiRun, PullRequest, SessionStatus, WorkKind, WorkPullRequest};

use super::delivery::same;
use super::{Command, SessionManager};
use crate::clock::now_ms;
use crate::error::Result;
use crate::store::LinkFilter;

/// How long a repo the Work page asked about stays watched.
const VIEWED_FOR: Duration = Duration::from_secs(10 * 60);
/// The longest wait after failures.
const MAX_BACKOFF: Duration = Duration::from_secs(30 * 60);
/// How long nothing is asked once GitHub says its rate limit is reached.
const RATE_LIMIT_PAUSE: Duration = Duration::from_secs(15 * 60);

/// One list of a repo as GitHub last answered, and when.
#[derive(Clone)]
pub(crate) struct Fetched<T> {
    pub at: Instant,
    /// Unix milliseconds, for "updated … ago".
    pub at_ms: i64,
    pub items: T,
}

#[derive(Default)]
struct RepoState {
    /// Every state: an open-only list is cut from it.
    pulls: Option<Fetched<Vec<WorkPullRequest>>>,
    runs: Option<Fetched<Vec<CiRun>>>,
    failures: u32,
    retry_at: Option<Instant>,
}

#[derive(Default)]
struct Board {
    viewed: HashMap<String, Instant>,
    repos: HashMap<String, RepoState>,
    paused_until: Option<Instant>,
}

/// The board, shared by the Work page's reads and the watcher.
#[derive(Default)]
pub(crate) struct WorkBoard(Mutex<Board>);

/// What a list is.
#[derive(Clone, Copy, PartialEq, Eq)]
pub(crate) enum Listed {
    Pulls,
    Runs,
}

impl WorkBoard {
    fn board(&self) -> MutexGuard<'_, Board> {
        // Each critical section is one read or one change of the maps.
        self.0.lock().unwrap_or_else(PoisonError::into_inner)
    }

    /// The Work page asked about these repos: watch them for a while.
    pub(crate) fn viewed(&self, repo_ids: impl IntoIterator<Item = String>) {
        let until = Instant::now() + VIEWED_FOR;
        let mut board = self.board();
        for repo_id in repo_ids {
            board.viewed.insert(repo_id, until);
        }
    }

    /// The repos the Work page asked about lately.
    fn viewed_now(&self) -> HashSet<String> {
        let now = Instant::now();
        let mut board = self.board();
        board.viewed.retain(|_, until| *until > now);
        board.viewed.keys().cloned().collect()
    }

    /// The repo's pull requests when they are younger than `fresh`.
    pub(crate) fn pulls(
        &self,
        repo_id: &str,
        fresh: Duration,
    ) -> Option<Fetched<Vec<WorkPullRequest>>> {
        let board = self.board();
        let found = board.repos.get(repo_id)?.pulls.clone()?;
        (found.at.elapsed() < fresh).then_some(found)
    }

    pub(crate) fn runs(&self, repo_id: &str, fresh: Duration) -> Option<Fetched<Vec<CiRun>>> {
        let board = self.board();
        let found = board.repos.get(repo_id)?.runs.clone()?;
        (found.at.elapsed() < fresh).then_some(found)
    }

    pub(crate) fn store_pulls(&self, repo_id: &str, items: Vec<WorkPullRequest>) {
        let mut board = self.board();
        let state = board.repos.entry(repo_id.to_owned()).or_default();
        state.pulls = Some(fetched(items));
        state.failures = 0;
        state.retry_at = None;
    }

    pub(crate) fn store_runs(&self, repo_id: &str, items: Vec<CiRun>) {
        let mut board = self.board();
        let state = board.repos.entry(repo_id.to_owned()).or_default();
        state.runs = Some(fetched(items));
    }

    /// A read of the repo failed: the watcher waits longer each time, and
    /// pauses everything for a while when GitHub's rate limit was reached.
    pub(crate) fn failed(&self, repo_id: &str, interval: Duration, reason: &str) {
        let mut board = self.board();
        if is_rate_limit(reason) {
            board.paused_until = Some(Instant::now() + RATE_LIMIT_PAUSE);
        }
        let state = board.repos.entry(repo_id.to_owned()).or_default();
        state.failures = state.failures.saturating_add(1);
        state.retry_at = Some(Instant::now() + backoff(interval, state.failures));
    }

    /// Whether the watcher should ask about the repo now.
    fn due(&self, repo_id: &str, what: Listed, interval: Duration) -> bool {
        let board = self.board();
        let Some(state) = board.repos.get(repo_id) else {
            return true;
        };
        if state.retry_at.is_some_and(|at| at > Instant::now()) {
            return false;
        }
        let at = match what {
            Listed::Pulls => state.pulls.as_ref().map(|f| f.at),
            Listed::Runs => state.runs.as_ref().map(|f| f.at),
        };
        at.is_none_or(|at| at.elapsed() >= interval)
    }

    /// True while GitHub's rate limit keeps the watcher from asking.
    pub(crate) fn paused(&self) -> bool {
        self.board()
            .paused_until
            .is_some_and(|until| until > Instant::now())
    }
}

fn fetched<T>(items: T) -> Fetched<T> {
    Fetched {
        at: Instant::now(),
        at_ms: now_ms(),
        items,
    }
}

/// `interval` doubled with each failure in a row, at most [`MAX_BACKOFF`].
pub(crate) fn backoff(interval: Duration, failures: u32) -> Duration {
    let factor = 1u32 << failures.min(6);
    interval.saturating_mul(factor).min(MAX_BACKOFF)
}

/// What `gh` says when GitHub's primary or secondary rate limit is reached.
pub(crate) fn is_rate_limit(reason: &str) -> bool {
    let reason = reason.to_ascii_lowercase();
    reason.contains("rate limit") || reason.contains("abuse detection")
}

impl SessionManager {
    /// One round of the watcher: each repo with a pull request linked to a
    /// session still at work or in review, and each repo the Work page asked
    /// about lately, is read once if it is due; what changed in a pull
    /// request a session opened goes to that session. Shipping sessions are
    /// looked at by their own watch and skipped here.
    pub(crate) async fn watch_work(&self) {
        let Some(interval) = self.refresh_interval().await else {
            return;
        };
        if self.inner.board.paused() {
            return;
        }
        let viewed = self.inner.board.viewed_now();
        let linked = match self.linked_repos().await {
            Ok(linked) => linked,
            Err(err) => {
                tracing::warn!(%err, "could not read the links to watch");
                return;
            }
        };
        let mut repos: Vec<String> = linked.union(&viewed).cloned().collect();
        repos.sort();
        for repo_id in repos {
            if self.inner.board.paused() {
                return;
            }
            if self.inner.board.due(&repo_id, Listed::Pulls, interval) {
                self.watch_repo(&repo_id).await;
            }
            if viewed.contains(&repo_id) && self.inner.board.due(&repo_id, Listed::Runs, interval) {
                // Read errors are recorded on the board by the read itself.
                let _ = self.work_runs_fresh(&repo_id).await;
            }
        }
        // With the setting on, the project follows the pull requests (section 5).
        self.project_auto_move().await;
    }

    async fn watch_repo(&self, repo_id: &str) {
        match self.work_pull_requests_fresh(repo_id).await {
            Ok(pulls) => {
                if let Err(err) = self.observe(repo_id, &pulls).await {
                    tracing::warn!(repo = %repo_id, %err, "could not hand the pull requests to their sessions");
                }
            }
            Err(err) => {
                tracing::debug!(repo = %repo_id, %err, "could not read the repo's pull requests");
            }
        }
    }

    /// The repos of the pull requests linked to sessions that are not over.
    async fn linked_repos(&self) -> Result<HashSet<String>> {
        let filter = LinkFilter {
            kind: Some(WorkKind::PullRequest),
            ..LinkFilter::default()
        };
        let links = self.inner.store.links(filter).await?;
        let sessions = self.inner.store.sessions().await?;
        let live: HashSet<&str> = sessions
            .iter()
            .filter(|session| !is_over(session.status))
            .map(|session| session.id.as_str())
            .collect();
        Ok(links
            .into_iter()
            .filter(|link| live.contains(link.session_id.as_str()))
            .map(|link| link.repo_id)
            .collect())
    }

    /// Each pull request a session opened that GitHub now describes
    /// differently goes to that session, which records it.
    pub(crate) async fn observe(&self, repo_id: &str, pulls: &[WorkPullRequest]) -> Result<()> {
        let recorded = self.inner.store.recorded_pull_requests(repo_id).await?;
        let mut by_session: HashMap<String, Vec<PullRequest>> = HashMap::new();
        for one in recorded {
            let Some(now) = pulls.iter().find(|pull| {
                pull.number == one.pull_request.number && pull.url == one.pull_request.url
            }) else {
                continue;
            };
            let seen = PullRequest {
                session_repo_id: one.pull_request.session_repo_id.clone(),
                number: now.number,
                url: now.url.clone(),
                title: now.title.clone(),
                state: now.state,
                checks: now.checks,
                review: now.review,
                updated_at: now_ms(),
            };
            if !same(&one.pull_request, &seen) {
                by_session.entry(one.session_id).or_default().push(seen);
            }
        }
        let sessions = self.inner.store.sessions().await?;
        for (session_id, observed) in by_session {
            let status = sessions
                .iter()
                .find(|session| session.id == session_id)
                .map(|session| session.status);
            // Shipping has its own watch; an ended session records nothing more.
            if matches!(status, Some(SessionStatus::Shipping) | None) || status.is_some_and(is_over)
            {
                continue;
            }
            self.post(&session_id, Command::Observed { observed });
        }
        Ok(())
    }
}

fn is_over(status: SessionStatus) -> bool {
    matches!(
        status,
        SessionStatus::Done | SessionStatus::Failed | SessionStatus::Cancelled
    )
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_wait_doubles_with_each_failure_up_to_half_an_hour() {
        let minute = Duration::from_secs(60);
        assert_eq!(backoff(minute, 0), minute);
        assert_eq!(backoff(minute, 1), minute * 2);
        assert_eq!(backoff(minute, 3), minute * 8);
        assert_eq!(backoff(minute, 40), MAX_BACKOFF);
    }

    #[test]
    fn a_rate_limit_is_told_from_other_failures() {
        assert!(is_rate_limit(
            "HTTP 403: API rate limit exceeded for user ID 1."
        ));
        assert!(is_rate_limit("You have exceeded a secondary rate limit"));
        assert!(!is_rate_limit("HTTP 502: Bad Gateway"));
    }

    #[test]
    fn a_failed_repo_waits_and_a_rate_limit_pauses_everything() {
        let board = WorkBoard::default();
        let minute = Duration::from_secs(60);
        assert!(board.due("api", Listed::Pulls, minute));
        board.store_pulls("api", Vec::new());
        assert!(!board.due("api", Listed::Pulls, minute));
        assert!(board.due("api", Listed::Pulls, Duration::ZERO));
        assert!(board.pulls("api", minute).is_some());
        board.failed("web", minute, "HTTP 502");
        assert!(!board.due("web", Listed::Pulls, Duration::ZERO));
        assert!(!board.paused());
        board.failed("web", minute, "API rate limit exceeded");
        assert!(board.paused());
        board.viewed(["api".to_owned()]);
        assert_eq!(board.viewed_now(), HashSet::from(["api".to_owned()]));
    }
}
