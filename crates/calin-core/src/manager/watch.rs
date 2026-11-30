//! Live GitHub state outside shipping (GitHub work spec, section 4): what
//! the Work page and linked sessions read is kept in one board, refreshed per
//! repo on a slow interval by the manager's one watcher, backing off on
//! errors and on GitHub's rate limit. Off in dry run.

use std::collections::{HashMap, HashSet};
use std::sync::{Mutex, MutexGuard, PoisonError};
use std::time::{Duration, Instant};

use calin_git::PullRequestStates;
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
    /// The open pull requests only.
    open: Option<Fetched<Vec<WorkPullRequest>>>,
    /// Every state: an open-only list can be cut from it too.
    all: Option<Fetched<Vec<WorkPullRequest>>>,
    runs: Option<Fetched<Vec<CiRun>>>,
    failures: u32,
    retry_at: Option<Instant>,
}

#[derive(Default)]
struct Board {
    /// Until when each repo is watched, and which pull requests its page showed.
    viewed: HashMap<String, (Instant, PullRequestStates)>,
    repos: HashMap<String, RepoState>,
    paused_until: Option<Instant>,
}

/// The board, shared by the Work page's reads and the watcher.
#[derive(Default)]
pub(crate) struct WorkBoard(Mutex<Board>);

/// What a list is.
#[derive(Clone, Copy, PartialEq, Eq)]
pub(crate) enum Listed {
    Pulls(PullRequestStates),
    Runs,
}

impl WorkBoard {
    fn board(&self) -> MutexGuard<'_, Board> {
        // Each critical section is one read or one change of the maps.
        self.0.lock().unwrap_or_else(PoisonError::into_inner)
    }

    /// The Work page asked about these repos and showed `states` of their
    /// pull requests: watch them for a while. Every state, once asked,
    /// stays what is watched until the watch ends.
    pub(crate) fn viewed(
        &self,
        repo_ids: impl IntoIterator<Item = String>,
        states: PullRequestStates,
    ) {
        let now = Instant::now();
        let until = now + VIEWED_FOR;
        let mut board = self.board();
        for repo_id in repo_ids {
            let kept = board
                .viewed
                .get(&repo_id)
                .filter(|(was, _)| *was > now)
                .map(|(_, states)| *states);
            let states = match kept {
                Some(PullRequestStates::All) => PullRequestStates::All,
                _ => states,
            };
            board.viewed.insert(repo_id, (until, states));
        }
    }

    /// The repos the Work page asked about lately, with what it showed.
    fn viewed_now(&self) -> HashMap<String, PullRequestStates> {
        let now = Instant::now();
        let mut board = self.board();
        board.viewed.retain(|_, (until, _)| *until > now);
        board
            .viewed
            .iter()
            .map(|(repo_id, (_, states))| (repo_id.clone(), *states))
            .collect()
    }

    /// The repo's pull requests of `states` when a list younger than
    /// `fresh` holds them: for open ones, the open list, else the list of
    /// every state (the caller cuts it).
    pub(crate) fn pulls(
        &self,
        repo_id: &str,
        states: PullRequestStates,
        fresh: Duration,
    ) -> Option<Fetched<Vec<WorkPullRequest>>> {
        let board = self.board();
        let state = board.repos.get(repo_id)?;
        let young = |list: &Option<Fetched<Vec<WorkPullRequest>>>| {
            list.clone().filter(|found| found.at.elapsed() < fresh)
        };
        match states {
            PullRequestStates::All => young(&state.all),
            PullRequestStates::Open => young(&state.open).or_else(|| young(&state.all)),
        }
    }

    /// The repo's pull requests as last read, whatever their age: every
    /// state when that list was read (a merge shows), else the open ones.
    pub(crate) fn last_pulls(&self, repo_id: &str) -> Option<Fetched<Vec<WorkPullRequest>>> {
        self.pulls(repo_id, PullRequestStates::All, Duration::MAX)
            .or_else(|| self.pulls(repo_id, PullRequestStates::Open, Duration::MAX))
    }

    pub(crate) fn runs(&self, repo_id: &str, fresh: Duration) -> Option<Fetched<Vec<CiRun>>> {
        let board = self.board();
        let found = board.repos.get(repo_id)?.runs.clone()?;
        (found.at.elapsed() < fresh).then_some(found)
    }

    pub(crate) fn store_pulls(
        &self,
        repo_id: &str,
        states: PullRequestStates,
        items: Vec<WorkPullRequest>,
    ) {
        let mut board = self.board();
        let state = board.repos.entry(repo_id.to_owned()).or_default();
        let list = match states {
            PullRequestStates::Open => &mut state.open,
            PullRequestStates::All => &mut state.all,
        };
        *list = Some(fetched(items));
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
        let young = |list: &Option<Fetched<Vec<WorkPullRequest>>>| {
            list.as_ref().is_some_and(|f| f.at.elapsed() < interval)
        };
        match what {
            Listed::Pulls(PullRequestStates::All) => !young(&state.all),
            Listed::Pulls(PullRequestStates::Open) => !young(&state.open) && !young(&state.all),
            Listed::Runs => state
                .runs
                .as_ref()
                .is_none_or(|f| f.at.elapsed() >= interval),
        }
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
        for (repo_id, states) in watched(&linked, &viewed) {
            if self.inner.board.paused() {
                return;
            }
            if self
                .inner
                .board
                .due(&repo_id, Listed::Pulls(states), interval)
            {
                self.watch_repo(&repo_id, states).await;
            }
            if self.inner.board.due(&repo_id, Listed::Runs, interval) {
                // Read errors are recorded on the board by the read itself.
                let _ = self.work_runs_fresh(&repo_id).await;
            }
        }
        // With the setting on, the project follows the pull requests (section 5).
        self.project_auto_move().await;
    }

    async fn watch_repo(&self, repo_id: &str, states: PullRequestStates) {
        match self.work_pull_requests_fresh(repo_id, states).await {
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

/// Each repo to watch, in order, with the pull requests to read: every
/// state for a repo with linked sessions (a merge must be seen), else what
/// the Work page showed.
fn watched(
    linked: &HashSet<String>,
    viewed: &HashMap<String, PullRequestStates>,
) -> Vec<(String, PullRequestStates)> {
    let mut repos: Vec<(String, PullRequestStates)> = linked
        .iter()
        .map(|repo_id| (repo_id.clone(), PullRequestStates::All))
        .chain(
            viewed
                .iter()
                .filter(|(repo_id, _)| !linked.contains(*repo_id))
                .map(|(repo_id, states)| (repo_id.clone(), *states)),
        )
        .collect();
    repos.sort_by(|a, b| a.0.cmp(&b.0));
    repos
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
        let (open, all) = (PullRequestStates::Open, PullRequestStates::All);
        assert!(board.due("api", Listed::Pulls(open), minute));
        board.store_pulls("api", all, Vec::new());
        assert!(!board.due("api", Listed::Pulls(open), minute));
        assert!(board.due("api", Listed::Pulls(open), Duration::ZERO));
        assert!(board.pulls("api", open, minute).is_some());
        board.failed("web", minute, "HTTP 502");
        assert!(!board.due("web", Listed::Pulls(open), Duration::ZERO));
        assert!(!board.paused());
        board.failed("web", minute, "API rate limit exceeded");
        assert!(board.paused());
    }

    #[test]
    fn open_pull_requests_do_not_stand_for_every_state() {
        let board = WorkBoard::default();
        let minute = Duration::from_secs(60);
        let (open, all) = (PullRequestStates::Open, PullRequestStates::All);
        board.store_pulls("api", open, Vec::new());
        assert!(board.pulls("api", open, minute).is_some());
        assert!(board.pulls("api", all, minute).is_none());
        assert!(!board.due("api", Listed::Pulls(open), minute));
        assert!(board.due("api", Listed::Pulls(all), minute));
        // A list of every state serves both.
        board.store_pulls("web", all, Vec::new());
        assert!(board.pulls("web", open, minute).is_some());
        assert!(board.pulls("web", all, minute).is_some());
        assert!(board.due("api", Listed::Runs, minute));
        assert!(board.runs("api", minute).is_none());
        board.store_runs("api", Vec::new());
        assert!(!board.due("api", Listed::Runs, minute));
        assert!(board.runs("api", minute).is_some());
        assert!(board.runs("api", Duration::ZERO).is_none());
        assert!(board.runs("web", minute).is_none());
    }

    #[test]
    fn a_viewed_repo_keeps_every_state_once_shown_and_linked_ones_read_every_state() {
        let board = WorkBoard::default();
        let (open, all) = (PullRequestStates::Open, PullRequestStates::All);
        board.viewed(["api".to_owned(), "web".to_owned()], open);
        board.viewed(["web".to_owned()], all);
        board.viewed(["web".to_owned()], open);
        let viewed = board.viewed_now();
        assert_eq!(viewed["api"], open);
        assert_eq!(viewed["web"], all);
        let linked = HashSet::from(["api".to_owned(), "cli".to_owned()]);
        assert_eq!(
            watched(&linked, &viewed),
            [
                ("api".to_owned(), all),
                ("cli".to_owned(), all),
                ("web".to_owned(), all),
            ]
        );
        assert_eq!(
            watched(&HashSet::new(), &viewed),
            [("api".to_owned(), open), ("web".to_owned(), all)]
        );
    }
}
