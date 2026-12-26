//! The Work page (GitHub work spec, section 2): issues, pull requests and CI
//! runs across the catalog's repos, each with the sessions linked to it.
//! Every GitHub call goes through `calin_git::GitHub`; dry run answers from
//! `samples.rs` and asks nobody.

use std::collections::{BTreeSet, HashMap};
use std::future::Future;
use std::path::PathBuf;
use std::sync::PoisonError;
use std::time::{Duration, Instant};

use calin_git::{
    IssueQuery, MyPullRequest, ProjectFields, ProjectRef, PullRequestStates, RateLimit,
};
use calin_proto::{
    CiRun, GithubLimit, Issue, IssueState, LinkedSession, MergeMethod, ProjectProblem,
    PullRequestDetail, PullRequestDiff, PullRequestState, Repo, RepoProblem, WorkIssue, WorkIssues,
    WorkKind, WorkPullRequest, WorkPullRequests, WorkRuns,
};
use tokio::task::JoinSet;

use super::SessionManager;
use super::issues::{MAX_ISSUES, from_github, named};
use super::links::SeenPullRequest;
use super::projects::project_problem;
use super::samples;
use super::watch::{Fetched, IssueRead, WORK_KEEP_FLOOR, WorkBoard, is_rate_limit};
use crate::clock::now_ms;
use crate::error::{Error, Result};
use crate::repos::blocking;
use crate::store::{LinkFilter, RecordedPullRequest};

/// The most pull requests and runs a repo lists.
pub(crate) const MAX_PULL_REQUESTS: u32 = 50;
pub(crate) const MAX_RUNS: u32 = 30;
/// The most repos asked of GitHub at once, across every list: each read runs `gh` and `git`
/// processes, and GitHub answers a burst with its secondary rate limit.
pub(crate) const GITHUB_PARALLEL: usize = 4;
/// How long a repo's merge methods are kept before `gh` is asked again.
pub(crate) const MERGE_METHODS_KEEP: Duration = Duration::from_secs(300);

/// What a repo's read says while GitHub's limit is reached and nothing of it was kept. It has the
/// words of the limit, which `settle_limit` takes out of the list's problems.
const LIMIT_PAUSED: &str = "GitHub's rate limit is reached";

/// What reading a project's fields gave, or why it could not.
type ProjectRead<T> = std::result::Result<T, ProjectProblem>;

/// A repo the Work page asks about, and where its clone is.
#[derive(Clone)]
pub(super) struct Asked {
    pub(super) repo: Repo,
    pub(super) dir: PathBuf,
    /// `owner/name` its `origin` remote names, when the remote says.
    pub(super) repository: Option<String>,
}

impl SessionManager {
    /// The pull requests of one repo, or of every repo on GitHub, most
    /// recently updated first, each with its linked sessions. A repo that
    /// cannot answer is a problem of the list, not a failure of it.
    ///
    /// What GitHub said is reused while it is younger than the refresh
    /// interval, unless `fresh` asks for it again; `updated_at` is when the
    /// oldest part of the answer was read. The repos asked about are watched
    /// for a while (section 4).
    pub async fn work_pull_requests(
        &self,
        repo_id: Option<&str>,
        states: PullRequestStates,
        fresh: bool,
    ) -> Result<WorkPullRequests> {
        let (asked, mut problems) = self.asked(repo_id).await?;
        self.watch_viewed(&asked, states);
        let reads = self.inner.board.reads_made();
        let mut items = Vec::new();
        let mut oldest = now_ms();
        for (repo, found) in self
            .each_repo(asked, move |m, a| async move {
                m.repo_pulls(a, states, fresh, None).await
            })
            .await
        {
            match found {
                Ok((mut pulls, at)) => {
                    items.append(&mut pulls);
                    oldest = oldest.min(at);
                }
                Err(err) => problems.push(problem(&repo, err)),
            }
        }
        items.sort_by_key(|item| std::cmp::Reverse(item.updated_at));
        let github_limit = self.settle_limit(reads, &mut problems).await;
        Ok(WorkPullRequests {
            github_limit,
            items,
            problems,
            viewer: self.inner.github_viewer().await,
            updated_at: oldest,
        })
    }

    /// The issues of one repo or of every repo on GitHub, newest first; with
    /// `assignee_me`, only those assigned to the signed-in user. With a
    /// project in the settings, each issue also carries its sprint and
    /// priority there; a project that cannot be read leaves them out and is
    /// not a problem of the list.
    pub async fn work_issues(
        &self,
        repo_id: Option<&str>,
        state: IssueState,
        assignee_me: bool,
        fresh: bool,
    ) -> Result<WorkIssues> {
        let (mut asked, mut problems) = self.asked(repo_id).await?;
        // A project that cannot be understood is no project here: it has a page of its own.
        let project = self.project_ref().await.ok().flatten();
        let made = self.inner.board.reads_made();
        if assignee_me && repo_id.is_none() {
            // The viewer's issues of every repo are one search, whose answer is kept per repo.
            if let Err(reason) = self
                .prefetch_mine(&asked, state, project.as_ref(), fresh)
                .await
            {
                problems.extend(unanswered(&asked, &reason));
                asked.clear();
            }
        }
        let mut items = Vec::new();
        let mut reads = Vec::new();
        let mut oldest = now_ms();
        for (repo, found) in self
            .each_repo(asked, {
                let project = project.clone();
                move |m, a| {
                    let project = project.clone();
                    async move { m.repo_issues(a, state, assignee_me, project, fresh).await }
                }
            })
            .await
        {
            match found {
                Ok((mut issues, read, at)) => {
                    items.append(&mut issues);
                    reads.extend(read);
                    oldest = oldest.min(at);
                }
                Err(err) => problems.push(problem(&repo, err)),
            }
        }
        items.sort_by_key(|item| std::cmp::Reverse(item.issue.updated_at));
        let (project_fields, project_problem) = match &project {
            Some(project) => self.project_columns(project, reads).await,
            None => (false, None),
        };
        let github_limit = self.settle_limit(made, &mut problems).await;
        Ok(WorkIssues {
            github_limit,
            items,
            problems,
            viewer: self.inner.github_viewer().await,
            project_fields: project_fields.then_some(true),
            project_problem,
            updated_at: oldest,
        })
    }

    /// Whether the project's columns show, or why they do not, from what reading each repo's
    /// fields came to. No issue of the listing in the project says nothing of whether the
    /// project is readable: the project is asked for its title then.
    async fn project_columns(
        &self,
        project: &ProjectRef,
        reads: Vec<ProjectRead<bool>>,
    ) -> (bool, Option<ProjectProblem>) {
        if reads.iter().any(|read| matches!(read, Ok(true))) {
            return (true, None);
        }
        if reads.iter().any(ProjectRead::is_ok) {
            return match self.project_title(project).await {
                Ok(_) => (true, None),
                Err(problem) => (false, Some(problem)),
            };
        }
        (false, reads.into_iter().find_map(ProjectRead::err))
    }

    /// The newest CI runs of one repo or of every repo on GitHub, each with
    /// the pull request of its branch and that pull request's sessions.
    pub async fn work_runs(&self, repo_id: Option<&str>, fresh: bool) -> Result<WorkRuns> {
        let (asked, mut problems) = self.asked(repo_id).await?;
        // A run's pull request may be merged already: runs read every state.
        self.watch_viewed(&asked, PullRequestStates::All);
        let reads = self.inner.board.reads_made();
        let mut items = Vec::new();
        let mut oldest = now_ms();
        for (repo, found) in self
            .each_repo(
                asked,
                move |m, a| async move { m.repo_runs(a, fresh).await },
            )
            .await
        {
            match found {
                Ok((mut runs, at)) => {
                    items.append(&mut runs);
                    oldest = oldest.min(at);
                }
                Err(err) => problems.push(problem(&repo, err)),
            }
        }
        items.sort_by_key(|item| std::cmp::Reverse(item.updated_at));
        let github_limit = self.settle_limit(reads, &mut problems).await;
        Ok(WorkRuns {
            github_limit,
            items,
            problems,
            updated_at: oldest,
        })
    }

    /// One repo's pull requests read again from GitHub, for the watcher.
    pub(crate) async fn work_pull_requests_fresh(
        &self,
        repo_id: &str,
        states: PullRequestStates,
        after_action: Option<u32>,
    ) -> Result<Vec<WorkPullRequest>> {
        let asked = self.asked_one(repo_id).await?;
        let reads = self.inner.board.reads_made();
        let result = self.repo_pulls(asked, states, true, after_action).await;
        self.settle_limit(reads, &mut Vec::new()).await;
        Ok(result?.0)
    }

    /// One repo's runs read again from GitHub, for the watcher.
    pub(crate) async fn work_runs_fresh(&self, repo_id: &str) -> Result<Vec<CiRun>> {
        let asked = self.asked_one(repo_id).await?;
        Ok(self.repo_runs(asked, true).await?.0)
    }

    fn watch_viewed(&self, asked: &[Asked], states: PullRequestStates) {
        if !self.inner.registry.dry_run() {
            let ids = asked.iter().map(|one| one.repo.id.clone());
            self.inner.board.viewed(ids, states);
        }
    }

    /// One pull request in full, with its linked sessions. `Missing` for an
    /// unknown repo or number.
    pub async fn pull_request_detail(
        &self,
        repo_id: &str,
        number: u32,
    ) -> Result<PullRequestDetail> {
        let asked = self.asked_one(repo_id).await?;
        // `repo_id` may be `owner/repo`: from here on, the catalog's id.
        let repo_id = asked.repo.id.as_str();
        let mut detail = if self.inner.registry.dry_run() {
            let recorded = self.inner.store.recorded_pull_requests(repo_id).await?;
            let mut detail = samples::pull_request_detail(&asked.repo, &recorded, number)
                .ok_or_else(|| no_pull_request(&asked.repo, number))?;
            self.inner.overlay.on_detail(&mut detail);
            detail
        } else {
            self.github_detail(&asked, number)
                .await
                .map_err(|err| named(err, &asked.repo))?
        };
        detail.pull_request.repo_id = repo_id.to_owned();
        let mut one = vec![detail.pull_request];
        self.with_sessions(repo_id, &mut one).await?;
        detail.pull_request = one.remove(0);
        Ok(detail)
    }

    async fn github_detail(&self, asked: &Asked, number: u32) -> Result<PullRequestDetail> {
        let (github, dir) = (self.inner.github.clone(), asked.dir.clone());
        let mut detail = blocking(move || {
            github
                .pull_request_detail(&dir, number)
                .map_err(from_github)
        })
        .await?;
        self.receive_details(
            &asked.repo.id,
            std::slice::from_mut(&mut detail.pull_request),
        )
        .await?;
        Ok(detail)
    }

    async fn receive_details(&self, repo: &str, pulls: &mut [WorkPullRequest]) -> Result<()> {
        let recorded = self.reconcile(repo, pulls).await?;
        let mut changed = false;
        for pull in pulls.iter_mut() {
            changed |= self.inner.board.store_detail(repo, pull);
        }
        self.record_changes(recorded, pulls);
        if changed {
            self.inner.store.work_changed(repo).await;
        }
        Ok(())
    }

    /// The changed files of one pull request with their patches (`gh pr diff`; made up in dry
    /// run), cut at the limits of `calin-git`. `Missing` for an unknown repo or number.
    pub async fn pull_request_diff(&self, repo_id: &str, number: u32) -> Result<PullRequestDiff> {
        let asked = self.asked_one(repo_id).await?;
        if self.inner.registry.dry_run() {
            let recorded = self
                .inner
                .store
                .recorded_pull_requests(&asked.repo.id)
                .await?;
            return samples::pull_request_diff(&recorded, number)
                .ok_or_else(|| no_pull_request(&asked.repo, number));
        }
        let (github, dir) = (self.inner.github.clone(), asked.dir.clone());
        blocking(move || github.pull_request_diff(&dir, number).map_err(from_github))
            .await
            .map_err(|err| named(err, &asked.repo))
    }

    /// A pull request as its page shows it: in full, with the merge methods
    /// its repository allows (GitHub work spec, section 3). Methods that
    /// could not be read are none, which offers every one.
    pub async fn pull_request_page(&self, repo_id: &str, number: u32) -> Result<PullRequestDetail> {
        if self.inner.registry.dry_run() {
            return self.pull_request_detail(repo_id, number).await;
        }
        let asked = self.asked_one(repo_id).await?;
        // Three `gh` calls that do not need each other: read together.
        let (github, dir) = (self.inner.github.clone(), asked.dir.clone());
        let (detail, methods, threads) = tokio::join!(
            self.pull_request_detail(repo_id, number),
            self.merge_methods_of(&asked),
            blocking(move || github.review_threads(&dir, number).map_err(from_github))
        );
        let mut detail = detail?;
        detail.allowed_merge_methods = methods.unwrap_or_else(|err| {
            tracing::warn!(repo = %asked.repo.name, %err, "the merge methods could not be read");
            Vec::new()
        });
        match threads {
            Ok(threads) => detail.review_threads = threads,
            Err(err) => {
                tracing::warn!(repo = %asked.repo.name, %err, "the review threads could not be read");
                detail.review_threads_problem =
                    Some("The line comments could not be read.".to_owned());
            }
        }
        Ok(detail)
    }

    /// A repo's merge methods: kept for `MERGE_METHODS_KEEP`, since a repo's settings rarely
    /// change. A failed read is not kept.
    async fn merge_methods_of(&self, asked: &Asked) -> Result<Vec<MergeMethod>> {
        let key = asked.repo.id.clone();
        let kept = {
            let known = self
                .inner
                .merge_methods
                .lock()
                .unwrap_or_else(PoisonError::into_inner);
            known
                .get(&key)
                .filter(|(at, _)| at.elapsed() < MERGE_METHODS_KEEP)
                .map(|(_, methods)| methods.clone())
        };
        if let Some(methods) = kept {
            return Ok(methods);
        }
        let (github, dir) = (self.inner.github.clone(), asked.dir.clone());
        let methods = blocking(move || github.merge_methods(&dir).map_err(from_github)).await?;
        self.inner
            .merge_methods
            .lock()
            .unwrap_or_else(PoisonError::into_inner)
            .insert(key, (Instant::now(), methods.clone()));
        Ok(methods)
    }

    /// A repo's pull requests with their sessions, and when GitHub said so.
    async fn repo_pulls(
        &self,
        asked: Asked,
        states: PullRequestStates,
        fresh: bool,
        after_action: Option<u32>,
    ) -> Result<(Vec<WorkPullRequest>, i64)> {
        let repo_id = asked.repo.id.clone();
        let (mut pulls, at) = if self.inner.registry.dry_run() {
            (self.sample_pulls(&asked.repo).await?, now_ms())
        } else {
            self.github_pulls(&asked, states, fresh, after_action)
                .await?
        };
        if states == PullRequestStates::Open {
            pulls.retain(|pull| pull.state.is_open());
        }
        for pull in &mut pulls {
            pull.repo_id = repo_id.clone();
            self.link_seen(pull).await;
        }
        self.with_sessions(&repo_id, &mut pulls).await?;
        Ok((pulls, at))
    }

    /// The repo's made-up pull requests in dry run, with what was done to them here.
    pub(super) async fn sample_pulls(&self, repo: &Repo) -> Result<Vec<WorkPullRequest>> {
        let recorded = self.inner.store.recorded_pull_requests(&repo.id).await?;
        let mut pulls = samples::pull_requests(repo, &recorded);
        pulls
            .iter_mut()
            .for_each(|pull| self.inner.overlay.on_pull(pull));
        Ok(pulls)
    }

    /// The repo's pull requests of `states` (or more: the caller cuts),
    /// from the board while a list is fresh, else from GitHub, asking only
    /// for `states`; a failed read is put on the board, which backs off.
    async fn github_pulls(
        &self,
        asked: &Asked,
        states: PullRequestStates,
        fresh: bool,
        after_action: Option<u32>,
    ) -> Result<(Vec<WorkPullRequest>, i64)> {
        let repo_id = asked.repo.id.clone();
        let _read = self.inner.board.lock_pull_list(&repo_id).await;
        let any_age = |board: &WorkBoard| board.pulls(&repo_id, states, Duration::MAX);
        if let Some(paused) = self.paused_answer(any_age) {
            return paused;
        }
        let keep = self.keep_for().await;
        let kept = (!fresh)
            .then(|| self.inner.board.pulls(&repo_id, states, keep))
            .flatten();
        if let Some(kept) = kept {
            return Ok((kept.items, kept.at_ms));
        }
        self.inner.board.read_made();
        let (github, dir) = (self.inner.github.clone(), asked.dir.clone());
        let read = blocking(move || {
            github
                .list_pull_requests(&dir, states, MAX_PULL_REQUESTS)
                .map_err(from_github)
        })
        .await;
        let mut items = match read {
            Ok(items) => items,
            Err(err) => return self.failed_read(&repo_id, keep, err, any_age),
        };
        let at = now_ms();
        let mut linked = self.receive_list(&repo_id, states, &mut items).await?;
        if states == PullRequestStates::All {
            if let Some(number) = after_action {
                linked = BTreeSet::from([number]);
            }
            self.refresh_missing(asked, &linked).await;
        }
        Ok((items, at))
    }

    async fn receive_list(
        &self,
        repo_id: &str,
        states: PullRequestStates,
        items: &mut [WorkPullRequest],
    ) -> Result<BTreeSet<u32>> {
        let links = self
            .inner
            .store
            .links(LinkFilter {
                repo_id: Some(repo_id.to_owned()),
                kind: Some(WorkKind::PullRequest),
                ..LinkFilter::default()
            })
            .await?;
        let mut linked: BTreeSet<_> = links.into_iter().map(|link| link.number).collect();
        let recorded = self.reconcile(repo_id, items).await?;
        let changed = self.inner.board.store_list(repo_id, states, items, &linked);
        for one in &recorded {
            if !one.pull_request.state.is_open() {
                linked.remove(&one.pull_request.number);
            }
        }
        self.record_changes(recorded, items);
        if changed {
            self.inner.store.work_changed(repo_id).await;
        }
        Ok(linked)
    }

    async fn reconcile(
        &self,
        repo_id: &str,
        pulls: &mut [WorkPullRequest],
    ) -> Result<Vec<RecordedPullRequest>> {
        let recorded = self.inner.store.recorded_pull_requests(repo_id).await?;
        for one in &recorded {
            if one.pull_request.state == PullRequestState::Merged
                && let Some(pull) = pulls
                    .iter_mut()
                    .find(|p| p.number == one.pull_request.number)
            {
                self.inner
                    .board
                    .reconcile_merge(repo_id, pull, &one.pull_request);
            }
        }
        Ok(recorded)
    }

    async fn refresh_missing(&self, asked: &Asked, linked: &BTreeSet<u32>) {
        let board = &self.inner.board;
        if board.paused() || !board.stretched_for().is_zero() {
            return;
        }
        let repo = &asked.repo.id;
        let numbers = board.next_missing(repo, linked);
        if numbers.is_empty() {
            return;
        }
        board.read_made();
        if let Err(err) = self.read_missing(asked, numbers).await {
            board.failed_everywhere(&err.to_string());
            tracing::debug!(%repo, %err, "could not refresh linked pull requests");
        }
    }

    /// Pull requests `numbers` of the repo as last read; those Calin has not read yet are asked
    /// of GitHub in one request. A number that names none is left out.
    pub(super) async fn pulls_by_number(
        &self,
        repo_id: &str,
        numbers: &[u32],
    ) -> Result<Vec<WorkPullRequest>> {
        let known = |wanted: &[u32]| -> Vec<WorkPullRequest> {
            let mut seen = self.inner.board.seen_pulls(repo_id);
            seen.retain(|pull| wanted.contains(&pull.number));
            seen
        };
        let kept = known(numbers);
        let missing: Vec<u32> = numbers
            .iter()
            .copied()
            .filter(|number| !kept.iter().any(|pull| pull.number == *number))
            .collect();
        if missing.is_empty() {
            return Ok(kept);
        }
        let asked = self.asked_one(repo_id).await?;
        self.one_read(self.read_by_number(&asked, missing)).await?;
        Ok(known(numbers))
    }

    /// The signed-in user's newest pull requests, in every repository: one request.
    pub(super) async fn my_pull_requests(&self) -> Result<Vec<MyPullRequest>> {
        let github = self.inner.github.clone();
        self.one_read(blocking(move || {
            github.my_pull_requests().map_err(from_github)
        }))
        .await
    }

    /// Makes one read of GitHub outside the lists, within the same slots, limit and budget.
    async fn one_read<T>(&self, read: impl Future<Output = Result<T>>) -> Result<T> {
        // The semaphore is never closed: a refusal would only mean asking at once.
        let _slot = self.inner.github_slots.acquire().await.ok();
        let board = &self.inner.board;
        let reads = board.reads_made();
        board.read_made();
        let found = read.await;
        if let Err(err) = &found {
            board.failed_everywhere(&err.to_string());
        }
        self.settle_limit(reads, &mut Vec::new()).await;
        found
    }

    async fn read_missing(&self, asked: &Asked, numbers: Vec<u32>) -> Result<()> {
        if let [number] = numbers.as_slice() {
            return self.github_detail(asked, *number).await.map(drop);
        }
        self.read_by_number(asked, numbers).await
    }

    async fn read_by_number(&self, asked: &Asked, numbers: Vec<u32>) -> Result<()> {
        let (github, dir) = (self.inner.github.clone(), asked.dir.clone());
        let mut pulls = blocking(move || {
            github
                .pull_requests_by_number(&dir, &numbers)
                .map_err(from_github)
        })
        .await?;
        self.receive_details(&asked.repo.id, &mut pulls).await
    }

    /// The repo's runs, the same way.
    async fn github_runs(&self, asked: &Asked, fresh: bool) -> Result<(Vec<CiRun>, i64)> {
        let repo_id = asked.repo.id.clone();
        let any_age = |board: &WorkBoard| board.runs(&repo_id, Duration::MAX);
        if let Some(paused) = self.paused_answer(any_age) {
            return paused;
        }
        let keep = self.keep_for().await;
        let kept = (!fresh)
            .then(|| self.inner.board.runs(&repo_id, keep))
            .flatten();
        if let Some(kept) = kept {
            return Ok((kept.items, kept.at_ms));
        }
        self.inner.board.read_made();
        let (github, dir) = (self.inner.github.clone(), asked.dir.clone());
        let read = blocking(move || github.list_runs(&dir, MAX_RUNS).map_err(from_github)).await;
        self.on_board(
            &repo_id,
            keep,
            read,
            |board, items| board.store_runs(&repo_id, items),
            any_age,
        )
    }

    /// How long what GitHub said is reused for the Work page: the refresh interval, but never
    /// less than [`WORK_KEEP_FLOOR`] (the setting turns the watcher off, not the keeping), and
    /// until the window resets while the budget is low.
    pub(crate) async fn keep_for(&self) -> Duration {
        let interval = self.refresh_interval().await.unwrap_or_default();
        interval
            .max(WORK_KEEP_FLOOR)
            .max(self.inner.board.stretched_for())
    }

    /// While GitHub's rate limit keeps reads from being made: what was kept, of any age, else
    /// the failure that says why there is nothing. `None` when reads are allowed.
    fn paused_answer<T>(
        &self,
        kept: impl FnOnce(&WorkBoard) -> Option<Fetched<T>>,
    ) -> Option<Result<(T, i64)>> {
        self.inner.board.paused().then(|| {
            kept(&self.inner.board)
                .map(|kept| (kept.items, kept.at_ms))
                .ok_or_else(|| Error::Conflict(LIMIT_PAUSED.to_owned()))
        })
    }

    /// Records a read on the board: what it found, or that it failed. A failure that reaches
    /// GitHub's limit answers with what was kept, like every read after it.
    fn on_board<T: Clone>(
        &self,
        repo_id: &str,
        keep: Duration,
        read: Result<T>,
        store: impl FnOnce(&WorkBoard, T),
        any_age: impl FnOnce(&WorkBoard) -> Option<Fetched<T>>,
    ) -> Result<(T, i64)> {
        match read {
            Ok(items) => {
                store(&self.inner.board, items.clone());
                Ok((items, now_ms()))
            }
            Err(err) => self.failed_read(repo_id, keep, err, any_age),
        }
    }

    fn failed_read<T>(
        &self,
        repo_id: &str,
        keep: Duration,
        err: Error,
        any_age: impl FnOnce(&WorkBoard) -> Option<Fetched<T>>,
    ) -> Result<(T, i64)> {
        self.inner.board.failed(repo_id, keep, &err.to_string());
        self.paused_answer(any_age).unwrap_or(Err(err))
    }

    /// After a list: learns when a limit that was just reached resumes, looks at the budget when
    /// the list read GitHub (at most once a minute), and says the limit once for the list in
    /// place of the repos that could not be read for it. `reads` is the count before the list.
    async fn settle_limit(
        &self,
        reads: u64,
        problems: &mut Vec<RepoProblem>,
    ) -> Option<GithubLimit> {
        if self.inner.registry.dry_run() {
            return None;
        }
        let board = &self.inner.board;
        if board.limit_to_learn() {
            let window = self.rate_limit().await.and_then(|rate| rate.tightest());
            if let Some(window) = window {
                board.learn_limit(window);
            }
        } else if board.reads_made() > reads && !board.paused() && board.budget_due() {
            let window = self
                .rate_limit()
                .await
                .and_then(|rate| rate.graphql.or(rate.core));
            if let Some(window) = window {
                board.watch_budget(window);
            }
        }
        let shown = board.limit_shown();
        if shown.as_ref().is_some_and(|limit| limit.reached) {
            problems.retain(|problem| !is_rate_limit(&problem.problem));
        }
        shown
    }

    /// GitHub's budget now, which costs none; `None` when it cannot be read.
    async fn rate_limit(&self) -> Option<RateLimit> {
        let github = self.inner.github.clone();
        blocking(move || github.rate_limit().map_err(from_github))
            .await
            .map_err(|err| tracing::debug!(%err, "GitHub's budget could not be read"))
            .ok()
    }

    /// A repo's issues with their sessions and, when `project` is given, their project fields.
    /// The second answer is `None` when no fields were asked for: no project, or no issue. Else
    /// it says whether some issue is in the project, or why the fields could not be read.
    async fn repo_issues(
        &self,
        asked: Asked,
        state: IssueState,
        assignee_me: bool,
        project: Option<ProjectRef>,
        fresh: bool,
    ) -> Result<(Vec<WorkIssue>, Option<ProjectRead<bool>>, i64)> {
        let repo_id = asked.repo.id.clone();
        let (read, at) = self
            .read_issues(&asked, state, assignee_me, project, fresh)
            .await?;
        let sessions = self.sessions_by_item(&repo_id).await?;
        let found = read.fields.as_ref().map(|fields| {
            fields
                .as_ref()
                .map(|fields| !fields.is_empty())
                .map_err(Clone::clone)
        });
        let mut fields = read.fields.and_then(ProjectRead::ok).unwrap_or_default();
        let items = read
            .issues
            .into_iter()
            .map(|issue| {
                let ProjectFields {
                    sprint,
                    priority,
                    status,
                } = fields.remove(&issue.number).unwrap_or_default();
                WorkIssue {
                    repo_id: repo_id.clone(),
                    sessions: sessions
                        .get(&(WorkKind::Issue, issue.number))
                        .cloned()
                        .unwrap_or_default(),
                    issue,
                    sprint,
                    priority,
                    status,
                }
            })
            .collect();
        Ok((items, found, at))
    }

    /// A repo's issues and their project fields as GitHub said them: from the board while the
    /// read is younger than [`Self::keep_for`], unless `fresh`; else read, and put on the board.
    /// While GitHub's rate limit is reached, what was kept of any age. In dry run, the samples.
    async fn read_issues(
        &self,
        asked: &Asked,
        state: IssueState,
        assignee_me: bool,
        project: Option<ProjectRef>,
        fresh: bool,
    ) -> Result<(IssueRead, i64)> {
        let repo_id = asked.repo.id.clone();
        if self.inner.registry.dry_run() {
            let read = self
                .fetch_issues(&repo_id, state, assignee_me, project)
                .await;
            return read.map(|read| (read, now_ms()));
        }
        let board = &self.inner.board;
        let any_age = |board: &WorkBoard| {
            board.issues(
                &repo_id,
                state,
                assignee_me,
                project.as_ref(),
                Duration::MAX,
            )
        };
        if let Some(paused) = self.paused_answer(any_age) {
            return paused;
        }
        let keep = self.keep_for().await;
        let kept = (!fresh)
            .then(|| board.issues(&repo_id, state, assignee_me, project.as_ref(), keep))
            .flatten();
        if let Some(kept) = kept {
            return Ok((kept.items, kept.at_ms));
        }
        board.read_made();
        let read = self
            .fetch_issues(&repo_id, state, assignee_me, project.clone())
            .await;
        self.on_board(
            &repo_id,
            keep,
            read,
            |board, read| board.store_issues(&repo_id, state, assignee_me, read),
            any_age,
        )
    }

    /// Reads a repo's issues, and their project fields when `project` is given, from GitHub.
    async fn fetch_issues(
        &self,
        repo_id: &str,
        state: IssueState,
        assignee_me: bool,
        project: Option<ProjectRef>,
    ) -> Result<IssueRead> {
        let query = IssueQuery {
            state,
            search: None,
            label: None,
            assignee_me,
            limit: MAX_ISSUES,
        };
        let issues: Vec<Issue> = self
            .find_issues(repo_id, query.clone())
            .await?
            .into_iter()
            .map(|detail| detail.issue)
            .collect();
        let fields = match &project {
            Some(project) => {
                if !issues.is_empty() {
                    self.inner.board.read_made();
                }
                self.issue_fields(&issues, project, query).await
            }
            None => None,
        };
        // GitHub's limit is no fact about the project: it fails the whole read.
        if let Some(Err(problem)) = &fields
            && is_rate_limit(&problem.message)
        {
            return Err(Error::Conflict(problem.message.clone()));
        }
        Ok(IssueRead {
            project,
            issues,
            fields,
        })
    }

    /// The viewer's own issues of every repo in `asked` from one search, put on the board for
    /// each repo that is a registered one: `repo_issues` then finds them kept. A repo the search
    /// cannot stand for (its remote names no repository, or there are more issues than one
    /// search returns) is left to its own read. `Err` with the reason when GitHub refused: no
    /// repo is then asked one by one. Nothing is asked while a limit is reached, or when every
    /// repo's issues are kept.
    async fn prefetch_mine(
        &self,
        asked: &[Asked],
        state: IssueState,
        project: Option<&ProjectRef>,
        fresh: bool,
    ) -> std::result::Result<(), String> {
        let board = &self.inner.board;
        if self.inner.registry.dry_run() || board.paused() {
            return Ok(());
        }
        let keep = self.keep_for().await;
        let wanted: HashMap<String, &Asked> = asked
            .iter()
            .filter(|one| {
                fresh
                    || board
                        .issues(&one.repo.id, state, true, project, keep)
                        .is_none()
            })
            .filter_map(|one| Some((one.repository.as_ref()?.to_lowercase(), one)))
            .collect();
        if wanted.is_empty() {
            return Ok(());
        }
        let mut problem = None;
        let mut mine = self.search_mine(state, project).await;
        if let (Err(err), Some(project)) = (&mine, project)
            && !is_rate_limit(&err.to_string())
        {
            // The project fields may be what GitHub refused (no scope): the issues still show.
            problem = Some(project_problem(project, &err.to_string()));
            mine = self.search_mine(state, None).await;
        }
        let mine = match mine {
            Ok(mine) => mine,
            Err(err) => {
                let reason = err.to_string();
                board.failed_everywhere(&reason);
                // A limit leaves the repos to answer from what was kept.
                return if board.paused() { Ok(()) } else { Err(reason) };
            }
        };
        if !mine.complete {
            return Ok(());
        }
        let mut by_repo: HashMap<String, Vec<calin_git::MineIssue>> = HashMap::new();
        for found in mine.issues {
            by_repo
                .entry(found.repository.to_lowercase())
                .or_default()
                .push(found);
        }
        for (name, one) in wanted {
            let mut found = by_repo.remove(&name).unwrap_or_default();
            // Newest first, as `gh issue list` gives them, and no more than it was asked for.
            found.sort_by_key(|found| std::cmp::Reverse(found.issue.number));
            found.truncate(MAX_ISSUES as usize);
            let fields = match (project, &problem) {
                (_, Some(problem)) if !found.is_empty() => Some(Err(problem.clone())),
                (Some(_), None) if !found.is_empty() => Some(Ok(found
                    .iter()
                    .filter_map(|found| Some((found.issue.number, found.fields.clone()?)))
                    .collect())),
                _ => None,
            };
            board.store_issues(
                &one.repo.id,
                state,
                true,
                IssueRead {
                    project: project.cloned(),
                    issues: found.into_iter().map(|found| found.issue).collect(),
                    fields,
                },
            );
        }
        Ok(())
    }

    async fn search_mine(
        &self,
        state: IssueState,
        project: Option<&ProjectRef>,
    ) -> Result<calin_git::Mine> {
        self.inner.board.read_made();
        let (github, project) = (self.inner.github.clone(), project.cloned());
        blocking(move || {
            github
                .my_issues(state, project.as_ref())
                .map_err(from_github)
        })
        .await
    }

    /// The project's status, sprint and priority of `issues`, which are one repo's, by number.
    /// `None` when there is nothing to ask; an `Err` says why they could not be read (no scope, no
    /// answer): the list shows without them, and says why once.
    async fn issue_fields(
        &self,
        issues: &[Issue],
        project: &ProjectRef,
        query: IssueQuery,
    ) -> Option<ProjectRead<HashMap<u32, ProjectFields>>> {
        if self.inner.registry.dry_run() {
            return Some(Ok(issues
                .iter()
                .map(|issue| (issue.number, samples::issue_fields(issue.number)))
                .collect()));
        }
        let repository = calin_git::repository_of(&issues.first()?.url)?;
        let (github, asked) = (self.inner.github.clone(), project.clone());
        let read = blocking(move || {
            github
                .project_fields(&asked, &repository, &query)
                .map_err(from_github)
        })
        .await;
        Some(read.map_err(|err| {
            tracing::debug!(%err, "could not read the project fields of the issues");
            project_problem(project, &err.to_string())
        }))
    }

    async fn repo_runs(&self, asked: Asked, fresh: bool) -> Result<(Vec<CiRun>, i64)> {
        let repo_id = asked.repo.id.clone();
        let (pulls, _) = self
            .repo_pulls(asked.clone(), PullRequestStates::All, false, None)
            .await?;
        let (mut runs, at) = if self.inner.registry.dry_run() {
            let mut runs = samples::runs(&asked.repo, &pulls);
            runs.iter_mut()
                .for_each(|run| self.inner.overlay.on_run(run));
            (runs, now_ms())
        } else {
            self.github_runs(&asked, fresh).await?
        };
        for run in &mut runs {
            run.repo_id = repo_id.clone();
            // The open pull request of the run's branch, else the newest one.
            let of_branch = pulls
                .iter()
                .filter(|pull| pull.branch.is_some() && pull.branch == run.branch)
                .min_by_key(|pull| (!pull.state.is_open(), std::cmp::Reverse(pull.updated_at)));
            if let Some(pull) = of_branch {
                run.pull_request = Some(pull.number);
                run.sessions = pull.sessions.clone();
            }
        }
        Ok((runs, at))
    }

    /// Links the sessions on a pull request's head branch. A link that
    /// cannot be recorded is logged: the list still answers.
    async fn link_seen(&self, pull: &WorkPullRequest) {
        let Some(branch) = &pull.branch else {
            return;
        };
        let seen = SeenPullRequest {
            repo_id: pull.repo_id.clone(),
            number: pull.number,
            url: pull.url.clone(),
            title: pull.title.clone(),
            branch: branch.clone(),
        };
        if let Err(err) = self.link_by_branch(&seen).await {
            tracing::warn!(repo = %pull.repo_id, number = pull.number, %err, "could not link the pull request to its sessions");
        }
    }

    async fn with_sessions(&self, repo_id: &str, pulls: &mut [WorkPullRequest]) -> Result<()> {
        let sessions = self.sessions_by_item(repo_id).await?;
        for pull in pulls {
            pull.sessions = sessions
                .get(&(WorkKind::PullRequest, pull.number))
                .cloned()
                .unwrap_or_default();
        }
        Ok(())
    }

    /// The sessions linked to each item of a repo, oldest link first.
    pub(super) async fn sessions_by_item(
        &self,
        repo_id: &str,
    ) -> Result<HashMap<(WorkKind, u32), Vec<LinkedSession>>> {
        let filter = LinkFilter {
            repo_id: Some(repo_id.to_owned()),
            ..LinkFilter::default()
        };
        let links = self.inner.store.links(filter).await?;
        if links.is_empty() {
            return Ok(HashMap::new());
        }
        let sessions: HashMap<String, (String, calin_proto::SessionStatus)> = self
            .inner
            .store
            .sessions()
            .await?
            .into_iter()
            .map(|session| (session.id, (session.title, session.status)))
            .collect();
        let mut by_item: HashMap<(WorkKind, u32), Vec<LinkedSession>> = HashMap::new();
        for link in links {
            let Some((title, status)) = sessions.get(&link.session_id) else {
                continue;
            };
            by_item
                .entry((link.kind, link.number))
                .or_default()
                .push(LinkedSession {
                    session_id: link.session_id,
                    title: title.clone(),
                    status: *status,
                    origin: link.origin,
                });
        }
        Ok(by_item)
    }

    /// Asks each repo, off the runtime, at most [`GITHUB_PARALLEL`] at a time across every list
    /// being read, and collects the answers in the order the repos were listed.
    pub(super) async fn each_repo<T, F, Fut>(
        &self,
        asked: Vec<Asked>,
        ask: F,
    ) -> Vec<(Repo, Result<T>)>
    where
        T: Send + 'static,
        F: Fn(SessionManager, Asked) -> Fut,
        Fut: std::future::Future<Output = Result<T>> + Send + 'static,
    {
        let mut set = JoinSet::new();
        for (index, one) in asked.iter().cloned().enumerate() {
            let work = ask(self.clone(), one);
            let slots = self.inner.github_slots.clone();
            set.spawn(async move {
                // The semaphore is never closed: a refusal would only mean asking at once.
                let _slot = slots.acquire_owned().await.ok();
                (index, work.await)
            });
        }
        let mut answers: Vec<Option<Result<T>>> = asked.iter().map(|_| None).collect();
        while let Some(joined) = set.join_next().await {
            match joined {
                Ok((index, answer)) => answers[index] = Some(answer),
                Err(err) => tracing::error!(%err, "a repo's GitHub work could not be read"),
            }
        }
        asked
            .into_iter()
            .zip(answers)
            .map(|(one, answer)| {
                let answer = answer.unwrap_or_else(|| {
                    Err(Error::Conflict("GitHub could not be asked".to_owned()))
                });
                (one.repo, answer)
            })
            .collect()
    }

    /// The repos to ask: the one named, or every available one whose
    /// `origin` is on GitHub (all available ones in dry run). Problems that
    /// keep GitHub from answering at all come back as one per repo.
    async fn asked(&self, repo_id: Option<&str>) -> Result<(Vec<Asked>, Vec<RepoProblem>)> {
        if let Some(repo_id) = repo_id {
            return Ok((vec![self.asked_one(repo_id).await?], Vec::new()));
        }
        let asked = self.github_repos().await?;
        if self.inner.registry.dry_run() || asked.is_empty() {
            return Ok((asked, Vec::new()));
        }
        match self.inner.github_problem(true).await {
            Some(reason) => Ok((Vec::new(), unanswered(&asked, &reason))),
            None => Ok((asked, Vec::new())),
        }
    }

    /// Every available repo with a clone whose `origin` is on GitHub; every
    /// available one in dry run.
    async fn github_repos(&self) -> Result<Vec<Asked>> {
        let dry_run = self.inner.registry.dry_run();
        let mut asked = Vec::new();
        for repo in self.inner.repos.list().await {
            if !repo.available || repo.path.is_empty() {
                continue;
            }
            let dir = PathBuf::from(&repo.path);
            let probe = dir.clone();
            let origin = if dry_run {
                Some(None)
            } else {
                blocking(move || Ok(calin_git::github_origin(&probe).ok().map(|(_, name)| name)))
                    .await?
            };
            if let Some(repository) = origin {
                asked.push(Asked {
                    repo,
                    dir,
                    repository,
                });
            }
        }
        Ok(asked)
    }

    /// One repo: `Missing` when unknown, `Conflict` when it has no clone, is
    /// not on GitHub, or `gh` cannot be used.
    async fn asked_one(&self, repo_id: &str) -> Result<Asked> {
        let repo = self.issue_repo(repo_id).await?;
        let (dir, repository) = if self.inner.registry.dry_run() {
            (PathBuf::from(&repo.path), None)
        } else {
            let dir = self.github_dir(&repo).await?;
            blocking(move || calin_git::github_origin(&dir).map_err(from_github))
                .await
                .map_err(|err| named(err, &repo))?
        };
        Ok(Asked {
            repo,
            dir,
            repository,
        })
    }
}

fn no_pull_request(repo: &Repo, number: u32) -> Error {
    Error::Missing(format!("{} has no pull request #{number}", repo.name))
}

/// Each repo, as a problem of the list: GitHub cannot be asked, for `reason`.
fn unanswered(asked: &[Asked], reason: &str) -> Vec<RepoProblem> {
    asked
        .iter()
        .map(|one| RepoProblem {
            repo_id: one.repo.id.clone(),
            name: one.repo.name.clone(),
            problem: format!("GitHub cannot be asked: {reason}"),
        })
        .collect()
}

/// A repo's failure as a problem of the list, which names the repo itself: the name that some
/// failures lead with (`named`) is not said twice.
fn problem(repo: &Repo, err: Error) -> RepoProblem {
    let said = err.to_string();
    let said = said
        .strip_prefix(&format!("{}: ", repo.name))
        .map_or_else(|| said.clone(), str::to_owned);
    RepoProblem {
        repo_id: repo.id.clone(),
        name: repo.name.clone(),
        problem: said,
    }
}
