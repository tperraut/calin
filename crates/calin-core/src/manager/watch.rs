//! Live GitHub state outside shipping (GitHub work spec, section 4): what
//! the Work page and linked sessions read is kept in one board, refreshed per
//! repo on a slow interval by the manager's one watcher, backing off on
//! errors and on GitHub's rate limit. Off in dry run.

use std::collections::{BTreeMap, BTreeSet, HashMap, HashSet};
use std::sync::{Arc, Mutex, MutexGuard, PoisonError};
use std::time::{Duration, Instant};

use calin_git::{ProjectFields, ProjectRef, PullRequestStates, RateWindow};
use calin_proto::{
    CiRun, GithubLimit, Issue, IssueState, PullRequest, PullRequestState, SessionStatus, WorkKind,
    WorkPullRequest,
};

use super::delivery::same;
use super::{Command, SessionManager};
use crate::clock::now_ms;
use crate::error::Result;
use crate::store::{LinkFilter, RecordedPullRequest};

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
    pull_read: Arc<tokio::sync::Mutex<()>>,
    /// The open pull requests only.
    open: Option<Fetched<Vec<u32>>>,
    /// Every state: an open-only list can be cut from it too.
    all: Option<Fetched<Vec<u32>>>,
    latest: BTreeMap<u32, WorkPullRequest>,
    checked: HashMap<u32, Instant>,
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
    pub(super) async fn lock_pull_list(&self, repo_id: &str) -> tokio::sync::OwnedMutexGuard<()> {
        let lock = self
            .board()
            .repos
            .entry(repo_id.to_owned())
            .or_default()
            .pull_read
            .clone();
        lock.lock_owned().await
    }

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
        let list = state.members(states, fresh)?;
        Some(Fetched {
            at: list.at,
            at_ms: list.at_ms,
            items: list
                .items
                .into_iter()
                .filter_map(|n| state.latest.get(&n).cloned())
                .collect(),
        })
    }

    pub(crate) fn last_pulls(&self, repo_id: &str) -> Option<Vec<WorkPullRequest>> {
        let board = self.board();
        let state = board.repos.get(repo_id)?;
        state.all.as_ref().or(state.open.as_ref())?;
        Some(state.newest_first())
    }

    pub(super) fn seen_pulls(&self, repo_id: &str) -> Vec<WorkPullRequest> {
        self.board()
            .repos
            .get(repo_id)
            .map(RepoState::newest_first)
            .unwrap_or_default()
    }

    pub(crate) fn runs(&self, repo_id: &str, fresh: Duration) -> Option<Fetched<Vec<CiRun>>> {
        let board = self.board();
        let found = board.repos.get(repo_id)?.runs.clone()?;
        (found.at.elapsed() < fresh).then_some(found)
    }

    #[cfg(test)]
    pub(crate) fn store_pulls(
        &self,
        repo_id: &str,
        states: PullRequestStates,
        mut items: Vec<WorkPullRequest>,
    ) {
        self.store_list(repo_id, states, &mut items, &BTreeSet::new());
    }

    pub(super) fn store_list(
        &self,
        repo_id: &str,
        states: PullRequestStates,
        items: &mut [WorkPullRequest],
        linked: &BTreeSet<u32>,
    ) -> bool {
        let mut board = self.board();
        let state = board.repos.entry(repo_id.to_owned()).or_default();
        let mut changed = false;
        for pull in items.iter_mut() {
            changed |= state.observe(repo_id, pull);
        }
        let numbers = items.iter().map(|pull| pull.number).collect::<Vec<_>>();
        let list = match states {
            PullRequestStates::Open => &mut state.open,
            PullRequestStates::All => &mut state.all,
        };
        changed |= list.as_ref().is_none_or(|before| before.items != numbers);
        *list = Some(fetched(numbers));
        let listed: HashSet<_> = [&state.open, &state.all]
            .into_iter()
            .flatten()
            .flat_map(|list| &list.items)
            .collect();
        state
            .latest
            .retain(|number, _| listed.contains(number) || linked.contains(number));
        state.checked.retain(|number, _| linked.contains(number));
        state.failures = 0;
        state.retry_at = None;
        changed
    }

    pub(super) fn store_detail(&self, repo_id: &str, pull: &mut WorkPullRequest) -> bool {
        self.board()
            .repos
            .entry(repo_id.to_owned())
            .or_default()
            .observe(repo_id, pull)
    }

    pub(super) fn reconcile_merge(
        &self,
        repo_id: &str,
        pull: &mut WorkPullRequest,
        recorded: &PullRequest,
    ) {
        if keep_merge(pull, recorded)
            && let Some(previous) = self
                .board()
                .repos
                .get(repo_id)
                .and_then(|state| state.latest.get(&pull.number))
            && previous.url == pull.url
            && previous.state == PullRequestState::Merged
        {
            pull.clone_from(previous);
        }
    }

    pub(super) fn record_merge(&self, repo_id: &str, recorded: &PullRequest) -> bool {
        self.board()
            .repos
            .get_mut(repo_id)
            .and_then(|state| state.latest.get_mut(&recorded.number))
            .is_some_and(|pull| keep_merge(pull, recorded))
    }

    pub(super) fn next_missing(&self, repo_id: &str, linked: &BTreeSet<u32>) -> Vec<u32> {
        let mut board = self.board();
        let Some(state) = board.repos.get_mut(repo_id) else {
            return Vec::new();
        };
        let Some(listed) = &state.all else {
            return Vec::new();
        };
        let mut missing: Vec<_> = linked
            .iter()
            .copied()
            .filter(|n| !listed.items.contains(n))
            .filter(|n| state.latest.get(n).is_none_or(|pull| pull.state.is_open()))
            .collect();
        missing.sort_by_key(|n| (state.checked.get(n).copied(), state.latest.contains_key(n)));
        missing.truncate(super::work::MAX_PULL_REQUESTS as usize);
        let now = Instant::now();
        state.checked.extend(missing.iter().map(|n| (*n, now)));
        missing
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
        let young = |list: &Option<Fetched<Vec<u32>>>| {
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

    /// False while the limit is reached or the budget is under its reserve: a read that can wait
    /// does.
    pub(super) fn may_ask(&self) -> bool {
        !self.paused() && self.stretched_for().is_zero()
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

impl RepoState {
    fn newest_first(&self) -> Vec<WorkPullRequest> {
        let mut pulls: Vec<_> = self.latest.values().cloned().collect();
        pulls.sort_by_key(|pull| std::cmp::Reverse(pull.updated_at));
        pulls
    }

    fn members(&self, states: PullRequestStates, fresh: Duration) -> Option<Fetched<Vec<u32>>> {
        let young = |list: &Option<Fetched<Vec<u32>>>| {
            list.clone().filter(|found| found.at.elapsed() < fresh)
        };
        let all = young(&self.all);
        if states == PullRequestStates::All {
            return all;
        }
        let Some(mut open) = young(&self.open) else {
            return all;
        };
        if let Some(all) = all.filter(|all| all.at >= open.at) {
            for number in all.items {
                if !open.items.contains(&number) && self.latest.get(&number)?.state.is_open() {
                    open.items.push(number);
                }
            }
        }
        Some(open)
    }

    fn observe(&mut self, repo_id: &str, pull: &mut WorkPullRequest) -> bool {
        pull.repo_id = repo_id.to_owned();
        if let Some(previous) = self.latest.get(&pull.number)
            && previous.url == pull.url
        {
            if !supersedes(pull, previous.state, previous.updated_at) {
                pull.clone_from(previous);
                return false;
            }
            let changed = (
                previous.state,
                previous.checks,
                previous.review,
                &previous.title,
            ) != (pull.state, pull.checks, pull.review, &pull.title);
            self.latest.insert(pull.number, pull.clone());
            return changed;
        }
        self.latest.insert(pull.number, pull.clone());
        true
    }
}

fn keep_merge(pull: &mut WorkPullRequest, known: &PullRequest) -> bool {
    if known.state != PullRequestState::Merged
        || pull.state == PullRequestState::Merged
        || pull.number != known.number
        || pull.url != known.url
    {
        return false;
    }
    pull.state = known.state;
    pull.title.clone_from(&known.title);
    pull.checks = known.checks;
    pull.review = known.review;
    pull.head_sha = None;
    pull.base = None;
    pull.additions = None;
    pull.deletions = None;
    true
}

pub(super) fn supersedes(pull: &WorkPullRequest, state: PullRequestState, updated_at: i64) -> bool {
    match (pull.state, state) {
        (PullRequestState::Merged, PullRequestState::Merged) => pull.updated_at >= updated_at,
        (PullRequestState::Merged, _) => true,
        (_, PullRequestState::Merged) => false,
        _ => pull.updated_at >= updated_at,
    }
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
                self.watch_repo(&repo_id, states, None).await;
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
    pub(super) async fn watch_repo(
        &self,
        repo_id: &str,
        states: PullRequestStates,
        after_action: Option<u32>,
    ) {
        match self
            .work_pull_requests_fresh(repo_id, states, after_action)
            .await
        {
            Ok(pulls) if self.inner.registry.dry_run() => {
                if let Err(err) = self.observe(repo_id, &pulls).await {
                    tracing::warn!(repo = %repo_id, %err, "could not hand the pull requests to their sessions");
                }
            }
            Ok(_) => {}
            Err(err) => {
                tracing::debug!(repo = %repo_id, %err, "could not read the repo's pull requests");
            }
        }
    }

    pub(super) async fn linked_repos(&self) -> Result<HashSet<String>> {
        let links = self
            .inner
            .store
            .links(LinkFilter {
                kind: Some(WorkKind::PullRequest),
                ..LinkFilter::default()
            })
            .await?;
        let sessions = self.inner.store.sessions().await?;
        let by_id: HashMap<_, _> = sessions.iter().map(|s| (&s.id, s)).collect();
        let board = self.inner.board.board();
        Ok(links
            .into_iter()
            .filter_map(|link| {
                let session = by_id.get(&link.session_id)?;
                if !session.archived && !is_over(session.status) {
                    return Some(link.repo_id);
                }
                let recorded = session.pull_requests.iter().find(|brief| {
                    brief.repo_id.as_ref() == Some(&link.repo_id) && brief.number == link.number
                });
                let state = recorded.map(|brief| brief.state).or_else(|| {
                    board
                        .repos
                        .get(&link.repo_id)?
                        .latest
                        .get(&link.number)
                        .map(|p| p.state)
                });
                state.is_none_or(|s| s.is_open()).then_some(link.repo_id)
            })
            .collect())
    }

    /// Each pull request a session opened that GitHub now describes
    /// differently goes to that session, which records it.
    pub(crate) async fn observe(&self, repo_id: &str, pulls: &[WorkPullRequest]) -> Result<()> {
        let recorded = self.inner.store.recorded_pull_requests(repo_id).await?;
        self.record_changes(recorded, pulls);
        Ok(())
    }

    pub(super) fn record_changes(
        &self,
        recorded: Vec<RecordedPullRequest>,
        pulls: &[WorkPullRequest],
    ) {
        let mut by_session: HashMap<String, Vec<PullRequest>> = HashMap::new();
        for one in recorded {
            let Some(now) = pulls.iter().find(|pull| {
                pull.number == one.pull_request.number && pull.url == one.pull_request.url
            }) else {
                continue;
            };
            let seen = super::session_pulls::refreshed(&one.pull_request, now);
            if !same(&one.pull_request, &seen) {
                by_session.entry(one.session_id).or_default().push(seen);
            }
        }
        for (session_id, observed) in by_session {
            self.post(&session_id, Command::Observed { observed });
        }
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
    fn a_shipping_merge_uses_only_the_head_confirmed_by_github_after_the_merge() {
        let board = WorkBoard::default();
        let all = PullRequestStates::All;
        let open = WorkPullRequest {
            head_sha: Some("before".into()),
            base: Some("old-base".into()),
            updated_at: 1,
            ..listed(7, PullRequestState::Open)
        };
        let recorded = PullRequest {
            session_repo_id: "one".into(),
            number: open.number,
            url: open.url.clone(),
            title: open.title.clone(),
            state: PullRequestState::Merged,
            checks: open.checks,
            review: open.review,
            updated_at: 3,
        };
        board.store_pulls("api", all, vec![open]);
        assert!(board.record_merge("api", &recorded));
        let cached = board.last_pulls("api").unwrap().remove(0);
        let merged = WorkPullRequest {
            head_sha: Some("merged".into()),
            base: Some("main".into()),
            updated_at: 2,
            ..listed(7, PullRequestState::Merged)
        };
        board.store_pulls("api", all, vec![merged]);
        let fresh = board.last_pulls("api").unwrap().remove(0);
        assert_eq!(fresh.head_sha.as_deref(), Some("merged"));
        assert_eq!(fresh.base.as_deref(), Some("main"));
        assert_eq!(cached.state, PullRequestState::Merged);
        assert_eq!((cached.head_sha, cached.base), (None, None));
        let mut late = listed(7, PullRequestState::Open);
        late.updated_at = 2;
        board.reconcile_merge("api", &mut late, &recorded);
        board.store_pulls("api", all, vec![late]);
        assert_eq!(board.last_pulls("api").unwrap()[0], fresh);
    }

    #[test]
    fn missing_pulls_start_with_unread_links_and_rotate_after_failures() {
        let board = WorkBoard::default();
        let links = (1..=52).collect();
        board.store_pulls("api", PullRequestStates::All, vec![]);
        for n in 1..=2 {
            board.store_detail("api", &mut listed(n, PullRequestState::Open));
        }
        assert_eq!(
            board.next_missing("api", &links),
            (3..=52).collect::<Vec<_>>()
        );
        assert_eq!(&board.next_missing("api", &links)[..2], &[1, 2]);
        assert_eq!(&board.next_missing("api", &links)[..2], &[51, 52]);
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
    fn both_lists_and_the_card_keep_merges_but_accept_reopens() {
        use calin_proto::PullRequestState::{Closed, Merged, Open};
        let board = WorkBoard::default();
        let all = PullRequestStates::All;
        board.store_pulls(
            "api",
            all,
            vec![listed(1, Merged), listed(2, Closed), listed(3, Closed)],
        );
        let newer = |n, state| WorkPullRequest {
            updated_at: 5,
            ..listed(n, state)
        };
        board.store_pulls(
            "api",
            PullRequestStates::Open,
            vec![newer(1, Open), newer(2, Open), listed(4, Open)],
        );
        for states in [all, PullRequestStates::Open] {
            let list = board.pulls("api", states, Duration::MAX).unwrap();
            assert_eq!(list.items[0].state, Merged);
            assert_eq!(list.items[1].state, Open);
        }
        board.store_pulls("api", all, vec![listed(1, Open), listed(2, Closed)]);
        let last = board.last_pulls("api").unwrap();
        assert!(last.iter().any(|p| p.number == 1 && p.state == Merged));
        assert!(last.iter().any(|p| p.number == 2 && p.state == Open));
        assert!(last.iter().any(|p| p.number == 4 && p.state == Open));
    }

    #[test]
    fn a_stored_list_names_its_repo_on_each_pull_request() {
        use calin_proto::PullRequestState::Merged;
        let board = WorkBoard::default();
        let both = vec![listed(5, Merged), listed(6, Merged)];
        board.store_pulls("api", PullRequestStates::All, both);
        let last = board.last_pulls("api").expect("the list just stored");
        let repos: Vec<_> = last.iter().map(|pull| pull.repo_id.as_str()).collect();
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
