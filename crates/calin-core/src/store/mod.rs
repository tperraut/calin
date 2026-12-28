//! The store: an SQLite index at `<home>/calin.db` and one append-only NDJSON
//! log per session. See the invariants in `AGENTS.md`: append-only, log
//! first, exact replay.

mod active_time;
mod activity;
pub(crate) mod attention;
mod conversation;
mod index;
mod links;
mod log;
mod pricing;
mod steps;
mod usage;
mod views;
mod writer;

#[cfg(test)]
mod tests;

use std::collections::BTreeMap;
use std::sync::Arc;
use std::time::Instant;

use calin_agents::TokenTotals;
use calin_proto::{
    AttachRepoRequest, Attachment, ConversationSnapshot, Event, EventBody, Graph, IssueRef,
    PermissionMode, Session, SessionDetail, SessionUsage, TeamMember, Timeline, Usage,
    UsageSession, WorkLink, WorkflowRun,
};
use serde::{Deserialize, Serialize};
use tokio::sync::{broadcast, mpsc, oneshot};

use self::writer::{Cmd, Writer};
use crate::error::{Error, Result};
use crate::home::Home;

pub(crate) use self::index::agent_ended;
pub use self::links::{LinkFilter, RecordedPullRequest};
pub use self::usage::UsageFilter;
pub(crate) use self::usage::{UsageQuery, resolve_range};

/// Commands waiting for the writer thread. A full queue slows callers down
/// instead of growing without bound.
const COMMAND_BUFFER: usize = 256;

pub(crate) enum TeamCost {
    Display,
    Reported,
}

/// What a session is created with. The store assigns the id and the timestamps.
#[derive(Clone, Debug)]
pub struct NewSession {
    pub task_preferences: Option<calin_proto::TaskPreferences>,
    pub title: String,
    pub prompt: String,
    pub runner: String,
    pub permission_mode: PermissionMode,
    /// The workflow the session runs; `None` for the built-in `quick`.
    pub workflow: Option<String>,
    /// The model the request asked for, if any.
    pub model: Option<String>,
    /// The lead's effort, if one was asked for or is the default.
    pub effort: Option<calin_proto::Effort>,
    /// Automatic resume after a usage limit; `None` is on.
    pub auto_resume: Option<bool>,
    /// The lead's advisor, where its runner has one; `None` is off.
    pub advisor: Option<bool>,
    /// The lead's role (`Settings::roles`) and its instructions, if it has one.
    pub role: Option<String>,
    pub instructions: Option<String>,
    /// The Claude Code agent the lead runs as (`Role::agent`), already checked.
    pub agent: Option<String>,
    /// The repos the request asked for, in order.
    pub repos: Vec<AttachRepoRequest>,
    /// Set for a child session: who dispatched it, and from where.
    pub dispatch: Option<Dispatch>,
    /// The issue the session starts from.
    pub issue: Option<IssueRef>,
    /// What the agent is handed after the prompt, and the transcript does
    /// not show: the issue's text.
    pub context: Option<String>,
    /// The automation that starts the session.
    pub automation_id: Option<String>,
    /// The files sent with the prompt (workspace spec, section 1).
    pub attachments: Vec<Attachment>,
    /// By repo id: the branch to work on instead of the session's own, such
    /// as the head branch of a pull request the session was started from.
    pub branches: BTreeMap<String, String>,
}

/// How a child session came to be (the "Child sessions" semantics in
/// `calin-proto/src/api.rs`). Kept in the child's `session.json`.
#[derive(Clone, Debug, Default, PartialEq, Eq, Serialize, Deserialize)]
pub struct Dispatch {
    pub parent_session_id: String,
    pub root_session_id: String,
    /// The agent that dispatched the child: its report goes back to it.
    pub agent_id: String,
    /// The id of the child's lead agent, fixed before that agent starts so
    /// that the dispatch message can be addressed to it.
    pub lead_agent_id: String,
    /// The `dispatch` message, which the child's reports answer.
    pub message_id: String,
    /// By repo id: the commit the child's branch starts at, which is the
    /// parent's commit in that repo when it dispatched.
    #[serde(default)]
    pub start_points: BTreeMap<String, String>,
}

/// What a session was asked to run with, beyond what [`Session`] carries.
/// Kept so the agent can be started again the way it was first started.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct SessionSetup {
    pub task_preferences: Option<calin_proto::TaskPreferences>,
    pub model: Option<String>,
    /// The lead's effort as created; the driver takes the index's newer one.
    pub effort: Option<calin_proto::Effort>,
    /// The lead's role and its instructions, as at creation.
    pub role: Option<String>,
    pub instructions: Option<String>,
    /// The Claude Code agent the lead runs as, as at creation.
    pub agent: Option<String>,
    pub repos: Vec<AttachRepoRequest>,
    pub dispatch: Option<Dispatch>,
    /// What the agent is handed after the prompt ([`NewSession::context`]).
    pub context: Option<String>,
    /// The files sent with the prompt ([`NewSession::attachments`]).
    pub attachments: Vec<Attachment>,
    /// [`NewSession::branches`].
    pub branches: BTreeMap<String, String>,
}

pub(crate) struct OpenCompaction {
    pub event_id: String,
    pub agent_id: Option<String>,
}

/// A question to the user that nobody answered yet.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct OpenQuestion {
    pub session_id: String,
    pub question_id: String,
    /// The agent that asked.
    pub agent_id: Option<String>,
    /// The `question_asked` event.
    pub event_id: String,
}

/// A permission request nobody answered yet.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct OpenPermission {
    pub session_id: String,
    pub request_id: String,
    /// The agent that asked.
    pub agent_id: Option<String>,
    /// The `permission_requested` event.
    pub event_id: String,
}

/// An event before the store gives it an id, a sequence number and a timestamp.
#[derive(Clone, Debug)]
pub struct EventDraft {
    pub agent_id: Option<String>,
    pub parent_id: Option<String>,
    pub body: EventBody,
}

impl EventDraft {
    /// An event of the user or the orchestrator, with no cause recorded.
    pub fn new(body: EventBody) -> Self {
        Self {
            agent_id: None,
            parent_id: None,
            body,
        }
    }

    pub fn agent(mut self, agent_id: impl Into<String>) -> Self {
        self.agent_id = Some(agent_id.into());
        self
    }

    pub fn parent(mut self, parent_id: Option<String>) -> Self {
        self.parent_id = parent_id;
        self
    }
}

/// A session's events from a point on: `backlog` holds every event after the
/// requested sequence number up to `head_seq`, `live` yields every later one.
/// Together they contain each event exactly once.
pub struct Subscription {
    pub backlog: Vec<Event>,
    /// Newest sequence number when the subscription was made.
    pub head_seq: u64,
    pub live: Live<Arc<Event>>,
}

/// A stream of updates that never slows the writer down. A receiver that
/// falls too far behind is told so and has to subscribe again.
pub struct Live<T> {
    receiver: broadcast::Receiver<T>,
}

/// What the `sessions` feed carries.
// Nearly every item is a session: boxing it would cost an allocation per upsert.
#[allow(clippy::large_enum_variant)]
#[derive(Clone, Debug, PartialEq)]
pub enum Feed {
    /// A session was created or changed.
    Session(Session),
    /// A read of the repo's pull requests found them different from the one before.
    WorkChanged { repo_id: String },
}

impl Live<Feed> {
    /// The next session on the feed, skipping what is not one.
    pub async fn recv_session(&mut self) -> std::result::Result<Session, LiveEnd> {
        loop {
            if let Feed::Session(session) = self.recv().await? {
                return Ok(session);
            }
        }
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum LiveEnd {
    /// This many updates were dropped because the receiver was too slow.
    Lagged(u64),
    /// The store closed or had to give up on the session.
    Closed,
}

impl<T: Clone> Live<T> {
    pub async fn recv(&mut self) -> std::result::Result<T, LiveEnd> {
        self.receiver.recv().await.map_err(|err| match err {
            broadcast::error::RecvError::Lagged(missed) => LiveEnd::Lagged(missed),
            broadcast::error::RecvError::Closed => LiveEnd::Closed,
        })
    }
}

/// A handle to the store. Cheap to clone; all clones talk to one writer
/// thread, so SQLite and file calls never run on the tokio runtime.
#[derive(Clone)]
pub struct Store {
    commands: mpsc::Sender<Cmd>,
    home: Arc<Home>,
}

impl Store {
    /// Opens the store under `home`, creating it if needed and bringing the
    /// index in line with the logs.
    pub async fn open(home: Home) -> Result<Self> {
        let (commands, receiver) = mpsc::channel(COMMAND_BUFFER);
        let (ready, opened) = oneshot::channel();
        let writer_home = home.clone();
        let (timer, wake_ups) = mpsc::unbounded_channel();
        // Weak, so the timer never keeps the writer alive after the last handle.
        tokio::spawn(run_timer(wake_ups, commands.downgrade()));
        std::thread::Builder::new()
            .name("calin-store".to_owned())
            .spawn(move || match Writer::open(writer_home, timer) {
                Ok(writer) => {
                    let _ = ready.send(Ok(()));
                    writer.run(receiver);
                }
                Err(err) => {
                    let _ = ready.send(Err(err));
                }
            })?;
        opened.await.map_err(|_| Error::Closed)??;
        Ok(Self {
            commands,
            home: Arc::new(home),
        })
    }

    pub fn home(&self) -> &Home {
        &self.home
    }

    pub(crate) async fn fold_log<T: Send + 'static>(
        &self,
        session_id: &str,
        through: u64,
        mut state: T,
        mut apply: impl FnMut(&mut T, Event) + Send + 'static,
    ) -> Result<T> {
        let path = self.home.log_path(session_id);
        let session_id = session_id.to_owned();
        tokio::task::spawn_blocking(move || {
            let reader = std::io::BufReader::new(std::fs::File::open(path)?);
            let mut read = 0;
            for event in log::events(reader, &session_id, 1).take(through as usize) {
                apply(&mut state, event?);
                read += 1;
            }
            if read < through {
                return Err(Error::Corrupt {
                    session: session_id,
                    detail: format!("it ends at event {read} of {through}"),
                });
            }
            Ok(state)
        })
        .await
        .map_err(std::io::Error::other)?
    }

    /// Stops the writer after the commands already queued. Later calls on
    /// any clone fail with [`Error::Closed`].
    pub async fn close(&self) {
        let (reply, closed) = oneshot::channel();
        if self.commands.send(Cmd::Close { reply }).await.is_ok() {
            let _ = closed.await;
        }
    }

    pub async fn create_session(&self, new: NewSession) -> Result<Session> {
        self.call(|reply| Cmd::CreateSession {
            new: Box::new(new),
            reply,
        })
        .await
    }

    /// Appends an event to the session's log, then indexes it, then hands it
    /// to subscribers. Returns it with its id, sequence number and timestamp.
    pub async fn append(&self, session_id: &str, draft: EventDraft) -> Result<Arc<Event>> {
        let session_id = session_id.to_owned();
        self.call(|reply| Cmd::Append {
            session_id,
            draft: Box::new(draft),
            reply,
        })
        .await
    }

    pub async fn conversation(&self, session_id: &str, full: bool) -> Result<ConversationSnapshot> {
        if full {
            let replay = self.subscribe(session_id, 0).await?;
            return Ok(conversation::full(replay.head_seq, replay.backlog));
        }
        let selection = self
            .call(|reply| Cmd::Conversation {
                session_id: session_id.to_owned(),
                reply,
            })
            .await?;
        let path = self.home.log_path(session_id);
        let session_id = session_id.to_owned();
        tokio::task::spawn_blocking(move || selection.read(&path, &session_id))
            .await
            .map_err(std::io::Error::other)?
    }

    /// Everything after `after_seq`: the backlog from the log, then live events.
    pub async fn subscribe(&self, session_id: &str, after_seq: u64) -> Result<Subscription> {
        let cut = self
            .call(|reply| Cmd::Cut {
                session_id: session_id.to_owned(),
                after_seq,
                reply,
            })
            .await?;
        let backlog = match cut.backlog {
            None => Vec::new(),
            Some((start, end)) => {
                // The cut fixed the byte range, so reading it needs no lock
                // and does not hold up the writer.
                let path = self.home.log_path(session_id);
                let session_id = session_id.to_owned();
                tokio::task::spawn_blocking(move || {
                    log::read_range(&path, &session_id, after_seq + 1, start, end)
                })
                .await
                .map_err(std::io::Error::other)??
            }
        };
        Ok(Subscription {
            backlog,
            head_seq: cut.head_seq,
            live: Live { receiver: cut.live },
        })
    }

    /// Every session, newest first, and the upserts that follow: one when a
    /// session is created, one each time its status changes or a repo is
    /// attached, and at most about one a second while other events arrive;
    /// and the repos whose pull requests changed ([`Feed::WorkChanged`]).
    pub async fn subscribe_sessions(&self) -> Result<(Vec<Session>, Live<Feed>)> {
        let (sessions, receiver) = self.call(|reply| Cmd::SubscribeSessions { reply }).await?;
        Ok((sessions, Live { receiver }))
    }

    /// Tells the `sessions` feed that the repo's pull requests changed.
    pub async fn work_changed(&self, repo_id: &str) {
        let repo_id = repo_id.to_owned();
        // A closed store has nobody left to tell.
        let _ = self.commands.send(Cmd::WorkChanged { repo_id }).await;
    }

    /// Every session, newest first.
    pub async fn sessions(&self) -> Result<Vec<Session>> {
        self.call(|reply| Cmd::Sessions { reply }).await
    }

    /// A session, its agents in spawn order, its repo set, primary first, and
    /// its pull requests in the order of the repo set.
    pub async fn session(&self, session_id: &str) -> Result<SessionDetail> {
        let session_id = session_id.to_owned();
        self.call(|reply| Cmd::Session { session_id, reply }).await
    }

    /// What the session was created with that [`Session`] does not carry.
    pub async fn setup(&self, session_id: &str) -> Result<SessionSetup> {
        let session_id = session_id.to_owned();
        self.call(|reply| Cmd::Setup { session_id, reply }).await
    }

    /// True when the repo is attached to a session that is not `done`,
    /// `failed` or `cancelled`.
    pub async fn repo_in_use(&self, repo_id: &str) -> Result<bool> {
        let repo_id = repo_id.to_owned();
        self.call(|reply| Cmd::RepoInUse { repo_id, reply }).await
    }

    /// Whether a permission request was answered. `None` when the session
    /// never had a request with this id.
    pub async fn permission_resolved(
        &self,
        session_id: &str,
        request_id: &str,
    ) -> Result<Option<bool>> {
        let (session_id, request_id) = (session_id.to_owned(), request_id.to_owned());
        self.call(|reply| Cmd::PermissionResolved {
            session_id,
            request_id,
            reply,
        })
        .await
    }

    /// The permission requests still waiting for an answer, oldest first:
    /// those of one session, or of every session when `session_id` is `None`.
    pub async fn open_permissions(&self, session_id: Option<&str>) -> Result<Vec<OpenPermission>> {
        let session_id = session_id.map(str::to_owned);
        self.call(|reply| Cmd::OpenPermissions { session_id, reply })
            .await
    }

    /// Whether a question was answered. `None` when the session never asked
    /// a question with this id.
    pub async fn question_answered(
        &self,
        session_id: &str,
        question_id: &str,
    ) -> Result<Option<bool>> {
        let (session_id, question_id) = (session_id.to_owned(), question_id.to_owned());
        self.call(|reply| Cmd::QuestionAnswered {
            session_id,
            question_id,
            reply,
        })
        .await
    }

    /// The questions still waiting for an answer, oldest first: those of one
    /// session, or of every session when `session_id` is `None`.
    pub async fn open_questions(&self, session_id: Option<&str>) -> Result<Vec<OpenQuestion>> {
        let session_id = session_id.map(str::to_owned);
        self.call(|reply| Cmd::OpenQuestions { session_id, reply })
            .await
    }

    pub(crate) async fn open_compactions(&self) -> Result<BTreeMap<String, OpenCompaction>> {
        self.call(|reply| Cmd::OpenCompactions { reply }).await
    }

    /// The graph of the whole tree the session belongs to: as it was at
    /// `at` (Unix milliseconds, clamped to the tree's time range), or as it
    /// is now. Read from the index; no log is opened.
    pub async fn graph(&self, session_id: &str, at: Option<i64>) -> Result<Graph> {
        let session_id = session_id.to_owned();
        self.call(|reply| Cmd::Graph {
            session_id,
            at,
            reply,
        })
        .await
    }

    /// The timeline of the whole tree the session belongs to.
    pub async fn timeline(&self, session_id: &str) -> Result<Timeline> {
        let session_id = session_id.to_owned();
        self.call(|reply| Cmd::Timeline { session_id, reply }).await
    }

    /// The session's workflow run, as its `workflow_*` events left it, with
    /// what the session tree has cost. `None` for a session without a run.
    pub async fn workflow_run(&self, session_id: &str) -> Result<Option<WorkflowRun>> {
        let session_id = session_id.to_owned();
        self.call(|reply| Cmd::WorkflowRun { session_id, reply })
            .await
    }

    /// Replaces the prices of each provider the catalog has usable ones for. An error without
    /// OpenAI's, which the cost estimates need, so that the caller asks again soon.
    pub async fn set_model_prices(&self, catalog: Vec<u8>) -> Result<()> {
        let prices = tokio::task::spawn_blocking(move || pricing::parse(&catalog))
            .await
            .map_err(std::io::Error::other)??;
        let prices_codex = prices.contains_key(calin_agents::CODEX_RUNNER_ID);
        self.call(|reply| Cmd::SetModelPrices { prices, reply })
            .await?;
        if !prices_codex {
            return Err(Error::Invalid("no usable OpenAI prices in catalog".into()));
        }
        Ok(())
    }

    pub(crate) async fn output_prices(&self) -> Result<pricing::OutputPrices> {
        self.call(|reply| Cmd::OutputPrices { reply }).await
    }

    /// Totals and a breakdown of what agents spent in a range, from the
    /// index's usage projection.
    pub(crate) async fn usage(&self, query: UsageQuery) -> Result<Usage> {
        self.call(|reply| Cmd::Usage { query, reply }).await
    }

    /// What one root session's agents spent in the range, by role.
    pub(crate) async fn session_usage(
        &self,
        query: UsageQuery,
        session_id: String,
    ) -> Result<UsageSession> {
        self.call(|reply| Cmd::SessionUsage {
            query,
            session_id,
            reply,
        })
        .await
    }

    /// The token totals an agent last reported; zero before its first report.
    pub(crate) async fn reported_tokens(
        &self,
        session_id: &str,
        agent_id: &str,
    ) -> Result<TokenTotals> {
        self.call(|reply| Cmd::ReportedTokens {
            session_id: session_id.to_owned(),
            agent_id: agent_id.to_owned(),
            reply,
        })
        .await
    }

    /// What every agent of the tree the session belongs to has cost so far,
    /// from the agents' own totals.
    pub async fn tree_cost(&self, session_id: &str) -> Result<f64> {
        Ok(self.tree_usage(session_id).await?.cost_usd)
    }

    /// What every agent of the tree the session belongs to has used so far:
    /// cost, and tokens in plus out.
    /// The tools the user allowed for the whole session, by name.
    pub async fn allowed_tools(&self, session_id: &str) -> Result<Vec<String>> {
        let session_id = session_id.to_owned();
        self.call(|reply| Cmd::AllowedTools { session_id, reply })
            .await
    }

    /// Every session of the tree `session_id` belongs to, each with its
    /// lead: the root first, then by creation. `NotFound` for an unknown session.
    pub async fn team(&self, session_id: &str) -> Result<Vec<TeamMember>> {
        self.team_with_cost(session_id, TeamCost::Display).await
    }

    pub(crate) async fn team_with_cost(
        &self,
        session_id: &str,
        cost: TeamCost,
    ) -> Result<Vec<TeamMember>> {
        let session_id = session_id.to_owned();
        self.call(|reply| Cmd::Team {
            session_id,
            cost,
            reply,
        })
        .await
    }

    pub async fn tree_usage(&self, session_id: &str) -> Result<SessionUsage> {
        let session_id = session_id.to_owned();
        self.call(|reply| Cmd::TreeUsage { session_id, reply })
            .await
    }

    /// The highest number among the pull requests recorded for a repo, in
    /// any session, whose URL starts with `url_prefix`; 0 when there is none.
    /// This is how made-up pull requests are numbered in dry run.
    pub async fn last_pull_request_number(&self, repo_id: &str, url_prefix: &str) -> Result<u32> {
        let (repo_id, url_prefix) = (repo_id.to_owned(), url_prefix.to_owned());
        self.call(|reply| Cmd::LastPullRequestNumber {
            repo_id,
            url_prefix,
            reply,
        })
        .await
    }

    /// The links between sessions and GitHub issues and pull requests that
    /// `filter` admits, oldest first (GitHub work spec, section 1). This is
    /// the one query of the links projection: by session, by item, by repo
    /// and by a pull request's head branch.
    pub async fn links(&self, filter: LinkFilter) -> Result<Vec<WorkLink>> {
        self.call(|reply| Cmd::Links { filter, reply }).await
    }

    /// Every pull request any session recorded for the repo, newest first.
    pub async fn recorded_pull_requests(&self, repo_id: &str) -> Result<Vec<RecordedPullRequest>> {
        let repo_id = repo_id.to_owned();
        self.call(|reply| Cmd::RecordedPullRequests { repo_id, reply })
            .await
    }

    /// The sessions whose worktree of `repo_id` is on `branch`.
    pub async fn sessions_on_branch(&self, repo_id: &str, branch: &str) -> Result<Vec<String>> {
        let (repo_id, branch) = (repo_id.to_owned(), branch.to_owned());
        self.call(|reply| Cmd::SessionsOnBranch {
            repo_id,
            branch,
            reply,
        })
        .await
    }

    async fn call<T>(&self, command: impl FnOnce(oneshot::Sender<Result<T>>) -> Cmd) -> Result<T> {
        let (reply, answer) = oneshot::channel();
        self.commands
            .send(command(reply))
            .await
            .map_err(|_| Error::Closed)?;
        answer.await.map_err(|_| Error::Closed)?
    }
}

/// Turns each wake-up the writer asks for into a [`Cmd::FlushUpserts`] at
/// that instant. Ends when the writer or the last store handle is gone.
async fn run_timer(
    mut wake_ups: mpsc::UnboundedReceiver<Instant>,
    commands: mpsc::WeakSender<Cmd>,
) {
    while let Some(due) = wake_ups.recv().await {
        tokio::time::sleep_until(due.into()).await;
        let Some(commands) = commands.upgrade() else {
            return;
        };
        if commands.send(Cmd::FlushUpserts).await.is_err() {
            return;
        }
    }
}
