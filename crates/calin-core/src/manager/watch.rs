//! Live GitHub state outside shipping (GitHub work spec, section 4): what
//! the Work page and linked sessions read is kept in one board, refreshed per
//! repo on a slow interval by the manager's one watcher, backing off on
//! errors and on GitHub's rate limit. Off in dry run.

use std::collections::{HashMap, HashSet};
use std::sync::{Mutex, MutexGuard, PoisonError};
use std::time::{Duration, Instant};

use calin_git::{ProjectFields, ProjectRef, PullRequestStates, RateWindow};
use calin_proto::{
    CiRun, GithubLimit, Issue, IssueState, PullRequest, Session, SessionStatus, WorkKind,
    WorkPullRequest,
};

use super::delivery::same;
use super::{Command, SessionManager};
use crate::clock::now_ms;
use crate::error::Result;
use crate::store::LinkFilter;

/// How long a repo the Work page asked about stays watched.
const VIEWED_FOR: Duration = Duration::from_secs(10 * 60);
/// The longest wait after failures.
const MAX_BACKOFF: Duration = Duration::from_secs(30 * 60);
/// How long nothing is asked once GitHub says its rate limit is reached and the window's end is
/// not known (`gh api rate_limit` could not say, or the limit is a secondary one).
const RATE_LIMIT_PAUSE: Duration = Duration::from_secs(15 * 60);
/// Added to the window's reset time: the clocks of GitHub and of this machine differ a little.
const RESET_MARGIN: Duration = Duration::from_secs(5);
/// What the Work page's reads are kept for at least, whatever the settings say (GitHub work spec,
/// section 4): the app asks every 30 s, and the page must cost GitHub nothing between two reads.
pub(crate) const WORK_KEEP_FLOOR: Duration = Duration::from_secs(2 * 60);
/// How often the budget is looked at (`gh api rate_limit` is free, but it is a process).
const BUDGET_EVERY: Duration = Duration::from_secs(60);
/// The share of the window's requests kept in reserve: with fewer left, what was read is kept
/// until the window resets instead of being read again.
const BUDGET_RESERVE_PERCENT: u32 = 10;

/// GitHub's hourly budget, when it keeps Calin from asking, and what is known of it.
#[derive(Clone, Copy)]
struct Limit {
    until: Instant,
    resumes_at_ms: i64,
    remaining: Option<u32>,
    limit: Option<u32>,
    /// Whether the window was read for it: once, then the fixed pause stands or is replaced.
    known: bool,
}

impl Limit {
    fn until_in(wait: Duration) -> Self {
        let millis = i64::try_from(wait.as_millis()).unwrap_or(i64::MAX);
        Self {
            until: Instant::now() + wait,
            resumes_at_ms: now_ms().saturating_add(millis),
            remaining: None,
            limit: None,
            known: false,
        }
    }

    /// Resumes when `window` resets, when it is the one that ran out.
    fn from_window(window: RateWindow) -> Self {
        let wait = u64::try_from(window.resets_at_ms.saturating_sub(now_ms())).unwrap_or(0);
        Self {
            remaining: Some(window.remaining),
            limit: Some(window.limit),
            known: true,
            ..Self::until_in(Duration::from_millis(wait) + RESET_MARGIN)
        }
    }

    fn left(&self) -> Option<Duration> {
        self.until.checked_duration_since(Instant::now())
    }

    fn wire(&self, reached: bool) -> GithubLimit {
        GithubLimit {
            reached,
            resumes_at: self.resumes_at_ms,
            remaining: self.remaining,
            limit: self.limit,
        }
    }
}

/// An issue list as GitHub said it, with the project fields asked with it. The fields are what
/// reading them said: a failure to read them is kept, so that it is not asked again at once.
#[derive(Clone)]
pub(crate) struct IssueRead {
    /// The project the fields are of: another project is another read.
    pub project: Option<ProjectRef>,
    pub issues: Vec<Issue>,
    /// `None` when no fields were asked for.
    pub fields:
        Option<std::result::Result<HashMap<u32, ProjectFields>, calin_proto::ProjectProblem>>,
}

/// Which list of issues of a repo: closed or open, the viewer's or everyone's.
type IssueKey = (String, bool, bool);

fn issue_key(repo_id: &str, state: IssueState, mine: bool) -> IssueKey {
    (repo_id.to_owned(), state == IssueState::Closed, mine)
}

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
    issues: HashMap<IssueKey, Fetched<IssueRead>>,
    /// Set while GitHub said its limit is reached: nothing is asked until then.
    limit: Option<Limit>,
    /// Set while the budget is low: what was read is kept until the window resets.
    stretch: Option<Limit>,
    budget_checked: Option<Instant>,
    /// How many reads of GitHub the Work page's lists made: what a batch cost.
    live_reads: u64,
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
    /// `fresh` holds them: for open ones, the open list brought up to date
    /// with a newer list of every state, else that list (the caller cuts it).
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
            PullRequestStates::Open => match (young(&state.open), young(&state.all)) {
                (Some(open), Some(all)) if all.at >= open.at => Some(Fetched {
                    items: brought_up_to_date(open.items, all.items),
                    ..open
                }),
                (open, all) => open.or(all),
            },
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

    /// Keeps a read list. True when it differs from the list of the same
    /// states kept before, or there was none.
    pub(crate) fn store_pulls(
        &self,
        repo_id: &str,
        states: PullRequestStates,
        mut items: Vec<WorkPullRequest>,
    ) -> bool {
        // `gh` knows no catalog id: a reader of the list (a task's card) needs it.
        for pull in &mut items {
            pull.repo_id = repo_id.to_owned();
        }
        let mut board = self.board();
        let state = board.repos.entry(repo_id.to_owned()).or_default();
        let list = match states {
            PullRequestStates::Open => &mut state.open,
            PullRequestStates::All => &mut state.all,
        };
        let changed = list
            .as_ref()
            .is_none_or(|before| !same_pulls(&before.items, &items));
        *list = Some(fetched(items));
        state.failures = 0;
        state.retry_at = None;
        changed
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
        note_rate_limit(&mut board, reason);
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

    /// True while GitHub's rate limit keeps every read from asking.
    pub(crate) fn paused(&self) -> bool {
        self.limit().is_some()
    }

    /// A read that is not of one repo failed (a search over every repo): only the rate limit
    /// of what it said is recorded.
    pub(crate) fn failed_everywhere(&self, reason: &str) {
        note_rate_limit(&mut self.board(), reason);
    }

    /// The limit GitHub said is reached, until it resumes. An ended one is forgotten.
    fn limit(&self) -> Option<Limit> {
        let mut board = self.board();
        if board.limit.is_some_and(|limit| limit.left().is_none()) {
            board.limit = None;
        }
        board.limit
    }

    /// The limit to show with a list: the reached one, else the stretched budget.
    pub(crate) fn limit_shown(&self) -> Option<GithubLimit> {
        if let Some(limit) = self.limit() {
            return Some(limit.wire(true));
        }
        let mut board = self.board();
        if board.stretch.is_some_and(|limit| limit.left().is_none()) {
            board.stretch = None;
        }
        board.stretch.map(|limit| limit.wire(false))
    }

    /// True once per limit that was just reached: its window is then read, to learn when it
    /// resumes. Until that read says so, the fixed pause stands.
    pub(crate) fn limit_to_learn(&self) -> bool {
        let mut board = self.board();
        match board.limit.as_mut() {
            Some(limit) if !limit.known => {
                limit.known = true;
                true
            }
            _ => false,
        }
    }

    /// What reading the window said of the limit that was reached: when it ran out, the pause
    /// lasts until it resets. A window with requests left says the limit was a secondary one:
    /// the fixed pause stands.
    pub(crate) fn learn_limit(&self, window: RateWindow) {
        let mut board = self.board();
        if let Some(limit) = board.limit.as_mut() {
            *limit = if window.remaining == 0 {
                Limit::from_window(window)
            } else {
                Limit {
                    remaining: Some(window.remaining),
                    limit: Some(window.limit),
                    known: true,
                    ..*limit
                }
            };
        }
    }

    /// True when the budget is due to be looked at: at most once a minute, whoever asks.
    pub(crate) fn budget_due(&self) -> bool {
        let mut board = self.board();
        let due = board
            .budget_checked
            .is_none_or(|at| at.elapsed() >= BUDGET_EVERY);
        if due {
            board.budget_checked = Some(Instant::now());
        }
        due
    }

    /// What the budget says: with fewer requests left than the reserve, what was read is kept
    /// until the window resets; with more, reads go on as the settings say.
    pub(crate) fn watch_budget(&self, window: RateWindow) {
        let low = window.limit > 0
            && u64::from(window.remaining) * 100
                < u64::from(window.limit) * u64::from(BUDGET_RESERVE_PERCENT);
        self.board().stretch = low.then(|| Limit::from_window(window));
    }

    /// How much longer what was read is kept because the budget is low; zero when it is not.
    pub(crate) fn stretched_for(&self) -> Duration {
        self.board()
            .stretch
            .and_then(|limit| limit.left())
            .unwrap_or_default()
    }

    /// A read of GitHub is made for a list.
    pub(crate) fn read_made(&self) {
        let mut board = self.board();
        board.live_reads = board.live_reads.saturating_add(1);
    }

    /// How many reads of GitHub the lists made so far.
    pub(crate) fn reads_made(&self) -> u64 {
        self.board().live_reads
    }

    /// The repo's issues of `state` (the viewer's own with `mine`) while a read younger than
    /// `fresh` holds them, and is of `project`.
    pub(crate) fn issues(
        &self,
        repo_id: &str,
        state: IssueState,
        mine: bool,
        project: Option<&ProjectRef>,
        fresh: Duration,
    ) -> Option<Fetched<IssueRead>> {
        let board = self.board();
        let found = board.issues.get(&issue_key(repo_id, state, mine))?;
        (found.at.elapsed() < fresh && found.items.project.as_ref() == project)
            .then(|| found.clone())
    }

    pub(crate) fn store_issues(
        &self,
        repo_id: &str,
        state: IssueState,
        mine: bool,
        read: IssueRead,
    ) {
        self.board()
            .issues
            .insert(issue_key(repo_id, state, mine), fetched(read));
    }
}

/// Starts the pause when `reason` says GitHub's rate limit is reached; a limit already known
/// keeps what was learned of it.
/// The open list with what a newer list of every state says: each pull request both hold as
/// that list has it, then the open ones only it holds. The list of every state is cut at the
/// newest, so an open pull request it lacks stays.
fn brought_up_to_date(
    open: Vec<WorkPullRequest>,
    all: Vec<WorkPullRequest>,
) -> Vec<WorkPullRequest> {
    let known: HashSet<u32> = open.iter().map(|pull| pull.number).collect();
    let mut newer: HashMap<u32, WorkPullRequest> =
        all.into_iter().map(|pull| (pull.number, pull)).collect();
    let mut items: Vec<WorkPullRequest> = open
        .into_iter()
        .map(|pull| newer.remove(&pull.number).unwrap_or(pull))
        .collect();
    let mut added: Vec<WorkPullRequest> = newer
        .into_values()
        .filter(|pull| pull.state.is_open() && !known.contains(&pull.number))
        .collect();
    added.sort_by_key(|pull| pull.number);
    items.extend(added);
    items
}

/// True when two lists read the same to a reader: not when each was read.
fn same_pulls(a: &[WorkPullRequest], b: &[WorkPullRequest]) -> bool {
    let key = |pull: &WorkPullRequest| (pull.number, pull.state, pull.checks, pull.review);
    a.len() == b.len()
        && a.iter()
            .zip(b)
            .all(|(a, b)| key(a) == key(b) && a.title == b.title)
}

fn note_rate_limit(board: &mut Board, reason: &str) {
    if is_rate_limit(reason) && board.limit.is_none_or(|limit| limit.left().is_none()) {
        board.limit = Some(Limit::until_in(RATE_LIMIT_PAUSE));
    }
}

#[cfg(test)]
impl WorkBoard {
    /// Lets `by` pass for everything on the board: what was read is older, a limit and a
    /// stretch have less left, the budget was looked at longer ago.
    pub(crate) fn age(&self, by: Duration) {
        let earlier = |at: Instant| at.checked_sub(by).unwrap_or(at);
        let mut board = self.board();
        let board = &mut *board;
        for state in board.repos.values_mut() {
            for list in [&mut state.open, &mut state.all].into_iter().flatten() {
                list.at = earlier(list.at);
            }
            if let Some(runs) = state.runs.as_mut() {
                runs.at = earlier(runs.at);
            }
        }
        for list in board.issues.values_mut() {
            list.at = earlier(list.at);
        }
        for limit in [&mut board.limit, &mut board.stretch].into_iter().flatten() {
            limit.until = earlier(limit.until);
        }
        board.budget_checked = board.budget_checked.map(earlier);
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
        // A low budget stretches the wait too: the watcher is the biggest spender.
        let interval = interval.max(self.inner.board.stretched_for());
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

    /// Reads the repo's pull requests again and hands them to their sessions: after a round of
    /// the watcher, and at once after an action of Calin's changed one. A failure is logged.
    pub(super) async fn watch_repo(&self, repo_id: &str, states: PullRequestStates) {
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

    /// The repos of the pull requests linked to sessions that are not over, and of those a
    /// session that is over and not archived still waits on: recorded in open or draft state or
    /// linked, and open in the last list read or not read since the server started.
    pub(super) async fn linked_repos(&self) -> Result<HashSet<String>> {
        let filter = LinkFilter {
            kind: Some(WorkKind::PullRequest),
            ..LinkFilter::default()
        };
        let links = self.inner.store.links(filter).await?;
        let sessions = self.inner.store.sessions().await?;
        let by_id: HashMap<&str, &Session> = sessions
            .iter()
            .map(|session| (session.id.as_str(), session))
            .collect();
        let mut repos: HashSet<String> = sessions
            .iter()
            .filter(|session| is_over(session.status) && !session.archived)
            .flat_map(|session| &session.pull_requests)
            .filter(|brief| brief.state.is_open())
            .filter_map(|brief| Some((brief.repo_id.clone()?, brief.number)))
            .filter(|(repo_id, number)| self.may_be_open(repo_id, *number))
            .map(|(repo_id, _)| repo_id)
            .collect();
        repos.extend(links.into_iter().filter_map(|link| {
            let session = by_id.get(link.session_id.as_str())?;
            // What the session recorded wins over what was read, as on its card.
            let recorded = session.pull_requests.iter().any(|brief| {
                brief.repo_id.as_deref() == Some(link.repo_id.as_str())
                    && brief.number == link.number
            });
            let waits = if !is_over(session.status) {
                true
            } else {
                !session.archived && !recorded && self.may_be_open(&link.repo_id, link.number)
            };
            waits.then_some(link.repo_id)
        }));
        Ok(repos)
    }

    /// False once the watcher read the pull request and found it merged or closed, or no longer
    /// listed (older than what a read returns).
    fn may_be_open(&self, repo_id: &str, number: u32) -> bool {
        match self.inner.board.last_pulls(repo_id) {
            None => true,
            Some(read) => read
                .items
                .iter()
                .any(|pull| pull.number == number && pull.state.is_open()),
        }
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
            // Shipping has its own watch. A session that is over records the state of its
            // pull requests and nothing else: its status stays.
            if matches!(status, Some(SessionStatus::Shipping) | None) {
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

    // As `gh` lists them: GitHub knows nothing of the catalog's ids.
    fn listed(number: u32, state: calin_proto::PullRequestState) -> WorkPullRequest {
        WorkPullRequest {
            repo_id: String::new(),
            number,
            title: format!("#{number}"),
            state,
            author: None,
            created_at: None,
            assignees: None,
            labels: None,
            updated_at: 0,
            url: format!("https://github.com/acme/api/pull/{number}"),
            branch: None,
            base: None,
            head_sha: None,
            checks: calin_proto::CheckState::None,
            review: calin_proto::ReviewState::None,
            sessions: Vec::new(),
            repository: Some("acme/api".into()),
            additions: None,
            deletions: None,
            issues: None,
            unread: None,
        }
    }

    #[test]
    fn a_newer_list_of_every_state_answers_for_the_open_ones() {
        use calin_proto::PullRequestState::{Merged, Open};
        let board = WorkBoard::default();
        let open = vec![listed(5, Open), listed(7, Open)];
        board.store_pulls("api", PullRequestStates::Open, open);
        // The list of every state is cut at the newest: #7 is too old for it, #8 is new.
        let all = vec![listed(5, Merged), listed(8, Open), listed(9, Merged)];
        board.store_pulls("api", PullRequestStates::All, all);
        let young = Duration::from_secs(60);
        let read = board
            .pulls("api", PullRequestStates::Open, young)
            .expect("a young list");
        let states: Vec<_> = read
            .items
            .iter()
            .map(|one| (one.number, one.state))
            .collect();
        assert_eq!(states, [(5, Merged), (7, Open), (8, Open)]);

        board.store_pulls("api", PullRequestStates::Open, vec![listed(6, Open)]);
        let read = board
            .pulls("api", PullRequestStates::Open, young)
            .expect("a young list");
        assert_eq!(read.items[0].number, 6);
    }

    #[test]
    fn a_stored_list_names_its_repo_on_each_pull_request() {
        use calin_proto::PullRequestState::Merged;
        let board = WorkBoard::default();
        let both = vec![listed(5, Merged), listed(6, Merged)];
        board.store_pulls("api", PullRequestStates::All, both);
        let last = board.last_pulls("api").expect("the list just stored");
        let repos: Vec<_> = last
            .items
            .iter()
            .map(|pull| pull.repo_id.as_str())
            .collect();
        assert_eq!(repos, ["api", "api"]);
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

    fn window(remaining: u32, resets_in: Duration) -> RateWindow {
        let millis = i64::try_from(resets_in.as_millis()).unwrap();
        RateWindow {
            limit: 5000,
            remaining,
            resets_at_ms: now_ms() + millis,
        }
    }

    #[test]
    fn a_limit_is_learned_once_and_lasts_until_the_window_resets() {
        let board = WorkBoard::default();
        let minute = Duration::from_secs(60);
        assert!(board.limit_shown().is_none() && !board.limit_to_learn());
        board.failed("api", minute, "API rate limit already exceeded");
        assert!(board.paused());
        assert!(board.limit_to_learn(), "the window is read for it");
        assert!(!board.limit_to_learn(), "once");
        board.learn_limit(window(0, Duration::from_secs(100)));
        let shown = board.limit_shown().unwrap();
        assert!(shown.reached);
        assert_eq!((shown.remaining, shown.limit), (Some(0), Some(5000)));
        assert!(board.paused());
        // Another failure of the same limit does not restart the pause.
        board.failed("web", minute, "API rate limit already exceeded");
        board.age(Duration::from_secs(120));
        assert!(!board.paused(), "over after the reset and its margin");
        assert!(board.limit_shown().is_none());
        // A new one starts again.
        board.failed("web", minute, "rate limit");
        assert!(board.paused());
    }

    #[test]
    fn a_window_with_requests_left_leaves_the_fixed_pause_in_place() {
        let board = WorkBoard::default();
        board.failed_everywhere("You have exceeded a secondary rate limit");
        assert!(board.limit_to_learn());
        board.learn_limit(window(4000, Duration::from_secs(10)));
        let shown = board.limit_shown().unwrap();
        assert_eq!(shown.remaining, Some(4000));
        board.age(Duration::from_secs(14 * 60));
        assert!(board.paused(), "the reset is no end of a secondary limit");
        board.age(Duration::from_secs(2 * 60));
        assert!(!board.paused());
    }

    #[test]
    fn a_failure_that_is_no_limit_pauses_nothing() {
        let board = WorkBoard::default();
        board.failed_everywhere("HTTP 502: Bad Gateway");
        assert!(!board.paused());
    }

    #[test]
    fn a_budget_under_the_reserve_keeps_reads_until_the_window_resets() {
        let board = WorkBoard::default();
        assert_eq!(board.stretched_for(), Duration::ZERO);
        // A tenth of 5,000 is the reserve: at it, nothing is kept back; under it, it is.
        board.watch_budget(window(500, Duration::from_secs(600)));
        assert_eq!(board.stretched_for(), Duration::ZERO);
        board.watch_budget(window(499, Duration::from_secs(600)));
        let kept = board.stretched_for();
        assert!(kept > Duration::from_secs(590) && kept < Duration::from_secs(620));
        let shown = board.limit_shown().unwrap();
        assert!(!shown.reached);
        assert_eq!(shown.remaining, Some(499));
        // A later look at a refilled budget ends it.
        board.watch_budget(window(4000, Duration::from_secs(600)));
        assert_eq!(board.stretched_for(), Duration::ZERO);
        assert!(board.limit_shown().is_none());
    }

    #[test]
    fn the_budget_is_due_once_a_minute() {
        let board = WorkBoard::default();
        assert!(board.budget_due());
        assert!(!board.budget_due());
        board.age(Duration::from_secs(59));
        assert!(!board.budget_due());
        board.age(Duration::from_secs(2));
        assert!(board.budget_due());
    }

    #[test]
    fn issues_are_kept_per_list_and_project() {
        let board = WorkBoard::default();
        let minute = Duration::from_secs(60);
        let read = |project: Option<ProjectRef>| IssueRead {
            project,
            issues: Vec::new(),
            fields: None,
        };
        let project = ProjectRef {
            owner: "acme".to_owned(),
            number: 3,
        };
        board.store_issues("api", IssueState::Open, false, read(None));
        assert!(
            board
                .issues("api", IssueState::Open, false, None, minute)
                .is_some()
        );
        assert!(
            board
                .issues("api", IssueState::Open, true, None, minute)
                .is_none()
        );
        assert!(
            board
                .issues("api", IssueState::Closed, false, None, minute)
                .is_none()
        );
        assert!(
            board
                .issues("web", IssueState::Open, false, None, minute)
                .is_none()
        );
        // A project that was set since is another read.
        assert!(
            board
                .issues("api", IssueState::Open, false, Some(&project), minute)
                .is_none()
        );
        assert!(
            board
                .issues("api", IssueState::Open, false, None, Duration::ZERO)
                .is_none()
        );
        assert!(
            board
                .issues("api", IssueState::Open, false, None, Duration::MAX)
                .is_some()
        );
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
