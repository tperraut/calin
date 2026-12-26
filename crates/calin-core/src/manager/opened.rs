//! Pull requests an agent opened without saying so plainly: through a script or a tool that is
//! no shell, or with an output that lost the address (GitHub work spec, section 1). GitHub says
//! who created a pull request and when; the calls on record say which session did.

use std::collections::{BTreeMap, HashMap};
use std::sync::{Arc, Mutex, MutexGuard, PoisonError};
use std::time::{Duration, Instant};

use calin_git::MyPullRequest;
use calin_proto::{
    AgentStatus, Event, EventBody, Item, ItemContent, LinkOrigin, WorkKind, WorkLink,
};

use super::SessionManager;
use super::watch::backoff;
use crate::clock::now_ms;
use crate::error::{Error, Result};
use crate::store::{LinkFilter, agent_ended};

/// GitHub cuts a creation time to the second, and its clock and this machine's differ a little.
const CLOCK_TOLERANCE_MS: i64 = 2_000;
/// The most pull requests one call can make Calin ask about, whatever it printed.
const MAX_ASKED: usize = 5;
/// How long before a turn a pull request may have been created, and how long before its creation
/// a call may have ended that opened it from the background. Longer than a pause for GitHub's
/// hourly limit, so that a check a restart cut off is made again after it.
const REACH_MS: i64 = 2 * 60 * 60 * 1000;

/// The checks still to make. One runs at a time, so that a burst of calls is no burst of requests.
#[derive(Default)]
pub(super) struct OpenedChecks {
    one_at_a_time: tokio::sync::Mutex<()>,
    owed: Mutex<Owed>,
}

/// One question stands for every turn that waits: what was created since the oldest began.
#[derive(Default)]
struct Owed {
    since: Option<i64>,
    failures: u32,
    retry_at: Option<Instant>,
}

impl OpenedChecks {
    fn owed(&self) -> MutexGuard<'_, Owed> {
        self.owed.lock().unwrap_or_else(PoisonError::into_inner)
    }

    pub(super) fn owe(&self, since: i64) {
        let mut owed = self.owed();
        owed.since = Some(owed.since.map_or(since, |before| before.min(since)));
    }

    fn take_due(&self) -> Option<i64> {
        let mut owed = self.owed();
        if owed.retry_at.is_some_and(|at| at > Instant::now()) {
            return None;
        }
        owed.since.take()
    }

    fn answered(&self) {
        let mut owed = self.owed();
        (owed.failures, owed.retry_at) = (0, None);
    }

    fn failed(&self, since: i64, interval: Duration) {
        self.owe(since);
        let mut owed = self.owed();
        owed.failures = owed.failures.saturating_add(1);
        owed.retry_at = Some(Instant::now() + backoff(interval, owed.failures));
    }
}

/// A finished call whose output names pull requests, as `owner/name` and number, newest first.
struct FinishedCall {
    session_id: String,
    by: CallRef,
    started_at: i64,
    ended_at: i64,
    named: Vec<(String, u32)>,
}

/// The event a link is caused by, and the agent that ran the call.
#[derive(Clone)]
struct CallRef {
    event_id: String,
    agent_id: Option<String>,
}

/// A pull request nobody is known to have opened, in a repo of the catalog.
struct Sought {
    repo_id: String,
    pull: MyPullRequest,
}

/// What a session's calls say of one pull request.
struct Claim {
    session_id: String,
    /// One of its calls ran when the pull request was created.
    running: bool,
    /// One of its calls, or its worktree, names the head branch or the address.
    named: bool,
    /// The call that opened it, if the session did.
    call: Option<CallRef>,
}

impl SessionManager {
    /// The driver saw a call end: what its output names is checked beside the turn.
    pub(super) fn call_ended(&self, completed: &Event, item: &Item, started_at: i64) {
        let ItemContent::Tool {
            output: Some(output),
            ..
        } = &item.content
        else {
            return;
        };
        if self.inner.registry.dry_run() {
            return;
        }
        let mut named = calin_git::pull_requests_in(output);
        if named.is_empty() {
            return;
        }
        named.sort_by_key(|(_, number)| std::cmp::Reverse(*number));
        let call = FinishedCall {
            session_id: completed.session_id.clone(),
            by: CallRef {
                event_id: completed.id.clone(),
                agent_id: completed.agent_id.clone(),
            },
            started_at,
            ended_at: completed.ts,
            named,
        };
        let manager = self.clone();
        tokio::spawn(async move { manager.check_call(call).await });
    }

    /// A turn whose first call began at `since` is over.
    pub(super) fn turn_ended(&self, since: i64) {
        if self.inner.registry.dry_run() {
            return;
        }
        self.inner.opened.owe(since);
        let manager = self.clone();
        tokio::spawn(async move { manager.check_opened().await });
    }

    /// A call that cannot be checked now is left to the check of the turns, which is tried again.
    async fn check_call(&self, call: FinishedCall) {
        let checks = &self.inner.opened;
        let _one = checks.one_at_a_time.lock().await;
        if !self.may_ask_github() {
            checks.owe(call.started_at);
            return;
        }
        if let Err(err) = self.link_opened_by(&call).await {
            tracing::debug!(session = %call.session_id, %err, "could not check the pull requests a call named");
            checks.owe(call.started_at);
        }
    }

    /// Makes the check the ended turns wait for, unless it is too early to ask GitHub (again).
    /// What cannot be read stays owed: the watcher comes back to it.
    pub(super) async fn check_opened(&self) {
        let checks = &self.inner.opened;
        let _one = checks.one_at_a_time.lock().await;
        if !self.may_ask_github() {
            return;
        }
        let Some(since) = checks.take_due() else {
            return;
        };
        match self.link_opened_since(since).await {
            Ok(()) => checks.answered(),
            Err(err) => {
                tracing::debug!(%err, "could not look for the pull requests of the ended turns");
                checks.failed(since, self.inner.config.pull_request_poll);
            }
        }
    }

    fn may_ask_github(&self) -> bool {
        let board = &self.inner.board;
        !board.paused() && board.stretched_for().is_zero()
    }

    /// The output only says which numbers to ask about: the author and the time of creation
    /// GitHub answers decide.
    async fn link_opened_by(&self, call: &FinishedCall) -> Result<()> {
        let slugs = self.catalog_slugs().await;
        let links = self.pull_request_links().await?;
        for (repo_id, numbers) in wanted(call, &slugs, &links) {
            for pull in self.pulls_by_number(repo_id, &numbers).await? {
                let repository = pull.repository.as_deref().unwrap_or_default();
                let in_repo = slugs.get(&repository.to_ascii_lowercase());
                let ran = pull
                    .created_at
                    .is_some_and(|at| ran_at(at, call.started_at, Some(call.ended_at)));
                if in_repo.map(String::as_str) != Some(repo_id)
                    || !ran
                    || !self.is_viewer(pull.author.as_deref()).await?
                {
                    continue;
                }
                let link = opened_link(
                    &call.session_id,
                    repo_id,
                    (pull.number, pull.url, pull.title),
                    pull.branch,
                );
                self.record_opened(link, &call.by).await?;
            }
        }
        Ok(())
    }

    async fn is_viewer(&self, author: Option<&str>) -> Result<bool> {
        let viewer = self.inner.github_viewer().await.ok_or_else(|| {
            Error::Conflict("GitHub did not say who is signed in to `gh`".to_owned())
        })?;
        Ok(author.is_some_and(|author| author.eq_ignore_ascii_case(&viewer)))
    }

    async fn link_opened_since(&self, since: i64) -> Result<()> {
        let slugs = self.catalog_slugs().await;
        if slugs.is_empty() {
            return Ok(());
        }
        let mine = self.my_pull_requests().await?;
        let links = self.pull_request_links().await?;
        let sought: Arc<[Sought]> = mine
            .into_iter()
            .filter(|pull| pull.created_at >= since - REACH_MS)
            .filter_map(|pull| {
                let repo_id = slugs.get(&pull.repository)?.clone();
                let opened = links.iter().any(|link| {
                    link.origin == LinkOrigin::Opened && is_link_to(link, &repo_id, pull.number)
                });
                (!opened).then_some(Sought { repo_id, pull })
            })
            .collect();
        if sought.is_empty() {
            return Ok(());
        }
        let claims = self.claims(&sought).await?;
        for (one, claims) in sought.iter().zip(claims) {
            self.link_claimed(one, claims).await?;
        }
        Ok(())
    }

    /// Who may have opened each pull request, from the logs of the sessions active around it.
    async fn claims(&self, sought: &Arc<[Sought]>) -> Result<Vec<Vec<Claim>>> {
        let mut claims: Vec<Vec<Claim>> = sought.iter().map(|_| Vec::new()).collect();
        for session in self.inner.store.sessions().await? {
            let active = sought.iter().any(|one| {
                let at = one.pull.created_at;
                session.created_at <= at + CLOCK_TOLERANCE_MS && session.updated_at >= at - REACH_MS
            });
            if !active {
                continue;
            }
            let reader = CallReader::new(Arc::clone(sought));
            let read = self
                .inner
                .store
                .fold_log(&session.id, session.head_seq, reader, CallReader::read)
                .await;
            match read {
                Ok(reader) => {
                    for (claims, found) in claims.iter_mut().zip(reader.finish()) {
                        claims.extend(found.map(|found| found.of(&session.id)));
                    }
                }
                Err(err) => {
                    tracing::warn!(session = %session.id, %err, "could not read the session's calls");
                }
            }
        }
        for (one, claims) in sought.iter().zip(&mut claims) {
            self.claim_by_worktree(one, claims).await?;
        }
        Ok(claims)
    }

    /// A session whose worktree is on the head branch names it, whatever its calls say.
    async fn claim_by_worktree(&self, one: &Sought, claims: &mut Vec<Claim>) -> Result<()> {
        let store = &self.inner.store;
        let on_branch = store
            .sessions_on_branch(&one.repo_id, &one.pull.branch)
            .await?;
        for session_id in on_branch {
            match claims.iter_mut().find(|one| one.session_id == session_id) {
                Some(claim) => claim.named = true,
                None => claims.push(Claim {
                    session_id,
                    running: false,
                    named: true,
                    call: None,
                }),
            }
        }
        Ok(())
    }

    async fn link_claimed(&self, one: &Sought, claims: Vec<Claim>) -> Result<()> {
        let pull = &one.pull;
        let several = claims.iter().filter(|claim| claim.named).count() > 1;
        let Some(claim) = opener(claims) else {
            if several {
                tracing::info!(url = %pull.url, "several sessions may have opened the pull request: linked to none");
            }
            return Ok(());
        };
        // On its branch without a call that opened it: the lists link it by its branch.
        let Some(call) = claim.call else {
            return Ok(());
        };
        let link = opened_link(
            &claim.session_id,
            &one.repo_id,
            (pull.number, pull.url.clone(), pull.title.clone()),
            (!pull.from_fork).then(|| pull.branch.clone()),
        );
        self.record_opened(link, &call).await
    }

    async fn record_opened(&self, link: WorkLink, call: &CallRef) -> Result<()> {
        let (agent_id, cause) = (call.agent_id.clone(), Some(call.event_id.clone()));
        self.record_link(link, agent_id, cause).await?;
        Ok(())
    }

    async fn pull_request_links(&self) -> Result<Vec<WorkLink>> {
        let filter = LinkFilter {
            kind: Some(WorkKind::PullRequest),
            ..LinkFilter::default()
        };
        self.inner.store.links(filter).await
    }
}

/// The numbers to look up per catalog repo: what the call named and nobody is known to have
/// opened, nor its own session is linked to.
fn wanted<'a>(
    call: &FinishedCall,
    slugs: &'a HashMap<String, String>,
    links: &[WorkLink],
) -> BTreeMap<&'a str, Vec<u32>> {
    let settled = |repo_id: &str, number| {
        links.iter().any(|link| {
            is_link_to(link, repo_id, number)
                && (link.origin == LinkOrigin::Opened || link.session_id == call.session_id)
        })
    };
    let mut wanted: BTreeMap<&str, Vec<u32>> = BTreeMap::new();
    call.named
        .iter()
        .filter_map(|(repository, number)| Some((slugs.get(repository)?.as_str(), *number)))
        .filter(|(repo_id, number)| !settled(repo_id, *number))
        .take(MAX_ASKED)
        .for_each(|(repo_id, number)| wanted.entry(repo_id).or_default().push(number));
    wanted
}

fn is_link_to(link: &WorkLink, repo_id: &str, number: u32) -> bool {
    link.repo_id == repo_id && link.number == number
}

fn opened_link(
    session_id: &str,
    repo_id: &str,
    (number, url, title): (u32, String, String),
    branch: Option<String>,
) -> WorkLink {
    WorkLink {
        session_id: session_id.to_owned(),
        repo_id: repo_id.to_owned(),
        kind: WorkKind::PullRequest,
        number,
        url,
        title,
        origin: LinkOrigin::Opened,
        branch,
        linked_at: now_ms(),
    }
}

fn ran_at(at: i64, started: i64, ended: Option<i64>) -> bool {
    at >= started - CLOCK_TOLERANCE_MS && ended.is_none_or(|end| at <= end + CLOCK_TOLERANCE_MS)
}

/// The one session that names the pull request. Of several, the one with a call running at its
/// creation. A running call alone is no claim: the user opens pull requests by hand meanwhile.
fn opener(mut claims: Vec<Claim>) -> Option<Claim> {
    claims.retain(|claim| claim.named);
    if claims.len() > 1 {
        claims.retain(|claim| claim.running);
    }
    claims.pop().filter(|_| claims.is_empty())
}

/// Reads a session's log for the calls that may have opened the pull requests sought.
struct CallReader {
    sought: Arc<[Sought]>,
    running: HashMap<String, StartedCall>,
    found: Vec<Option<Found>>,
}

struct StartedCall {
    at: i64,
    by: CallRef,
    item: Item,
}

struct Found {
    running: bool,
    named: bool,
    /// How well the call explains the pull request; the innermost of nested calls starts last.
    rank: (bool, bool, i64),
    call: CallRef,
}

impl Found {
    fn of(self, session_id: &str) -> Claim {
        Claim {
            session_id: session_id.to_owned(),
            running: self.running,
            named: self.named,
            call: Some(self.call),
        }
    }
}

impl CallReader {
    fn new(sought: Arc<[Sought]>) -> Self {
        let found = sought.iter().map(|_| None).collect();
        Self {
            sought,
            running: HashMap::new(),
            found,
        }
    }

    fn read(&mut self, event: Event) {
        let by = CallRef {
            event_id: event.id,
            agent_id: event.agent_id,
        };
        match event.body {
            EventBody::ItemStarted { item } if is_call(&item) => {
                let at = event.ts;
                self.running
                    .insert(item.id.clone(), StartedCall { at, by, item });
            }
            EventBody::ItemCompleted { item } if is_call(&item) => {
                let at = self.running.remove(&item.id).map_or(event.ts, |c| c.at);
                self.call(StartedCall { at, by, item }, Some(event.ts));
            }
            // An agent that rests or is gone runs none of the calls it never completed.
            EventBody::AgentStatus { status }
                if status == AgentStatus::Idle || agent_ended(status) =>
            {
                let cut: Vec<StartedCall> = self
                    .running
                    .extract_if(|_, call| call.by.agent_id == by.agent_id)
                    .map(|(_, call)| call)
                    .collect();
                for call in cut {
                    self.call(call, Some(event.ts));
                }
            }
            _ => {}
        }
    }

    fn call(&mut self, call: StartedCall, ended: Option<i64>) {
        for (one, found) in self.sought.iter().zip(&mut self.found) {
            let created = one.pull.created_at;
            let running = ran_at(created, call.at, ended);
            let before = (created - REACH_MS..=created + CLOCK_TOLERANCE_MS).contains(&call.at);
            let named = before && names(&call.item, &one.pull);
            if !running && !named {
                continue;
            }
            let rank = (running, named, call.at);
            match found {
                Some(found) => {
                    found.running |= running;
                    found.named |= named;
                    if rank > found.rank {
                        (found.rank, found.call) = (rank, call.by.clone());
                    }
                }
                None => {
                    *found = Some(Found {
                        running,
                        named,
                        rank,
                        call: call.by.clone(),
                    });
                }
            }
        }
    }

    fn finish(mut self) -> Vec<Option<Found>> {
        for (_, call) in std::mem::take(&mut self.running) {
            self.call(call, None);
        }
        self.found
    }
}

pub(super) fn is_call(item: &Item) -> bool {
    matches!(item.content, ItemContent::Tool { .. })
}

/// Whether what the call was given or printed has the pull request's address or head branch.
fn names(item: &Item, pull: &MyPullRequest) -> bool {
    let ItemContent::Tool { input, output, .. } = &item.content else {
        return false;
    };
    let in_text = |text: &str| {
        names_branch(text, &pull.branch)
            || calin_git::pull_requests_in(text)
                .iter()
                .any(|(name, number)| *name == pull.repository && *number == pull.number)
    };
    output.as_deref().is_some_and(in_text) || any_string(input, &in_text)
}

fn any_string(value: &serde_json::Value, test: &impl Fn(&str) -> bool) -> bool {
    match value {
        serde_json::Value::String(text) => test(text),
        serde_json::Value::Array(list) => list.iter().any(|one| any_string(one, test)),
        serde_json::Value::Object(map) => map.values().any(|one| any_string(one, test)),
        _ => false,
    }
}

/// Whether `branch` stands in `text` as a whole name, not as a part of a longer one.
fn names_branch(text: &str, branch: &str) -> bool {
    let in_name = |c: char| c.is_alphanumeric() || matches!(c, '-' | '_' | '/');
    !branch.is_empty()
        && text.match_indices(branch).any(|(at, found)| {
            let (before, after) = (&text[..at], &text[at + found.len()..]);
            let begins = !before.ends_with(|c| in_name(c) || c == '.')
                || before.ends_with("origin/")
                || before.ends_with("refs/heads/");
            begins && !after.starts_with(in_name)
        })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_branch_is_named_as_a_whole_word_only() {
        for text in [
            "gh pr create --head tp/fix --fill",
            "git push origin HEAD:tp/fix",
            "branch=tp/fix\ncommit=1",
            "git push origin 'tp/fix'",
            "origin/tp/fix",
            "HEAD:refs/heads/tp/fix",
            "on tp/fix.",
        ] {
            assert!(names_branch(text, "tp/fix"), "{text}");
        }
        for text in [
            "tp/fix-2",
            "my-tp/fix",
            "http/tp/fix",
            "tp/fixed",
            "tp/fix/2",
        ] {
            assert!(!names_branch(text, "tp/fix"), "{text}");
        }
        assert!(!names_branch("anything", ""));
    }

    #[test]
    fn a_creation_counts_within_the_call_and_the_tolerance() {
        let ran = |at| ran_at(at, 10_000, Some(20_000));
        assert!(ran(8_000) && ran(15_000) && ran(22_000));
        assert!(!ran(7_999) && !ran(22_001));
        assert!(ran_at(99_000, 10_000, None), "still running");
    }

    #[test]
    fn a_claim_names_the_pull_request_and_a_running_call_decides_between_several() {
        let claim = |session: &str, running, named| Claim {
            session_id: session.to_owned(),
            running,
            named,
            call: None,
        };
        let of = |claims| opener(claims).map(|claim| claim.session_id);
        assert_eq!(of(vec![]), None);
        assert_eq!(of(vec![claim("a", true, false)]), None);
        assert_eq!(of(vec![claim("a", false, true)]).as_deref(), Some("a"));
        let named = vec![claim("a", true, false), claim("b", false, true)];
        assert_eq!(of(named).as_deref(), Some("b"));
        let running = vec![claim("a", false, true), claim("b", true, true)];
        assert_eq!(of(running).as_deref(), Some("b"));
        for running in [true, false] {
            let same = vec![claim("a", running, true), claim("b", running, true)];
            assert_eq!(of(same), None);
        }
    }

    #[test]
    fn owed_checks_become_one_and_a_failed_one_waits() {
        let checks = OpenedChecks::default();
        assert_eq!(checks.take_due(), None);
        checks.owe(20);
        checks.owe(10);
        checks.owe(30);
        assert_eq!(checks.take_due(), Some(10));
        checks.failed(10, Duration::from_secs(60));
        checks.owe(40);
        assert_eq!(checks.take_due(), None, "asked again later");
        checks.answered();
        assert_eq!(checks.take_due(), Some(10));
        assert_eq!(checks.take_due(), None);
    }
}
