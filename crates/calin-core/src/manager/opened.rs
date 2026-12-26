//! Pull requests an agent opened without saying so plainly: through a script or a tool that is
//! no shell, or with an output that lost the address (GitHub work spec, section 1). GitHub says
//! who created a pull request and when; the calls on record say which session did.

use std::collections::HashMap;
use std::path::Path;
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, Mutex, MutexGuard, PoisonError};
use std::time::{Duration, Instant};

use calin_git::{MyPullRequest, Opening};
use calin_proto::{
    AgentStatus, Event, EventBody, Item, ItemContent, ItemStatus, LinkOrigin, RepoMode, Session,
    ToolKind, WorkKind, WorkLink,
};

use super::SessionManager;
use super::watch::backoff;
use crate::clock::now_ms;
use crate::error::Result;
use crate::repos::blocking;
use crate::store::{LinkFilter, agent_ended};

/// GitHub cuts a creation time to the second, and its clock and this machine's differ a little.
const CLOCK_TOLERANCE_MS: i64 = 2_000;
/// How long before a turn a pull request may have been created, and how long before its creation
/// a call may have ended that opened it from the background. Longer than a pause for GitHub's
/// hourly limit, so that a look a restart cut off is made again after it.
const REACH_MS: i64 = 2 * 60 * 60 * 1000;

/// The looks still to make. One is made at a time, and at most one task waits to make the next.
#[derive(Default)]
pub(super) struct OpenedChecks {
    one_at_a_time: tokio::sync::Mutex<()>,
    waiting: AtomicBool,
    owed: Mutex<Owed>,
}

/// Each look finds what was created since a time: one stands for every turn that waits.
#[derive(Default)]
struct Owed {
    since: Option<i64>,
    /// A look that found no answer, and when to make it again. New turns do not wait for it.
    again: Option<(i64, Instant)>,
    failures: u32,
}

impl Owed {
    fn again_due(&self) -> bool {
        self.again.is_some_and(|(_, at)| at <= Instant::now())
    }
}

impl OpenedChecks {
    fn owed(&self) -> MutexGuard<'_, Owed> {
        self.owed.lock().unwrap_or_else(PoisonError::into_inner)
    }

    pub(super) fn owe(&self, since: i64) {
        let mut owed = self.owed();
        owed.since = Some(owed.since.map_or(since, |before| before.min(since)));
    }

    fn is_due(&self) -> bool {
        let owed = self.owed();
        owed.since.is_some() || owed.again_due()
    }

    fn take_due(&self) -> Option<i64> {
        let mut owed = self.owed();
        let again = if owed.again_due() {
            owed.again.take()
        } else {
            None
        };
        let again = again.map(|(since, _)| since);
        owed.since.take().into_iter().chain(again).min()
    }

    fn answered(&self) {
        let mut owed = self.owed();
        if owed.again.is_none() {
            owed.failures = 0;
        }
    }

    fn ask_again(&self, since: i64, interval: Duration) {
        let mut owed = self.owed();
        let since = owed.again.map_or(since, |(before, _)| before.min(since));
        owed.failures = owed.failures.saturating_add(1);
        owed.again = Some((since, Instant::now() + backoff(interval, owed.failures)));
    }
}

/// What came of a look at GitHub.
enum Look {
    Done,
    /// The limit or the budget kept it from asking.
    NotAsked,
    /// A session's log or worktree could not be read, which may decide a pull request created
    /// then or later.
    Undecided(i64),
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

impl Sought {
    fn concerns(&self, session: &Session) -> bool {
        let at = self.pull.created_at;
        session.created_at <= at + CLOCK_TOLERANCE_MS && session.updated_at >= at - REACH_MS
    }
}

/// A session whose calls or worktree name a pull request.
struct Claim {
    session_id: String,
    /// One of its calls is an explicit creation of it.
    created: bool,
    /// One of its calls that may open a pull request ran at the creation.
    running: bool,
    /// The call that opened it, if the session did.
    call: Option<CallRef>,
}

impl SessionManager {
    /// The driver saw a call end: an address in its output is worth a look before the turn ends.
    pub(super) fn call_ended(&self, item: &Item, started_at: i64) {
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
        let named = calin_git::pull_requests_in(output);
        if named.is_empty() || !opening_of(item).may_open() {
            return;
        }
        let manager = self.clone();
        tokio::spawn(async move {
            if manager.may_be_new(&named).await {
                manager.look_for_opened(started_at);
            }
        });
    }

    /// A turn whose first call began at `since` is over.
    pub(super) fn turn_ended(&self, since: i64) {
        if !self.inner.registry.dry_run() {
            self.look_for_opened(since);
        }
    }

    fn look_for_opened(&self, since: i64) {
        self.inner.opened.owe(since);
        self.wake_opened();
    }

    /// Has the looks that are due made beside the caller.
    pub(super) fn wake_opened(&self) {
        let checks = &self.inner.opened;
        if checks.is_due() && !checks.waiting.swap(true, Ordering::SeqCst) {
            let manager = self.clone();
            tokio::spawn(async move { manager.check_opened().await });
        }
    }

    /// Makes the looks that are due, unless GitHub may not be asked now. What finds no answer
    /// stays owed: the watcher's loop wakes this again.
    pub(super) async fn check_opened(&self) {
        let checks = &self.inner.opened;
        let interval = self.inner.config.pull_request_poll;
        let _one = checks.one_at_a_time.lock().await;
        checks.waiting.store(false, Ordering::SeqCst);
        while self.inner.board.may_ask() {
            let Some(since) = checks.take_due() else {
                return;
            };
            match self.link_opened_since(since).await {
                Ok(Look::Done) => checks.answered(),
                Ok(Look::NotAsked) => return checks.owe(since),
                Ok(Look::Undecided(from)) => checks.ask_again(from, interval),
                Err(err) => {
                    tracing::debug!(%err, "could not look for the pull requests agents opened");
                    checks.ask_again(since, interval);
                }
            }
        }
    }

    /// Whether one of the pull requests `named` is of a catalog repo and opened by nobody known.
    async fn may_be_new(&self, named: &[(String, u32)]) -> bool {
        let slugs = self.catalog_slugs().await;
        // A store that cannot answer says so to the look, which is made again.
        let links = self.opened_links().await.unwrap_or_default();
        named.iter().any(|(repository, number)| {
            slugs
                .get(repository)
                .is_some_and(|repo_id| !is_opened(&links, repo_id, *number))
        })
    }

    async fn link_opened_since(&self, since: i64) -> Result<Look> {
        let slugs = self.catalog_slugs().await;
        if slugs.is_empty() {
            return Ok(Look::Done);
        }
        let Some(mine) = self.my_pull_requests().await? else {
            return Ok(Look::NotAsked);
        };
        let links = self.opened_links().await?;
        let sought: Arc<[Sought]> = mine
            .into_iter()
            .filter(|pull| pull.created_at >= since - REACH_MS)
            .filter_map(|pull| {
                let repo_id = slugs.get(&pull.repository)?.clone();
                (!is_opened(&links, &repo_id, pull.number)).then_some(Sought { repo_id, pull })
            })
            .collect();
        if sought.is_empty() {
            return Ok(Look::Done);
        }
        let mut undecided = Vec::new();
        for (one, claims) in sought.iter().zip(self.claims(&sought).await?) {
            match claims {
                Some(claims) => self.link_claimed(one, claims).await?,
                None => undecided.push(one.pull.created_at),
            }
        }
        Ok(worth_asking_again(&undecided, now_ms()).map_or(Look::Done, Look::Undecided))
    }

    /// Who may have opened each pull request, from the sessions active around it: `None` when
    /// one of them cannot be read, since it may be the one.
    async fn claims(&self, sought: &Arc<[Sought]>) -> Result<Vec<Option<Vec<Claim>>>> {
        let mut claims: Vec<Option<Vec<Claim>>> = sought.iter().map(|_| Some(Vec::new())).collect();
        for session in self.inner.store.sessions().await? {
            if !sought.iter().any(|one| one.concerns(&session)) {
                continue;
            }
            let read = self.evidence_of(&session, sought).await;
            if let Err(err) = &read {
                tracing::warn!(session = %session.id, %err, "could not read what the session opened");
            }
            let mut found = read.ok().map(Vec::into_iter);
            for (one, claims) in sought.iter().zip(&mut claims) {
                let evidence = found.as_mut().and_then(Iterator::next);
                if !one.concerns(&session) {
                    continue;
                }
                match evidence {
                    Some(evidence) => {
                        if let Some(claims) = claims {
                            claims.extend(evidence.claim(&session.id));
                        }
                    }
                    None => *claims = None,
                }
            }
        }
        Ok(claims)
    }

    /// What the session's log and worktrees say of each pull request.
    async fn evidence_of(
        &self,
        session: &Session,
        sought: &Arc<[Sought]>,
    ) -> Result<Vec<Evidence>> {
        let store = &self.inner.store;
        let reader = CallReader::new(Arc::clone(sought));
        let reader = store
            .fold_log(&session.id, session.head_seq, reader, CallReader::read)
            .await?;
        let mut found = reader.finish();
        for repo in store.session(&session.id).await?.repos {
            // A clone the user works in too says nothing of who is on its branch.
            if repo.mode != RepoMode::Write || !sought.iter().any(|one| one.repo_id == repo.repo_id)
            {
                continue;
            }
            let path = repo.path;
            let now_on = blocking(move || {
                let path = Path::new(&path);
                if path.exists() {
                    Ok(calin_git::current_branch(path)?)
                } else {
                    Ok(None)
                }
            })
            .await?;
            for (one, evidence) in sought.iter().zip(&mut found) {
                let branch = Some(&one.pull.branch);
                evidence.named |= one.repo_id == repo.repo_id
                    && !one.pull.from_fork
                    && (branch == repo.branch.as_ref() || branch == now_on.as_ref());
            }
        }
        Ok(found)
    }

    async fn link_claimed(&self, one: &Sought, claims: Vec<Claim>) -> Result<()> {
        let pull = &one.pull;
        let several = claims.len() > 1;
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
        let link = WorkLink {
            session_id: claim.session_id,
            repo_id: one.repo_id.clone(),
            kind: WorkKind::PullRequest,
            number: pull.number,
            url: pull.url.clone(),
            title: pull.title.clone(),
            origin: LinkOrigin::Opened,
            branch: (!pull.from_fork).then(|| pull.branch.clone()),
            linked_at: now_ms(),
        };
        self.record_link(link, call.agent_id, Some(call.event_id))
            .await?;
        Ok(())
    }

    async fn opened_links(&self) -> Result<Vec<WorkLink>> {
        let filter = LinkFilter {
            kind: Some(WorkKind::PullRequest),
            ..LinkFilter::default()
        };
        let mut links = self.inner.store.links(filter).await?;
        links.retain(|link| link.origin == LinkOrigin::Opened);
        Ok(links)
    }
}

fn is_opened(opened: &[WorkLink], repo_id: &str, number: u32) -> bool {
    opened
        .iter()
        .any(|link| link.repo_id == repo_id && link.number == number)
}

/// From when to look again for the pull requests that stayed undecided. One older than the reach
/// is given up: a log that stays broken does not cost requests forever.
fn worth_asking_again(undecided: &[i64], now: i64) -> Option<i64> {
    undecided
        .iter()
        .copied()
        .filter(|created_at| *created_at >= now - REACH_MS)
        .min()
}

fn ran_at(at: i64, started: i64, ended: Option<i64>) -> bool {
    at >= started - CLOCK_TOLERANCE_MS && ended.is_none_or(|end| at <= end + CLOCK_TOLERANCE_MS)
}

/// The one session that opened it: an explicit creation comes first, then a call that ran at the
/// creation, and what several sessions can say decides nothing.
fn opener(claims: Vec<Claim>) -> Option<Claim> {
    let strength = |claim: &Claim| (claim.created, claim.running);
    let strongest = claims.iter().map(strength).max()?;
    let mut best = claims
        .into_iter()
        .filter(|claim| strength(claim) == strongest);
    best.next().filter(|_| best.next().is_none())
}

/// Reads a session's log for the calls that may have opened the pull requests sought.
struct CallReader {
    sought: Arc<[Sought]>,
    running: HashMap<String, StartedCall>,
    calls: Vec<Call>,
    /// How many pull requests are linked as opened by the call of each event.
    accounted: HashMap<String, usize>,
}

struct StartedCall {
    at: i64,
    by: CallRef,
    item: Item,
}

/// A call that ran, or began, around the creation of a pull request sought.
struct Call {
    at: i64,
    ended: Option<i64>,
    failed: bool,
    by: CallRef,
    /// The event it began with: a link made while it ran is caused by that one.
    started: Option<String>,
    says: Says,
}

impl Call {
    fn ran(&self, one: &Sought) -> bool {
        ran_at(one.pull.created_at, self.at, self.ended)
    }

    /// It ran then, or may have left something in the background that did.
    fn is_near(&self, one: &Sought) -> bool {
        is_near(one, self.at, self.ended)
    }

    /// Which of the pull requests its creations made. Each made one at most: those `accounted`
    /// for made another, and what more of them fit than are left is no evidence.
    fn made(&self, sought: &[Sought], accounted: usize) -> Vec<bool> {
        let creations = &self.says.opening.creations;
        let left = creations.len().saturating_sub(accounted);
        let mut made: Vec<bool> = sought
            .iter()
            .map(|one| {
                let pull = &one.pull;
                let printed = self.says.printed_addresses.is_empty() || self.says.prints(pull);
                let ran = self.ran(one);
                printed
                    && self.is_near(one)
                    && creations.iter().any(|creation| {
                        (ran || (creation.head.is_some() && !self.failed)) && creation.fits(pull)
                    })
            })
            .collect();
        let count = |made: &[bool]| made.iter().filter(|one| **one).count();
        if count(&made) > left {
            for (one, made) in sought.iter().zip(&mut made) {
                *made &= self.ran(one);
            }
        }
        if count(&made) > left {
            made.fill(false);
        }
        made
    }
}

/// What a session says of one pull request.
#[derive(Default)]
struct Evidence {
    named: bool,
    /// By a creation: one that names no head is no claim until the session names the branch.
    created: bool,
    running: bool,
    /// The call that explains it best, and how well: the innermost of nested calls starts last.
    call: Option<((bool, bool, bool, i64), CallRef)>,
}

impl Evidence {
    /// `made`: one of the call's creations is of this pull request, as far as it says.
    fn add(&mut self, call: &Call, one: &Sought, made: bool) {
        let (says, pull) = (&call.says, &one.pull);
        let ran = call.ran(one);
        let may_be_it = made || says.opening.unknown;
        let named = (made && says.names_head(pull))
            || says.names_branch(pull)
            || (ran && may_be_it && says.prints(pull));
        self.named |= named;
        self.created |= made;
        self.running |= ran && may_be_it;
        let rank = (made, ran, named, call.at);
        if may_be_it && (ran || named) && self.call.as_ref().is_none_or(|(best, _)| rank > *best) {
            self.call = Some((rank, call.by.clone()));
        }
    }

    fn claim(self, session_id: &str) -> Option<Claim> {
        self.named.then(|| Claim {
            session_id: session_id.to_owned(),
            created: self.created,
            running: self.running,
            call: self.call.map(|(_, call)| call),
        })
    }
}

impl CallReader {
    fn new(sought: Arc<[Sought]>) -> Self {
        Self {
            sought,
            running: HashMap::new(),
            calls: Vec::new(),
            accounted: HashMap::new(),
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
                let started = self.running.remove(&item.id);
                let at = started.as_ref().map_or(event.ts, |call| call.at);
                let started = started.map(|call| call.by.event_id);
                self.call(StartedCall { at, by, item }, started, Some(event.ts));
            }
            EventBody::WorkLinked { link }
                if link.kind == WorkKind::PullRequest && link.origin == LinkOrigin::Opened =>
            {
                if let Some(call) = event.parent_id {
                    *self.accounted.entry(call).or_default() += 1;
                }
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
                    self.call(call, None, Some(event.ts));
                }
            }
            _ => {}
        }
    }

    fn call(&mut self, call: StartedCall, started: Option<String>, ended: Option<i64>) {
        let StartedCall { at, by, item } = call;
        if self.sought.iter().any(|one| is_near(one, at, ended)) {
            self.calls.push(Call {
                at,
                ended,
                failed: item.status == ItemStatus::Failed,
                by,
                started,
                says: Says::of(&item),
            });
        }
    }

    fn finish(mut self) -> Vec<Evidence> {
        for (_, call) in std::mem::take(&mut self.running) {
            self.call(call, None, None);
        }
        let mut found: Vec<Evidence> = self.sought.iter().map(|_| Evidence::default()).collect();
        for call in self.calls {
            let events = [Some(&call.by.event_id), call.started.as_ref()];
            let accounted = events.into_iter().flatten();
            let accounted = accounted
                .filter_map(|event| self.accounted.get(event))
                .sum();
            let made = call.made(&self.sought, accounted);
            for ((one, found), made) in self.sought.iter().zip(&mut found).zip(made) {
                if call.is_near(one) {
                    found.add(&call, one, made);
                }
            }
        }
        found
    }
}

fn is_near(one: &Sought, started: i64, ended: Option<i64>) -> bool {
    let created = one.pull.created_at;
    ran_at(created, started, ended)
        || (created - REACH_MS..=created + CLOCK_TOLERANCE_MS).contains(&started)
}

pub(super) fn is_call(item: &Item) -> bool {
    matches!(item.content, ItemContent::Tool { .. })
}

/// What a call was given and printed, read once for every pull request sought.
struct Says {
    opening: Opening,
    printed_branches: Vec<String>,
    printed_addresses: Vec<(String, u32)>,
}

impl Says {
    fn of(item: &Item) -> Self {
        let opening = opening_of(item);
        let output = match &item.content {
            ItemContent::Tool {
                output: Some(output),
                ..
            } if opening.speaks() => output.as_str(),
            _ => "",
        };
        Self {
            opening,
            printed_branches: calin_git::branches_printed(output),
            printed_addresses: calin_git::pull_requests_in(output),
        }
    }

    fn names_head(&self, pull: &MyPullRequest) -> bool {
        let mut creations = self.opening.creations.iter();
        creations.any(|creation| creation.head.is_some() && creation.fits(pull))
    }

    /// The branches of a fork have the names of the repo's own: only a creation tells them apart.
    fn names_branch(&self, pull: &MyPullRequest) -> bool {
        !pull.from_fork
            && self
                .opening
                .branches
                .iter()
                .chain(&self.printed_branches)
                .any(|branch| *branch == pull.branch)
    }

    fn prints(&self, pull: &MyPullRequest) -> bool {
        self.printed_addresses
            .iter()
            .any(|(repository, number)| *repository == pull.repository && *number == pull.number)
    }
}

/// What a call has to do with opening a pull request: of a shell call its command says it, of a
/// tool of another server its name and its `head` argument.
fn opening_of(item: &Item) -> Opening {
    let ItemContent::Tool {
        name,
        tool_kind,
        input,
        ..
    } = &item.content
    else {
        return Opening::default();
    };
    let text = |key: &str| input.get(key).and_then(|value| value.as_str());
    match (tool_kind, text("command")) {
        (ToolKind::Execute, Some(command)) => calin_git::opening_of(command),
        (ToolKind::Execute | ToolKind::Other, _) => {
            let tool = name.rsplit("__").next().unwrap_or(name);
            let reads = ["get", "list", "read", "search", "view", "fetch"]
                .iter()
                .any(|verb| tool.starts_with(verb));
            Opening {
                unknown: !reads,
                branches: text("head")
                    .filter(|_| !reads)
                    .map(str::to_owned)
                    .into_iter()
                    .collect(),
                ..Opening::default()
            }
        }
        // A delegation reports what others did: their own calls are on record.
        _ => Opening::default(),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_creation_counts_within_the_call_and_the_tolerance() {
        let ran = |at| ran_at(at, 10_000, Some(20_000));
        assert!(ran(8_000) && ran(15_000) && ran(22_000));
        assert!(!ran(7_999) && !ran(22_001));
        assert!(ran_at(99_000, 10_000, None), "still running");
    }

    #[test]
    fn an_explicit_creation_comes_first_then_a_running_call_and_a_tie_decides_nothing() {
        let claim = |session: &str, created, running| Claim {
            session_id: session.to_owned(),
            created,
            running,
            call: None,
        };
        let of = |claims| opener(claims).map(|claim| claim.session_id);
        assert_eq!(of(vec![]), None);
        assert_eq!(of(vec![claim("a", false, false)]).as_deref(), Some("a"));
        let created = vec![claim("a", false, true), claim("b", true, false)];
        assert_eq!(of(created).as_deref(), Some("b"));
        let running = vec![claim("a", false, false), claim("b", false, true)];
        assert_eq!(of(running).as_deref(), Some("b"));
        for (created, running) in [(true, true), (true, false), (false, true), (false, false)] {
            let same = vec![claim("a", created, running), claim("b", created, running)];
            assert_eq!(of(same), None);
        }
    }

    #[test]
    fn owed_looks_become_one_and_one_without_an_answer_waits_alone() {
        let checks = OpenedChecks::default();
        assert_eq!(checks.take_due(), None);
        checks.owe(20);
        checks.owe(10);
        checks.owe(30);
        assert_eq!(checks.take_due(), Some(10));
        checks.ask_again(10, Duration::from_secs(60));
        assert!(!checks.is_due(), "asked again later");
        checks.owe(40);
        assert_eq!(
            checks.take_due(),
            Some(40),
            "a new turn does not wait for it"
        );
        checks.answered();
        assert_eq!(checks.owed().failures, 1, "that one still has no answer");
        checks.owed().again = Some((10, Instant::now()));
        checks.owe(50);
        assert_eq!(checks.take_due(), Some(10));
        checks.answered();
        assert_eq!(checks.owed().failures, 0);
        assert!(!checks.is_due());
    }

    #[test]
    fn an_undecided_pull_request_is_given_up_once_it_is_old() {
        let now = 10 * REACH_MS;
        assert_eq!(worth_asking_again(&[], now), None);
        assert_eq!(worth_asking_again(&[now - REACH_MS - 1], now), None);
        let some = [now - 1, now - REACH_MS, now - 2 * REACH_MS];
        assert_eq!(worth_asking_again(&some, now), Some(now - REACH_MS));
    }

    #[test]
    fn a_tool_that_reads_or_delegates_opens_nothing() {
        let may_open = |name: &str, tool_kind| {
            let content = ItemContent::Tool {
                name: name.to_owned(),
                tool_kind,
                title: String::new(),
                input: serde_json::json!({}),
                output: None,
                locations: Vec::new(),
            };
            let item = Item {
                id: "call".to_owned(),
                status: ItemStatus::Completed,
                content,
            };
            opening_of(&item).may_open()
        };
        assert!(may_open(
            "mcp__github__create_pull_request",
            ToolKind::Other
        ));
        assert!(!may_open(
            "mcp__github__list_pull_requests",
            ToolKind::Other
        ));
        assert!(!may_open("WebFetch", ToolKind::Fetch));
        assert!(!may_open("Agent", ToolKind::Task));
    }
}
