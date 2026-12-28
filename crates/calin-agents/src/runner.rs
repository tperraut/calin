use std::ffi::OsString;
use std::path::PathBuf;

use std::future::Future;
use std::pin::Pin;

use calin_proto::{
    Effort, EventBody, ItemContent, ItemStatus, LimitWindow, ModelInfo, PermissionDecision,
    PermissionMode, PermissionRequest,
};
use tokio::sync::mpsc;

/// Outputs buffered between an agent and the orchestrator. Small on purpose:
/// a full buffer is the backpressure that keeps an agent from outrunning the log.
const OUTPUT_BUFFER: usize = 64;

/// Token totals, as `EventBody::Usage` has them.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub struct TokenTotals {
    pub input: u64,
    pub output: u64,
    /// `None` when the runner did not say.
    pub cache_read: Option<u64>,
    pub cache_write: Option<u64>,
}

/// What a runner needs to start an agent.
#[derive(Clone, Default)]
pub struct StartParams {
    pub session_id: String,
    /// Assigned by the orchestrator; stable across restarts of the same agent.
    pub agent_id: String,
    /// The user text of the first turn.
    pub prompt: String,
    /// The directory the agent works in. Must exist.
    pub cwd: PathBuf,
    /// Further directories the agent may read and write, for example the
    /// session's other worktrees.
    pub add_dirs: Vec<PathBuf>,
    /// Variables to set in the environment of the agent's process.
    pub env: Vec<(OsString, OsString)>,
    /// Decides which tool calls the agent asks about at all. The runner never
    /// answers a request itself: see [`RunnerOutput::PermissionRequest`].
    pub permission_mode: PermissionMode,
    /// The model to use; `None` leaves the choice to the runner.
    pub model: Option<String>,
    /// How hard the agent thinks; `None` leaves it to the runner.
    pub effort: Option<Effort>,
    /// The conversation to continue: the id a previous start of this agent
    /// announced with [`RunnerOutput::NativeSession`]. `None` starts a new one.
    pub resume: Option<String>,
    /// What this agent's newest `Usage` said, zero before its first: see
    /// "Totals" on [`Runner`].
    pub reported_tokens: TokenTotals,
    /// The session's newest sequence number at start. It differs for every
    /// start within a session, so a runner that mints its own item ids can
    /// use it as a namespace.
    pub start_seq: u64,
    /// Where this agent reaches the orchestrator's own tools: the URL of a
    /// Model Context Protocol endpoint over HTTP that is this agent's alone.
    /// `None` when there is none; a runner without such a channel ignores it.
    pub tool_endpoint: Option<String>,
    /// Text to add to the agent's system prompt: where it runs and what the
    /// orchestrator's tools are for.
    pub system_prompt: Option<String>,
    /// The name of a Claude Code agent definition to run as. Only the Claude
    /// runner has such a thing: any other ignores it.
    pub agent: Option<String>,
    /// The agent may use its advisor, a stronger model it can consult, where
    /// its runner has one. Off by default: only the Claude runner has one,
    /// and any other ignores it.
    pub advisor: bool,
}

/// The endpoint holds the agent's token, which must never reach a log.
impl std::fmt::Debug for StartParams {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.debug_struct("StartParams")
            .field("session_id", &self.session_id)
            .field("agent_id", &self.agent_id)
            .field("prompt", &self.prompt)
            .field("cwd", &self.cwd)
            .field("add_dirs", &self.add_dirs)
            .field("env", &self.env)
            .field("permission_mode", &self.permission_mode)
            .field("model", &self.model)
            .field("effort", &self.effort)
            .field("resume", &self.resume)
            .field("reported_tokens", &self.reported_tokens)
            .field("start_seq", &self.start_seq)
            .field(
                "tool_endpoint",
                &self.tool_endpoint.as_ref().map(|_| "<redacted>"),
            )
            .field("system_prompt", &self.system_prompt)
            .field("agent", &self.agent)
            .field("advisor", &self.advisor)
            .finish()
    }
}

/// A permission request with what the orchestrator needs to decide it by
/// policy, in terms that do not depend on the runner's tool names.
#[derive(Clone, Debug, PartialEq)]
pub struct PermissionAsk {
    pub request: PermissionRequest,
    pub access: ToolAccess,
    /// The key of the subagent that asks ([`SubagentStart::key`]); `None`
    /// when the process agent itself does.
    pub subagent: Option<String>,
}

/// The role of the subagent that stands for a command an agent left running
/// in the background: it keeps the session working like a subagent does.
pub const COMMAND_ROLE: &str = "shell";

/// Told about a subagent whose call names no type.
pub(crate) const DEFAULT_SUBAGENT_ROLE: &str = "subagent";

/// A title is one line; a command can be a page.
pub(crate) const TITLE_CHARS: usize = 200;

/// The first line of `text`, short enough for a title.
pub(crate) fn one_line(text: &str) -> String {
    let line = text.trim().lines().next().unwrap_or_default().trim_end();
    let mut title: String = line.chars().take(TITLE_CHARS).collect();
    if line.chars().count() > TITLE_CHARS {
        title.push('…');
    }
    title
}

/// A subagent an agent started inside its own process. It has no process and
/// no conversation of its own: the runner tells its output apart by `key`.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct SubagentStart {
    /// Chosen by the runner, unique among the subagents of one agent start.
    /// The orchestrator never looks inside it.
    pub key: String,
    /// The key of the subagent that started this one; `None` when the
    /// process agent did.
    pub parent: Option<String>,
    /// The subagent's type, for example `general-purpose`. It becomes the
    /// role of the agent the orchestrator records.
    pub role: String,
    /// One line saying what it was asked to do.
    pub description: String,
    /// The tool item whose call started it, when there is one. That item
    /// belongs to the agent that made the call, not to the subagent.
    pub item_id: Option<String>,
}

/// What the tool call behind a permission request reaches for.
#[derive(Clone, Debug, PartialEq, Eq)]
pub enum ToolAccess {
    /// A file tool. `paths` are absolute and name every file or directory
    /// the call touches; `write` is true when it creates or changes them.
    Files { paths: Vec<PathBuf>, write: bool },
    /// One of the orchestrator's own tools, served at
    /// [`StartParams::tool_endpoint`].
    Orchestrator,
    /// Anything else: a command, a fetch, a tool the runner knows nothing about.
    Other,
    /// A request to widen the agent's own rights or sandbox, such as Codex's
    /// `permissions` request. Decided like `Other`, but never covered by a
    /// session-wide allow.
    Escalation,
}

impl From<PermissionRequest> for PermissionAsk {
    /// A request about which nothing more is known.
    fn from(request: PermissionRequest) -> Self {
        Self {
            request,
            access: ToolAccess::Other,
            subagent: None,
        }
    }
}

/// A directory to open to the agent for the rest of its run, sent along with
/// an allowed request so that later calls there do not ask again.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct DirGrant {
    /// Absolute.
    pub dir: PathBuf,
    /// False grants reading only.
    pub write: bool,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Retry {
    Overloaded,
    Other,
    OverloadFailed,
    /// The turn ended without overload or interruption. Cancel any pending recovery.
    Finished,
}

/// What an agent tells the orchestrator.
#[derive(Clone, Debug, PartialEq)]
pub enum RunnerOutput {
    /// A retry or its outcome, scoped to the current turn.
    Retry(Retry),
    /// The live conversation now accepts or no longer accepts a compaction request.
    CompactionAvailable(bool),
    /// Something to append to the session log, attributed to the agent.
    Event(EventBody),
    /// The agent wants to use a tool and waits for
    /// [`RunnerInput::PermissionDecision`] with the request's id. The runner
    /// forwards every request it receives and applies no policy of its own.
    /// [`PermissionAsk::subagent`] says which subagent asks, if one does.
    PermissionRequest(PermissionAsk),
    /// The request with this id is void before its turn ends: who asked is
    /// over. A decision that arrives afterwards is ignored.
    PermissionVoid(String),
    /// The agent, or one of its subagents, started a subagent inside the
    /// same process. Sent after the `ItemStarted` of the tool item that
    /// started it and before any output that carries its key.
    SubagentStarted(SubagentStart),
    /// Like [`RunnerOutput::Event`], for something the subagent with this
    /// key produced.
    SubagentEvent { key: String, body: EventBody },
    /// The subagent is over: `ok` when it finished its work, false when it
    /// failed or was cut short. Nothing with its key follows.
    SubagentEnded { key: String, ok: bool },
    /// The runner's own conversation id for this agent, and the model in use
    /// when the runner knows it. Sent when first known and again whenever
    /// either changes; store the id and pass it as [`StartParams::resume`].
    NativeSession { id: String, model: Option<String> },
    /// The plan's limit windows as the agent's CLI reports them, for the
    /// whole process like `Usage`. Sent whenever the CLI reports them; the
    /// orchestrator decides what is worth recording.
    Limits(Vec<LimitWindow>),
    /// The plan's allowance is spent: the turn that ends next could not
    /// finish its work. Sent before that turn's `TurnEnded`. A throttle that
    /// the CLI retries is not this (integrations spec, section 1).
    LimitReached(LimitReached),
    /// The agent read the oldest text it was handed and had not read yet:
    /// the prompt, then each [`RunnerInput::UserMessage`], in order. Only a
    /// runner that [takes input mid-turn](Runner::takes_input_mid_turn)
    /// sends it, exactly once per text; see "Input during a turn".
    InputTaken,
    /// The agent answered the current user message and waits for the next one.
    TurnEnded,
    /// The agent is gone. Always the last output.
    Exited(Exit),
}

impl RunnerOutput {
    pub(crate) fn observed_compaction() -> Self {
        Self::Event(EventBody::Compaction {
            action: calin_proto::CompactionAction::Observed,
            context: None,
        })
    }
}

pub(crate) fn event(body: EventBody) -> RunnerOutput {
    RunnerOutput::Event(body)
}

/// An event of the subagent `owner`, or of the lead when there is none.
pub(crate) fn event_of(owner: &Option<String>, body: EventBody) -> RunnerOutput {
    match owner {
        Some(key) => RunnerOutput::SubagentEvent {
            key: key.clone(),
            body,
        },
        None => event(body),
    }
}

/// Which of the plan's windows ran out, as far as the CLI said.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct LimitReached {
    /// The window's name as in [`LimitWindow::name`], when known.
    pub window: Option<String>,
    /// When it resets, in Unix milliseconds, when known.
    pub resets_at: Option<i64>,
}

/// How an item that was still running completes when its turn is cut short
/// (see "Items" on [`Runner`]): a tool call failed, prose keeps what was written.
pub fn cut_status(content: &ItemContent) -> ItemStatus {
    match content {
        ItemContent::Tool { .. } => ItemStatus::Failed,
        ItemContent::Text { .. } | ItemContent::Reasoning { .. } => ItemStatus::Completed,
    }
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub enum Exit {
    /// The agent finished or honored a stop request.
    Ok,
    /// The agent died; the message is shown to the user.
    Error(String),
}

/// What the orchestrator tells an agent.
#[derive(Clone, Debug, PartialEq, Eq)]
pub enum RunnerInput {
    /// Starts a compaction turn without handing over another user message.
    Compact,
    /// Starts another turn. During a turn, only a runner that takes input
    /// mid-turn may be sent one: it goes into that turn.
    UserMessage(String),
    /// Answers the [`RunnerOutput::PermissionRequest`] with this id. Ignored
    /// when no such request is waiting.
    PermissionDecision {
        request_id: String,
        decision: PermissionDecision,
        /// Shown to the agent with a denial, so it can adapt.
        message: Option<String>,
        /// With an allow: directories to open for the rest of the run. A
        /// runner that has no notion of directories ignores them.
        grants: Vec<DirGrant>,
    },
    /// End the current turn but stay alive. Ignored between turns.
    Interrupt,
    /// End the current turn and exit.
    Stop,
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_tool_endpoint_never_shows_in_debug_output() {
        let params = StartParams {
            tool_endpoint: Some("http://127.0.0.1:4680/api/v1/mcp/secret-token".into()),
            ..StartParams::default()
        };
        let shown = format!("{params:?}");
        assert!(!shown.contains("secret-token"), "{shown}");
        assert!(shown.contains("<redacted>"));
        assert!(format!("{:?}", StartParams::default()).contains("tool_endpoint: None"));
    }
}

#[derive(Debug, thiserror::Error)]
pub enum RunnerError {
    #[error("the agent could not be started: {0}")]
    Start(String),
    #[error("the agent is no longer running")]
    Gone,
}

/// One way of running an agent: a scripted mock, a child process, a protocol client.
///
/// # Turns
///
/// The first turn starts with [`StartParams::prompt`], each later one with a
/// [`RunnerInput::UserMessage`]. A turn produces any number of `Event`,
/// `PermissionRequest` and `NativeSession` outputs and then exactly one
/// `TurnEnded`, unless the agent exits first. `Exited` is always the last
/// output, in a turn or between turns.
///
/// Between turns an agent is silent, with one exception: work it left running
/// in the background (a subagent, a watched command) may report `Event`s
/// whenever it has some. They never come with a `TurnEnded` of their own.
///
/// # Input during a turn
///
/// A runner that [takes input mid-turn](Runner::takes_input_mid_turn) may
/// be sent a `UserMessage` while a turn runs. Nothing is interrupted: the
/// agent reads it at its next step and goes on in the same turn, with one
/// `TurnEnded` at the end. Each text it reads yields an `InputTaken`, the
/// prompt included. A message the turn ended before reading is read in a
/// turn the agent starts by itself: an `InputTaken`, that turn's outputs
/// and its own `TurnEnded` follow. So a `TurnEnded` with texts not yet
/// taken means another turn follows. Any other runner is sent a message
/// only between turns, and sends no `InputTaken`.
///
/// # Items
///
/// Every item a runner starts, it completes before the `TurnEnded` or
/// `Exited` that follows. A tool call cut short by an interrupt, a stop or the
/// death of the agent completes as `failed`, unfinished text as `completed`
/// with what was written so far. Item ids are unique within the session.
///
/// # Subagents
///
/// An agent that starts a subagent inside its own process says so with
/// `SubagentStarted`, then reports what the subagent does as `SubagentEvent`
/// (and `PermissionRequest` with the subagent's key) and closes it with
/// `SubagentEnded`. A subagent may start subagents of its own; they end
/// before it does, unless it left them running in the background. The item
/// of the call that started a subagent belongs to the caller and completes
/// after the `SubagentEnded`, unless the call returned at once and left the
/// subagent running in the background.
///
/// A subagent's items complete before its `SubagentEnded`. A subagent that
/// runs in the foreground ends before the `TurnEnded` of the turn that
/// started it. One left running in the background may outlive the turn, and
/// its items with it: they are the one exception to the rule above, and
/// its outputs, its `SubagentEnded` included, may arrive between turns.
/// Every subagent is over once the agent has `Exited`, whether or not the
/// runner could still say so.
///
/// # Totals
///
/// `Usage` is an `Event` of the agent itself and covers its whole process,
/// subagents included. The orchestrator records the difference between two
/// of them, across restarts too, and takes a total that falls for a counter
/// that began again at zero, whose cost it cannot tell. A runner that adds
/// the total up itself goes on from [`StartParams::reported_tokens`], so
/// that it never falls.
///
/// # Permission requests
///
/// A request blocks its tool call, not the stream: other outputs may follow
/// while it waits. Allowed, the call runs. Denied, its item completes as
/// `declined` and the turn goes on. A request lives no longer than its turn:
/// `TurnEnded` and `Exited` void every request still unanswered,
/// `PermissionVoid` a single one, and a decision that arrives afterwards is
/// ignored.
///
/// # Interrupt and stop
///
/// `Interrupt` ends the current turn early. The turn still ends with
/// `TurnEnded`, the agent keeps its conversation and takes the next message.
/// `Stop` ends the current turn and the agent: events of the dying turn and
/// even its `TurnEnded` may still arrive, then `Exited(Exit::Ok)`. Both void
/// the pending permission requests as described above. Dropping the
/// [`AgentHandle`] ends the agent at once and without further outputs.
pub trait Runner: Send + Sync + 'static {
    /// The id users select the runner by, for example `mock` or `claude`.
    fn id(&self) -> &str;

    /// The model the agents of this runner use, when it is known up front.
    /// [`RunnerOutput::NativeSession`] reports the one actually in use.
    fn model(&self) -> Option<String> {
        None
    }

    /// True when its agents take a message during a turn, the way Claude
    /// Code reads one at its next tool call: see "Input during a turn".
    /// False, the default, means a message waits for the turn to end.
    fn takes_input_mid_turn(&self) -> bool {
        false
    }

    /// Why [`StartParams::advisor`] cannot give its agents an advisor, when
    /// the runner has one that the server's own setup turns off. `None`, the
    /// default, means nothing prevents it, or the runner has none.
    fn advisor_problem(&self) -> Option<String> {
        None
    }

    /// What the runner's CLI says about itself: whether it is signed in and
    /// which models it offers. Runs the CLI briefly; the registry caches it.
    fn discover(&self) -> DiscoveryFuture {
        Box::pin(async {
            Discovery {
                signed_in: None,
                models: Ok(Vec::new()),
            }
        })
    }

    /// The plan's limit windows as the CLI says them now, without running an
    /// agent (integrations spec, section 1). `None` when the runner cannot;
    /// that is the default. The answer has its own time limit, and an `Err`
    /// is only for a debug log: the CLI may be signed out or on an API key.
    fn limits_now(&self) -> Option<LimitsFuture> {
        None
    }

    /// True when starting this runner requires blocking file access before it returns a handle.
    fn start_needs_blocking_io(&self) -> bool {
        false
    }

    /// Starts an agent. Must be called inside a tokio runtime: implementations
    /// spawn the task (and the child process, if any) that feeds the handle.
    /// Slow setup belongs in that task, not here.
    fn start(&self, params: StartParams) -> Result<AgentHandle, RunnerError>;
}

/// What a runner's CLI said about itself.
#[derive(Clone, Debug, PartialEq)]
pub struct Discovery {
    /// `None` when the CLI could not tell.
    pub signed_in: Option<bool>,
    /// The models it lists, or why it could not list them.
    pub models: Result<Vec<ModelInfo>, String>,
}

pub type DiscoveryFuture = Pin<Box<dyn Future<Output = Discovery> + Send>>;

/// What [`Runner::limits_now`] resolves to: the windows, or why there are none.
pub type LimitsFuture = Pin<Box<dyn Future<Output = Result<Vec<LimitWindow>, String>> + Send>>;

/// The orchestrator's end of a running agent. Dropping it ends the agent.
#[derive(Debug)]
pub struct AgentHandle {
    outputs: mpsc::Receiver<RunnerOutput>,
    inputs: mpsc::UnboundedSender<RunnerInput>,
}

/// The runner's end of a running agent.
#[derive(Debug)]
pub struct AgentIo {
    /// Closed when the orchestrator dropped the handle: stop working.
    pub outputs: mpsc::Sender<RunnerOutput>,
    /// Yields `None` when the orchestrator dropped the handle.
    pub inputs: mpsc::UnboundedReceiver<RunnerInput>,
}

impl AgentHandle {
    /// A connected handle and runner end.
    pub fn channel() -> (AgentHandle, AgentIo) {
        let (out_tx, out_rx) = mpsc::channel(OUTPUT_BUFFER);
        let (in_tx, in_rx) = mpsc::unbounded_channel();
        (
            AgentHandle {
                outputs: out_rx,
                inputs: in_tx,
            },
            AgentIo {
                outputs: out_tx,
                inputs: in_rx,
            },
        )
    }

    /// The next output, or `None` when the agent ended without saying so.
    pub async fn next_output(&mut self) -> Option<RunnerOutput> {
        self.outputs.recv().await
    }

    pub fn send_message(&self, text: impl Into<String>) -> Result<(), RunnerError> {
        self.send(RunnerInput::UserMessage(text.into()))
    }

    /// Only between turns after CompactionAvailable(true). Ends with TurnEnded.
    pub fn compact(&self) -> Result<(), RunnerError> {
        self.send(RunnerInput::Compact)
    }

    /// Answers a permission request. `message` goes to the agent with a denial.
    pub fn resolve_permission(
        &self,
        request_id: impl Into<String>,
        decision: PermissionDecision,
        message: Option<String>,
    ) -> Result<(), RunnerError> {
        self.send(RunnerInput::PermissionDecision {
            request_id: request_id.into(),
            decision,
            message,
            grants: Vec::new(),
        })
    }

    /// Allows a permission request and opens `grants` to the agent, so that
    /// it stops asking about those directories.
    pub fn allow_granting(
        &self,
        request_id: impl Into<String>,
        grants: Vec<DirGrant>,
    ) -> Result<(), RunnerError> {
        self.send(RunnerInput::PermissionDecision {
            request_id: request_id.into(),
            decision: PermissionDecision::Allow,
            message: None,
            grants,
        })
    }

    /// Asks the agent to end its turn and wait for the next message.
    /// `TurnEnded` follows.
    pub fn interrupt(&self) -> Result<(), RunnerError> {
        self.send(RunnerInput::Interrupt)
    }

    /// Asks the agent to end its turn and exit. `Exited` follows.
    pub fn stop(&self) -> Result<(), RunnerError> {
        self.send(RunnerInput::Stop)
    }

    fn send(&self, input: RunnerInput) -> Result<(), RunnerError> {
        self.inputs.send(input).map_err(|_| RunnerError::Gone)
    }
}
