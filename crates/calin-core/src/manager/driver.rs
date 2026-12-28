//! A session's driver: the one task that changes the session. It takes the
//! manager's commands, the agent's output and the results of preparing the
//! repos, one at a time, and appends what follows from each.

mod allowance;
mod compaction;
mod handover;
mod idle_handoff;
mod overload;
mod run;
mod worktrees;

use std::collections::{BTreeMap, HashMap, HashSet, VecDeque};
use std::path::{Path, PathBuf};
use std::pin::Pin;
use std::sync::Arc;
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::Duration;

use calin_agents::{
    AgentHandle, DirGrant, Exit, LimitReached, PermissionAsk, Runner, RunnerOutput, StartParams,
    SubagentStart, ToolAccess, cut_status,
};
use calin_proto::{
    Agent, AgentKind, AgentMessage, AgentStatus, AttachRepoRequest, Attachment, DecisionSource,
    Effort, Event, EventBody, FileOp, InputWait, IssueRef, Item, ItemContent, ItemStatus,
    LimitWindow, MessageKind, PermissionDecision, PermissionMode, PermissionRequest, PullRequest,
    PullRequestState, Question, Repo, RepoMode, SessionDetail, SessionRepo, SessionStatus,
    SetTodoRequest, StepState, TaskStep, TaskTodo, ToolKind, WithdrawnMessage,
};
use tokio::sync::{mpsc, oneshot};
use tokio::time::Sleep;
use ulid::Ulid;

use self::allowance::Paused;
use self::run::{Abort, Run, Worked, next_worked};
use super::delivery::{self, ShipPlan, Shipped};
use super::opened::is_call;
use super::queue::Slot;
use super::unreported::{self, MAX_CHANGES_PER_TURN, Tracker};
use super::{
    ChildEnd, Command, Dispatched, DispatchedRepo, Inner, NoteOutcome, NoteTarget, Prompt, Reply,
    SessionManager, StopBy, closed, expired, is_closed, no_attaching, no_longer_active,
    no_shipping, no_turn, ships, status_name, takes_messages, takes_repos, unanswered,
};
use crate::briefing::{self, ChildOf, ReportedBranch};
use crate::clock::now_ms;
use crate::error::{Error, Result};
use crate::home::ENV_ARTIFACTS_DIR;
use crate::policy::{self, Place, Target, Verdict};
use crate::repos::{Reservation, blocking};
use crate::settings;
use crate::store::attention::{WAITING_FOR_ANSWER, WAITING_FOR_PERMISSION};
use crate::store::{Dispatch, EventDraft, NewSession, OpenQuestion, SessionSetup, agent_ended};
use crate::tokens::{AgentRef, Token};
use crate::workspace::{locate, make_artifacts_dir, primary, working_directory};

/// How long a stopped agent, or a git command of a stopped preparation, may
/// take to end before the session is cancelled without it.
const STOP_GRACE: Duration = Duration::from_secs(5);
pub(super) const LEAD_ROLE: &str = "lead";
/// Said in the transcript when an interrupted turn did not end in time.
const UNHEEDED_INTERRUPT: &str = "The agent did not end its turn after the interrupt: Calin \
     stopped it and started it again on its conversation.";
/// The body of a child's report when its agent said nothing at all.
const NO_REPORT: &str = "(The child session ended its turn without a report.)";
/// Why a request made between turns that needs the user is refused: what
/// the agent is told, and the log says.
const NO_TURN_TO_ASK: &str = "No turn is running, so the user could not be asked. Say in your \
     reply what you need and end your turn.";
/// The reason of `queued` while every slot is taken (the "queue" semantics
/// in `calin-proto/src/api.rs`).
pub(super) const WAITING_FOR_SLOT: &str = "waiting for a slot: as many sessions as the settings \
     allow are running";

/// The lead agent as the driver knows it.
struct Lead {
    id: String,
    status: AgentStatus,
    idle_readings: idle_handoff::Readings,
    last_turn_interrupted: bool,
    /// The runner's conversation id, passed back to resume the agent.
    native_session_id: Option<String>,
    model: Option<String>,
}

/// An input for the lead agent: a user message, or what Calin delivers (a
/// report, a note, an answer).
struct Queued {
    /// What the agent is handed.
    text: String,
    /// The event that recorded the input: the cause of the turn it starts.
    event_id: String,
}

/// What an input waits for, as its last `input_queued` says.
#[derive(Clone, Copy, PartialEq, Eq)]
struct Wait {
    until: InputWait,
    /// Written to the agent already: only its reading is awaited.
    written: bool,
}

/// A `user_message` as the log has it, for taking it back.
struct UserMessage {
    text: String,
    attachments: Vec<Attachment>,
    /// An `input_queued` follows it: it did not go to the agent at once.
    queued: bool,
    handed: bool,
    withdrawn: bool,
}

/// An item of the current turn that is still running.
struct TurnItem {
    /// Its `item_started` event.
    event_id: String,
    /// For a tool call: the tool's name.
    tool: Option<String>,
    /// As it started, and whose it is: what closes it when its agent never does.
    item: Item,
    agent_id: Option<String>,
    started_at: i64,
}

/// A permission request waiting for the user.
struct OpenRequest {
    request_id: String,
    /// The `permission_requested` event: the cause of the answer.
    event_id: String,
    /// The repos of the session the request reaches into, as indexes into
    /// the driver's list: what an allow may have to open to the agent.
    repos: Vec<usize>,
    /// The agent that asked: the lead, or one of its subagents.
    agent_id: Option<String>,
    /// The tool asked for, by name.
    tool: String,
}

/// One repo to make ready for a session.
struct AttachPlan {
    session_id: String,
    repo: Repo,
    mode: RepoMode,
    /// The folder of the worktree of a `write` repo, in the repo's own
    /// `.worktrees/` (workspace spec, section 2).
    folder: String,
    branch: String,
    primary: bool,
    start: Start,
    /// How long the repo's setup command may run.
    setup_limit: Duration,
    /// Set when `branch` is another's (a pull request's head branch) and
    /// may have to come from `origin` first: how long that fetch may take.
    /// Never in dry run, which reaches no network.
    fetch_limit: Option<Duration>,
}

/// Where the branch of a new worktree starts (workspace spec, section 2,
/// "Where a task starts").
enum Start {
    DefaultBranch,
    /// The clone's `HEAD`: the branch is another's and has its own commits.
    CloneHead,
    /// A child session: its parent's commit when it was dispatched.
    Commit(String),
}

impl Start {
    /// Blocking. The commit in `clone`; `None` is its `HEAD`.
    fn commit_in(self, clone: &Path, branch: &str) -> Result<Option<String>> {
        match self {
            Self::DefaultBranch => Ok(calin_git::task_start_point(clone, "origin", branch)?),
            Self::CloneHead => Ok(None),
            Self::Commit(commit) => Ok(Some(commit)),
        }
    }
}

/// A step of making repos ready, reported to the driver, which is the one
/// that writes to the log.
enum Prepared {
    Repo(SessionRepo),
    /// The setup command of a new worktree: the tool item as it starts, then
    /// as it ended, with what to tell the user when it failed.
    SetupStarted(Item),
    SetupEnded {
        item: Item,
        failure: Option<String>,
    },
    Failed {
        repo: String,
        error: Error,
    },
}

/// A repo being attached to a session that is already at work.
struct Attaching {
    results: mpsc::Receiver<Prepared>,
    /// Set to end the setup command early.
    cancel: Arc<AtomicBool>,
    /// The agent that asked through Calin's tools; `None` for the user.
    agent_id: Option<String>,
    reply: Reply<SessionRepo>,
    /// Set once the repo is on record; its setup may still be running.
    attached: Option<SessionRepo>,
    /// Keeps the repo registered until it is attached.
    _reservation: Reservation,
}

/// An attach request waiting for the one in progress.
struct QueuedAttach {
    request: AttachRepoRequest,
    agent_id: Option<String>,
    reply: Reply<SessionRepo>,
}

/// Repos being made ready in the background, and the turn that waits for them.
struct Preparation {
    /// One message per repo as it becomes ready; closed when all are.
    results: mpsc::Receiver<Prepared>,
    /// Set to skip the repos not started yet.
    cancel: Arc<AtomicBool>,
    text: String,
    cause: String,
    /// Keeps the repos registered until they are attached.
    _reservation: Option<Reservation>,
}

/// A ship in progress: the background work reports each step here.
struct Shipping {
    results: mpsc::Receiver<Shipped>,
    /// Set to end the ship between two steps.
    cancel: Arc<AtomicBool>,
    /// A pull request was opened or found: the session is being shipped.
    delivered: bool,
}

/// A look at the session's pull requests on GitHub, in progress.
struct Polling {
    /// The pull requests that could be read, as they are now.
    observed: oneshot::Receiver<Vec<PullRequest>>,
    /// Everyone who asked for a look and is told when this one is on record.
    waiting: Vec<Reply>,
}

/// A session that waits for a queue slot, and what it does with one.
struct Parked {
    /// Resolves when the queue gave the session a slot.
    granted: oneshot::Receiver<()>,
    then: Resume,
}

/// What a session goes on with once it holds a slot.
enum Resume {
    /// A turn on this input, after making the session's repos ready.
    Launch {
        text: String,
        cause: String,
        reservation: Option<Reservation>,
        /// The session's status before it joined the queue: what it goes
        /// back to when the user takes the input back.
        was: SessionStatus,
    },
    /// The turn in progress, which the session may now be said to run; or,
    /// when that turn has ended meanwhile, the inputs that waited behind it.
    Turn,
    /// The next node of the workflow run.
    Action(Box<calin_workflow::Action>),
}

/// What a child session is dispatched with when it is not an agent's tool
/// call that asks: a workflow node, which may name a runner and a model.
#[derive(Default)]
pub(super) struct ChildWith {
    pub runner: Option<String>,
    pub model: Option<String>,
    pub effort: Option<Effort>,
    /// The child lead's role and its instructions.
    pub role: Option<String>,
    pub instructions: Option<String>,
    /// The agent its role names, unchecked: `Inner::role_agent` checks it
    /// against the runner the child gets.
    pub agent: Option<String>,
    /// The event that caused the dispatch; the running `dispatch` tool
    /// call when `None`.
    pub cause: Option<String>,
}

/// Where a note goes: the session, its agent, and what that agent is
/// handed; nothing is handed to the user, who reads it where it is sent.
struct NoteRoute {
    session: String,
    agent: Option<String>,
    handed: Option<String>,
}

/// The driver hit a storage error and cannot go on.
struct Halt;

enum Step {
    Command(Command),
    Output(Option<RunnerOutput>),
    Prepared(Option<Prepared>),
    Attached(Option<Prepared>),
    Shipped(Option<Shipped>),
    Polled(Vec<PullRequest>),
    /// The queue gave the session a slot; false when it forgot the session.
    Granted(bool),
    Worked(Option<Worked>),
    /// An interrupted turn did not end in time.
    Unheeded,
}

pub(super) struct Driver {
    inner: Arc<Inner>,
    session_id: String,
    commands: mpsc::UnboundedReceiver<Command>,
    status: SessionStatus,
    title: String,
    prompt: String,
    /// The issue the session was started from: its pull requests close it.
    issue: Option<IssueRef>,
    /// The root of the session's tree: the session itself unless it is a child.
    root_session_id: String,
    /// The lead may use its advisor at its next start: the task's option, and
    /// only for a root session.
    advisor: bool,
    runner_id: String,
    /// The runner name a workflow step moved the lead to, when one did. It
    /// can differ from `runner_id`: in dry run every name is the mock.
    lead_runner: Option<String>,
    permission_mode: PermissionMode,
    setup: SessionSetup,
    head_seq: u64,
    /// The repos attached so far, in order.
    repos: Vec<SessionRepo>,
    runner: Option<Arc<dyn Runner>>,
    lead: Option<Lead>,
    previous_lead: Option<Lead>,
    idle_input: Option<idle_handoff::IdleInput>,
    /// The running agent. `None` before the first turn, after the agent
    /// exited and after a restart; the next turn starts it (again).
    handle: Option<AgentHandle>,
    compaction: compaction::Compaction,
    overload: overload::Overload,
    preparation: Option<Preparation>,
    in_turn: bool,
    /// The current turn was asked to end. What waits runs once it has.
    interrupted: bool,
    /// Armed by an interrupt: when it fires before the turn ended, the
    /// agent is restarted on its conversation.
    unheeded: Option<Pin<Box<Sleep>>>,
    /// The user message the current turn answers: the parent of its events.
    cause: Option<String>,
    /// Inputs that wait to be handed to the lead.
    pending: VecDeque<Queued>,
    /// The running agent takes input mid-turn (`Runner::takes_input_mid_turn`).
    takes_input: bool,
    /// What such an agent was handed and has not read yet, oldest first.
    sent: VecDeque<Queued>,
    /// The inputs with an `input_queued` on record and no `input_handed`
    /// yet, with what they wait for. One of a dropped driver is not here.
    waited: HashMap<String, Wait>,
    /// Permission requests of the current turn that wait for the user.
    open: Vec<OpenRequest>,
    /// The running items of the current turn, by item id.
    turn_items: HashMap<String, TurnItem>,
    /// The `item_started` event of each finished call of the running agent
    /// that may still start a subagent, by item id.
    task_calls: HashMap<String, String>,
    /// When the first tool call of the turn began.
    called_since: Option<i64>,
    /// The subagents the running agent has open: the runner's key for each
    /// to the id of the agent it is on record as.
    subagents: HashMap<String, String>,
    /// The question that waits for the user: one at a time.
    question: Option<OpenQuestion>,
    /// What a child's agent passed to the `report` tool since its last report.
    report: Option<String>,
    /// The lead's last finished text since the last report: what a child
    /// reports when its agent called no `report`.
    last_text: Option<String>,
    /// The repo being attached mid-session, and the requests behind it: one
    /// at a time, so two never fight over a worktree or a name.
    attaching: Option<Attaching>,
    attach_queue: VecDeque<QueuedAttach>,
    /// What to tell the agent with the next user message it is handed. The
    /// transcript keeps the user's own text: notes only exist on that path.
    notes: Vec<String>,
    /// Ids of the session repos the running agent can work in without
    /// asking: the ones it was started with and the ones opened to it since.
    granted: HashSet<String>,
    /// The running agent's key to Calin's tools. Revoked when dropped.
    token: Option<Token>,
    /// The session's pull requests on record, at most one per repo.
    pull_requests: Vec<PullRequest>,
    /// The ship in progress: one at a time, so two never push the same
    /// branch or open the same pull request twice.
    shipping: Option<Shipping>,
    polling: Option<Polling>,
    /// Set while the session waits for a queue slot.
    parked: Option<Parked>,
    /// Permission decisions of the user's that wait with the session for a
    /// slot: handing one over lets the agent's tool call run.
    held: Vec<(OpenRequest, PermissionDecision, Option<String>)>,
    /// The workflow the session was created with, until its run starts.
    workflow: Option<Box<calin_workflow::Workflow>>,
    /// The workflow run in progress.
    run: Option<Run>,
    /// The child sessions workflow nodes dispatched. Their reports are the
    /// workflow's, never a turn of the lead agent.
    workflow_children: HashSet<String>,
    /// The id the lead agent will have, fixed before it starts when a
    /// workflow node dispatches in its name.
    reserved_lead: Option<String>,
    /// A workflow run just ended well: the inputs that waited for the lead
    /// start a turn once the step that ended it is over.
    flush_pending: bool,
    /// What the lead's current turn was started with, before any handoff.
    turn_text: Option<String>,
    /// The runner said the current turn ran out of the plan's allowance.
    limit_hit: Option<LimitReached>,
    /// The turn that waits for the user's word to run.
    paused: Option<Paused>,
    running_model: Option<String>,
    running_effort: Option<Effort>,
    /// The tools the user allowed for the whole session: their later
    /// requests are allowed by policy, so each one is still recorded.
    allowed_tools: HashSet<String>,
}

async fn next_granted(parked: &mut Option<Parked>) -> bool {
    match parked {
        Some(parked) => (&mut parked.granted).await.is_ok(),
        None => std::future::pending().await,
    }
}

/// Fires once when the timer is armed; never when it is not.
async fn fired(timer: &mut Option<Pin<Box<Sleep>>>) {
    match timer {
        Some(sleep) => sleep.await,
        None => std::future::pending().await,
    }
}

async fn next_output(handle: &mut Option<AgentHandle>) -> Option<RunnerOutput> {
    match handle {
        Some(handle) => handle.next_output().await,
        None => std::future::pending().await,
    }
}

/// The next report of a background task; a task that is not there never reports.
async fn next_result<T>(results: Option<&mut mpsc::Receiver<T>>) -> Option<T> {
    match results {
        Some(results) => results.recv().await,
        None => std::future::pending().await,
    }
}

/// The time work that was asked to stop still has to report: what it says
/// before [`STOP_GRACE`] runs out is kept, the rest is dropped.
struct Grace(Pin<Box<Sleep>>);

impl Grace {
    fn start() -> Self {
        Self(Box::pin(tokio::time::sleep(STOP_GRACE)))
    }

    /// What `next` yields, or `None` once the grace ran out.
    async fn within<T>(&mut self, next: impl Future<Output = Option<T>>) -> Option<T> {
        tokio::select! {
            item = next => item,
            () = &mut self.0 => None,
        }
    }
}

async fn next_polled(polling: &mut Option<Polling>) -> Vec<PullRequest> {
    match polling {
        // A look that died saw nothing; the next one starts over.
        Some(polling) => (&mut polling.observed).await.unwrap_or_default(),
        None => std::future::pending().await,
    }
}

impl Driver {
    /// A driver that knows nothing yet: it loads the session when it runs.
    pub(super) fn new(
        inner: Arc<Inner>,
        session_id: String,
        commands: mpsc::UnboundedReceiver<Command>,
    ) -> Self {
        Self {
            inner,
            session_id,
            commands,
            status: SessionStatus::Queued,
            title: String::new(),
            prompt: String::new(),
            issue: None,
            root_session_id: String::new(),
            advisor: false,
            runner_id: String::new(),
            lead_runner: None,
            permission_mode: PermissionMode::default(),
            setup: SessionSetup::default(),
            head_seq: 0,
            repos: Vec::new(),
            runner: None,
            lead: None,
            previous_lead: None,
            idle_input: None,
            handle: None,
            compaction: compaction::Compaction::default(),
            overload: overload::Overload::default(),
            preparation: None,
            in_turn: false,
            interrupted: false,
            unheeded: None,
            cause: None,
            pending: VecDeque::new(),
            takes_input: false,
            sent: VecDeque::new(),
            waited: HashMap::new(),
            open: Vec::new(),
            turn_items: HashMap::new(),
            task_calls: HashMap::new(),
            called_since: None,
            subagents: HashMap::new(),
            question: None,
            running_model: None,
            running_effort: None,
            allowed_tools: HashSet::new(),
            report: None,
            last_text: None,
            attaching: None,
            attach_queue: VecDeque::new(),
            notes: Vec::new(),
            granted: HashSet::new(),
            token: None,
            pull_requests: Vec::new(),
            shipping: None,
            polling: None,
            parked: None,
            held: Vec::new(),
            workflow: None,
            run: None,
            workflow_children: HashSet::new(),
            reserved_lead: None,
            flush_pending: false,
            turn_text: None,
            limit_hit: None,
            paused: None,
        }
    }

    pub(super) async fn run(mut self) {
        let retired = self.drive().await;
        if !retired {
            // However it ended, it runs nothing any more. Given back while
            // still on the map: a later driver of this session may hold a
            // slot of its own, which is not this one's to give.
            self.leave_queue();
            self.inner.drivers().remove(&self.session_id);
        }
        self.abort_attaching();
        self.abort_shipping();
        self.end_polling(Err(no_longer_active()));
        // Off the map, so nothing new arrives; what is queued came too late.
        // A dropped command drops its reply, which its sender reads as
        // "no longer active" (`SessionManager::command`).
        self.commands.close();
        while let Ok(command) = self.commands.try_recv() {
            drop(command);
        }
    }

    /// Runs until the session has no agent, no preparation and nothing to do.
    /// Returns true when the driver already took itself off the map.
    async fn drive(&mut self) -> bool {
        let loaded = self.load().await;
        if self.or_halt(loaded, "could not load the session").is_err() {
            return false;
        }
        loop {
            let step = if self.idle() {
                let Some(command) = self.idle_command() else {
                    return true;
                };
                Step::Command(command)
            } else {
                let Some(step) = self.next_step().await else {
                    return false;
                };
                step
            };
            if self.on_step(step).await.is_err() || self.after_step().await.is_err() {
                return false;
            }
        }
    }

    /// True when nothing but a command can wake the driver. A run and a
    /// place in the queue only exist in this task.
    fn idle(&self) -> bool {
        self.handle.is_none()
            && self.preparation.is_none()
            && self.attaching.is_none()
            && self.shipping.is_none()
            && self.polling.is_none()
            && self.parked.is_none()
            && self.run.is_none()
    }

    /// The next command of an idle driver, or `None` once it took itself
    /// off the map: a driver with nothing to do runs nothing.
    fn idle_command(&mut self) -> Option<Command> {
        loop {
            if let Ok(command) = self.commands.try_recv() {
                return Some(command);
            }
            let mut drivers = self.inner.drivers();
            if self.commands.is_empty() {
                if self.setup.dispatch.is_none() {
                    self.inner.queue.leave(&self.session_id);
                }
                drivers.remove(&self.session_id);
                return None;
            }
        }
    }

    /// Waits for whatever comes first; `None` once the manager dropped the
    /// session's command channel.
    async fn next_step(&mut self) -> Option<Step> {
        let step = tokio::select! {
            command = self.commands.recv() => Step::Command(command?),
            output = next_output(&mut self.handle) => Step::Output(output),
            prepared = next_result(self.preparation.as_mut().map(|task| &mut task.results)) => {
                Step::Prepared(prepared)
            }
            attached = next_result(self.attaching.as_mut().map(|task| &mut task.results)) => {
                Step::Attached(attached)
            }
            shipped = next_result(self.shipping.as_mut().map(|task| &mut task.results)) => {
                Step::Shipped(shipped)
            }
            polled = next_polled(&mut self.polling) => Step::Polled(polled),
            granted = next_granted(&mut self.parked) => Step::Granted(granted),
            worked = next_worked(&mut self.run) => Step::Worked(worked),
            () = fired(&mut self.unheeded) => Step::Unheeded,
        };
        Some(step)
    }

    async fn on_step(&mut self, step: Step) -> std::result::Result<(), Halt> {
        let (result, what) = match step {
            Step::Command(command) => return self.on_command(command).await,
            Step::Output(output) => (
                self.on_output(output).await,
                "could not record agent output",
            ),
            Step::Prepared(prepared) => (
                self.on_prepared(prepared).await,
                "could not record the session's repos",
            ),
            Step::Attached(attached) => (
                self.on_attached(attached).await,
                "could not record an attached repo",
            ),
            Step::Shipped(shipped) => (
                self.on_shipped(shipped).await,
                "could not record a step of the ship",
            ),
            Step::Polled(observed) => (
                self.on_polled(observed).await,
                "could not record the pull requests",
            ),
            Step::Granted(granted) => (
                self.on_granted(granted).await,
                "could not start the session from the queue",
            ),
            Step::Worked(worked) => (
                self.on_worked(worked).await,
                "could not record a step of the workflow",
            ),
            Step::Unheeded => (
                self.unheeded_interrupt().await,
                "could not restart an agent that ignored an interrupt",
            ),
        };
        self.or_halt(result, what)
    }

    /// What follows every step, whichever it was.
    async fn after_step(&mut self) -> std::result::Result<(), Halt> {
        // Whatever the step ended of the workflow run, the run goes on from.
        let advanced = self.advance_run().await;
        self.or_halt(advanced, "could not go on with the workflow")?;
        if std::mem::take(&mut self.flush_pending) && !self.defers_input() {
            let ran = self.run_pending().await;
            self.or_halt(ran, "could not go on after the workflow")?;
        }
        // A slot is for a session that prepares or runs. Every path above
        // gives it back with the status; this holds for the one that does not.
        if !self.status.is_active() && self.parked.is_none() {
            self.leave_queue();
        }
        Ok(())
    }

    /// A storage error the driver cannot go on after: it is logged, saying
    /// `what` failed.
    fn or_halt<T>(&self, result: Result<T>, what: &str) -> std::result::Result<T, Halt> {
        result.map_err(|err| {
            tracing::error!(session = %self.session_id, %err, "{what}");
            Halt
        })
    }

    async fn load(&mut self) -> Result<()> {
        let detail = self.inner.store.session(&self.session_id).await?;
        self.setup = self.inner.store.setup(&self.session_id).await?;
        self.setup.model = detail.session.selected_model;
        self.setup.effort = detail.session.effort;
        let allowed = self.inner.store.allowed_tools(&self.session_id).await?;
        self.allowed_tools = allowed.into_iter().collect();
        self.status = detail.session.status;
        self.title = detail.session.title;
        self.prompt = detail.session.prompt;
        self.issue = detail.session.issue;
        self.root_session_id = detail.session.root_session_id;
        self.advisor =
            detail.session.parent_session_id.is_none() && detail.session.advisor == Some(true);
        self.runner_id = detail.session.runner;
        self.permission_mode = detail.session.permission_mode;
        self.head_seq = detail.session.head_seq;
        self.repos = detail.repos;
        self.pull_requests = detail.pull_requests;
        self.lead = detail
            .agents
            .into_iter()
            .rev()
            .find(|agent| agent.role == LEAD_ROLE)
            .map(|agent| Lead {
                id: agent.id,
                status: agent.status,
                idle_readings: Default::default(),
                last_turn_interrupted: false,
                native_session_id: agent.native_session_id,
                model: agent.model,
            });
        // A question outlives the driver that recorded it: the agent may
        // have exited while the user was still thinking.
        let open = self.inner.store.open_questions(Some(&self.session_id));
        self.question = open.await?.into_iter().next();
        // Missing them is better than not starting at all.
        match self.unheard_reports().await {
            Ok(notes) => self.notes = notes,
            Err(err) => {
                tracing::warn!(session = %self.session_id, %err, "could not look for reports the agent never got");
            }
        }
        Ok(())
    }

    fn manager(&self) -> SessionManager {
        SessionManager {
            inner: Arc::clone(&self.inner),
        }
    }

    async fn on_command(&mut self, command: Command) -> std::result::Result<(), Halt> {
        match command {
            Command::DecideCompaction {
                planner_id,
                decision,
                reply,
            } => {
                let result = self.decide_compaction(&planner_id, decision).await;
                self.answer(reply, result)
            }
            Command::Start {
                runner,
                reservation,
                brief,
                workflow,
                reply,
            } => {
                self.runner = Some(runner);
                self.workflow = workflow;
                self.start(reservation, brief, reply).await
            }
            Command::SetModel { model, reply } => {
                let result = self.set_model(model).await;
                self.answer_with(reply, result)
            }
            Command::SetEffort { effort, reply } => {
                let result = self.set_effort(effort).await;
                self.answer_with(reply, result)
            }
            Command::Dispatch {
                agent_id,
                title,
                brief,
                repos,
                with,
                reply,
            } => {
                let result = self.dispatch(agent_id, title, brief, repos, with).await;
                self.answer_with(reply, result)
            }
            Command::Note {
                agent_id,
                to,
                kind,
                text,
                reply,
            } => {
                let result = self.note(agent_id, to, kind, text).await;
                self.answer_with(reply, result)
            }
            Command::Report { summary, reply } => {
                let result = self.keep_report(summary);
                self.answer(reply, result)
            }
            Command::Ask {
                agent_id,
                question,
                options,
                reply,
            } => {
                let result = self.ask(agent_id, question, options).await;
                self.answer_with(reply, result)
            }
            Command::Answer {
                question_id,
                answer,
                comment,
                reply,
            } => {
                let result = self.answer_question(question_id, answer, comment).await;
                self.answer(reply, result)
            }
            Command::Deliver {
                message,
                cause,
                text,
                ended,
            } => {
                let delivered = self.deliver(message, cause, text, ended).await;
                self.or_halt(delivered, "could not record a delivered message")
            }
            Command::Spent => {
                let checked = self.spent().await;
                self.or_halt(checked, "could not check the budget")
            }
            Command::Observed { .. }
                if self.status == SessionStatus::Shipping && !self.inner.registry.dry_run() =>
            {
                Ok(())
            }
            Command::Observed { observed } => {
                let recorded = if self.status == SessionStatus::Shipping {
                    self.on_polled(observed).await
                } else {
                    self.record_observed(observed).await
                };
                self.or_halt(recorded, "could not record the pull requests")
            }
            Command::Message {
                text,
                attachments,
                idle,
                reply,
            } => {
                let result = self.message(text, attachments, idle).await;
                self.answer_with(reply, result)
            }
            Command::Record { draft, reply } => {
                let result = self
                    .append(draft.parent(self.cause.clone()))
                    .await
                    .map(|_| ());
                self.answer(reply, result)
            }
            Command::SetTodo { todo, reply } => {
                let result = self.set_todo(todo).await;
                self.answer(reply, result)
            }
            Command::SetArchived { archived, reply } => {
                let result = self.set_archived(archived).await;
                self.answer(reply, result)
            }
            Command::RemoveWorktree {
                session_repo_id,
                discard,
                commits_kept,
                reply,
            } => {
                let result = self
                    .remove_worktree(&session_repo_id, discard, commits_kept)
                    .await;
                self.answer(reply, result)
            }
            Command::DeleteBranch {
                session_repo_id,
                tip,
                remote_tip,
                reply,
            } => {
                let result = self.delete_branch(&session_repo_id, tip, remote_tip).await;
                self.answer_with(reply, result)
            }
            Command::RestoreWorktree {
                session_repo_id,
                reply,
            } => {
                let result = self
                    .restore_worktree(&session_repo_id, worktrees::Restore::ExistingBranch)
                    .await;
                self.answer_with(reply, result)
            }
            Command::RerunSetup {
                session_repo_id,
                reply,
            } => {
                let result = self.rerun_setup(&session_repo_id).await;
                self.answer_with(reply, result)
            }
            Command::FreeBuildFolders {
                session_repo_id,
                reply,
            } => {
                let result = self.free_build_folders(&session_repo_id).await;
                self.answer_with(reply, result)
            }
            Command::Interrupt { reply } => {
                let result = self.interrupt().await;
                self.answer(reply, result)
            }
            Command::Withdraw { input_id, reply } => {
                let result = self.withdraw(&input_id).await;
                self.answer_with(reply, result)
            }
            Command::ResumeOn {
                runner,
                model,
                reply,
            } => {
                let result = self.resume_on(runner, model).await;
                self.answer(reply, result)
            }
            Command::Resume { automatic, reply } => {
                let result = self.resume(automatic).await;
                self.answer(reply, result)
            }
            Command::SetAutoResume { enabled, reply } => {
                let result = self.set_auto_resume(enabled).await;
                self.answer_with(reply, result)
            }
            Command::SetAdvisor { enabled, reply } => {
                let result = self.set_advisor(enabled).await;
                self.answer_with(reply, result)
            }
            Command::Stop { by, reply } => {
                let result = self.stop(by).await;
                self.answer(reply, result)
            }
            Command::Permission {
                request_id,
                decision,
                message,
                reply,
            } => {
                let result = self.answer_permission(request_id, decision, message).await;
                self.answer(reply, result)
            }
            Command::Attach {
                request,
                agent_id,
                reply,
            } => {
                let queued = QueuedAttach {
                    request,
                    agent_id,
                    reply,
                };
                self.attach_or_queue(queued).await
            }
            Command::Ship {
                title,
                body,
                draft,
                reply,
            } => {
                let result = self.begin_ship(title, body, draft);
                self.answer(reply, result)
            }
            Command::Poll { reply } => {
                let polled = self.begin_poll(reply).await;
                self.or_halt(polled, "could not record the pull requests")
            }
        }
    }

    /// Sends the result of a command to its caller. A refusal is an answer
    /// like any other; anything else means the driver cannot go on.
    fn answer(&self, reply: Reply, result: Result<()>) -> std::result::Result<(), Halt> {
        self.answer_with(reply, result)
    }

    fn answer_with<T>(&self, reply: Reply<T>, result: Result<T>) -> std::result::Result<(), Halt> {
        self.answer_as(reply, result, "session command failed")
    }

    /// [`Self::answer_with`], logging a failure as `what`.
    fn answer_as<T>(
        &self,
        reply: Reply<T>,
        result: Result<T>,
        what: &str,
    ) -> std::result::Result<(), Halt> {
        let halt = match &result {
            Err(err) if !err.is_refusal() => {
                tracing::error!(session = %self.session_id, %err, "{what}");
                Err(Halt)
            }
            _ => Ok(()),
        };
        let _ = reply.send(result);
        halt
    }

    async fn on_output(&mut self, output: Option<RunnerOutput>) -> Result<()> {
        match output {
            Some(RunnerOutput::Retry(retry)) => self.retry(retry).await,
            Some(RunnerOutput::CompactionAvailable(available)) => {
                self.compaction_available(available).await
            }
            Some(RunnerOutput::Event(EventBody::Compaction {
                action: calin_proto::CompactionAction::Observed,
                ..
            })) => self.compaction_observed().await,
            Some(RunnerOutput::Event(body)) => self.agent_event(body, None).await,
            Some(RunnerOutput::SubagentEvent { key, body }) => {
                self.agent_event(body, Some(&key)).await
            }
            Some(RunnerOutput::SubagentStarted(start)) => self.subagent_started(start).await,
            Some(RunnerOutput::SubagentEnded { key, ok }) => self.subagent_ended(&key, ok).await,
            Some(RunnerOutput::PermissionRequest(ask)) => self.permission_requested(ask).await,
            Some(RunnerOutput::PermissionVoid(request)) => self.permission_void(&request).await,
            Some(RunnerOutput::NativeSession { id, model }) => self.native_session(id, model).await,
            Some(RunnerOutput::Limits(windows)) => self.limits(windows).await,
            Some(RunnerOutput::LimitReached(hit)) => {
                self.limit_hit = Some(hit);
                Ok(())
            }
            Some(RunnerOutput::InputTaken) => self.input_taken().await,
            Some(RunnerOutput::TurnEnded) if self.previous_lead.is_some() => {
                self.fail("The replacement did not report a conversation.".into())
                    .await
            }
            Some(RunnerOutput::TurnEnded) => self.turn_ended().await,
            Some(RunnerOutput::Exited(Exit::Ok)) => self.agent_exited().await,
            Some(RunnerOutput::Exited(Exit::Error(message))) => self.fail(message).await,
            None => {
                self.fail("the agent ended without a result".to_owned())
                    .await
            }
        }
    }

    /// Records the prompt, answers the caller, then goes on to the repos and
    /// the first turn without making the caller wait for either.
    async fn start(
        &mut self,
        reservation: Option<Reservation>,
        brief: Option<(AgentMessage, String)>,
        reply: Reply<SessionDetail>,
    ) -> std::result::Result<(), Halt> {
        let recorded = async {
            // A session that has to wait says so from its first event on.
            let reason = (!self.take_slot()).then(|| WAITING_FOR_SLOT.to_owned());
            self.set_status(SessionStatus::Queued, reason).await?;
            let prompt = match brief {
                // A child's prompt is the brief it was dispatched with: it
                // arrives as a message, caused by the one its parent sent.
                Some((message, sent)) => {
                    EventDraft::new(EventBody::MessageReceived { message }).parent(Some(sent))
                }
                None => EventDraft::new(EventBody::UserMessage {
                    text: self.prompt.clone(),
                    attachments: self.setup.attachments.clone(),
                }),
            };
            let message = self.append(prompt).await?;
            let detail = self.inner.store.session(&self.session_id).await?;
            Ok::<_, Error>((message.id.clone(), detail))
        }
        .await;
        let cause = match recorded {
            Ok((cause, detail)) => {
                let _ = reply.send(Ok(detail));
                cause
            }
            Err(err) => {
                tracing::error!(session = %self.session_id, %err, "could not record the new session");
                let _ = reply.send(Err(err));
                return Err(Halt);
            }
        };
        let prompt = self.initial_prompt().await;
        let launched = self.launch(prompt, cause, reservation).await;
        self.or_halt(launched, "could not start the session")
    }

    async fn initial_prompt(&self) -> String {
        if self.setup.dispatch.is_some() {
            let parent = self.parent_title().await.unwrap_or_default();
            briefing::dispatch_text(&parent, &self.prompt)
        } else {
            self.task()
        }
    }

    /// What the session asks of its agent: the prompt the user wrote, then
    /// what only the agent is handed (the issue it starts from).
    fn task(&self) -> String {
        let task = briefing::with_context(&self.prompt, self.setup.context.as_deref());
        self.with_attachments(&task, &self.setup.attachments)
    }

    /// `text` followed by where the agent finds the files sent with it.
    fn with_attachments(&self, text: &str, attachments: &[Attachment]) -> String {
        let store = &self.inner.attachments;
        let files: Vec<(PathBuf, &Attachment)> = attachments
            .iter()
            .map(|file| (store.path(&self.session_id, file), file))
            .collect();
        briefing::with_attachments(text, &files)
    }

    /// Keeps the agent's report of the plan limits and logs it when the
    /// rule of the integrations spec, section 1, says to.
    async fn limits(&mut self, windows: Vec<LimitWindow>) -> Result<()> {
        let Some(agent_id) = self.lead.as_ref().map(|lead| lead.id.clone()) else {
            return Ok(());
        };
        let now = self.inner.config.clock.now_ms();
        let board = &self.inner.limits;
        if board.report(&self.runner_id, &self.session_id, &agent_id, &windows, now) {
            let draft = self.by_agent(EventBody::Limits { windows });
            self.append(draft.parent(self.cause.clone())).await?;
        }
        Ok(())
    }

    /// The title of the session that dispatched this one, when one did.
    async fn parent_title(&self) -> Option<String> {
        let parent = &self.setup.dispatch.as_ref()?.parent_session_id;
        let detail = self.inner.store.session(parent).await.ok()?;
        Some(detail.session.title)
    }

    async fn set_archived(&mut self, archived: bool) -> Result<()> {
        let manager = self.manager();
        if !manager
            .archive_change_needed(&self.session_id, archived)
            .await?
        {
            return Ok(());
        }
        self.append(EventDraft::new(EventBody::SessionArchived { archived }))
            .await?;
        if archived {
            manager.free_build_folders_later(&self.session_id);
        } else {
            if self.status == SessionStatus::Done {
                self.settle(SessionStatus::Review).await?;
            }
            manager.set_up_freed_later(&self.session_id);
        }
        Ok(())
    }

    async fn message(
        &mut self,
        text: String,
        attachments: Vec<Attachment>,
        choice: Option<calin_proto::IdleChoice>,
    ) -> Result<Option<calin_proto::IdleOffer>> {
        if !takes_messages(self.status) {
            return Err(closed(self.status));
        }
        let idle = self.idle_input(&text, choice).await?;
        if idle.as_ref().is_some_and(|input| input.offer) {
            return Ok(Some(calin_proto::IdleOffer {
                after_seq: self.head_seq,
            }));
        }
        let manager = self.manager();
        manager
            .take_attachments(&self.session_id, attachments.clone())
            .await?;
        manager.disarm_auto_resume(&self.session_id);
        // A worktree deleted by the clean-up comes back for the turn.
        self.restore_missing().await?;
        self.recover_conversation().await;
        let body = if idle
            .as_ref()
            .is_some_and(|input| !input.policy.observe_only)
        {
            idle_handoff::resume_text(&text).unwrap_or(&text)
        } else {
            &text
        };
        let handed = self.with_attachments(body, &attachments);
        let message = self
            .append(EventDraft::new(EventBody::UserMessage {
                text,
                attachments,
            }))
            .await?;
        let queued = Queued {
            text: handed,
            event_id: message.id.clone(),
        };
        self.idle_input = idle;
        let result = self.hand_on(queued).await;
        self.idle_input = None;
        result.map(|()| None)
    }

    async fn set_todo(&mut self, todo: SetTodoRequest) -> Result<()> {
        let detail = self.inner.store.session(&self.session_id).await?;
        if detail.session.archived || is_closed(self.status) {
            return Err(Error::Conflict("the session is archived or closed".into()));
        }
        let input = match todo_change(&detail.steps, &todo)? {
            TodoChange::Unchanged => return Ok(()),
            TodoChange::Record => None,
            TodoChange::Resume => {
                if self.waits_on_user()
                    || !matches!(self.status, SessionStatus::Running | SessionStatus::Review)
                {
                    return Err(Error::Conflict(
                        "the session cannot resume from a checklist right now".into(),
                    ));
                }
                self.restore_missing().await?;
                Some(format!(
                    "[Calin] The user checked the last blocking manual item for step {:?}. \
                     Continue this step. This does not grant permission or answer a question.",
                    todo.step
                ))
            }
        };
        let resumed = input.is_some();
        let event = self
            .append(EventDraft::new(EventBody::TodoChanged { todo, resumed }))
            .await?;
        if let Some(text) = input {
            self.hand_on(Queued {
                text,
                event_id: event.id.clone(),
            })
            .await?;
        }
        Ok(())
    }

    /// Hands an input to the lead: into the turn that runs when its agent
    /// takes input mid-turn, else in a turn of its own. One that has to
    /// wait is queued, with what it waits for on record.
    async fn hand_on(&mut self, queued: Queued) -> Result<()> {
        if let Some(until) = self.input_wait() {
            self.note_wait(&queued.event_id, until).await?;
            self.pending.push_back(queued);
            return Ok(());
        }
        self.pending.push_back(queued);
        match self.in_turn {
            // Into the turn that runs, behind what it already holds.
            true => self.hand_waiting().await,
            false => self.run_pending().await,
        }
    }

    fn input_wait(&self) -> Option<InputWait> {
        if self.preparation.is_some() {
            Some(InputWait::Preparing)
        } else if self.shipping.is_some() {
            Some(InputWait::Shipping)
        } else if self.parked.is_some() {
            Some(InputWait::Slot)
        } else if self.run_holds_lead() {
            Some(InputWait::Workflow)
        } else if self.in_turn
            && (!self.takes_input
                || self.model_change_pending()
                || self.interrupted
                || self.overload.pending.is_some()
                || self.limit_hit.is_some()
                || self.compaction.running())
        {
            Some(InputWait::TurnEnd)
        } else {
            None
        }
    }

    /// True while no turn may start on an input: one runs, or the input waits.
    fn defers_input(&self) -> bool {
        self.in_turn || self.input_wait().is_some()
    }

    /// Records that the input `input_id`, held by Calin, waits `until`;
    /// `input_handed` ends it.
    async fn note_wait(&mut self, input_id: &str, until: InputWait) -> Result<()> {
        let held = Wait {
            until,
            written: false,
        };
        self.record_wait(input_id, held).await
    }

    async fn record_wait(&mut self, input_id: &str, wait: Wait) -> Result<()> {
        let queued = EventBody::InputQueued {
            input_id: input_id.to_owned(),
            until: wait.until,
            written: wait.written.then_some(true),
        };
        self.append(EventDraft::new(queued).parent(Some(input_id.to_owned())))
            .await?;
        self.waited.insert(input_id.to_owned(), wait);
        Ok(())
    }

    /// Puts on record that each input Calin holds waits `until` now, when
    /// that is news.
    async fn note_pending(&mut self, until: InputWait) -> Result<()> {
        let held = Wait {
            until,
            written: false,
        };
        let changed: Vec<String> = self
            .pending
            .iter()
            .map(|queued| &queued.event_id)
            .filter(|id| self.waited.get(*id) != Some(&held))
            .cloned()
            .collect();
        for id in changed {
            self.record_wait(&id, held).await?;
        }
        Ok(())
    }

    /// True while a tool call of the lead's own runs (not a subagent's).
    fn lead_calls_tool(&self) -> bool {
        let lead = self.lead.as_ref().map(|lead| lead.id.as_str());
        self.turn_items
            .values()
            .any(|item| item.tool.is_some() && item.agent_id.as_deref() == lead)
    }

    /// Writes `queued` to the agent whose turn runs: it reads it at its next
    /// step, in this turn. Until then it is on record as written and waiting
    /// for that.
    async fn hand_mid_turn(&mut self, queued: Queued) -> Result<()> {
        let written = Wait {
            until: InputWait::NextStep,
            written: true,
        };
        self.record_wait(&queued.event_id, written).await?;
        let text = self.with_notes(queued.text);
        // A turn that runs out of the allowance is handed over with all it read.
        if let Some(turn) = &mut self.turn_text {
            turn.push_str("\n\n");
            turn.push_str(&text);
        }
        self.send_to_agent(text, queued.event_id).await
    }

    /// Hands what waits to the agent whose turn runs, when it takes input
    /// mid-turn and nothing else holds it: written while a tool call of the
    /// agent's own runs, it is read when that call returns, the agent's next
    /// step. Until one runs Calin holds it, so that the user can still take
    /// a message back; written after the call returned, it would be read
    /// only at the call after (the "Messages" semantics in
    /// `calin-proto/src/api.rs`).
    async fn hand_waiting(&mut self) -> Result<()> {
        // Not for an agent being stopped either: its handle is gone already.
        if !self.in_turn
            || !self.takes_input
            || self.handle.is_none()
            || self.input_wait().is_some()
        {
            return Ok(());
        }
        if !self.lead_calls_tool() {
            return self.note_pending(InputWait::NextStep).await;
        }
        while self.in_turn && self.takes_input && self.input_wait().is_none() {
            let Some(next) = self.pending.pop_front() else {
                break;
            };
            self.hand_mid_turn(next).await?;
        }
        Ok(())
    }

    /// Writes `text`, the input `cause` recorded, to the running agent. An
    /// agent that is gone fails the session.
    async fn send_to_agent(&mut self, text: String, cause: String) -> Result<()> {
        let sent = self
            .handle
            .as_ref()
            .is_some_and(|handle| handle.send_message(text.clone()).is_ok());
        if !sent {
            return self.fail("the agent is no longer running".to_owned()).await;
        }
        self.handed(Queued {
            text,
            event_id: cause,
        })
        .await
    }

    /// The agent was written `queued`. One that takes input mid-turn says
    /// when it read it (`input_taken`); any other has it with its turn.
    async fn handed(&mut self, queued: Queued) -> Result<()> {
        if self.takes_input {
            self.sent.push_back(queued);
            return Ok(());
        }
        self.input_handed(&queued.event_id).await
    }

    /// The agent read the oldest text it was handed: what it does next
    /// answers that input.
    async fn input_taken(&mut self) -> Result<()> {
        let Some(taken) = self.sent.pop_front() else {
            return Ok(());
        };
        self.cause = Some(taken.event_id.clone());
        self.input_handed(&taken.event_id).await
    }

    /// Ends the wait of the input `input_id`, when one is on record.
    async fn input_handed(&mut self, input_id: &str) -> Result<()> {
        if self.waited.remove(input_id).is_none() {
            return Ok(());
        }
        let handed = EventBody::InputHanded {
            input_id: input_id.to_owned(),
        };
        let handed = self.by_agent(handed).parent(Some(input_id.to_owned()));
        self.append(handed).await?;
        Ok(())
    }

    /// Takes back the user's message `input_id` while it still waits in
    /// Calin (the "Messages" semantics in `calin-proto/src/api.rs`). Decided
    /// here, where inputs are handed, so that a message is never both.
    async fn withdraw(&mut self, input_id: &str) -> Result<WithdrawnMessage> {
        let message = self.user_message(input_id).await?;
        let taken = || {
            Error::Conflict(
                "the agent already has this message, so it can no longer be taken back".to_owned(),
            )
        };
        if message.withdrawn {
            return Err(Error::Conflict(
                "this message was already taken back".to_owned(),
            ));
        }
        // Never said to wait: the agent's at once, or the prompt a queued
        // session starts on, which is the session's own state.
        if message.handed || !message.queued {
            return Err(taken());
        }
        if let Some(at) = self.pending.iter().position(|q| q.event_id == input_id) {
            self.pending.remove(at);
            self.waited.remove(input_id);
            self.withdrawn(input_id).await?;
            self.rest_if_nothing_waits().await?;
        } else if let Some(was) = self.parked_launch(input_id) {
            self.waited.remove(input_id);
            self.leave_queue();
            self.withdrawn(input_id).await?;
            if !self.pending.is_empty() {
                self.run_pending().await?;
            } else if self.status != was {
                self.set_status(was, None).await?;
            }
        } else if self.waited.contains_key(input_id) {
            // Written to the agent, or on its way into a turn: it is the agent's.
            return Err(taken());
        } else {
            // Waited for a driver a restart, a stop or a failure dropped:
            // nothing will hand it any more.
            self.withdrawn(input_id).await?;
        }
        Ok(WithdrawnMessage {
            text: message.text,
            attachments: message.attachments,
        })
    }

    async fn withdrawn(&mut self, input_id: &str) -> Result<()> {
        let withdrawn = EventBody::InputWithdrawn {
            input_id: input_id.to_owned(),
        };
        self.append(EventDraft::new(withdrawn).parent(Some(input_id.to_owned())))
            .await?;
        Ok(())
    }

    /// The status the session had before it joined the queue to run a turn
    /// on `input_id`, when that is what it waits for.
    fn parked_launch(&self, input_id: &str) -> Option<SessionStatus> {
        match &self.parked {
            Some(Parked {
                then: Resume::Launch { cause, was, .. },
                ..
            }) if cause == input_id => Some(*was),
            _ => None,
        }
    }

    /// A session that waited for a slot only to run what was taken back
    /// rests instead.
    async fn rest_if_nothing_waits(&mut self) -> Result<()> {
        let turn_parked = matches!(
            &self.parked,
            Some(Parked {
                then: Resume::Turn,
                ..
            })
        );
        if self.in_turn || !self.pending.is_empty() || !turn_parked {
            return Ok(());
        }
        self.leave_queue();
        self.rest().await
    }

    /// The user's message `input_id` as the log has it: what was typed, and
    /// whether it waited, was handed or was taken back. `Missing` when no
    /// `user_message` of this session has that id.
    async fn user_message(&self, input_id: &str) -> Result<UserMessage> {
        let events = self
            .inner
            .store
            .subscribe(&self.session_id, 0)
            .await?
            .backlog;
        let mut found: Option<UserMessage> = None;
        for event in &events {
            match (&event.body, &mut found) {
                (EventBody::UserMessage { text, attachments }, None) if event.id == input_id => {
                    found = Some(UserMessage {
                        text: text.clone(),
                        attachments: attachments.clone(),
                        queued: false,
                        handed: false,
                        withdrawn: false,
                    });
                }
                (EventBody::InputQueued { input_id: id, .. }, Some(message)) if id == input_id => {
                    message.queued = true;
                }
                (EventBody::InputHanded { input_id: id }, Some(message)) if id == input_id => {
                    message.handed = true;
                }
                (EventBody::InputWithdrawn { input_id: id }, Some(message)) if id == input_id => {
                    message.withdrawn = true;
                }
                _ => {}
            }
        }
        found.ok_or_else(|| {
            Error::Missing(format!(
                "this session has no message of the user's with id {input_id}"
            ))
        })
    }

    /// True when the session may be `preparing` or `running`: it holds a
    /// queue slot, or took a free one just now. A child session always may:
    /// the queue is for root sessions.
    fn take_slot(&self) -> bool {
        self.setup.dispatch.is_some() || self.inner.queue.try_acquire(&self.session_id)
    }

    /// Gives the session's slot back, or its place in the queue.
    fn leave_queue(&mut self) {
        self.parked = None;
        if self.setup.dispatch.is_none() {
            self.inner.queue.leave(&self.session_id);
        }
    }

    /// Joins the queue: the session is `queued` until a slot is free, then
    /// goes on with `then`.
    async fn park(&mut self, then: Resume) -> Result<()> {
        let granted = match self.inner.queue.acquire(&self.session_id) {
            Slot::Wait(granted) => granted,
            // One was freed since the caller looked: the wait is over
            // before it began.
            Slot::Held => {
                let (now, granted) = oneshot::channel();
                let _ = now.send(());
                granted
            }
        };
        self.parked = Some(Parked { granted, then });
        if self.status != SessionStatus::Queued {
            let reason = Some(WAITING_FOR_SLOT.to_owned());
            self.set_status(SessionStatus::Queued, reason).await?;
        }
        Ok(())
    }

    /// Parks a turn on `text` until a slot is free; its input waits for that.
    async fn wait_for_slot(
        &mut self,
        text: String,
        cause: String,
        reservation: Option<Reservation>,
    ) -> Result<()> {
        // Not for the prompt of a session that starts queued: that is the
        // session's own state, not a message held back.
        if self.lead.is_some() {
            self.note_wait(&cause, InputWait::Slot).await?;
        }
        let waits = Resume::Launch {
            text,
            cause,
            reservation,
            was: self.status,
        };
        self.park(waits).await
    }

    /// The session holds a slot now: it goes on with what waited for one.
    async fn on_granted(&mut self, granted: bool) -> Result<()> {
        let Some(parked) = self.parked.take() else {
            return Ok(());
        };
        if !granted {
            // The queue lost track of the session; join it again.
            return self.park(parked.then).await;
        }
        match parked.then {
            Resume::Launch {
                text,
                cause,
                reservation,
                ..
            } => self.launch(text, cause, reservation).await,
            Resume::Turn if self.in_turn => {
                self.resume_status().await?;
                self.forward_held();
                self.hand_waiting().await
            }
            Resume::Turn if self.pending.is_empty() || self.run_holds_lead() => self.rest().await,
            Resume::Turn => self.run_pending().await,
            Resume::Action(action) => self.begin(*action).await,
        }
    }

    /// Hands the agent the decisions that waited for a slot with the session.
    fn forward_held(&mut self) {
        for (open, decision, message) in std::mem::take(&mut self.held) {
            self.forward_decision(open, decision, message);
        }
    }

    /// The id of the lead agent, also before it starts.
    fn lead_agent_id(&mut self) -> String {
        match &self.lead {
            Some(lead) => lead.id.clone(),
            None => self
                .reserved_lead
                .get_or_insert_with(|| Ulid::generate().to_string())
                .clone(),
        }
    }

    /// Starts a turn on the message that waited longest, if one waits.
    async fn run_pending(&mut self) -> Result<()> {
        // The front of the queue is the newest message, unless an interrupt
        // or a ship held earlier ones back: those run first.
        let Some(next) = self.pending.pop_front() else {
            return Ok(());
        };
        let text = if self.lead.is_some() {
            next.text
        } else {
            // No agent ever saw the prompt (the session failed before one
            // started), so the message alone would have no context.
            format!("{}\n\n{}", self.initial_prompt().await, next.text)
        };
        self.launch(text, next.event_id, None).await
    }

    /// Runs a turn on `text`, after making the session's repos ready if some
    /// are not yet.
    async fn launch(
        &mut self,
        text: String,
        cause: String,
        reservation: Option<Reservation>,
    ) -> Result<()> {
        if !self.take_slot() {
            return self.wait_for_slot(text, cause, reservation).await;
        }
        self.cause = Some(cause.clone());
        // By repo, not by count: repos attached later are in the list too.
        let attached = |wanted: &AttachRepoRequest| {
            let same = |repo: &SessionRepo| repo.repo_id == wanted.repo_id;
            self.repos.iter().any(same)
        };
        let wanted: Vec<AttachRepoRequest> = self
            .setup
            .repos
            .iter()
            .filter(|wanted| !attached(wanted))
            .cloned()
            .collect();
        if wanted.is_empty() {
            return self.first_turn(text, cause).await;
        }
        self.set_status(SessionStatus::Preparing, None).await?;
        // The first repo the session was created with is where its agent works.
        let first = self.setup.repos.first().map(|repo| repo.repo_id.clone());
        let mut plans = Vec::with_capacity(wanted.len());
        for wanted in wanted {
            let Some(repo) = self.inner.repos.get(&wanted.repo_id).await else {
                let message = format!("repo {} is no longer registered", wanted.repo_id);
                return self.fail(message).await;
            };
            let primary = first.as_ref() == Some(&repo.id);
            plans.push(self.plan(repo, wanted.mode.unwrap_or_default(), primary));
        }
        let (results, receiver) = mpsc::channel(plans.len().max(1));
        let cancel = Arc::new(AtomicBool::new(false));
        tokio::spawn(prepare(plans, results, Arc::clone(&cancel)));
        self.preparation = Some(Preparation {
            results: receiver,
            cancel,
            text,
            cause,
            _reservation: reservation,
        });
        Ok(())
    }

    /// The repos are ready: the session's workflow starts if it has one that
    /// did not start yet, else a turn on `text`.
    async fn first_turn(&mut self, text: String, cause: String) -> Result<()> {
        match self.workflow.take() {
            Some(workflow) => self.start_run(*workflow, cause).await,
            None => self.begin_turn(text, cause).await,
        }
    }

    /// How to make `repo` ready for this session.
    fn plan(&self, repo: Repo, mode: RepoMode, primary: bool) -> AttachPlan {
        let repo_id = repo.id.clone();
        // A session started from a pull request works on its head branch.
        let given = self.setup.branches.get(&repo_id).cloned();
        let fetch_limit = given
            .as_ref()
            .filter(|_| !self.inner.registry.dry_run())
            .map(|_| self.inner.config.push_timeout);
        let dispatch = self.setup.dispatch.as_ref();
        let start = match dispatch.and_then(|dispatch| dispatch.start_points.get(&repo_id)) {
            Some(commit) => Start::Commit(commit.clone()),
            None if given.is_some() => Start::CloneHead,
            None => Start::DefaultBranch,
        };
        AttachPlan {
            session_id: self.session_id.clone(),
            folder: calin_git::session_folder_name(&self.title, &self.session_id),
            repo,
            mode,
            branch: given
                .unwrap_or_else(|| calin_git::session_branch_name(&self.title, &self.session_id)),
            fetch_limit,
            primary,
            start,
            setup_limit: self.inner.config.setup_limit,
        }
    }

    async fn on_prepared(&mut self, prepared: Option<Prepared>) -> Result<()> {
        match prepared {
            Some(Prepared::Repo(repo)) => self.attach(repo, None).await,
            Some(Prepared::SetupStarted(item)) => self.setup_started(item).await,
            Some(Prepared::SetupEnded { item, failure }) => self.setup_ended(item, failure).await,
            Some(Prepared::Failed { repo, error }) => {
                self.preparation = None;
                self.fail(format!("could not prepare repo {repo}: {error}"))
                    .await
            }
            None => match self.preparation.take() {
                Some(preparation) => self.first_turn(preparation.text, preparation.cause).await,
                None => Ok(()),
            },
        }
    }

    /// Records a repo that is ready. `agent_id` is the agent that asked for
    /// it through Calin's tools, if one did.
    async fn attach(&mut self, repo: SessionRepo, agent_id: Option<&str>) -> Result<()> {
        let mut attached =
            EventDraft::new(EventBody::RepoAttached { repo }).parent(self.cause.clone());
        if let Some(agent_id) = agent_id {
            attached = attached.agent(agent_id);
        }
        self.append(attached).await?;
        Ok(())
    }

    /// The setup command shows in the transcript as a tool call nobody but
    /// the orchestrator made.
    async fn setup_started(&mut self, item: Item) -> Result<()> {
        self.record(EventBody::ItemStarted { item }).await?;
        Ok(())
    }

    /// A setup that failed is said, and the session goes on: the agent can
    /// often work without it, or run it again itself.
    async fn setup_ended(&mut self, item: Item, failure: Option<String>) -> Result<()> {
        self.record(EventBody::ItemCompleted { item }).await?;
        if let Some(message) = failure {
            self.record(EventBody::Error { message }).await?;
        }
        Ok(())
    }

    /// Takes up an attach request, or queues it behind the one in progress.
    async fn attach_or_queue(&mut self, queued: QueuedAttach) -> std::result::Result<(), Halt> {
        if self.attaching.is_some() {
            self.attach_queue.push_back(queued);
            return Ok(());
        }
        self.begin_attach(queued).await
    }

    /// Starts making a repo ready for a session that is already at work.
    /// The caller is answered when the repo is ready, or at once when the
    /// request cannot be met.
    async fn begin_attach(&mut self, queued: QueuedAttach) -> std::result::Result<(), Halt> {
        let QueuedAttach {
            request,
            agent_id,
            reply,
        } = queued;
        match self.plan_attach(&request).await {
            Ok((plan, reservation)) => {
                let (results, receiver) = mpsc::channel(4);
                let cancel = Arc::new(AtomicBool::new(false));
                tokio::spawn(prepare(vec![plan], results, Arc::clone(&cancel)));
                self.attaching = Some(Attaching {
                    results: receiver,
                    cancel,
                    agent_id,
                    reply,
                    attached: None,
                    _reservation: reservation,
                });
                Ok(())
            }
            Err(err) => self.answer_as(reply, Err(err), "could not attach a repo"),
        }
    }

    async fn plan_attach(&self, request: &AttachRepoRequest) -> Result<(AttachPlan, Reservation)> {
        if !takes_repos(self.status) {
            return Err(no_attaching(self.status));
        }
        let Some(repo) = self.inner.repos.get(&request.repo_id).await else {
            return Err(Error::Missing(format!("unknown repo {}", request.repo_id)));
        };
        let mode = request.mode.unwrap_or_default();
        match self.repos.iter().find(|r| r.repo_id == repo.id) {
            // The agent's working directory, where its conversation lives,
            // must not move to a new worktree.
            Some(read) if read.mode == RepoMode::Read && mode == RepoMode::Write => {
                if read.primary {
                    return Err(Error::Conflict(format!(
                        "{} is the primary repo of this session, attached read-only at {}: \
                         its mode cannot change",
                        read.name, read.path
                    )));
                }
            }
            Some(attached) => {
                return Err(Error::Conflict(format!(
                    "{} is already attached to this session, at {}",
                    attached.name, attached.path
                )));
            }
            None => {}
        }
        // The name is the repo's folder in the session.
        if self
            .repos
            .iter()
            .any(|attached| attached.name == repo.name && attached.repo_id != repo.id)
        {
            return Err(Error::Conflict(format!(
                "another repo named {} is attached to this session",
                repo.name
            )));
        }
        // Refuses a repo without a clone, and holds the others in place.
        let reservation = self.inner.repos.reserve(&[&repo.id]).await?;
        // Never the primary: the agent already works somewhere.
        let plan = self.plan(repo, mode, false);
        Ok((plan, reservation))
    }

    async fn on_attached(&mut self, prepared: Option<Prepared>) -> Result<()> {
        match prepared {
            Some(Prepared::Repo(repo)) => self.attach_recorded(repo).await,
            Some(Prepared::SetupStarted(item)) => self.setup_started(item).await,
            Some(Prepared::SetupEnded { item, failure }) => self.setup_ended(item, failure).await,
            Some(Prepared::Failed { repo, error }) => {
                tracing::warn!(session = %self.session_id, %repo, %error, "could not attach a repo");
                if let Some(attaching) = self.attaching.take() {
                    let _ = attaching.reply.send(Err(error));
                }
                self.next_attach().await
            }
            None => {
                self.attach_ended().await;
                self.next_attach().await
            }
        }
    }

    /// The repo being attached is on record, by the agent that asked for
    /// it, if one did; its setup may still be running.
    async fn attach_recorded(&mut self, repo: SessionRepo) -> Result<()> {
        let agent_id = self.attaching.as_ref().and_then(|a| a.agent_id.clone());
        self.attach(repo.clone(), agent_id.as_deref()).await?;
        if let Some(attaching) = &mut self.attaching {
            attaching.attached = Some(repo);
        }
        Ok(())
    }

    /// The attach in progress is over: its caller is answered with the
    /// repo, once the repo is tracked.
    async fn attach_ended(&mut self) {
        let Some(attaching) = self.attaching.take() else {
            return;
        };
        let result = attaching.attached.ok_or_else(no_longer_active);
        // An agent that asked is told by its tool's result. One that did
        // not is told with the next message, unless it is not running: its
        // next start names every repo.
        if let (Ok(repo), None, true) = (&result, &attaching.agent_id, self.handle.is_some()) {
            self.notes.push(briefing::attach_note(repo));
        }
        // Tracked from now on, before anyone is told it is there.
        let tracker = unreported::tracker(&self.inner.trackers, &self.session_id);
        if let (Ok(repo), Some(tracker)) = (&result, tracker) {
            tracker.lock().await.attached(&self.session_id, repo).await;
        }
        let _ = attaching.reply.send(result);
    }

    /// Takes up the next attach request that waited for the one that ended.
    async fn next_attach(&mut self) -> Result<()> {
        while self.attaching.is_none() {
            let Some(queued) = self.attach_queue.pop_front() else {
                break;
            };
            if self.begin_attach(queued).await.is_err() {
                return Err(Error::Closed);
            }
        }
        Ok(())
    }

    /// Ends the attach in progress, as far as it can be ended, and answers
    /// everyone who waits for one.
    fn abort_attaching(&mut self) {
        if let Some(attaching) = self.attaching.take() {
            attaching.cancel.store(true, Ordering::Relaxed);
            let _ = attaching
                .reply
                .send(attaching.attached.ok_or_else(no_longer_active));
        }
        for queued in self.attach_queue.drain(..) {
            let _ = queued.reply.send(Err(no_longer_active()));
        }
    }

    fn model_change_pending(&self) -> bool {
        self.running_model != self.setup.model
    }

    fn restart_needed(&self) -> bool {
        self.handle.is_some()
            && (self.model_change_pending() || self.running_effort != self.setup.effort)
    }

    /// Starts a turn on `text`, starting the agent first if it is not running.
    async fn begin_turn(&mut self, text: String, cause: String) -> Result<()> {
        // A turn that starts while another is held: the held one runs next.
        if let Some(held) = self.paused.take() {
            self.pending.push_front(Queued {
                text: held.text,
                event_id: held.cause.unwrap_or_default(),
            });
        }
        // A session that waits on the user stays `waiting` through the turn.
        if !self.waits_on_user() && !self.take_slot() {
            return self.wait_for_slot(text, cause, None).await;
        }
        self.cause = Some(cause);
        let text = self.idle_return(text).await?;
        self.interrupted = false;
        self.resume_status().await?;
        // What the agent is handed, which may say more than the user wrote.
        let text = self.with_notes(text);
        self.turn_text = Some(text.clone());
        if self.restart_needed() {
            Box::pin(self.stop_agent()).await?;
            self.drop_agent().await?;
        }
        // What the repos hold now is not this turn's doing: neither what was
        // there when the agent starts, nor what the user changed in a
        // terminal or another editor since its last turn.
        let mut tracker = unreported::fresh(&self.inner.trackers, &self.session_id).await;
        unreported::baseline(&mut tracker, &self.session_id, &self.repos).await;
        drop(tracker);
        let Some(handle) = &self.handle else {
            return self.start_agent(text).await;
        };
        if handle.send_message(text.clone()).is_err() {
            return self.fail("the agent is no longer running".to_owned()).await;
        }
        self.set_agent_status(AgentStatus::Running).await?;
        self.in_turn = true;
        self.turn_handed(text).await
    }

    /// The turn that just began was handed `text`, for its cause; what else
    /// waits follows it into the turn when the agent takes that.
    async fn turn_handed(&mut self, text: String) -> Result<()> {
        let cause = self.cause.clone().unwrap_or_default();
        self.handed(Queued {
            text,
            event_id: cause,
        })
        .await?;
        self.hand_waiting().await
    }

    async fn set_model(&mut self, model: Option<String>) -> Result<()> {
        if self.setup.model != model {
            self.append(self.by_agent(EventBody::ModelChanged {
                model: model.clone(),
            }))
            .await?;
            self.expire_compaction().await?;
            self.setup.model = model;
            if self.in_turn && self.takes_input && !self.pending.is_empty() {
                match self.input_wait() {
                    Some(until) => self.note_pending(until).await?,
                    None => self.hand_waiting().await?,
                }
            }
        }
        Ok(())
    }

    async fn set_effort(&mut self, effort: Option<Effort>) -> Result<()> {
        if self.setup.effort != effort {
            self.append(self.by_agent(EventBody::EffortChanged { effort }))
                .await?;
            self.setup.effort = effort;
        }
        Ok(())
    }

    /// The lead's advisor from its next start on: a running agent keeps what
    /// it started with.
    async fn set_advisor(&mut self, enabled: bool) -> Result<()> {
        if self.advisor == enabled {
            return Ok(());
        }
        self.append(EventDraft::new(EventBody::AdvisorChanged { enabled }))
            .await?;
        self.advisor = enabled;
        Ok(())
    }

    /// Starts the lead agent on `text` in the session's working directory,
    /// with what it may reach; its first start puts it on record.
    async fn start_agent(&mut self, text: String) -> Result<()> {
        let Some(runner) = self.session_runner() else {
            let message = format!("runner {} is not available", self.runner_id);
            return self.fail(message).await;
        };
        let work_dir = self.inner.store.home().work_dir(&self.session_id);
        let cwd = match working_directory(&work_dir, &self.repos).await {
            Ok(cwd) => cwd,
            Err(err) => {
                let message = format!("the working directory cannot be used: {err}");
                return self.fail(message).await;
            }
        };
        let artifacts = self.inner.store.home().artifacts_dir(&self.session_id);
        let artifacts = match make_artifacts_dir(artifacts).await {
            Ok(dir) => dir,
            Err(err) => {
                let message = format!("the artifacts folder cannot be used: {err}");
                return self.fail(message).await;
            }
        };
        let (mut add_dirs, granted) = self.start_dirs();
        add_dirs.push(artifacts.clone());
        let permission_mode = self.start_mode();
        let agent_id = self.start_agent_id();
        let tool_endpoint = self.issue_token(&agent_id);
        let system_prompt = self
            .start_prompt(&cwd, &artifacts, tool_endpoint.is_some(), runner.as_ref())
            .await;
        let reported_tokens = self
            .inner
            .store
            .reported_tokens(&self.session_id, &agent_id)
            .await?;
        let params = StartParams {
            session_id: self.session_id.clone(),
            agent_id: agent_id.clone(),
            prompt: text.clone(),
            cwd,
            add_dirs,
            env: vec![(ENV_ARTIFACTS_DIR.into(), artifacts.into())],
            permission_mode,
            model: self.start_model(),
            effort: self.setup.effort,
            resume: self
                .lead
                .as_ref()
                .and_then(|lead| lead.native_session_id.clone()),
            reported_tokens,
            start_seq: self.head_seq,
            tool_endpoint,
            system_prompt: Some(system_prompt),
            agent: self.setup.agent.clone(),
            advisor: self.advisor,
        };
        let started = if runner.start_needs_blocking_io() {
            let launcher = runner.clone();
            blocking(move || Ok(launcher.start(params))).await?
        } else {
            runner.start(params)
        };
        match started {
            Ok(handle) => {
                self.handle = Some(handle);
                self.granted = granted;
                self.running_model.clone_from(&self.setup.model);
                self.running_effort = self.setup.effort;
                self.takes_input = runner.takes_input_mid_turn();
            }
            Err(err) => return self.fail(err.to_string()).await,
        }
        if self.previous_lead.is_none() {
            let model = self.setup.model.clone().or_else(|| runner.model());
            self.record_lead(agent_id, model, None).await?;
        }
        self.in_turn = true;
        self.turn_handed(text).await
    }

    /// The directories the agent gets besides its working directory, and
    /// the ids of the repos it works in without asking. A repo attached
    /// `read` is not a directory to work in: the agent asks before it
    /// touches one, and the policy answers.
    fn start_dirs(&self) -> (Vec<PathBuf>, HashSet<String>) {
        let main = primary(&self.repos).map(|repo| repo.id.clone());
        let open: Vec<&SessionRepo> = self
            .repos
            .iter()
            .filter(|repo| Some(&repo.id) == main.as_ref() || repo.mode != RepoMode::Read)
            .collect();
        let add_dirs = open
            .iter()
            .filter(|repo| Some(&repo.id) != main.as_ref())
            .map(|repo| PathBuf::from(&repo.path))
            .collect();
        let granted = open.iter().map(|repo| repo.id.clone()).collect();
        (add_dirs, granted)
    }

    /// An agent that accepts edits does not ask about the directory it
    /// works in. When that is a repo attached `read`, it has to ask about
    /// every edit, so that the policy can refuse those.
    fn start_mode(&self) -> PermissionMode {
        let read_only_home = primary(&self.repos).is_some_and(|r| r.mode == RepoMode::Read);
        match self.permission_mode {
            PermissionMode::AcceptEdits if read_only_home => PermissionMode::Ask,
            mode => mode,
        }
    }

    /// The id the lead starts as: its own, the one its dispatch message was
    /// addressed to, or the one kept for it.
    fn start_agent_id(&mut self) -> String {
        match (&self.lead, &self.setup.dispatch) {
            (Some(lead), _) => lead.id.clone(),
            (None, Some(dispatch)) => dispatch.lead_agent_id.clone(),
            (None, None) => self.lead_agent_id(),
        }
    }

    /// A token of its own for every start; the previous one is revoked
    /// here. Returns the address of Calin's tools for it, when there is one.
    fn issue_token(&mut self, agent_id: &str) -> Option<String> {
        self.token = self.inner.tool_endpoint().and_then(|_| {
            self.inner.tokens.issue(AgentRef {
                session_id: self.session_id.clone(),
                agent_id: agent_id.to_owned(),
            })
        });
        if self.token.is_some()
            && self.root_session_id == self.session_id
            && self.setup.role.as_deref() == Some(settings::PLANNER)
            && let Some(driver) = self.inner.drivers().get_mut(&self.session_id)
        {
            driver.planner_id = Some(agent_id.to_owned());
        }
        match (self.inner.tool_endpoint(), &self.token) {
            (Some(base), Some(token)) => Some(format!("{base}/{}", token.value())),
            _ => None,
        }
    }

    /// The system prompt of an agent that starts in `cwd` on `runner`.
    async fn start_prompt(
        &self,
        cwd: &Path,
        artifacts: &Path,
        tools: bool,
        runner: &dyn Runner,
    ) -> String {
        let parent_title = self.parent_title().await;
        let can_dispatch = self.may_have_children().await;
        let child = self.setup.dispatch.as_ref().map(|_| ChildOf {
            parent_title: parent_title.as_deref().unwrap_or_default(),
            can_dispatch,
        });
        let model = self.start_model().or_else(|| runner.model());
        let role = match (&self.setup.role, &self.setup.instructions) {
            (Some(name), Some(instructions)) => Some((name.as_str(), instructions.as_str())),
            _ => None,
        };
        let prompt = Prompt {
            repos: &self.repos,
            cwd,
            artifacts,
            tools,
            child,
            role,
            own: (runner.id(), model.as_deref(), self.setup.effort),
        };
        self.inner.system_prompt(prompt).await
    }

    /// The lead that just started runs again, or, at its first start, is
    /// put on record.
    async fn record_lead(
        &mut self,
        agent_id: String,
        model: Option<String>,
        native_session_id: Option<String>,
    ) -> Result<()> {
        if self.lead.is_some() {
            self.set_agent_status(AgentStatus::Running).await?;
            return Ok(());
        }
        let agent = Agent {
            id: agent_id.clone(),
            session_id: self.session_id.clone(),
            parent_agent_id: None,
            kind: AgentKind::Process,
            effort: self.setup.effort,
            team_role: self.setup.role.clone(),
            role: LEAD_ROLE.to_owned(),
            runner: self.runner_id.clone(),
            model: model.clone(),
            native_session_id: native_session_id.clone(),
            status: AgentStatus::Running,
            cost_usd: 0.0,
            tokens_in: 0,
            tokens_out: 0,
        };
        self.record(EventBody::AgentSpawned { agent }).await?;
        self.lead = Some(Lead {
            id: agent_id,
            status: AgentStatus::Running,
            idle_readings: Default::default(),
            last_turn_interrupted: false,
            native_session_id,
            model,
        });
        Ok(())
    }

    async fn turn_ended(&mut self) -> Result<()> {
        if !self.in_turn {
            return Ok(());
        }
        // The runner voided what was still unanswered; say so in the log.
        self.expire_permissions().await?;
        if let Some(model) = self.overload_boundary().await? {
            return self.continue_on(model).await;
        }
        if self.compaction_boundary().await? {
            return Ok(());
        }
        self.clear_turn_activity();
        let interrupted = std::mem::take(&mut self.interrupted);
        if let Some(lead) = &mut self.lead {
            lead.last_turn_interrupted = interrupted;
        }
        // Asked to stop, it stops: running out on the way changes nothing.
        if let Some(hit) = self.limit_hit.take().filter(|_| !interrupted) {
            // Boxed: moving the lead waits for it to stop, which reads its output.
            return Box::pin(self.ran_out(hit)).await;
        }
        self.capture_lead(interrupted);
        // The turn ended before the agent read what it was sent last: the
        // agent reads it in a turn it starts by itself (`Runner`, "Input
        // during a turn"). Nothing is sent again.
        if let Some(unread) = self.sent.front() {
            let (cause, text) = (unread.event_id.clone(), unread.text.clone());
            self.turn_text = Some(text);
            return self.turn_boundary(cause).await;
        }
        // What waits runs now, after an interrupted turn too.
        if self.pending.is_empty() {
            return self.rest_after_turn().await;
        }
        // The next turn follows at once when the session may run. One that
        // may not waits for a slot, with what it was handed.
        if !self.next_turn_runs() {
            return self.hold_next_turn().await;
        }
        let Some(next) = self.pending.pop_front() else {
            return self.rest_after_turn().await;
        };
        self.next_turn(next).await
    }

    /// True when a turn on what waits may begin now: the session waits on
    /// the user (and stays `waiting`), runs already, or takes a free slot.
    fn next_turn_runs(&self) -> bool {
        self.waits_on_user()
            || (self.parked.is_none()
                && (self.status == SessionStatus::Running || self.take_slot()))
    }

    /// The lead is idle, and the changes of the turn it ended are on record.
    async fn end_lead_turn(&mut self) -> Result<()> {
        let ended = self.set_agent_status(AgentStatus::Idle).await?;
        self.report_unreported(ended).await
    }

    async fn rest_after_turn(&mut self) -> Result<()> {
        self.in_turn = false;
        self.end_lead_turn().await?;
        self.rest().await
    }

    /// Ends the turn and waits for a slot with what is to follow it.
    async fn hold_next_turn(&mut self) -> Result<()> {
        self.in_turn = false;
        self.end_lead_turn().await?;
        if self.parked.is_none() {
            self.park(Resume::Turn).await?;
        }
        Ok(())
    }

    /// The next turn begins on `next`, which the agent is handed.
    async fn next_turn(&mut self, next: Queued) -> Result<()> {
        if self.restart_needed() {
            self.in_turn = false;
            self.end_lead_turn().await?;
            return self.begin_turn(next.text, next.event_id).await;
        }
        self.turn_boundary(next.event_id.clone()).await?;
        let text = self.with_notes(next.text);
        self.turn_text = Some(text.clone());
        self.send_to_agent(text, next.event_id).await?;
        self.hand_waiting().await
    }

    /// The log has no event for the end of a turn but the agent's status:
    /// one turn ends and the next begins, caused by `cause`.
    async fn turn_boundary(&mut self, cause: String) -> Result<()> {
        self.end_lead_turn().await?;
        self.cause = Some(cause);
        self.set_agent_status(AgentStatus::Running).await?;
        self.resume_status().await
    }

    /// Appends a `file_changed` for each change the turn made that no tool
    /// call reported, caused by `ended`, the event that ended the turn. The
    /// shell does not say which subagent ran a command: they are the lead's.
    async fn report_unreported(&mut self, ended: Option<String>) -> Result<()> {
        let Some(tracker) = unreported::tracker(&self.inner.trackers, &self.session_id) else {
            return Ok(());
        };
        let tracker = tracker.lock_owned().await;
        self.report_unreported_with(tracker, ended).await
    }

    async fn report_unreported_with(
        &mut self,
        mut tracker: tokio::sync::OwnedMutexGuard<Tracker>,
        ended: Option<String>,
    ) -> Result<()> {
        let repos = self.repos.clone();
        // Held while appending, so that a save in between is not lost.
        let found = tracker.end_turn(&self.session_id, &repos).await;
        let parent = ended.or_else(|| self.cause.clone());
        for (repo, changes) in found {
            let more = changes.len().saturating_sub(MAX_CHANGES_PER_TURN);
            for (path, op) in changes.into_iter().take(MAX_CHANGES_PER_TURN) {
                let changed = EventBody::FileChanged {
                    session_repo_id: Some(repo.id.clone()),
                    path,
                    op,
                };
                self.append(self.by_agent(changed).parent(parent.clone()))
                    .await?;
            }
            if more > 0 {
                let error = EventBody::Error {
                    message: format!(
                        "{more} more files changed in {} during this turn than are listed \
                         one by one; the Changes view shows them all.",
                        repo.name
                    ),
                };
                self.append(self.by_agent(error).parent(parent.clone()))
                    .await?;
            }
        }
        Ok(())
    }

    /// The agent has nothing left to do for now: the session is in `review`
    /// and, when it is a child, reports. A session with a question open
    /// keeps waiting for its answer instead.
    async fn rest(&mut self) -> Result<()> {
        if self.question.is_some() {
            return self.wait_for_user(WAITING_FOR_ANSWER).await;
        }
        if self.run.is_some() {
            // The lead resting ends its node, not the session.
            self.lead_rested();
            return Ok(());
        }
        if self.status == SessionStatus::Review {
            return Ok(());
        }
        let owes_report = !self.status.is_settled();
        self.set_status(SessionStatus::Review, None).await?;
        if owes_report {
            self.send_report(Ending::Rested).await?;
        }
        Ok(())
    }

    /// True while the user owes the session an answer.
    fn waits_on_user(&self) -> bool {
        !self.open.is_empty() || self.question.is_some()
    }

    /// Moves a session whose turn goes on to `running`, unless it still
    /// waits on the user: it is `waiting` while a request or a question is
    /// open. Running takes a slot; without one the session is `queued`
    /// until there is one.
    async fn resume_status(&mut self) -> Result<()> {
        if self.waits_on_user() || self.status == SessionStatus::Running {
            return Ok(());
        }
        if !self.take_slot() {
            return self.park(Resume::Turn).await;
        }
        self.set_status(SessionStatus::Running, None).await
    }

    /// Forgets the agent that is gone: its handle, its token, and what was
    /// only ever true of that process.
    async fn drop_agent(&mut self) -> Result<()> {
        self.end_compaction().await?;
        if let Some(previous) = self.previous_lead.take() {
            self.lead = Some(previous);
            self.reserved_lead = None;
            self.sent.clear();
        }
        if let Some(driver) = self.inner.drivers().get_mut(&self.session_id) {
            driver.planner_id = None;
            driver.compaction_suggestions.clear();
        }
        self.handle = None;
        self.unheeded = None;
        self.task_calls.clear();
        // What it was handed and never read goes to its next start, first.
        while let Some(unread) = self.sent.pop_back() {
            self.pending.push_front(unread);
        }
        unreported::forget(&self.inner.trackers, &self.session_id);
        self.token = None;
        self.granted.clear();
        // Its next start is told about every repo in its system prompt.
        self.notes.clear();
        Ok(())
    }

    /// The tracker of the turn in progress, locked, taken before the agent
    /// is dropped: a turn that ends without its end (the agent exits, fails
    /// or is stopped) still has what it changed looked for, once the
    /// agent's status says how it ended. `None` between turns.
    async fn turn_tracker(&self) -> Option<tokio::sync::OwnedMutexGuard<Tracker>> {
        match unreported::tracker(&self.inner.trackers, &self.session_id) {
            Some(tracker) if self.in_turn => Some(tracker.lock_owned().await),
            _ => None,
        }
    }

    async fn agent_exited(&mut self) -> Result<()> {
        if self.previous_lead.is_some() {
            return self
                .fail("The replacement exited before reporting a conversation.".into())
                .await;
        }
        if let Some(model) = self.overload_boundary().await? {
            self.expire_permissions().await?;
            self.close_subagents(AgentStatus::Stopped).await?;
            self.handle = None;
            return self.continue_on(model).await;
        }
        let tracker = self.turn_tracker().await;
        self.drop_agent().await?;
        if self.in_turn {
            let interrupted = self.interrupted;
            self.capture_lead(interrupted);
        }
        self.forget_turn();
        self.expire_permissions().await?;
        // Whatever it left running inside its process went with it.
        self.close_agents(tracker, AgentStatus::Stopped, AgentStatus::Done)
            .await?;
        // A workflow node that is not the lead's holds what waits for it.
        if self.run_holds_lead() {
            return Ok(());
        }
        match self.pending.pop_front() {
            // Messages are still waiting: the next turn starts the agent again.
            Some(next) => self.begin_turn(next.text, next.event_id).await,
            None => self.rest().await,
        }
    }

    async fn interrupt(&mut self) -> Result<()> {
        if !self.in_turn || self.status == SessionStatus::Review {
            return Err(no_turn(self.status));
        }
        // An interrupted turn asks for nothing any more.
        self.expire_permissions().await?;
        self.held.clear();
        // The turn is about to end: a session without a slot does not join
        // the queue for that, it stays as it is until it rests.
        if self.parked.is_none() && !self.waits_on_user() && self.take_slot() {
            self.resume_status().await?;
        }
        self.ask_to_end_turn().await
    }

    /// Asks the agent to end its turn; what waits runs once it has, else the
    /// session rests. An agent that is gone fails the session, and one that
    /// does not end its turn in time is restarted (`unheeded_interrupt`).
    async fn ask_to_end_turn(&mut self) -> Result<()> {
        self.interrupted = true;
        self.request_interrupt().await
    }

    async fn request_interrupt(&mut self) -> Result<()> {
        if self.unheeded.is_some() && self.overload.pending.is_some() {
            return Ok(());
        }
        let asked = self
            .handle
            .as_ref()
            .is_some_and(|handle| handle.interrupt().is_ok());
        if !asked {
            return self.fail("the agent is no longer running".to_owned()).await;
        }
        let grace = self.inner.config.interrupt_grace;
        self.unheeded
            .get_or_insert_with(|| Box::pin(tokio::time::sleep(grace)));
        Ok(())
    }

    /// The agent did not end the turn it was asked to end: it is stopped,
    /// what it left running is closed in the log, and it starts again on
    /// its conversation with what waits, the way a message after a stop
    /// starts it. Nothing waiting, the session rests.
    async fn unheeded_interrupt(&mut self) -> Result<()> {
        self.unheeded = None;
        if !self.in_turn || self.handle.is_none() {
            return Ok(());
        }
        self.record_error(UNHEEDED_INTERRUPT.to_owned()).await?;
        // Boxed: what it says while stopping is recorded like any output.
        Box::pin(self.stop_agent()).await?;
        self.close_turn_items().await?;
        self.agent_exited().await
    }

    /// Completes the items of the turn that the agent never completed, the
    /// way a runner completes those of a turn cut short.
    async fn close_turn_items(&mut self) -> Result<()> {
        let mut open: Vec<TurnItem> = std::mem::take(&mut self.turn_items).into_values().collect();
        // Newest first, so that a call ends after what it started.
        open.sort_unstable_by(|a, b| b.event_id.cmp(&a.event_id));
        for TurnItem {
            mut item, agent_id, ..
        } in open
        {
            item.status = cut_status(&item.content);
            let mut completed = EventDraft::new(EventBody::ItemCompleted { item });
            completed.agent_id = agent_id;
            self.append(completed.parent(self.cause.clone())).await?;
        }
        Ok(())
    }

    /// Drops the inputs that wait: nothing hands them any more, so a user
    /// message among them can still be taken back (`withdraw`).
    fn drop_pending(&mut self) {
        for dropped in self.pending.drain(..) {
            self.waited.remove(&dropped.event_id);
        }
    }

    /// Forgets the turn in progress: nothing of it runs any more.
    fn forget_turn(&mut self) {
        self.overload = overload::Overload::default();
        self.in_turn = false;
        self.interrupted = false;
        self.clear_turn_activity();
    }

    fn clear_turn_activity(&mut self) {
        self.unheeded = None;
        self.turn_items.clear();
        self.held.clear();
    }

    /// Closes the subagents as `subagents` and the lead as `lead`, then
    /// reports the changes of the turn `tracker` followed, caused by how
    /// the lead ended.
    async fn close_agents(
        &mut self,
        tracker: Option<tokio::sync::OwnedMutexGuard<Tracker>>,
        subagents: AgentStatus,
        lead: AgentStatus,
    ) -> Result<()> {
        self.close_subagents(subagents).await?;
        let ended = self.set_agent_status(lead).await?;
        if let Some(tracker) = tracker {
            self.report_unreported_with(tracker, ended).await?;
        }
        Ok(())
    }

    /// Records why the agent cannot go on, said by the lead when there is one.
    async fn record_error(&mut self, message: String) -> Result<()> {
        let error = self.by_agent(EventBody::Error { message });
        self.append(error.parent(self.cause.clone())).await?;
        Ok(())
    }

    /// Ends the agent and cancels the session. A child that had not come
    /// to rest since its last report tells its parent it was stopped,
    /// unless an ancestor is being stopped too.
    async fn stop(&mut self, by: StopBy) -> Result<()> {
        if is_closed(self.status) {
            return Err(closed(self.status));
        }
        let owes_report = !self.status.is_settled();
        if by == StopBy::Parent && !owes_report {
            return Err(Error::Conflict(format!(
                "\"{}\" already came to rest ({}) and reported: there is nothing to cancel",
                self.title,
                status_name(self.status)
            )));
        }
        // The run ends with the session (workflows spec, section 6).
        self.abort_run(Abort::Stopped).await?;
        self.workflow = None;
        self.stop_work().await?;
        let tracker = self.turn_tracker().await;
        self.drop_agent().await?;
        self.forget_turn();
        self.drop_pending();
        // Before the session's last status: the changes belong to the turn.
        self.close_agents(tracker, AgentStatus::Stopped, AgentStatus::Stopped)
            .await?;
        self.set_status(SessionStatus::Cancelled, None).await?;
        if owes_report && by != StopBy::Ancestor {
            self.send_report(Ending::Stopped).await?;
        }
        Ok(())
    }

    /// Ends what the session has at work, keeping on record what each part
    /// still reports within the grace period.
    async fn stop_work(&mut self) -> Result<()> {
        // First: an agent waiting for a repo it asked for would otherwise
        // hold up its own stop.
        self.abort_attaching();
        self.stop_preparation().await?;
        self.stop_shipping().await?;
        self.end_polling(Ok(()));
        self.expire_permissions().await?;
        self.expire_question().await?;
        self.stop_agent().await
    }

    /// The git command already running cannot be recalled. Waits for it, so
    /// its repo is on record and a later message can go on from there.
    async fn stop_preparation(&mut self) -> Result<()> {
        let Some(mut preparation) = self.preparation.take() else {
            return Ok(());
        };
        preparation.cancel.store(true, Ordering::Relaxed);
        let mut grace = Grace::start();
        while let Some(prepared) = grace.within(preparation.results.recv()).await {
            if matches!(prepared, Prepared::Failed { .. }) {
                break;
            }
            self.on_prepared(Some(prepared)).await?;
        }
        Ok(())
    }

    /// The push or the `gh` call already running cannot be recalled. Waits
    /// for it, so a pull request it opens is on record.
    async fn stop_shipping(&mut self) -> Result<()> {
        let Some(mut shipping) = self.shipping.take() else {
            return Ok(());
        };
        shipping.cancel.store(true, Ordering::Relaxed);
        let mut grace = Grace::start();
        while let Some(shipped) = grace.within(shipping.results.recv()).await {
            self.record_shipped(shipped).await?;
        }
        Ok(())
    }

    /// Asks the agent to stop and keeps what it says before it notices.
    /// Dropping the handle ends an agent that ignores the request.
    async fn stop_agent(&mut self) -> Result<()> {
        let Some(mut handle) = self.handle.take() else {
            return Ok(());
        };
        if handle.stop().is_err() {
            return Ok(());
        }
        let mut grace = Grace::start();
        while let Some(output) = grace.within(handle.next_output()).await {
            if !self.on_output_while_stopping(output).await? {
                break;
            }
        }
        Ok(())
    }

    /// Keeps what a stopping agent says; `false` once it exited.
    async fn on_output_while_stopping(&mut self, output: RunnerOutput) -> Result<bool> {
        match output {
            RunnerOutput::PermissionRequest(ask) => {
                // Asked while stopping: nobody will answer it.
                let open = self
                    .record_request(ask.request, ask.subagent.as_deref())
                    .await?;
                self.expire(open).await?;
            }
            RunnerOutput::Retry(calin_agents::Retry::Finished) => self.overload.pending = None,
            RunnerOutput::TurnEnded | RunnerOutput::Retry(_) => {}
            RunnerOutput::Exited(_) => return Ok(false),
            // Recorded as it is mid-turn.
            output => self.on_output(Some(output)).await?,
        }
        Ok(true)
    }

    /// Records that the session cannot go on and fails it.
    async fn fail(&mut self, message: String) -> Result<()> {
        // In a workflow run an agent that fails fails its node, and the run
        // decides what becomes of the session (workflows spec, section 3).
        if self.run.is_some() {
            return self.lead_lost(message).await;
        }
        self.workflow = None;
        let owes_report = !self.status.is_settled();
        let tracker = self.turn_tracker().await;
        self.drop_agent().await?;
        self.abort_attaching();
        self.abort_shipping();
        self.preparation = None;
        self.forget_turn();
        self.drop_pending();
        self.expire_permissions().await?;
        self.expire_question().await?;
        self.record_error(message.clone()).await?;
        self.close_agents(tracker, AgentStatus::Failed, AgentStatus::Failed)
            .await?;
        self.set_status(SessionStatus::Failed, Some(message.clone()))
            .await?;
        if owes_report {
            self.send_report(Ending::Failed(&message)).await?;
        }
        Ok(())
    }

    async fn permission_requested(&mut self, ask: PermissionAsk) -> Result<()> {
        if self.in_turn && ask.subagent.is_none() {
            self.overload.record_progress();
        }
        let PermissionAsk {
            mut request,
            access,
            subagent,
        } = ask;
        // The verdict comes before the record: the request says whether it asks the user, so a
        // client never draws a question that the next event takes back.
        let dir = self.inner.store.home().attachments_dir(&self.session_id);
        let probe = access.clone();
        let attached = blocking(move || Ok(policy::attachments_verdict(&probe, &dir))).await?;
        let target = self.place(access).await?;
        let verdict =
            attached.unwrap_or_else(|| policy::decide(self.permission_mode, &target, &self.repos));
        // What the user allowed for the session is not asked again; what the
        // policy refuses stays refused.
        let verdict = match verdict {
            Verdict::Ask
                if self.allowed_tools.contains(&request.tool_name)
                    && policy::covered_by_session_allow(&target) =>
            {
                Verdict::Allow
            }
            verdict => verdict,
        };
        request.asks_user = Some(matches!(verdict, Verdict::Ask) && self.in_turn);
        let mut open = self.record_request(request, subagent.as_deref()).await?;
        if let Target::Files { places, .. } = &target {
            open.repos = places.iter().filter_map(Place::repo).collect();
        }
        match verdict {
            Verdict::Allow => {
                self.policy_decided(open, PermissionDecision::Allow, None)
                    .await
            }
            Verdict::Deny(message) => {
                self.policy_decided(open, PermissionDecision::Deny, Some(message))
                    .await
            }
            // Asked between turns, in a turn the agent began by itself or by
            // a subagent left in the background: the user is asked only
            // during a turn of Calin's, so the agent is told no.
            Verdict::Ask if !self.in_turn => {
                let message = Some(NO_TURN_TO_ASK.to_owned());
                self.decided(
                    open,
                    PermissionDecision::Deny,
                    DecisionSource::Expired,
                    message,
                )
                .await
            }
            Verdict::Ask => {
                self.open.push(open);
                self.wait_for_user(WAITING_FOR_PERMISSION).await
            }
        }
    }

    /// The session waits for the user, for `reason`, unless it already does.
    async fn wait_for_user(&mut self, reason: &str) -> Result<()> {
        if self.status != SessionStatus::Waiting {
            let reason = Some(reason.to_owned());
            self.set_status(SessionStatus::Waiting, reason).await?;
        }
        Ok(())
    }

    /// Records the policy's answer to a request and hands it to the agent.
    async fn policy_decided(
        &mut self,
        open: OpenRequest,
        decision: PermissionDecision,
        message: Option<String>,
    ) -> Result<()> {
        self.decided(open, decision, DecisionSource::Policy, message)
            .await
    }

    /// Records the answer `by` gave to a request and hands it to the agent.
    async fn decided(
        &mut self,
        open: OpenRequest,
        decision: PermissionDecision,
        by: DecisionSource,
        message: Option<String>,
    ) -> Result<()> {
        let resolved = EventBody::PermissionResolved {
            request_id: open.request_id.clone(),
            decision,
            by,
            message: message.clone(),
        };
        let draft = as_agent(open.agent_id.clone(), resolved);
        self.append(draft.parent(Some(open.event_id.clone())))
            .await?;
        self.forward_decision(open, decision, message);
        Ok(())
    }

    /// Appends `permission_requested`, caused by the tool item it is about
    /// when the runner named one. `subagent` is the runner's key of the
    /// subagent that asks, when one does.
    async fn record_request(
        &mut self,
        request: PermissionRequest,
        subagent: Option<&str>,
    ) -> Result<OpenRequest> {
        let request_id = request.id.clone();
        let parent = request
            .item_id
            .as_ref()
            .and_then(|item_id| self.turn_items.get(item_id))
            .map(|item| item.event_id.clone())
            .or_else(|| self.cause.clone());
        let tool = request.tool_name.clone();
        let requested = EventBody::PermissionRequested { request };
        let draft = self.by(subagent, requested).parent(parent);
        let agent_id = draft.agent_id.clone();
        let event = self.append(draft).await?;
        Ok(OpenRequest {
            request_id,
            event_id: event.id.clone(),
            repos: Vec::new(),
            agent_id,
            tool,
        })
    }

    /// Finds the places a request reaches into. Resolving links reads the disk.
    async fn place(&self, access: ToolAccess) -> Result<Target> {
        let artifacts = self.inner.store.home().artifacts_dir(&self.session_id);
        let repos = self.repos.clone();
        blocking(move || Ok(policy::place(&access, &repos, &artifacts))).await
    }

    async fn answer_permission(
        &mut self,
        request_id: String,
        decision: PermissionDecision,
        message: Option<String>,
    ) -> Result<()> {
        let waiting = self
            .open
            .iter()
            .position(|open| open.request_id == request_id)
            .map(|index| self.open.remove(index));
        // The `permission_requested` event: the cause of the answer.
        let (asked, asker) = match &waiting {
            Some(open) => (Some(open.event_id.clone()), open.agent_id.clone()),
            None => self.unheld_request(&request_id).await?,
        };
        let resolved = EventBody::PermissionResolved {
            request_id: request_id.clone(),
            decision,
            by: DecisionSource::User,
            message: message.clone(),
        };
        self.append(as_agent(asker, resolved).parent(asked)).await?;
        if decision == PermissionDecision::AllowSession
            && let Some(open) = &waiting
        {
            self.allow_for_session(open.tool.clone()).await?;
        }
        let Some(open) = waiting else {
            return self.resume_if_waiting().await;
        };
        // The last answer the session waited for lets it run again, which
        // takes a slot. Without one the decision waits with the session:
        // handing it over is what lets the agent go on.
        let resumes = self.status == SessionStatus::Waiting && !self.waits_on_user();
        if resumes && !self.take_slot() {
            self.held.push((open, decision, message));
            return self.park(Resume::Turn).await;
        }
        self.forward_decision(open, decision, message);
        self.resume_if_waiting().await
    }

    /// Allows `tool` for the rest of the session, and the requests of it
    /// that wait now, by policy.
    async fn allow_for_session(&mut self, tool: String) -> Result<()> {
        let (same, others): (Vec<OpenRequest>, Vec<OpenRequest>) = std::mem::take(&mut self.open)
            .into_iter()
            .partition(|open| open.tool == tool);
        self.open = others;
        for open in same {
            self.policy_decided(open, PermissionDecision::Allow, None)
                .await?;
        }
        self.allowed_tools.insert(tool);
        Ok(())
    }

    /// The cause and the asker of a request no agent waits on here. One the
    /// log still has open belongs to an agent that is gone: the answer is
    /// still recorded, so that its card closes.
    async fn unheld_request(&self, request_id: &str) -> Result<(Option<String>, Option<String>)> {
        let store = &self.inner.store;
        match store
            .permission_resolved(&self.session_id, request_id)
            .await?
        {
            None => Err(Error::Missing(format!(
                "unknown permission request {request_id}"
            ))),
            Some(true) => Err(Error::Conflict(
                "this permission request was already answered".to_owned(),
            )),
            Some(false) => {
                let lead = self.lead.as_ref().map(|lead| lead.id.clone());
                let open = store.open_permissions(Some(&self.session_id)).await?;
                let open = open.into_iter().find(|open| open.request_id == request_id);
                Ok(open.map_or((None, lead), |open| (Some(open.event_id), open.agent_id)))
            }
        }
    }

    async fn resume_if_waiting(&mut self) -> Result<()> {
        if self.status == SessionStatus::Waiting {
            self.resume_status().await?;
        }
        Ok(())
    }

    /// Hands a decision to the agent. An allow also opens the repos the
    /// request reached into, when the agent was not started with them: it
    /// then stops asking about every file there.
    fn forward_decision(
        &mut self,
        open: OpenRequest,
        decision: PermissionDecision,
        message: Option<String>,
    ) {
        let Some(handle) = &self.handle else {
            return;
        };
        // The agent CLI is told of one call: the session's rule is Calin's.
        let decision = match decision {
            PermissionDecision::AllowSession => PermissionDecision::Allow,
            other => other,
        };
        let mut grants = Vec::new();
        if decision == PermissionDecision::Allow {
            for repo in open.repos.iter().filter_map(|index| self.repos.get(*index)) {
                if self.granted.insert(repo.id.clone()) {
                    grants.push(DirGrant {
                        dir: PathBuf::from(&repo.path),
                        write: repo.mode != RepoMode::Read,
                    });
                }
            }
        }
        // An agent that is gone says so on its output, which is handled there.
        let _ = if grants.is_empty() {
            handle.resolve_permission(open.request_id, decision, message)
        } else {
            handle.allow_granting(open.request_id, grants)
        };
    }

    /// Closes every request still waiting for the user.
    async fn expire_permissions(&mut self) -> Result<()> {
        for open in std::mem::take(&mut self.open) {
            self.expire(open).await?;
        }
        Ok(())
    }

    /// Closes a request that nobody waits for any more.
    async fn permission_void(&mut self, request_id: &str) -> Result<()> {
        let index = self
            .open
            .iter()
            .position(|open| open.request_id == request_id);
        let Some(index) = index else {
            return Ok(());
        };
        let open = self.open.remove(index);
        self.expire(open).await?;
        self.resume_if_waiting().await
    }

    async fn expire(&mut self, open: OpenRequest) -> Result<()> {
        let closed = as_agent(open.agent_id, expired(open.request_id)).parent(Some(open.event_id));
        self.append(closed).await?;
        Ok(())
    }

    /// Closes the question nobody answered: the session ended first.
    async fn expire_question(&mut self) -> Result<()> {
        if let Some(open) = self.question.take() {
            let closing =
                as_agent(open.agent_id, unanswered(open.question_id)).parent(Some(open.event_id));
            self.append(closing).await?;
        }
        Ok(())
    }

    /// Records the runner's conversation id and model when either is news.
    async fn native_session(&mut self, id: String, model: Option<String>) -> Result<()> {
        if let Some(previous) = &self.previous_lead {
            if id.trim().is_empty() || previous.native_session_id.as_ref() == Some(&id) {
                return self
                    .fail("The runner did not start a fresh conversation.".into())
                    .await;
            }
            let model = model.or_else(|| self.start_model());
            let agent_id = self.lead_agent_id();
            self.record_lead(agent_id, model, Some(id)).await?;
            self.previous_lead = None;
            return self.say("Started a fresh conversation after idle time. The previous conversation stays in Flow.".into()).await;
        }
        let Some(lead) = &self.lead else {
            return Ok(());
        };
        let new_id = lead.native_session_id.as_deref() != Some(id.as_str());
        let new_model = model.is_some() && model != lead.model;
        if !new_id && !new_model {
            return Ok(());
        }
        self.expire_compaction().await?;
        let announced = EventBody::AgentSession {
            native_session_id: id,
            model,
        };
        self.append(self.by_agent(announced).parent(self.cause.clone()))
            .await?;
        Ok(())
    }

    async fn set_status(&mut self, status: SessionStatus, reason: Option<String>) -> Result<()> {
        self.record(EventBody::SessionStatus { status, reason })
            .await?;
        Ok(())
    }

    /// Appends what the orchestrator itself says, caused by the input the
    /// current turn answers.
    async fn record(&mut self, body: EventBody) -> Result<Arc<Event>> {
        self.append(EventDraft::new(body).parent(self.cause.clone()))
            .await
    }

    /// Moves the lead agent to `status`, unless it has none, is already
    /// there, or has ended for good. Returns the event's id when one was appended.
    async fn set_agent_status(&mut self, status: AgentStatus) -> Result<Option<String>> {
        let Some(lead) = &self.lead else {
            return Ok(None);
        };
        let restarting = status == AgentStatus::Running;
        if lead.status == status || (agent_ended(lead.status) && !restarting) {
            return Ok(None);
        }
        let draft = self
            .by_agent(EventBody::AgentStatus { status })
            .parent(self.cause.clone());
        let changed = self.append(draft).await?.id.clone();
        if !restarting && let Some(since) = self.called_since.take() {
            self.manager().turn_ended(since);
        }
        Ok(Some(changed))
    }

    /// A draft attributed to the lead agent, when there is one.
    fn by_agent(&self, body: EventBody) -> EventDraft {
        let draft = EventDraft::new(body);
        match &self.lead {
            Some(lead) => draft.agent(lead.id.clone()),
            None => draft,
        }
    }

    /// A draft attributed to the subagent the runner calls `subagent`, or
    /// to the lead when it names none or one that is not open.
    fn by(&self, subagent: Option<&str>, body: EventBody) -> EventDraft {
        match subagent.and_then(|key| self.subagents.get(key)) {
            Some(agent_id) => EventDraft::new(body).agent(agent_id.clone()),
            None => self.by_agent(body),
        }
    }

    /// Appends what the agent said (or, with `subagent`, what one of its
    /// subagents did), and what follows from it.
    async fn agent_event(&mut self, body: EventBody, subagent: Option<&str>) -> Result<()> {
        if self.in_turn && subagent.is_none() && overload::progress(&body) {
            self.overload.record_progress();
        }
        let draft = self.by(subagent, body).parent(self.cause.clone());
        let event = self.append(draft).await?;
        if let EventBody::ItemStarted { item } | EventBody::ItemCompleted { item } = &event.body
            && is_call(item)
        {
            self.called_since.get_or_insert(event.ts);
        }
        match &event.body {
            EventBody::ItemStarted { item } => {
                self.item_started(&event, item);
                // What Calin held goes into the call that starts, if it is the lead's.
                self.hand_waiting().await?;
            }
            EventBody::ItemCompleted { item } => {
                self.item_completed(&event, item, subagent).await?
            }
            EventBody::Usage { .. } => self.spent().await?,
            EventBody::ContextUsage {
                used_tokens,
                max_tokens,
                estimated,
                ..
            } if subagent.is_none() => {
                self.check_context(
                    &event.id,
                    if *estimated { 0 } else { *used_tokens },
                    *max_tokens,
                )
                .await?;
            }
            _ => {}
        }
        Ok(())
    }

    /// Keeps a running item of the turn, recorded by `event`.
    fn item_started(&mut self, event: &Event, item: &Item) {
        let tool = match &item.content {
            ItemContent::Tool { name, .. } => Some(name.clone()),
            _ => None,
        };
        let started = TurnItem {
            event_id: event.id.clone(),
            tool,
            item: item.clone(),
            agent_id: event.agent_id.clone(),
            started_at: event.ts,
        };
        self.turn_items.insert(item.id.clone(), started);
    }

    /// An item of the turn is over. The lead's text is what it said last;
    /// an edit records the files it changed.
    async fn item_completed(
        &mut self,
        event: &Event,
        item: &Item,
        subagent: Option<&str>,
    ) -> Result<()> {
        let started = self.turn_items.remove(&item.id);
        if let (None, ItemContent::Text { text }) = (subagent, &item.content)
            && !text.trim().is_empty()
        {
            self.last_text = Some(text.clone());
            self.lead_said(text);
        }
        self.file_changes(event, item).await?;
        self.created_links(event, item).await?;
        let started_at = started.as_ref().map_or(event.ts, |item| item.started_at);
        if let (Some(started), ItemContent::Tool { tool_kind, .. }) = (started, &item.content)
            && *tool_kind == ToolKind::Task
        {
            self.task_calls.insert(item.id.clone(), started.event_id);
        }
        self.manager().call_ended(item, started_at);
        Ok(())
    }

    /// A completed shell call that created a pull request or an issue ties it
    /// to this session at once, as the agent that ran it (a subagent of this
    /// process included), caused by the call.
    async fn created_links(&mut self, completed: &Event, item: &Item) -> Result<()> {
        let inner = Arc::clone(&self.inner);
        let _held = inner.links_lock.lock().await;
        let links = match self
            .manager()
            .links_created_by(&self.session_id, item)
            .await
        {
            Ok(links) => links,
            Err(err) => {
                tracing::warn!(session = %self.session_id, %err, "could not tell what the call created");
                return Ok(());
            }
        };
        for link in links {
            let linked = as_agent(completed.agent_id.clone(), EventBody::WorkLinked { link });
            self.append(linked.parent(Some(completed.id.clone())))
                .await?;
        }
        Ok(())
    }

    /// The tree costs more now: a workflow's budget is checked here, and in
    /// the session that dispatched this one.
    async fn spent(&mut self) -> Result<()> {
        if let Some(dispatch) = &self.setup.dispatch {
            self.manager()
                .post(&dispatch.parent_session_id, Command::Spent);
        }
        self.check_budget().await
    }

    /// The `item_started` event of a call that starts a subagent: a call that
    /// left it running in the background may have returned before it starts.
    fn call_of(&self, item_id: &str) -> Option<String> {
        let running = self.turn_items.get(item_id).map(|item| &item.event_id);
        running.or_else(|| self.task_calls.get(item_id)).cloned()
    }

    /// The agent started a subagent inside its process: it becomes an agent
    /// of the session, spawned by the tool call that started it (the
    /// "Subagents" semantics in `calin-proto/src/api.rs`).
    async fn subagent_started(&mut self, start: SubagentStart) -> Result<()> {
        let Some(lead) = &self.lead else {
            return Ok(());
        };
        let parent_agent = start
            .parent
            .as_ref()
            .and_then(|key| self.subagents.get(key))
            .unwrap_or(&lead.id)
            .clone();
        let agent = Agent {
            id: Ulid::generate().to_string(),
            session_id: self.session_id.clone(),
            parent_agent_id: Some(parent_agent),
            kind: AgentKind::Subagent,
            effort: None,
            team_role: None,
            role: start.role,
            runner: self.runner_id.clone(),
            // It runs in its parent's process; the totals stay there too.
            model: None,
            native_session_id: None,
            status: AgentStatus::Running,
            cost_usd: 0.0,
            tokens_in: 0,
            tokens_out: 0,
        };
        let cause = start
            .item_id
            .as_ref()
            .and_then(|item_id| self.call_of(item_id))
            .or_else(|| self.cause.clone());
        self.subagents.insert(start.key, agent.id.clone());
        let spawned = EventBody::AgentSpawned { agent };
        self.append(EventDraft::new(spawned).parent(cause)).await?;
        Ok(())
    }

    /// A subagent is over, and with it what it asked for.
    async fn subagent_ended(&mut self, key: &str, ok: bool) -> Result<()> {
        let Some(agent_id) = self.subagents.remove(key) else {
            return Ok(());
        };
        let (void, open): (Vec<OpenRequest>, Vec<OpenRequest>) = std::mem::take(&mut self.open)
            .into_iter()
            .partition(|open| open.agent_id.as_ref() == Some(&agent_id));
        self.open = open;
        let expired = !void.is_empty();
        for request in void {
            self.expire(request).await?;
        }
        let status = if ok {
            AgentStatus::Done
        } else {
            AgentStatus::Failed
        };
        let ended = EventDraft::new(EventBody::AgentStatus { status }).agent(agent_id);
        self.append(ended.parent(self.cause.clone())).await?;
        if expired {
            self.resume_if_waiting().await?;
        }
        Ok(())
    }

    /// Closes the subagents the runner never closed: their process is gone.
    async fn close_subagents(&mut self, status: AgentStatus) -> Result<()> {
        let mut open: Vec<String> = std::mem::take(&mut self.subagents).into_values().collect();
        // Newest first, so that a subagent ends before the one that started it.
        open.sort_unstable_by(|a, b| b.cmp(a));
        for agent_id in open {
            let ended = EventDraft::new(EventBody::AgentStatus { status }).agent(agent_id);
            self.append(ended.parent(self.cause.clone())).await?;
        }
        Ok(())
    }

    /// The event that caused something an agent did through `tool`, one of
    /// Calin's own: the call of it that is running (a runner may prefix the
    /// name with its server's), else the input the turn answers.
    fn tool_cause(&self, tool: &str) -> Option<String> {
        let suffix = format!("__{tool}");
        self.turn_items
            .values()
            .filter(|item| {
                item.tool
                    .as_deref()
                    .is_some_and(|name| name == tool || name.ends_with(&suffix))
            })
            .map(|item| &item.event_id)
            .max()
            .cloned()
            .or_else(|| self.cause.clone())
    }

    /// Starts a child session for the agent (the "Child sessions" semantics
    /// in `calin-proto/src/api.rs`).
    async fn dispatch(
        &mut self,
        agent_id: String,
        title: String,
        brief: String,
        repos: Option<Vec<String>>,
        with: ChildWith,
    ) -> Result<Dispatched> {
        self.may_dispatch().await?;
        let given = self.child_repos(repos)?;
        let (start_points, dispatched) = start_points(&given).await?;
        // Holds the repos in place until the child that is given them has them.
        let reservation = self
            .inner
            .repos
            .reserve_named(given.iter().map(|repo| repo.repo_id.as_str()))
            .await?;
        let runner = self.child_runner(with.runner.as_deref())?;
        let agent = match &with.role {
            Some(role) => self.inner.role_agent(role, with.agent, runner.id()).await?,
            None => None,
        };
        // The parent's model and effort mean nothing to another runner.
        let same = with.runner.as_deref().is_none_or(|r| r == self.runner_id);
        let model = with
            .model
            .or_else(|| same.then(|| self.setup.model.clone()).flatten());
        let model = self.dispatch_model(runner.as_ref(), model).await?;
        let link = Dispatch {
            parent_session_id: self.session_id.clone(),
            root_session_id: self.root_session_id.clone(),
            agent_id: agent_id.clone(),
            lead_agent_id: Ulid::generate().to_string(),
            message_id: Ulid::generate().to_string(),
            start_points,
        };
        let repos = given
            .iter()
            .map(|repo| AttachRepoRequest {
                repo_id: repo.repo_id.clone(),
                mode: Some(RepoMode::Write),
            })
            .collect();
        // The root's setting as it is now, which the user may have changed.
        let auto_resume = self
            .inner
            .store
            .session(&self.root_session_id)
            .await?
            .session
            .auto_resume;
        let child = self
            .inner
            .store
            .create_session(NewSession {
                title,
                auto_resume,
                task_preferences: self.setup.task_preferences,
                // The advisor is the task's option, for its own lead only.
                advisor: None,
                prompt: brief.clone(),
                // The runner that actually runs, which in dry run is the mock.
                runner: runner.id().to_owned(),
                permission_mode: self.permission_mode,
                // A child session never runs a workflow of its own.
                workflow: None,
                model,
                effort: with
                    .effort
                    .or_else(|| same.then_some(self.setup.effort).flatten()),
                role: with.role,
                instructions: with.instructions,
                agent,
                repos,
                dispatch: Some(link.clone()),
                // A child's work is its parent's: the parent's pull request closes the issue.
                issue: None,
                context: None,
                automation_id: None,
                attachments: Vec::new(),
                branches: Default::default(),
            })
            .await?;
        let message = AgentMessage {
            id: link.message_id,
            kind: MessageKind::Dispatch,
            from_session_id: self.session_id.clone(),
            from_agent_id: Some(agent_id.clone()),
            to_session_id: child.id.clone(),
            to_agent_id: Some(link.lead_agent_id),
            body: brief,
            in_reply_to: None,
            ts: now_ms(),
        };
        let sent = EventBody::MessageSent {
            message: message.clone(),
        };
        let cause = with.cause.or_else(|| self.tool_cause("dispatch"));
        let sent = EventDraft::new(sent).agent(agent_id).parent(cause);
        let sent = self.append(sent).await?.id.clone();
        // The child's driver is new and waits on nobody: it answers as soon
        // as the brief is in its log.
        let started = self
            .manager()
            .command(&child.id, |reply| Command::Start {
                runner,
                reservation,
                brief: Some((message, sent)),
                workflow: None,
                reply,
            })
            .await?;
        Ok(Dispatched {
            session: started.session,
            repos: dispatched,
        })
    }

    /// A root session always may dispatch; a child only when its role may
    /// (`can_dispatch` in the settings' roles).
    async fn may_have_children(&self) -> bool {
        self.setup.dispatch.is_none()
            || self
                .inner
                .role_may_dispatch(self.setup.role.as_deref())
                .await
    }

    /// Refuses a dispatch the "Child sessions" semantics do not allow: from
    /// a child whose role may not dispatch, from a session too deep in the
    /// tree, from a session that is over, or past the running children's limit.
    async fn may_dispatch(&self) -> Result<()> {
        if !self.may_have_children().await {
            return Err(Error::Conflict(
                "this session is a child session whose role may not dispatch. Do the work \
                 yourself, or say in your report what else should be dispatched."
                    .to_owned(),
            ));
        }
        let settings = self.inner.settings.get().await;
        let (max_depth, max_children) = (
            settings::max_depth(&settings),
            settings::max_children(&settings),
        );
        if is_closed(self.status) {
            return Err(closed(self.status));
        }
        let sessions = self.inner.store.sessions().await?;
        let parents: HashMap<&str, &str> = sessions
            .iter()
            .filter_map(|s| Some((s.id.as_str(), s.parent_session_id.as_deref()?)))
            .collect();
        // The hops up to the root; bounded, so that a broken link cannot loop.
        let depth = std::iter::successors(Some(self.session_id.as_str()), |id| {
            parents.get(id).copied()
        })
        .take(max_depth + 1)
        .count()
            - 1;
        if depth >= max_depth {
            return Err(Error::Conflict(format!(
                "this session is {depth} levels below the task, which is as deep as sessions \
                 go: it cannot dispatch. Do the work yourself, or say in your report what \
                 else should be dispatched."
            )));
        }
        let running = sessions
            .iter()
            .filter(|session| session.parent_session_id.as_deref() == Some(&self.session_id))
            .filter(|session| !session.status.is_settled())
            .count();
        if running >= max_children {
            return Err(Error::Conflict(format!(
                "{running} child sessions of this session are still running, which is the \
                 limit. End your turn: their reports arrive as messages. Dispatch again once \
                 one of them has reported."
            )));
        }
        Ok(())
    }

    /// The runner a child runs on: the one a workflow node names, else the
    /// session's own.
    fn child_runner(&self, named: Option<&str>) -> Result<Arc<dyn Runner>> {
        let Some(id) = named else {
            return self.session_runner().ok_or_else(|| {
                Error::Conflict(format!("runner {} is not available", self.runner_id))
            });
        };
        self.inner.registry.resolve(Some(id)).ok_or_else(|| {
            let known = self.inner.registry.ids().join(", ");
            Error::Invalid(format!("unknown runner {id}; this server has {known}"))
        })
    }

    /// The session's runner: the one it was started with, else the one of
    /// its name this server has.
    fn session_runner(&self) -> Option<Arc<dyn Runner>> {
        self.runner
            .clone()
            .or_else(|| self.inner.registry.resolve(Some(&self.runner_id)))
    }

    /// The repos a child is given: the named ones, which must be `write`
    /// repos of this session, or every `write` repo of it.
    fn child_repos(&self, names: Option<Vec<String>>) -> Result<Vec<SessionRepo>> {
        let writable = |repo: &&SessionRepo| repo.mode == RepoMode::Write;
        let Some(names) = names else {
            return Ok(self.repos.iter().filter(writable).cloned().collect());
        };
        let attached: Vec<&str> = self.repos.iter().map(|repo| repo.name.as_str()).collect();
        let mut given: Vec<SessionRepo> = Vec::with_capacity(names.len());
        for name in names {
            let name = name.trim();
            let Some(repo) = self.repos.iter().find(|repo| repo.name == name) else {
                return Err(Error::Missing(format!(
                    "no repository named {name} is attached to this session. Attached: {}. \
                     Attach it first with attach_repo if the child needs it.",
                    list(&attached)
                )));
            };
            if repo.mode != RepoMode::Write {
                return Err(Error::Invalid(format!(
                    "{name} is attached to this session in {} mode. A child session can only \
                     be given repositories attached in write mode, because it works on a \
                     branch of its own.",
                    briefing::mode_name(repo.mode)
                )));
            }
            if !given.iter().any(|known| known.id == repo.id) {
                given.push(repo.clone());
            }
        }
        Ok(given)
    }

    /// Sends a note for the agent (the "Notes" semantics in
    /// `calin-proto/src/api.rs`).
    async fn note(
        &mut self,
        agent_id: String,
        to: NoteTarget,
        kind: MessageKind,
        text: String,
    ) -> Result<NoteOutcome> {
        let store = self.inner.store.clone();
        let NoteRoute {
            session: to_session,
            agent: to_agent,
            handed: delivery,
        } = self.note_route(&to, kind, &text).await?;
        let message = AgentMessage {
            id: Ulid::generate().to_string(),
            kind,
            from_session_id: self.session_id.clone(),
            from_agent_id: Some(agent_id.clone()),
            to_session_id: to_session.clone(),
            to_agent_id: to_agent,
            body: text,
            in_reply_to: None,
            ts: now_ms(),
        };
        let sent = EventBody::MessageSent {
            message: message.clone(),
        };
        let sent = EventDraft::new(sent)
            .agent(agent_id)
            .parent(self.tool_cause("send_message"));
        let sent = self.append(sent).await?.id.clone();
        let Some(text) = delivery else {
            // For the user: it arrives where the user reads, which is here.
            let received = EventBody::MessageReceived { message };
            self.append(EventDraft::new(received).parent(Some(sent)))
                .await?;
            return Ok(NoteOutcome::Shown);
        };
        let status = store.session(&to_session).await?.session.status;
        let delivery = Command::Deliver {
            message,
            cause: sent,
            text,
            ended: None,
        };
        self.manager().post(&to_session, delivery);
        Ok(match is_closed(status) {
            true => NoteOutcome::Unread(status),
            false => NoteOutcome::Delivered,
        })
    }

    /// Where a note to `to` goes.
    async fn note_route(
        &self,
        to: &NoteTarget,
        kind: MessageKind,
        text: &str,
    ) -> Result<NoteRoute> {
        match to {
            NoteTarget::User => Ok(NoteRoute {
                session: self.session_id.clone(),
                agent: None,
                handed: None,
            }),
            NoteTarget::Parent => {
                let Some(dispatch) = &self.setup.dispatch else {
                    return Err(Error::Missing(
                        "this session was not dispatched by another session, so it has no \
                         parent. Use `user` to leave a note for the user."
                            .to_owned(),
                    ));
                };
                let handed = match kind {
                    MessageKind::Question => {
                        briefing::question_from(&self.title, &self.session_id, text)
                    }
                    _ => briefing::note_from_child(&self.title, &self.session_id, text),
                };
                Ok(NoteRoute {
                    session: dispatch.parent_session_id.clone(),
                    agent: Some(dispatch.agent_id.clone()),
                    handed: Some(handed),
                })
            }
            NoteTarget::Session(id) => self.team_route(id, kind, text).await,
        }
    }

    /// Where a message to the session `id` of the same team goes: a child,
    /// a sibling or the root. Refused, with the team's sessions, otherwise.
    async fn team_route(&self, id: &str, kind: MessageKind, text: &str) -> Result<NoteRoute> {
        let sessions = self.inner.store.sessions().await?;
        let team = super::teammates(&sessions, &self.root_session_id, &self.session_id);
        let Some(target) = team.clone().find(|session| session.id == id) else {
            let members: Vec<String> = team
                .rev()
                .map(|session| format!("{} (\"{}\")", session.id, session.title))
                .collect();
            let members = match members.is_empty() {
                true => "Your team has no other session.".to_owned(),
                false => format!("The other sessions of your team: {}.", members.join(", ")),
            };
            return Err(Error::Missing(format!(
                "{id} is not `parent`, `user` or the id of a session of your team. {members}"
            )));
        };
        let agent = match self.inner.store.setup(id).await?.dispatch {
            Some(dispatch) => Some(dispatch.lead_agent_id),
            // The root: its lead, as on record.
            None => {
                let agents = self.inner.store.session(id).await?.agents;
                let lead = agents.into_iter().rev().find(|a| a.role == LEAD_ROLE);
                lead.map(|agent| agent.id)
            }
        };
        let handed = match kind {
            MessageKind::Question => briefing::question_from(&self.title, &self.session_id, text),
            _ if target.parent_session_id.as_deref() == Some(&self.session_id) => {
                briefing::note_from_parent(&self.title, text)
            }
            _ => briefing::note_from_team(&self.title, &self.session_id, text),
        };
        Ok(NoteRoute {
            session: id.to_owned(),
            agent,
            handed: Some(handed),
        })
    }

    /// A message from another session: recorded, then handed to the agent
    /// as its next input, at once when it is idle. A session that is over
    /// records it and starts nothing.
    ///
    /// `ended` says how the child behind a report ended. The report of a
    /// child a workflow node dispatched is that node's result: it is
    /// recorded, and the lead agent gets no turn for it.
    async fn deliver(
        &mut self,
        message: AgentMessage,
        cause: String,
        text: String,
        ended: Option<ChildEnd>,
    ) -> Result<()> {
        let (from, body) = (message.from_session_id.clone(), message.body.clone());
        let received = EventBody::MessageReceived { message };
        let received = self
            .append(EventDraft::new(received).parent(Some(cause)))
            .await?;
        if is_closed(self.status) {
            // Nothing starts for it; the agent gets it if the user goes on.
            self.notes.push(text);
            return Ok(());
        }
        if let Some(ended) = ended
            && self.workflow_children.contains(&from)
        {
            return self.child_ended(&from, body, ended).await;
        }
        let queued = Queued {
            text,
            event_id: received.id.clone(),
        };
        self.hand_on(queued).await
    }

    /// Keeps what a child's agent wants reported when its turn ends.
    fn keep_report(&mut self, summary: String) -> Result<()> {
        if self.setup.dispatch.is_none() {
            return Err(Error::Conflict(
                "this session was not dispatched by another session, so there is nobody to \
                 report to. Say what you did in your answer to the user instead."
                    .to_owned(),
            ));
        }
        self.report = Some(summary);
        Ok(())
    }

    /// A child session came to rest, failed or was stopped for the first
    /// time since it was dispatched or last reported: its report goes to the
    /// agent that dispatched it (the "Child sessions" semantics in
    /// `calin-proto/src/api.rs`). Exactly one per such ending.
    async fn send_report(&mut self, ending: Ending<'_>) -> Result<()> {
        let Some(dispatch) = self.setup.dispatch.clone() else {
            return Ok(());
        };
        let said = self.report.take().or_else(|| self.last_text.take());
        self.last_text = None;
        let (body, status, ended) = match ending {
            Ending::Rested => (
                said.filter(|said| !said.is_empty())
                    .unwrap_or_else(|| NO_REPORT.to_owned()),
                "review",
                ChildEnd::Review,
            ),
            Ending::Failed(reason) => (
                briefing::child_failed_report(reason, said.as_deref()),
                "failed",
                ChildEnd::Failed,
            ),
            Ending::Stopped => (
                briefing::child_stopped_report(said.as_deref()),
                "cancelled",
                ChildEnd::Failed,
            ),
        };
        let branches = reported_branches(&self.repos).await;
        // A child that failed before its agent started still reports, as the
        // agent it would have had.
        let from = match &self.lead {
            Some(lead) => lead.id.clone(),
            None => dispatch.lead_agent_id.clone(),
        };
        let message = AgentMessage {
            id: Ulid::generate().to_string(),
            kind: MessageKind::Report,
            from_session_id: self.session_id.clone(),
            from_agent_id: Some(from.clone()),
            to_session_id: dispatch.parent_session_id.clone(),
            to_agent_id: Some(dispatch.agent_id),
            body,
            in_reply_to: Some(dispatch.message_id),
            ts: now_ms(),
        };
        let text = briefing::report_text(&self.title, status, &message.body, &branches);
        let sent = EventBody::MessageSent {
            message: message.clone(),
        };
        let sent = EventDraft::new(sent).agent(from).parent(self.cause.clone());
        let cause = self.append(sent).await?.id.clone();
        let delivery = Command::Deliver {
            message,
            cause,
            text,
            ended: Some(ended),
        };
        self.manager().post(&dispatch.parent_session_id, delivery);
        Ok(())
    }

    /// Reports that reached this session after its lead agent was last
    /// handed an input, so that no agent ever read them: they arrived while
    /// the session was over, or before a restart cut the turn they waited
    /// for (`report_restart` in `manager.rs`). The log is the only place
    /// they are kept, so a new driver looks there; they go with the agent's
    /// next input, as notes.
    async fn unheard_reports(&self) -> Result<Vec<String>> {
        let sessions = self.inner.store.sessions().await?;
        let parent = |session: &calin_proto::Session| {
            session.parent_session_id.as_deref() == Some(self.session_id.as_str())
        };
        // Only a session that dispatched has reports; the log is read only then.
        if !sessions.iter().any(parent) {
            return Ok(Vec::new());
        }
        let events = self
            .inner
            .store
            .subscribe(&self.session_id, 0)
            .await?
            .backlog;
        let lead = self.lead.as_ref().map(|lead| lead.id.as_str());
        let since = &events[last_handed(&events, lead).map_or(0, |at| at + 1)..];
        // Read during a turn, after that turn began.
        let read: HashSet<&str> = since
            .iter()
            .filter_map(|event| match &event.body {
                EventBody::InputHanded { input_id } => Some(input_id.as_str()),
                _ => None,
            })
            .collect();
        let mut notes = Vec::new();
        for event in since
            .iter()
            .filter(|event| !read.contains(event.id.as_str()))
        {
            if let Some(note) = self.report_note(event).await {
                notes.push(note);
            }
        }
        Ok(notes)
    }

    /// The note for the lead of the report `event` received, when it is one
    /// and its child can still be read.
    async fn report_note(&self, event: &Event) -> Option<String> {
        let EventBody::MessageReceived { message } = &event.body else {
            return None;
        };
        if message.kind != MessageKind::Report {
            return None;
        }
        let child = self
            .inner
            .store
            .session(&message.from_session_id)
            .await
            .ok()?;
        let branches = reported_branches(&child.repos).await;
        let status = status_name(child.session.status);
        let title = &child.session.title;
        Some(briefing::report_text(
            title,
            &status,
            &message.body,
            &branches,
        ))
    }

    /// Puts the agent's question to the user (the "Questions" semantics in
    /// `calin-proto/src/api.rs`). Answers with the question's id.
    async fn ask(
        &mut self,
        agent_id: String,
        text: String,
        options: Vec<String>,
    ) -> Result<String> {
        if is_closed(self.status) {
            return Err(closed(self.status));
        }
        if self.question.is_some() {
            return Err(Error::Conflict(
                "a question to the user is already open, and a session has one at a time. \
                 End your turn: the answer arrives as your next message. Ask the next \
                 question after that."
                    .to_owned(),
            ));
        }
        let question = Question {
            id: Ulid::generate().to_string(),
            text,
            options,
            gate: false,
        };
        let question_id = question.id.clone();
        let asked = EventDraft::new(EventBody::QuestionAsked { question })
            .agent(agent_id.clone())
            .parent(self.tool_cause("ask_user"));
        let asked = self.append(asked).await?;
        self.question = Some(OpenQuestion {
            session_id: self.session_id.clone(),
            question_id: question_id.clone(),
            agent_id: Some(agent_id),
            event_id: asked.id.clone(),
        });
        self.wait_for_user(WAITING_FOR_ANSWER).await?;
        Ok(question_id)
    }

    /// The open question `answer` answers, taken off the session. Refused,
    /// with the question still open, when it is unknown, already answered,
    /// or a gate that cannot take `answer`.
    async fn take_question(&mut self, question_id: &str, answer: &str) -> Result<OpenQuestion> {
        if self
            .question
            .as_ref()
            .is_some_and(|open| open.question_id == question_id)
        {
            // Refused before anything is on record: the gate stays open.
            self.check_answer(question_id, answer)?;
        }
        if let Some(open) = self
            .question
            .take_if(|open| open.question_id == question_id)
        {
            return Ok(open);
        }
        let answered = self
            .inner
            .store
            .question_answered(&self.session_id, question_id);
        Err(match answered.await? {
            None => Error::Missing(format!("unknown question {question_id}")),
            Some(_) => Error::Conflict("this question was already answered".to_owned()),
        })
    }

    /// Records the user's answer and hands it to the agent as its next
    /// input. The answer to a question of a workflow's own (a gate, an `ask`
    /// node) is that node's result instead; `comment` goes with a gate's.
    async fn answer_question(
        &mut self,
        question_id: String,
        answer: String,
        comment: Option<String>,
    ) -> Result<()> {
        let open = self.take_question(&question_id, &answer).await?;
        let answered = EventBody::QuestionAnswered {
            question_id: question_id.clone(),
            answer: answer.clone(),
            by: DecisionSource::User,
        };
        let answered = as_agent(open.agent_id, answered).parent(Some(open.event_id));
        let answered = self.append(answered).await?;
        if self.run_answered(&question_id, &answer, comment.as_deref()) {
            return Ok(());
        }
        self.hand_on(Queued {
            text: briefing::answer_text(&answer),
            event_id: answered.id.clone(),
        })
        .await?;
        // The agent has not ended its turn yet: it no longer waits on the user.
        if self.in_turn && self.status == SessionStatus::Waiting {
            self.resume_status().await?;
        }
        Ok(())
    }

    /// One `file_changed` per file a completed edit, delete or move touched,
    /// caused by the tool call: the link a graph view follows from a change
    /// back to what made it.
    async fn file_changes(&mut self, completed: &Event, item: &Item) -> Result<()> {
        let ItemContent::Tool {
            tool_kind,
            locations,
            ..
        } = &item.content
        else {
            return Ok(());
        };
        let Some(op) = file_op(*tool_kind) else {
            return Ok(());
        };
        if item.status != ItemStatus::Completed {
            return Ok(());
        }
        let tracker = unreported::tracker(&self.inner.trackers, &self.session_id);
        for location in locations {
            self.file_changed(completed, location, op, tracker.as_ref())
                .await?;
        }
        Ok(())
    }

    /// One `file_changed` for `location`, by whoever made the call: the
    /// lead or one of its subagents.
    async fn file_changed(
        &mut self,
        completed: &Event,
        location: &str,
        op: FileOp,
        tracker: Option<&Arc<tokio::sync::Mutex<Tracker>>>,
    ) -> Result<()> {
        let (session_repo_id, path) = locate(&self.repos, location);
        let state = match tracker {
            Some(_) => self.file_state(session_repo_id.as_deref(), &path).await,
            None => None,
        };
        let changed = EventBody::FileChanged {
            session_repo_id,
            path: path.clone(),
            op,
        };
        let draft = as_agent(completed.agent_id.clone(), changed);
        self.append(draft.parent(Some(completed.id.clone())))
            .await?;
        if let (Some(tracker), Some((repo_id, state))) = (tracker, state) {
            tracker.lock().await.reported(&repo_id, &path, state);
        }
        Ok(())
    }

    /// The file as the call left it, with the id of its repo, so that the
    /// turn's end reports it again only if it changed after this. `None`
    /// outside the repos whose changes are followed.
    async fn file_state(
        &self,
        session_repo_id: Option<&str>,
        path: &str,
    ) -> Option<(String, calin_git::FileState)> {
        let repo = self
            .repos
            .iter()
            .find(|repo| Some(repo.id.as_str()) == session_repo_id)?;
        if !unreported::is_tracked(repo) {
            return None;
        }
        let (repo, rel) = (repo.clone(), path.to_owned());
        let state = blocking(move || Ok(unreported::state_of(&repo, &rel)));
        let state = state.await.ok().flatten()?;
        session_repo_id.map(|id| (id.to_owned(), state))
    }

    /// Appends to the session's log and keeps the driver's view of the
    /// session in step with what it just wrote.
    async fn append(&mut self, draft: EventDraft) -> Result<Arc<Event>> {
        let event = self.inner.store.append(&self.session_id, draft).await?;
        if let Some(lead) = &mut self.lead {
            lead.idle_readings.observe(&event, &lead.id, self.head_seq);
        }
        self.head_seq = event.seq;
        match &event.body {
            EventBody::SessionStatus { status, .. } => self.status_recorded(*status),
            EventBody::AgentStatus { .. } | EventBody::AgentSession { .. } => {
                self.lead_recorded(&event);
            }
            EventBody::RepoAttached { repo } => self.repo_attached(repo.clone()),
            EventBody::PullRequestOpened { pull_request }
            | EventBody::PullRequestUpdated { pull_request } => {
                self.keep_pull_request(pull_request);
                if pull_request.state == PullRequestState::Merged
                    && let Some(repo) = self
                        .repos
                        .iter()
                        .find(|repo| repo.id == pull_request.session_repo_id)
                    && self.inner.board.record_merge(&repo.repo_id, pull_request)
                {
                    self.inner.store.work_changed(&repo.repo_id).await;
                }
            }
            _ => {}
        }
        Ok(event)
    }

    /// A repo attached again, from `read` to `write`, takes the place of its
    /// read entry: the indexes open requests hold still name the same repo.
    fn repo_attached(&mut self, repo: SessionRepo) {
        match self.repos.iter_mut().find(|r| r.repo_id == repo.repo_id) {
            Some(read) => *read = repo,
            None => self.repos.push(repo),
        }
    }

    /// Keeps the lead as `event` says it is now, when the event is the lead's.
    fn lead_recorded(&mut self, event: &Event) {
        let by = event.agent_id.as_deref();
        let Some(lead) = self
            .lead
            .as_mut()
            .filter(|lead| by == Some(lead.id.as_str()))
        else {
            return;
        };
        match &event.body {
            EventBody::AgentStatus { status } => lead.status = *status,
            EventBody::AgentSession {
                native_session_id,
                model,
            } => {
                lead.native_session_id = Some(native_session_id.clone());
                if model.is_some() {
                    lead.model.clone_from(model);
                }
            }
            _ => {}
        }
    }

    /// The session is in `status` now. Only a session that prepares or runs
    /// holds a slot, and only a `queued` one waits for one.
    fn status_recorded(&mut self, status: SessionStatus) {
        self.status = status;
        if !status.is_active() && status != SessionStatus::Queued {
            self.leave_queue();
            // What waited for a slot with the session is the agent's to
            // have: its turn, if any, goes on.
            self.forward_held();
        }
    }

    /// Keeps the pull request on record, one per repo.
    fn keep_pull_request(&mut self, pull_request: &PullRequest) {
        let same_repo =
            |known: &&mut PullRequest| known.session_repo_id == pull_request.session_repo_id;
        match self.pull_requests.iter_mut().find(same_repo) {
            Some(known) => *known = pull_request.clone(),
            None => self.pull_requests.push(pull_request.clone()),
        }
    }

    /// Starts delivering the session in the background (the "Shipping"
    /// semantics in `calin-proto/src/api.rs`). The caller is answered at
    /// once; what happens shows as events.
    fn begin_ship(
        &mut self,
        title: Option<String>,
        body: Option<String>,
        draft: bool,
    ) -> Result<()> {
        if !ships(self.status) || self.in_turn || self.preparation.is_some() {
            return Err(no_shipping(self.status));
        }
        if self.shipping.is_some() {
            return Err(Error::Conflict(
                "the session is already being shipped; wait for that to finish".to_owned(),
            ));
        }
        self.start_ship(title, body, draft);
        Ok(())
    }

    /// Starts the background work of a ship, for the Ship action and for a
    /// workflow's `ship` node alike.
    fn start_ship(&mut self, title: Option<String>, body: Option<String>, draft: bool) {
        let known = |repo: &SessionRepo| {
            let its = |pull_request: &&PullRequest| pull_request.session_repo_id == repo.id;
            self.pull_requests.iter().find(its).cloned()
        };
        let plan = ShipPlan {
            session_id: self.session_id.clone(),
            title: title.unwrap_or_else(|| one_line(&self.title)),
            body,
            draft,
            dry_run: self.inner.registry.dry_run(),
            github: self.inner.github.clone(),
            store: self.inner.store.clone(),
            repos: self
                .repos
                .iter()
                .map(|repo| (repo.clone(), known(repo)))
                .collect(),
            issue: self.issue.clone(),
            commit_timeout: self.inner.config.commit_timeout,
            push_timeout: self.inner.config.push_timeout,
        };
        let (results, receiver) = mpsc::channel(8);
        let cancel = Arc::new(AtomicBool::new(false));
        tokio::spawn(delivery::ship(plan, results, Arc::clone(&cancel)));
        self.shipping = Some(Shipping {
            results: receiver,
            cancel,
            delivered: false,
        });
    }

    async fn on_shipped(&mut self, shipped: Option<Shipped>) -> Result<()> {
        if let Some(shipped) = shipped {
            return self.record_shipped(shipped).await;
        }
        // Every repo was attempted.
        let Some(shipping) = self.shipping.take() else {
            return Ok(());
        };
        // A workflow's `ship` node: the run goes on from its result.
        if self.run_shipped() {
            return Ok(());
        }
        // Without a pull request the session stays where it was, with the
        // reasons in its log.
        if shipping.delivered && self.status == SessionStatus::Review {
            self.settle(SessionStatus::Shipping).await?;
        }
        // Messages sent meanwhile waited for the worktrees to be left alone.
        if self.defers_input() {
            return Ok(());
        }
        self.run_pending().await
    }

    /// Appends what one step of a ship did. Its cause is the user's
    /// request, which is no event, so these have no parent.
    async fn record_shipped(&mut self, shipped: Shipped) -> Result<()> {
        let body = match shipped {
            Shipped::Opened(pull_request) => EventBody::PullRequestOpened { pull_request },
            Shipped::Updated(pull_request) => EventBody::PullRequestUpdated { pull_request },
            Shipped::Kept => {
                if let Some(shipping) = &mut self.shipping {
                    shipping.delivered = true;
                }
                return Ok(());
            }
            // A repo that fails does not fail the session: the others carry on.
            Shipped::Failed(message) => {
                self.append(EventDraft::new(EventBody::Error { message }))
                    .await?;
                return Ok(());
            }
        };
        if let Some(shipping) = &mut self.shipping {
            shipping.delivered = true;
        }
        self.append(EventDraft::new(body)).await?;
        Ok(())
    }

    /// Ends the ship in progress between two of its steps. What it already
    /// did stays done; what it still reports is dropped.
    fn abort_shipping(&mut self) {
        if let Some(shipping) = self.shipping.take() {
            shipping.cancel.store(true, Ordering::Relaxed);
        }
    }

    /// Starts a look at the session's pull requests (the "While `shipping`"
    /// semantics in `calin-proto/src/api.rs`). `reply` is answered once what
    /// the look saw is on record.
    async fn begin_poll(&mut self, reply: Reply) -> Result<()> {
        if let Some(polling) = &mut self.polling {
            polling.waiting.push(reply);
            return Ok(());
        }
        // Not watched: any other status, a dry run (its pull requests are
        // made up), and a ship in progress, which reads them itself.
        let watched = self.status == SessionStatus::Shipping
            && self.shipping.is_none()
            && !self.inner.registry.dry_run();
        if !watched {
            let _ = reply.send(Ok(()));
            return Ok(());
        }
        // A merged pull request stays merged; a closed one can be reopened.
        let targets: Vec<(SessionRepo, PullRequest)> = self
            .pull_requests
            .iter()
            .filter(|pull_request| pull_request.state != PullRequestState::Merged)
            .filter_map(|pull_request| {
                let repo = self
                    .repos
                    .iter()
                    .find(|repo| repo.id == pull_request.session_repo_id)?;
                Some((repo.clone(), pull_request.clone()))
            })
            .collect();
        if targets.is_empty() {
            let result = self.finish_when_delivered().await;
            let _ = reply.send(Ok(()));
            return result;
        }
        let (done, observed) = oneshot::channel();
        let (session_id, github) = (self.session_id.clone(), self.inner.github.clone());
        tokio::spawn(async move {
            // The driver may be gone by then; nobody is left to tell.
            let _ = done.send(delivery::poll(session_id, github, targets).await);
        });
        self.polling = Some(Polling {
            observed,
            waiting: vec![reply],
        });
        Ok(())
    }

    /// Records the pull requests that are not as they were on record.
    async fn on_polled(&mut self, observed: Vec<PullRequest>) -> Result<()> {
        self.record_observed(observed).await?;
        let result = self.finish_when_delivered().await;
        self.end_polling(Ok(()));
        result
    }

    /// Appends `pull_request_updated` for each pull request on record that
    /// GitHub now describes differently.
    async fn record_observed(&mut self, observed: Vec<PullRequest>) -> Result<()> {
        for now in observed {
            let on_record = self.pull_requests.iter().find(|known| {
                known.session_repo_id == now.session_repo_id && known.number == now.number
            });
            // No longer the repo's pull request: a ship replaced it meanwhile.
            let Some(known) = on_record else {
                continue;
            };
            if known.state == PullRequestState::Merged && now.state != PullRequestState::Merged {
                continue;
            }
            if !delivery::same(known, &now) {
                let updated = EventBody::PullRequestUpdated { pull_request: now };
                self.append(EventDraft::new(updated)).await?;
            }
        }
        Ok(())
    }

    /// Answers everyone who waits for the look in progress, and forgets it.
    fn end_polling(&mut self, result: Result<()>) {
        if let Some(polling) = self.polling.take() {
            for reply in polling.waiting {
                let answer = match &result {
                    Ok(()) => Ok(()),
                    Err(_) => Err(no_longer_active()),
                };
                let _ = reply.send(answer);
            }
        }
    }

    /// A `shipping` session whose pull requests are all merged or closed is
    /// `done`. Not while a ship is still at work on them.
    async fn finish_when_delivered(&mut self) -> Result<()> {
        let over = |pull_request: &PullRequest| {
            matches!(
                pull_request.state,
                PullRequestState::Merged | PullRequestState::Closed
            )
        };
        let delivered = self.status == SessionStatus::Shipping
            && self.shipping.is_none()
            && !self.pull_requests.is_empty()
            && self.pull_requests.iter().all(over);
        if !delivered {
            return Ok(());
        }
        // A done session takes no more messages: its agent, idle since the
        // last turn, has nothing left to wait for.
        self.drop_agent().await?;
        self.set_agent_status(AgentStatus::Done).await?;
        self.settle(SessionStatus::Done).await
    }

    /// A status the session reaches through delivery: nothing the user
    /// said caused it, so it has no parent.
    async fn settle(&mut self, status: SessionStatus) -> Result<()> {
        let body = EventBody::SessionStatus {
            status,
            reason: None,
        };
        self.append(EventDraft::new(body)).await?;
        Ok(())
    }
}

enum TodoChange {
    Unchanged,
    Record,
    Resume,
}

fn todo_change(steps: &[TaskStep], todo: &SetTodoRequest) -> Result<TodoChange> {
    let step = steps
        .iter()
        .find(|step| step.title == todo.step)
        .ok_or_else(|| Error::Conflict("the step is no longer listed".into()))?;
    let (done, blocking) = step
        .todos
        .iter()
        .find_map(|item| match item {
            TaskTodo::Manual {
                id, done, blocking, ..
            } if *id == todo.id => Some((*done, *blocking)),
            _ => None,
        })
        .ok_or_else(|| Error::Conflict("the manual todo is no longer listed".into()))?;
    if done == todo.done {
        return Ok(TodoChange::Unchanged);
    }
    let blocked = step.todos.iter().any(|item| {
        matches!(item, TaskTodo::Manual { id, blocking: true, done: false, .. } if *id != todo.id)
    });
    if todo.done && blocking && step.state == StepState::NeedsUser && !blocked {
        Ok(TodoChange::Resume)
    } else {
        Ok(TodoChange::Record)
    }
}

/// A draft attributed to `agent_id`, when there is one.
/// How a child session came to an end that its parent is told about.
enum Ending<'a> {
    /// It came to rest in `review`.
    Rested,
    /// It failed, for this reason.
    Failed(&'a str),
    /// It was stopped before it came to rest.
    Stopped,
}

/// Where a child starts in each of `repos`: the commit each is at, by repo
/// id, and what the dispatching agent is told of each. Never committed on
/// the agent's behalf: the child starts from the last commit, and the agent
/// is told when that leaves work behind.
async fn start_points(
    repos: &[SessionRepo],
) -> Result<(BTreeMap<String, String>, Vec<DispatchedRepo>)> {
    let mut start_points = BTreeMap::new();
    let mut dispatched = Vec::with_capacity(repos.len());
    for repo in repos {
        let dir = PathBuf::from(&repo.path);
        let (commit, dirty) =
            blocking(move || Ok((calin_git::head_commit(&dir)?, calin_git::is_dirty(&dir)?)))
                .await?;
        start_points.insert(repo.repo_id.clone(), commit.clone());
        dispatched.push(DispatchedRepo {
            name: repo.name.clone(),
            commit,
            dirty,
        });
    }
    Ok((start_points, dispatched))
}

/// A session's branches as a report describes them: where each stands
/// against the commit it started from.
async fn reported_branches(repos: &[SessionRepo]) -> Vec<ReportedBranch> {
    let mut branches = Vec::new();
    for repo in repos {
        let (Some(branch), Some(base)) = (&repo.branch, &repo.base_ref) else {
            continue;
        };
        let (dir, base, name) = (PathBuf::from(&repo.path), base.clone(), branch.clone());
        // A count git cannot give is left out; the report still goes.
        let counted = blocking(move || {
            let ahead = calin_git::commits_ahead(&dir, &base, &name).ok();
            Ok((ahead, calin_git::is_dirty(&dir).unwrap_or(false)))
        });
        let (ahead, dirty) = counted.await.unwrap_or((None, false));
        branches.push(ReportedBranch {
            repo: repo.name.clone(),
            branch: branch.clone(),
            ahead,
            dirty,
        });
    }
    branches
}

/// Where the lead was last handed an input in `events`: a turn begins with
/// the lead's `running` (or its spawn), and what it was handed is on record
/// before that.
fn last_handed(events: &[Event], lead: Option<&str>) -> Option<usize> {
    events.iter().rposition(|event| match &event.body {
        EventBody::AgentStatus {
            status: AgentStatus::Running,
        } => lead.is_some() && event.agent_id.as_deref() == lead,
        EventBody::AgentSpawned { agent } => lead == Some(agent.id.as_str()),
        _ => false,
    })
}

/// What a completed tool call of `kind` did to the files it names, when it
/// changed them.
fn file_op(kind: ToolKind) -> Option<FileOp> {
    match kind {
        ToolKind::Edit => Some(FileOp::Edit),
        ToolKind::Delete => Some(FileOp::Delete),
        ToolKind::Move => Some(FileOp::Rename),
        _ => None,
    }
}

fn as_agent(agent_id: Option<String>, body: EventBody) -> EventDraft {
    let mut draft = EventDraft::new(body);
    draft.agent_id = agent_id;
    draft
}

/// `a, b and c`, for a sentence that names what there is.
fn list(names: &[&str]) -> String {
    match names {
        [] => "none".to_owned(),
        [only] => (*only).to_owned(),
        [rest @ .., last] => format!("{} and {last}", rest.join(", ")),
    }
}

/// The first line of a session's title that says something: what a commit
/// and a pull request are called when the ship request names nothing.
fn one_line(title: &str) -> String {
    let line = title.lines().map(str::trim).find(|line| !line.is_empty());
    line.unwrap_or("Calin session").to_owned()
}

/// Makes the repos ready one after the other and reports each step. Ends at
/// the first failure, or early when cancelled.
async fn prepare(plans: Vec<AttachPlan>, results: mpsc::Sender<Prepared>, cancel: Arc<AtomicBool>) {
    for plan in plans {
        if cancel.load(Ordering::Relaxed) || prepare_one(plan, &results, &cancel).await.is_none() {
            return;
        }
    }
}

/// Makes one repo ready, then runs the setup of a worktree that is new.
/// `None` when the preparation ends here: the repo failed, or nobody
/// listens any more.
async fn prepare_one(
    plan: AttachPlan,
    results: &mpsc::Sender<Prepared>,
    cancel: &Arc<AtomicBool>,
) -> Option<()> {
    let name = plan.repo.name.clone();
    let setup = plan.repo.setup.clone();
    let limit = plan.setup_limit;
    let (repo, fresh) = match blocking(move || attach(plan)).await {
        Ok(attached) => attached,
        Err(error) => {
            let _ = results.send(Prepared::Failed { repo: name, error }).await;
            return None;
        }
    };
    let dir = PathBuf::from(&repo.path);
    results.send(Prepared::Repo(repo)).await.ok()?;
    // Setup is for a worktree that was just made (design spec, section
    // 3): one that was already there has had it.
    match setup.filter(|_| fresh) {
        Some(command) => run_setup(&name, dir, command, limit, results, cancel).await,
        None => Some(()),
    }
}

/// Runs the setup command of `repo` in `dir`, its tool item started then
/// ended. `None` once nobody listens any more.
async fn run_setup(
    repo: &str,
    dir: PathBuf,
    command: String,
    limit: Duration,
    results: &mpsc::Sender<Prepared>,
    cancel: &Arc<AtomicBool>,
) -> Option<()> {
    let item = tool_item("setup", repo, &command);
    results
        .send(Prepared::SetupStarted(item.clone()))
        .await
        .ok()?;
    let (item, failure) =
        setup_run(item, repo, dir, command, limit, Arc::clone(cancel), None).await;
    results
        .send(Prepared::SetupEnded { item, failure })
        .await
        .ok()
}

/// Runs the setup command of `repo` in `dir` and ends its started `item`:
/// the item, and how the command failed in words when it did. `live` hears
/// what the command prints as it prints it.
async fn setup_run(
    mut item: Item,
    repo: &str,
    dir: PathBuf,
    command: String,
    limit: Duration,
    stop: Arc<AtomicBool>,
    live: Option<mpsc::UnboundedSender<Vec<u8>>>,
) -> (Item, Option<String>) {
    let ran = blocking(move || {
        let ran = match live {
            Some(live) => {
                // Nobody listens once the setup ended; nothing is lost then.
                let hear: calin_git::LiveOutput = Box::new(move |bytes| {
                    let _ = live.send(bytes.to_vec());
                });
                calin_git::run_setup_live(&dir, &command, limit, &stop, hear)
            }
            None => calin_git::run_setup(&dir, &command, limit, &stop),
        };
        Ok(ran?)
    })
    .await;
    let (output, failure) = setup_outcome(ran, limit);
    finish_item(&mut item, output, failure.is_some());
    (
        item,
        failure.map(|how| format!("the setup command of {repo} {how}")),
    )
}

/// What a setup command printed, and how it failed when it did.
fn setup_outcome(ran: Result<calin_git::SetupRun>, limit: Duration) -> (String, Option<String>) {
    let run = match ran {
        Ok(run) => run,
        Err(err) => return (String::new(), Some(format!("could not be run: {err}"))),
    };
    let failure = match run.end {
        calin_git::SetupEnd::Succeeded => None,
        calin_git::SetupEnd::Failed(how) => Some(format!("failed ({how})")),
        calin_git::SetupEnd::TimedOut => Some(format!("was stopped: it ran longer than {limit:?}")),
        calin_git::SetupEnd::Cancelled => Some("was cancelled".to_owned()),
    };
    (run.output, failure)
}

/// The tool item a command the orchestrator runs shows as, nobody's tool
/// call: `name` is `setup` or `check`. Its id is new for every run.
fn tool_item(name: &str, repo: &str, command: &str) -> Item {
    Item {
        id: format!("{name}-{}", Ulid::generate()),
        status: ItemStatus::Running,
        content: ItemContent::Tool {
            name: name.to_owned(),
            tool_kind: ToolKind::Execute,
            title: command.to_owned(),
            input: serde_json::json!({ "command": command, "repo": repo }),
            output: None,
            locations: Vec::new(),
        },
    }
}

/// Ends the tool item of such a command with what it printed.
fn finish_item(item: &mut Item, output: String, failed: bool) {
    item.status = match failed {
        true => ItemStatus::Failed,
        false => ItemStatus::Completed,
    };
    if let ItemContent::Tool { output: slot, .. } = &mut item.content {
        *slot = Some(output);
    }
}

/// Blocking: a worktree on the session's branch for a `write` repo, the
/// clone as it is for the others (design spec, section 3, "Repo set"). Also
/// says whether a worktree was made that was not there before.
fn attach(plan: AttachPlan) -> Result<(SessionRepo, bool)> {
    let clone = PathBuf::from(&plan.repo.path);
    let (path, branch, base_ref, fresh) = match plan.mode {
        RepoMode::Write => {
            if let Some(limit) = plan.fetch_limit {
                calin_git::fetch_branch(&clone, "origin", &plan.branch, limit)?;
            }
            let start = plan.start.commit_in(&clone, &plan.branch)?;
            // Inside the repo, kept out of git (workspace spec, section 2).
            let target = calin_git::session_worktree_path(&clone, &plan.folder)?;
            calin_git::prepare_worktrees_dir(&clone)?;
            let worktree =
                calin_git::create_worktree(&clone, &target, &plan.branch, start.as_deref())?;
            let path = utf8(&worktree.path)?;
            let fresh = worktree.outcome != calin_git::WorktreeOutcome::AlreadyPresent;
            (path, Some(worktree.branch), Some(worktree.base_ref), fresh)
        }
        RepoMode::Read | RepoMode::Live => {
            // A clone without commits has nothing to measure changes against.
            let base = match calin_git::head_commit(&clone) {
                Ok(commit) => Some(commit),
                Err(calin_git::Error::Conflict(_)) => None,
                Err(err) => return Err(err.into()),
            };
            (plan.repo.path.clone(), None, base, false)
        }
    };
    let repo = SessionRepo {
        id: Ulid::generate().to_string(),
        session_id: plan.session_id,
        repo_id: plan.repo.id,
        name: plan.repo.name,
        mode: plan.mode,
        path,
        branch,
        base_ref,
        primary: plan.primary,
    };
    Ok((repo, fresh))
}

fn utf8(path: &Path) -> Result<String> {
    path.to_str()
        .map(str::to_owned)
        .ok_or_else(|| Error::Invalid(format!("{} is not valid UTF-8", path.to_string_lossy())))
}
