//! The session manager: creates sessions and hands every command for one to
//! its driver, which prepares the session's repos, runs its lead agent and
//! turns what the agent says into appended events.
//!
//! Each session that may still run an agent has one driver task (see
//! `driver.rs`). Everything that changes the session goes through that task,
//! one step at a time, so the order of a session's events never depends on a
//! race.

mod actions;
mod artifacts;
mod auto_resume;
mod automate;
mod build_folders;
mod check_output;
mod cleanup;
mod default_branch;
mod delivery;
mod driver;
mod github_attachments;
mod home_pull;
mod home_setup;
mod impact;
mod issues;
mod links;
mod opened;
mod projects;
mod queue;
mod repo_commands;
mod samples;
mod session_pulls;
mod unreported;
mod watch;
mod work;
mod workflow_edit;

use std::collections::{BTreeMap, HashMap};
use std::future::Future;
use std::path::{Path, PathBuf};
use std::sync::{Arc, Mutex, MutexGuard, PoisonError, Weak};
use std::time::{Duration, Instant};

use calin_agents::{Runner, RunnerRegistry};
use calin_git::GitHub;
use calin_proto::{
    AgentKind, AgentMessage, AgentStatus, AttachRepoRequest, Attachment, Attention, CatalogEntry,
    CatalogFile, CatalogKind, CatalogSource, CreateSessionRequest, DecisionSource, Effort,
    EventBody, Graph, IssueRef, MessageKind, NodePhase, NodeRunState, PermissionDecision,
    PullRequest, RegisterRepoRequest, Repo, RepoMode, RepoSet, Role, RunnerLimits, Session,
    SessionDetail, SessionRepo, SessionStatus, Settings, ShipRequest, Step, Timeline, Usage,
    UsageBy, UsageSession, WorkflowInfo, WorkflowRun, WorkflowStatus,
};
use calin_proto::{
    CheckState, FromIssue, LinkOrigin, MAX_FROM_ISSUES, PullRequestState, RemoveWorktreesRequest,
    RemoveWorktreesResult, ReviewState, WorkKind, WorkLink, WorkPullRequest, WorktreeInfo,
    WorktreeRef, WorktreeRefusal,
};
use calin_proto::{
    ResumeRequest, RunnerInfo, SetTodoRequest, StepState, StepTodo, TeamMember, WithdrawnMessage,
};
use tokio::sync::{Semaphore, mpsc, oneshot};
use tokio::task::{JoinHandle, JoinSet};
use tokio::time::MissedTickBehavior;

pub use self::auto_resume::AutoResumeTiming;
use self::automate::Scheduler;
use self::build_folders::FreedWorktree;
use self::driver::Driver;
pub use self::links::ReviewTarget;
use self::projects::ProjectCheck;
use self::queue::Queue;
use crate::attachments::AttachmentStore;
use crate::automations::AutomationStore;
use crate::briefing;
use crate::claude_catalog;
use crate::clock::{SharedClock, TimeZone, now_ms};
use crate::error::{Error, Result};
use crate::limits::{Forced, LimitBoard};
use crate::repos::{RepoRegistry, Reservation, blocking};
use crate::settings::{self, DEFAULT_MAX_PARALLEL, SettingsStore, default_permission_mode, filled};
use crate::store::{
    EventDraft, NewSession, OpenCompaction, OpenPermission, OpenQuestion, Store, TeamCost,
    UsageFilter, UsageQuery, agent_ended, resolve_range,
};
use crate::title::{TASK_NAME_CHARS, default_title};
use crate::tokens::{AgentRef, Tokens};
use crate::workflows::WorkflowCatalog;
use crate::worktree_sizes::{Lookup, WALK_LIMIT, shown};

/// How long the setup command of a new worktree may run (the task of a
/// dependency install, not of a build farm).
const SETUP_LIMIT: Duration = Duration::from_secs(10 * 60);
/// How long a repo's clean command may run when its task is archived. It
/// deletes what a build made, which takes seconds to a minute or two even for
/// a large `target`; anything longer is stuck, and the job frees each
/// worktree of the tree in turn behind it.
const CLEAN_LIMIT: Duration = Duration::from_secs(5 * 60);
const WORKTREE_PARALLEL: usize = 4;

/// The GitHub CLI, found on `PATH`.
const GH_BIN: &str = "gh";
/// How long a forced limits read waits for a question another request started: a little more
/// than the 15 s the runners give a question.
const WAIT_FOR_RUNNING: Duration = Duration::from_secs(20);
/// One call to GitHub through `gh`: a round trip or two, never a transfer.
const GH_TIMEOUT: Duration = Duration::from_secs(60);
/// How often the pull requests of a `shipping` session are looked at. A
/// merge or a finished check shows within the minute, at one `gh` call per
/// pull request.
const PULL_REQUEST_POLL: Duration = Duration::from_secs(60);
/// How long an answer about `gh` (is it there, is it signed in) is trusted.
const GITHUB_STATUS_TTL: Duration = Duration::from_secs(60);
/// How long the answer to "does this project exist for this login" is trusted.
const PROJECT_CHECK_TTL: Duration = Duration::from_secs(5 * 60);
/// How often issue and pull request triggers ask GitHub (integrations spec, section 3).
const TRIGGER_POLL: Duration = Duration::from_secs(5 * 60);
/// How long a commit Calin makes may take, its hooks included: a hook that
/// waits for something nobody will give must not hold up a ship for good.
const COMMIT_TIMEOUT: Duration = Duration::from_secs(120);
/// How long a push may take: a large first push over a slow link, but not
/// a remote that never answers.
const PUSH_TIMEOUT: Duration = Duration::from_secs(300);
/// How long an interrupted turn may take to end before its agent is
/// restarted on its conversation: a tool call the CLI cannot cut short
/// must not keep the session `running` for good.
const INTERRUPT_GRACE: Duration = Duration::from_secs(15);

const RESTART_REASON: &str = "server restarted";
/// Recorded with a request that nobody answered while it could be answered.
const EXPIRED_MESSAGE: &str = "the turn ended before this request was answered";

type Reply<T = ()> = oneshot::Sender<Result<T>>;
type Drivers = HashMap<String, DriverHandle>;

/// How the manager reaches a session's driver.
struct DriverHandle {
    commands: mpsc::UnboundedSender<Command>,
    task: JoinHandle<()>,
    planner_id: Option<String>,
    compaction_suggestions: BTreeMap<String, CompactionSuggestion>,
}

struct CompactionSuggestion {
    context: calin_proto::CompactionContext,
    pending: bool,
}

impl CompactionSuggestion {
    fn qualifies(&self, percent: u32) -> bool {
        self.context.max_tokens > 0
            && u128::from(self.context.used_tokens) * 100
                > u128::from(self.context.max_tokens) * u128::from(percent)
    }

    fn take_note(&mut self, target: &str) -> Option<String> {
        let calin_proto::CompactionContext {
            used_tokens,
            max_tokens,
            threshold_percent,
        } = self.context;
        if !self.pending || !self.qualifies(threshold_percent) {
            return None;
        }
        self.pending = false;
        Some(format!(
            "[Calin] Session {target} uses {used_tokens}/{max_tokens} context tokens, above {threshold_percent}%. Optional: use decide_compaction to compact at a safe checkpoint, defer or decline."
        ))
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum CompactionDecision {
    Compact,
    Defer,
    Decline,
}

#[derive(Clone)]
pub struct SessionManager {
    inner: Arc<Inner>,
}

/// What a manager can be told to do differently. Every value has a working
/// default; tests shorten the waits.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct ManagerConfig {
    pub check_output: bool,
    /// How long the setup command of a new worktree may run before it is
    /// stopped and counted as failed.
    pub setup_limit: Duration,
    pub idle_handoff: Option<IdleHandoff>,
    /// How long a repo's clean command may run when its task is archived
    /// before it is killed with what it started.
    pub clean_limit: Duration,
    /// The GitHub CLI that opens and reads pull requests: a name looked up
    /// on `PATH`, or a path. Never run in dry run.
    pub gh_bin: PathBuf,
    /// How long one invocation of it may take before it is killed.
    pub gh_timeout: Duration,
    /// How often the pull requests of a `shipping` session are looked at.
    pub pull_request_poll: Duration,
    /// What time it is, for usage ranges, limits and automations.
    pub clock: SharedClock,
    /// The server's local time zone: where usage days begin and what
    /// automation schedules mean. The system's by default.
    pub time_zone: TimeZone,
    /// How often issue and pull request triggers ask GitHub.
    pub trigger_poll: Duration,
    /// Runs automations in the background. Tests turn it off and drive
    /// them with [`SessionManager::automations_tick`].
    pub automations: bool,
    /// How long a commit Calin makes (when shipping, or at a workflow's
    /// `commit` node) may take before git and its hooks are killed.
    pub commit_timeout: Duration,
    /// How long a push may take before git and what it started are killed.
    pub push_timeout: Duration,
    /// Claude Code's configuration folder, where its agents, skills and
    /// commands are read from (`GET /catalog`). `None` reads none: tests
    /// never look at the real one.
    pub claude_dir: Option<PathBuf>,
    /// When a session that waits on a usage limit continues by itself.
    pub auto_resume: AutoResumeTiming,
    /// How often the background task checks whether the home repo is due
    /// for a pull (every 5 minutes by the clock). `None` runs none: tests
    /// drive it with a manual clock.
    pub home_pull_poll: Option<Duration>,
    /// How long a pull of the home repo may take before git is killed.
    pub home_pull_limit: Duration,
    /// How long an interrupted turn may take to end before the agent is
    /// restarted on its conversation and what waits runs.
    pub interrupt_grace: Duration,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct IdleHandoff {
    pub observe_only: bool,
    pub min_idle: Duration,
    pub min_tokens: u64,
}

impl Default for IdleHandoff {
    fn default() -> Self {
        Self {
            observe_only: true,
            min_idle: Duration::from_secs(3600),
            min_tokens: 100_000,
        }
    }
}

impl Default for ManagerConfig {
    fn default() -> Self {
        Self {
            check_output: false,
            setup_limit: SETUP_LIMIT,
            idle_handoff: None,
            clean_limit: CLEAN_LIMIT,
            gh_bin: PathBuf::from(GH_BIN),
            gh_timeout: GH_TIMEOUT,
            pull_request_poll: PULL_REQUEST_POLL,
            clock: SharedClock::default(),
            time_zone: TimeZone::system(),
            trigger_poll: TRIGGER_POLL,
            automations: true,
            commit_timeout: COMMIT_TIMEOUT,
            push_timeout: PUSH_TIMEOUT,
            claude_dir: None,
            auto_resume: AutoResumeTiming::default(),
            home_pull_poll: Some(home_pull::HOME_PULL_POLL),
            home_pull_limit: home_pull::HOME_PULL_LIMIT,
            interrupt_grace: INTERRUPT_GRACE,
        }
    }
}

/// A child session an agent just dispatched.
#[derive(Clone, Debug, PartialEq)]
pub struct Dispatched {
    pub session: Session,
    /// The repos the child was given, in the parent's order.
    pub repos: Vec<DispatchedRepo>,
}

/// What an agent may choose for a child session beyond its brief: each
/// absent field is the parent's (the "Child sessions" semantics in
/// `calin-proto/src/api.rs`).
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct ChildSpec {
    pub runner: Option<String>,
    pub model: Option<String>,
    pub effort: Option<Effort>,
    /// A role from `Settings::roles`: its runner, model, effort and
    /// instructions are the defaults the fields above override.
    pub role: Option<String>,
}

/// One repo of a child session, as it was when the child was dispatched.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct DispatchedRepo {
    pub name: String,
    /// The parent's commit, where the child's branch starts.
    pub commit: String,
    /// The parent's worktree held uncommitted work, which the child does not have.
    pub dirty: bool,
}

/// What became of a note an agent sent.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum NoteOutcome {
    /// Addressed to the user: it shows in the transcript.
    Shown,
    /// Handed to the other session, whose agent gets it as its next input.
    Delivered,
    /// Recorded, but the other session is over and nobody will act on it.
    Unread(SessionStatus),
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(crate) enum StopBy {
    User,
    Ancestor,
    Parent,
}

/// Who an agent's note is for.
#[derive(Clone, Debug, PartialEq, Eq)]
pub(crate) enum NoteTarget {
    User,
    Parent,
    /// Another session of the same team (same root), by id: a child, a
    /// sibling, the root.
    Session(String),
}

/// A repo as an agent sees it through Calin's tools.
#[derive(Clone, Debug, PartialEq)]
pub struct AgentRepo {
    pub repo: Repo,
    /// How the repo takes part in the agent's session, when it does.
    pub attached: Option<SessionRepo>,
}

/// What an agent's system prompt is made from.
struct Prompt<'a> {
    repos: &'a [SessionRepo],
    cwd: &'a Path,
    /// The session's artifacts folder.
    artifacts: &'a Path,
    /// Whether the agent can reach Calin's tools.
    tools: bool,
    /// Set for the agent of a child session.
    child: Option<briefing::ChildOf<'a>>,
    /// The role's name and instructions, when it was started in one.
    role: Option<(&'a str, &'a str)>,
    /// The runner, model and effort it runs on.
    own: (&'a str, Option<&'a str>, Option<Effort>),
}

struct Inner {
    store: Store,
    registry: RunnerRegistry,
    repos: Arc<RepoRegistry>,
    settings: SettingsStore,
    /// The home repo's workflows, read again when their files change.
    workflows: WorkflowCatalog,
    /// Who may prepare or run now, and who waits for it.
    queue: Queue,
    config: ManagerConfig,
    /// How `gh` is run, from the config.
    github: GitHub,
    /// Why GitHub could not be used when that was last checked (`None` in
    /// the pair when it could), and when. Held while checking, so that a
    /// burst of requests asks `gh` once.
    github_status: tokio::sync::Mutex<Option<(Instant, Option<String>)>>,
    /// The last project the issues list asked the title of, when, and the answer: a title or
    /// why there is none. Held while asking, so that a burst of requests asks `gh` once.
    project_check: tokio::sync::Mutex<Option<ProjectCheck>>,
    /// The login `gh` is signed in as, and when it was read; `None` in the pair
    /// when it could not be read.
    github_viewer: tokio::sync::Mutex<Option<(Instant, Option<String>)>>,
    /// The merge methods each repo allows, by catalog id, and when they were read.
    merge_methods: Mutex<HashMap<String, (Instant, Vec<calin_proto::MergeMethod>)>>,
    /// Looks at the pull requests of `shipping` sessions. `None` in dry run.
    watcher: Mutex<Option<JoinHandle<()>>>,
    tokens: Arc<Tokens>,
    /// Where agents reach Calin's tools, without the token: known once the
    /// server has bound its port. Until then agents start without tools.
    tool_endpoint: Mutex<Option<String>>,
    /// Whether a session has a terminal open, as the server that owns the
    /// terminals tells; none is open until it says so.
    terminal_open: Mutex<Option<build_folders::TerminalOpen>>,
    /// Held across each read and write of the repo proposals file.
    proposals_lock: tokio::sync::Mutex<()>,
    links_lock: tokio::sync::Mutex<()>,
    /// The looks for pull requests that ended turns may have opened.
    opened: opened::OpenedChecks,
    /// What each running agent's repos looked like at its last turn end,
    /// to find the changes it made without a tool call (`unreported.rs`).
    trackers: unreported::Trackers,
    /// The command queue of every running driver. Commands are sent and
    /// drivers retire under this lock, so a command is never queued on a
    /// driver that has already decided to end.
    drivers: Mutex<Drivers>,
    /// The newest plan limits of each runner, and which were logged.
    limits: LimitBoard,
    model_overloads: Mutex<HashMap<(String, String), i64>>,
    automations: AutomationStore,
    /// What the user did to the made-up GitHub items of a dry run.
    overlay: samples::Overlay,
    /// What GitHub last said of each watched repo, outside shipping.
    board: watch::WorkBoard,
    /// One slot per GitHub read of a repo that may run now, for every Work list together.
    github_slots: Arc<tokio::sync::Semaphore>,
    attachment_slots: Arc<tokio::sync::Semaphore>,
    github_attachments: github_attachments::Downloads,
    scheduler: Scheduler,
    /// Files sent with messages, and those uploaded to be sent.
    attachments: AttachmentStore,
    /// The sizes of worktrees on disk, measured off the request path.
    worktree_sizes: crate::worktree_sizes::SizeCache,
    worktree_slots: Arc<Semaphore>,
    /// Sessions with a setup Retry on its way: one at a time, so that
    /// Retries never pile up in front of a Stop.
    retrying: Mutex<std::collections::HashSet<String>>,
    /// The sessions armed to resume themselves when a usage limit resets.
    auto_resumes: auto_resume::Timers,
    /// What the last pull of the home repo said, and when the next is due.
    home_pull: home_pull::HomePullState,
}

impl Inner {
    /// The agents, skills and commands Claude Code finds on this machine.
    async fn claude_catalog(&self) -> Result<Vec<CatalogEntry>> {
        let roots = self.catalog_roots().await;
        blocking(move || Ok(claude_catalog::read(&roots))).await
    }

    async fn catalog_roots(&self) -> claude_catalog::Roots {
        claude_catalog::Roots {
            claude_dir: self.config.claude_dir.clone(),
            home_repo: self.settings.get().await.home_repo.map(PathBuf::from),
        }
    }

    /// The Claude Code agent a role's session runs as, if any. It goes with
    /// the role only on Claude, like a model goes only with its own runner;
    /// and `Invalid` when the catalog no longer lists it, because Claude
    /// Code would refuse to start.
    async fn role_agent(
        &self,
        role: &str,
        agent: Option<String>,
        runner_id: &str,
    ) -> Result<Option<String>> {
        let Some(agent) = agent.filter(|_| runner_id == calin_agents::CLAUDE_RUNNER_ID) else {
            return Ok(None);
        };
        let listed = self
            .claude_catalog()
            .await?
            .iter()
            .any(|entry| entry.kind == CatalogKind::Agent && entry.name == agent);
        if !listed {
            return Err(Error::Invalid(format!(
                "the role {role} runs as the agent {agent}, which Claude Code does not list here"
            )));
        }
        Ok(Some(agent))
    }

    fn drivers(&self) -> MutexGuard<'_, Drivers> {
        // The map stays consistent even if a holder panicked: every critical
        // section is a single insert, remove or send.
        self.drivers.lock().unwrap_or_else(PoisonError::into_inner)
    }

    fn tool_endpoint(&self) -> Option<String> {
        // One read or one write of the value per critical section.
        let endpoint = self.tool_endpoint.lock();
        endpoint.unwrap_or_else(PoisonError::into_inner).clone()
    }

    /// What each runner's CLI says about itself, the settings' default
    /// runner first and its default models marked.
    async fn runners(&self, settings: &Settings) -> Vec<RunnerInfo> {
        let mut list = self.registry.catalog().await;
        settings::with_defaults(&mut list, settings);
        list
    }

    /// Whether a child session started in `role` may dispatch children of its own.
    async fn role_may_dispatch(&self, role: Option<&str>) -> bool {
        let Some(name) = role else { return false };
        let settings = self.settings.get().await;
        settings::roles(&settings)
            .into_iter()
            .any(|role| role.name == name && role.can_dispatch == Some(true))
    }

    /// The system prompt of an agent: Calin's part, the team it chooses
    /// from when it may dispatch, then its role. The one place it is put
    /// together, for an agent that starts and for the settings' preview.
    async fn system_prompt(&self, prompt: Prompt<'_>) -> String {
        let planner = prompt.child.is_none()
            && prompt
                .role
                .is_some_and(|(name, _)| name == settings::PLANNER);
        let may_dispatch = prompt.child.as_ref().is_none_or(|child| child.can_dispatch);
        let mut text =
            briefing::system_prompt(prompt.repos, prompt.cwd, prompt.tools, prompt.child);
        text.push_str(&briefing::artifacts(prompt.artifacts));
        if prompt.tools && may_dispatch {
            text.push_str(&self.team_roster(prompt.own).await);
        }
        if prompt.tools && planner {
            text.push_str("\nOnly you can use `decide_compaction` for yourself or a descendant. Treat suggestions as optional. Compact only at a safe checkpoint when losing detail is acceptable. You can defer, decline or ignore them.\n");
        }
        if let Some((name, instructions)) = prompt.role {
            text.push_str(&briefing::role(name, instructions));
        }
        text
    }

    /// The "Your team" section for an agent that runs on `own` (runner,
    /// model, effort) and may dispatch.
    async fn team_roster(&self, own: (&str, Option<&str>, Option<Effort>)) -> String {
        let settings = self.settings.get().await;
        let runners = self.runners(&settings).await;
        briefing::team_roster(&briefing::Team {
            roles: &settings::roles(&settings),
            runners: &runners,
            limits: &self.limits.newest(),
            own,
            max_children: settings::max_children(&settings),
            now_ms: self.config.clock.now_ms(),
        })
    }

    /// The GitHub login lists call "mine": the sample user in dry run, else the
    /// one `gh` is signed in as, remembered for a minute. `None` when unknown:
    /// a list still answers.
    async fn github_viewer(&self) -> Option<String> {
        if self.registry.dry_run() {
            return Some(samples::SAMPLE_AUTHOR.to_owned());
        }
        let mut kept = self.github_viewer.lock().await;
        if let Some((at, login)) = &*kept
            && at.elapsed() < GITHUB_STATUS_TTL
        {
            return login.clone();
        }
        let github = self.github.clone();
        let login = tokio::task::spawn_blocking(move || github.viewer())
            .await
            .ok()
            .and_then(|read| read.ok())
            .filter(|login| !login.is_empty());
        *kept = Some((Instant::now(), login.clone()));
        login
    }

    /// Why pull requests cannot be opened from this server, or `None` when
    /// they can. Dry run never uses GitHub, so it has no problem with it.
    /// The answer is remembered for a minute; with `recheck`, a remembered
    /// problem is asked about again, so that fixing it works at once.
    async fn github_problem(&self, recheck: bool) -> Option<String> {
        if self.registry.dry_run() {
            return None;
        }
        let mut status = self.github_status.lock().await;
        if let Some((at, problem)) = &*status {
            let stale = at.elapsed() >= GITHUB_STATUS_TTL || (recheck && problem.is_some());
            if !stale {
                return problem.clone();
            }
        }
        let github = self.github.clone();
        let problem = match tokio::task::spawn_blocking(move || github.status()).await {
            Ok(Ok(())) => None,
            Ok(Err(reason)) => Some(reason),
            Err(err) => Some(format!("the GitHub CLI could not be checked: {err}")),
        };
        *status = Some((Instant::now(), problem.clone()));
        problem
    }
}

enum Command {
    DecideCompaction {
        planner_id: String,
        decision: CompactionDecision,
        reply: Reply,
    },
    /// Record the prompt of a session that was just created, answer with the
    /// session as it is then, and go on to prepare its repos and run its
    /// first turn.
    Start {
        runner: Arc<dyn Runner>,
        reservation: Option<Reservation>,
        /// For a child session: the dispatch message that is its prompt, and
        /// the `message_sent` event of it in the parent's log.
        brief: Option<(AgentMessage, String)>,
        /// The workflow the session runs once its repos are ready; `None`
        /// for the built-in `quick` behavior.
        workflow: Option<Box<calin_workflow::Workflow>>,
        reply: Reply<SessionDetail>,
    },
    Message {
        text: String,
        attachments: Vec<Attachment>,
        idle: Option<calin_proto::IdleChoice>,
        reply: Reply<Option<calin_proto::IdleOffer>>,
    },
    /// Append an event that only records what happened outside the driver.
    Record {
        draft: EventDraft,
        reply: Reply,
    },
    SetTodo {
        todo: SetTodoRequest,
        reply: Reply,
    },
    SetArchived {
        archived: bool,
        reply: Reply,
    },
    /// Delete the worktree of one repo (workspace spec, section 2).
    RemoveWorktree {
        session_repo_id: String,
        discard: crate::cleanup::Unsaved,
        /// Every commit of its branch is in a branch that stays: none is lost.
        commits_kept: bool,
        reply: Reply,
    },
    /// Delete the session's merged branch of one repo, as the user confirmed
    /// it (workspace spec, section 2, "Cleaning up merged work").
    DeleteBranch {
        session_repo_id: String,
        tip: String,
        remote_tip: Option<String>,
        reply: Reply<calin_git::RemoteDeletion>,
    },
    /// Put a deleted worktree back.
    RestoreWorktree {
        session_repo_id: String,
        reply: Reply<SessionRepo>,
    },
    RerunSetup {
        session_repo_id: String,
        reply: Reply,
    },
    /// Delete the build folders of one repo's worktree (workspace spec,
    /// section 5, "Freeing build folders").
    FreeBuildFolders {
        session_repo_id: String,
        reply: Reply<FreedWorktree>,
    },
    Interrupt {
        reply: Reply,
    },
    /// Take back the user's message `input_id` while it waits (the
    /// "Messages" semantics in `calin-proto/src/api.rs`).
    Withdraw {
        input_id: String,
        reply: Reply<WithdrawnMessage>,
    },
    SetModel {
        model: Option<String>,
        reply: Reply,
    },
    /// The lead's effort from its next message.
    SetEffort {
        effort: Option<Effort>,
        reply: Reply,
    },
    /// Go on with a lead on this runner and model.
    ResumeOn {
        runner: String,
        model: Option<String>,
        reply: Reply,
    },
    /// Run the turn held for a usage limit; `automatic` when the timer
    /// of automatic resume asks, which the transcript says.
    Resume {
        automatic: bool,
        reply: Reply,
    },
    SetAutoResume {
        enabled: bool,
        reply: Reply,
    },
    /// The lead's advisor from its next start.
    SetAdvisor {
        enabled: bool,
        reply: Reply,
    },
    Stop {
        by: StopBy,
        reply: Reply,
    },
    Permission {
        request_id: String,
        decision: PermissionDecision,
        message: Option<String>,
        reply: Reply,
    },
    /// Make a repo ready and add it to the session's repo set. `agent_id` is
    /// the agent that asked through Calin's tools; `None` when the user did.
    Attach {
        request: AttachRepoRequest,
        agent_id: Option<String>,
        reply: Reply<SessionRepo>,
    },
    /// Commit, push and open or update the session's pull requests. The
    /// answer comes as soon as that is under way.
    Ship {
        title: Option<String>,
        body: Option<String>,
        draft: bool,
        reply: Reply,
    },
    /// Look at the session's pull requests on GitHub and record what
    /// changed. The answer comes once that is done.
    Poll {
        reply: Reply,
    },
    /// Start a child session for the agent (the "Child sessions" semantics
    /// in `calin-proto/src/api.rs`).
    Dispatch {
        agent_id: String,
        title: String,
        brief: String,
        /// Names of the repos to give the child; every `write` repo when `None`.
        repos: Option<Vec<String>>,
        /// The child's runner, model and effort; the session's when absent.
        with: driver::ChildWith,
        reply: Reply<Dispatched>,
    },
    /// Send a note, or a question, for the agent.
    Note {
        agent_id: String,
        to: NoteTarget,
        kind: MessageKind,
        text: String,
        reply: Reply<NoteOutcome>,
    },
    /// Keep what a child's agent wants reported when its turn ends.
    Report {
        summary: String,
        reply: Reply,
    },
    /// Put a question of the agent's to the user. Answers with the question's id.
    Ask {
        agent_id: String,
        question: String,
        options: Vec<String>,
        reply: Reply<String>,
    },
    Answer {
        question_id: String,
        answer: String,
        /// The note that goes with the answer at a workflow gate.
        comment: Option<String>,
        reply: Reply,
    },
    /// A message from another session arrived for this one's agent: record
    /// it and hand `text` to the agent as its next input. Nobody waits for
    /// this, so that two sessions writing to each other never wait on each
    /// other.
    Deliver {
        message: AgentMessage,
        /// The `message_sent` event in the sender's log.
        cause: String,
        text: String,
        /// For a report: how the child session behind it ended.
        ended: Option<ChildEnd>,
    },
    /// A child session's agents cost more than they did: a workflow run of
    /// this session has a budget to check. Nobody waits for this.
    Spent,
    /// The watcher read the session's pull requests on GitHub outside a
    /// look of the session's own: record the ones that changed. Nobody waits.
    Observed {
        observed: Vec<PullRequest>,
    },
}

/// How a child session ended when it reported. A child that was stopped
/// before it reported counts as failed.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
enum ChildEnd {
    Review,
    Failed,
}

impl SessionManager {
    /// Wraps the store, loads the settings and the repo registry, scans for
    /// the repos the home repo declares, and settles the sessions that a
    /// previous process left in the middle of their work.
    pub async fn start(store: Store, registry: RunnerRegistry) -> Result<Self> {
        Self::start_with(store, registry, ManagerConfig::default()).await
    }

    pub async fn start_with(
        store: Store,
        registry: RunnerRegistry,
        config: ManagerConfig,
    ) -> Result<Self> {
        let settings = SettingsStore::load(store.home()).await;
        let repos = Arc::new(RepoRegistry::load(store.home().repos_path()).await);
        let in_effect = settings.get().await;
        // The repo list must be whole before the first request reads it.
        if let Err(err) = repos.refresh(&in_effect).await {
            tracing::warn!(%err, "could not scan for repos; listing the registered ones only");
        }
        let workflows = WorkflowCatalog::default();
        workflows.reload(in_effect.home_repo.as_deref()).await;
        let queue = Queue::new(in_effect.max_parallel.unwrap_or(DEFAULT_MAX_PARALLEL));
        let github = GitHub::new(&config.gh_bin).with_timeout(config.gh_timeout);
        let automations = AutomationStore::load(store.home()).await;
        let attachments = AttachmentStore::new(store.home().clone());
        // Uploads left from before a restart never wait for the next upload to be swept.
        let sweeper = attachments.clone();
        blocking(move || {
            sweeper.sweep(std::time::SystemTime::now());
            Ok(())
        })
        .await?;
        // Nothing missed before the start is made up (integrations spec, section 3).
        let scheduler = Scheduler::new(config.clock.now_ms());
        let home_pull = home_pull::HomePullState::load(store.home().home_pull_path()).await;
        let manager = Self {
            inner: Arc::new(Inner {
                store,
                registry,
                repos,
                settings,
                workflows,
                queue,
                config,
                github,
                github_status: tokio::sync::Mutex::new(None),
                project_check: tokio::sync::Mutex::new(None),
                github_viewer: tokio::sync::Mutex::new(None),
                merge_methods: Mutex::new(HashMap::new()),
                watcher: Mutex::new(None),
                tokens: Arc::default(),
                tool_endpoint: Mutex::new(None),
                terminal_open: Mutex::new(None),
                proposals_lock: tokio::sync::Mutex::new(()),
                links_lock: tokio::sync::Mutex::new(()),
                opened: opened::OpenedChecks::default(),
                trackers: Mutex::new(HashMap::new()),
                drivers: Mutex::new(HashMap::new()),
                limits: LimitBoard::default(),
                model_overloads: Mutex::default(),
                automations,
                overlay: samples::Overlay::default(),
                board: watch::WorkBoard::default(),
                github_slots: Arc::new(tokio::sync::Semaphore::new(work::GITHUB_PARALLEL)),
                attachment_slots: Arc::new(tokio::sync::Semaphore::new(4)),
                github_attachments: Default::default(),
                scheduler,
                attachments,
                worktree_sizes: crate::worktree_sizes::SizeCache::default(),
                worktree_slots: Arc::new(Semaphore::new(WORKTREE_PARALLEL)),
                retrying: Mutex::default(),
                auto_resumes: auto_resume::Timers::default(),
                home_pull,
            }),
        };
        // What a turn opened before the last stop may not have been looked for yet; recovering
        // writes to the logs, so the last activity is read before it.
        let sessions = manager.inner.store.sessions().await?;
        if let Some(last) = sessions.iter().map(|session| session.updated_at).max() {
            manager.inner.opened.owe(last);
        }
        manager.recover().await?;
        // After a restart the board is empty: the usage must not wait for an agent to run.
        manager.ask_limits();
        if manager.inner.config.automations {
            automate::start(&manager);
        }
        if let Some(poll) = manager.inner.config.home_pull_poll {
            tokio::spawn(home_pull::run(Arc::downgrade(&manager.inner), poll));
        }
        // Dry run has made-up pull requests: there is nothing to look at.
        if !manager.inner.registry.dry_run() {
            let every = manager.inner.config.pull_request_poll;
            let watcher = tokio::spawn(watch(Arc::downgrade(&manager.inner), every));
            let slot = manager.inner.watcher.lock();
            *slot.unwrap_or_else(PoisonError::into_inner) = Some(watcher);
        }
        Ok(manager)
    }

    pub fn store(&self) -> &Store {
        &self.inner.store
    }

    pub fn registry(&self) -> &RunnerRegistry {
        &self.inner.registry
    }

    /// The settings in effect, with the default clone root and the default
    /// session limit filled in.
    pub async fn settings(&self) -> Settings {
        self.inner.settings.get().await
    }

    /// Replaces the settings, then reads the home repo again and rescans.
    /// A higher session limit starts the sessions that wait at once.
    /// `Invalid` when the home repo is not the root of a git work tree, a
    /// scan root is not an existing directory or the session limit is not
    /// between 1 and 64; nothing is changed then.
    pub async fn update_settings(&self, settings: Settings) -> Result<Settings> {
        let stored = self.inner.settings.replace(settings).await?;
        self.settings_changed(stored).await
    }

    /// [`Self::update_settings`] with one change to what is stored.
    pub(crate) async fn modify_settings(
        &self,
        change: impl FnOnce(&mut Settings),
    ) -> Result<Settings> {
        let stored = self.inner.settings.modify(change).await?;
        self.settings_changed(stored).await
    }

    async fn settings_changed(&self, stored: Settings) -> Result<Settings> {
        let percent = self.inner.settings.compaction_threshold().await;
        for driver in self.inner.drivers().values_mut() {
            driver.compaction_suggestions.retain(|_, suggestion| {
                if suggestion.context.threshold_percent == percent {
                    return true;
                }
                suggestion.context.threshold_percent = percent;
                suggestion.qualifies(percent)
            });
        }
        let limit = stored.max_parallel.unwrap_or(DEFAULT_MAX_PARALLEL);
        self.inner.queue.set_limit(limit);
        let home = stored.home_repo.as_deref();
        self.inner.workflows.reload(home).await;
        self.inner.repos.refresh(&stored).await?;
        Ok(stored)
    }

    /// The agents, skills and slash commands Claude Code finds in files:
    /// agents first, then skills, then commands, each by name.
    pub async fn catalog(&self) -> Result<Vec<CatalogEntry>> {
        self.inner.claude_catalog().await
    }

    /// The text of the file of one catalog entry, found by the catalog's own
    /// resolution (`Missing` when it lists no such entry).
    pub async fn catalog_file(
        &self,
        kind: CatalogKind,
        name: String,
        source: CatalogSource,
    ) -> Result<CatalogFile> {
        let roots = self.inner.catalog_roots().await;
        blocking(move || claude_catalog::read_file(&roots, kind, &name, source)).await
    }

    /// The workflows a session can run: the built-in `quick` first, then the
    /// home repo's by id. A file that does not validate is listed with its
    /// problems and no graph. The files are read again when they changed.
    pub async fn workflows(&self) -> Vec<WorkflowInfo> {
        self.inner.workflows.list().await
    }

    /// The session's workflow run: the graph it started with and where each
    /// node stands. `NotFound` for an unknown session, `Missing` for one
    /// that runs no workflow.
    pub async fn workflow_run(&self, session_id: &str) -> Result<WorkflowRun> {
        let run = self.inner.store.workflow_run(session_id).await?;
        run.ok_or_else(|| Error::Missing(format!("session {session_id} runs no workflow")))
    }

    /// Every repo this machine knows: the home repo first, then by name.
    pub async fn list_repos(&self) -> Vec<Repo> {
        self.inner.repos.list().await
    }

    /// Reads the home repo's `.calin/repos.yaml` again, rescans for clones
    /// and returns the list that results.
    pub async fn refresh_repos(&self) -> Result<Vec<Repo>> {
        let settings = self.inner.settings.get().await;
        let home = settings.home_repo.as_deref();
        self.inner.workflows.reload(home).await;
        self.inner.repos.refresh(&settings).await?;
        Ok(self.inner.repos.list().await)
    }

    /// The home repo's named sets, in its order.
    pub async fn repo_sets(&self) -> Vec<RepoSet> {
        self.inner.repos.sets().await
    }

    /// Starts cloning a declared repo into the clone root and returns at
    /// once; the repo list shows how it goes. `Missing` for an unknown id,
    /// `Conflict` unless the repo is declared with a URL, has no clone and is
    /// not being cloned already.
    pub async fn clone_repo(&self, repo_id: &str) -> Result<()> {
        let settings = self.inner.settings.get().await;
        self.inner.repos.start_clone(repo_id, settings).await
    }

    /// Registers a local clone. `Invalid` when the path is not the root of a
    /// git work tree or the name cannot be a folder name, `Conflict` when
    /// the name or the clone is already registered.
    pub async fn register_repo(&self, request: RegisterRepoRequest) -> Result<Repo> {
        self.inner
            .repos
            .register(&request.path, request.name.as_deref())
            .await
    }

    /// Forgets a repo; nothing on disk is touched. `Conflict` while it is
    /// attached to a session that is not `done`, `failed` or `cancelled`,
    /// and for a repo the home repo declares.
    pub async fn remove_repo(&self, repo_id: &str) -> Result<()> {
        self.inner.repos.remove(repo_id, &self.inner.store).await
    }

    /// Tells the manager where agents reach Calin's tool endpoint: `base`
    /// followed by `/` and the agent's token is the URL an agent is given.
    /// Called by the server once it knows the port it listens on.
    pub fn set_tool_endpoint(&self, base: impl Into<String>) {
        let endpoint = self.inner.tool_endpoint.lock();
        *endpoint.unwrap_or_else(PoisonError::into_inner) = Some(base.into());
    }

    /// The agent a tool endpoint token was issued to, while that agent runs.
    pub fn agent_for_token(&self, token: &str) -> Option<AgentRef> {
        self.inner.tokens.agent(token)
    }

    /// Every repo, with how it takes part in the agent's session.
    pub async fn agent_repos(&self, agent: &AgentRef) -> Result<Vec<AgentRepo>> {
        let attached = self.get(&agent.session_id).await?.repos;
        let repos = self.inner.repos.list().await;
        Ok(repos
            .into_iter()
            .map(|repo| AgentRepo {
                attached: attached.iter().find(|a| a.repo_id == repo.id).cloned(),
                repo,
            })
            .collect())
    }

    /// Attaches the repo called `name` to the agent's session, for the
    /// agent. `Missing` when no repo has that name; otherwise as
    /// [`Self::attach_repo`]. An agent cannot ask for `live`: editing the
    /// user's own checkout is for the user to decide.
    pub async fn agent_attach_repo(
        &self,
        agent: &AgentRef,
        name: &str,
        mode: Option<RepoMode>,
    ) -> Result<SessionRepo> {
        if mode == Some(RepoMode::Live) {
            return Err(Error::Invalid("the mode must be write or read".to_owned()));
        }
        let repo = self.repo_named(name).await?;
        let request = AttachRepoRequest {
            repo_id: repo.id,
            mode,
        };
        self.attach(&agent.session_id, request, Some(agent.agent_id.clone()))
            .await
    }

    async fn repo_named(&self, name: &str) -> Result<Repo> {
        self.inner
            .repos
            .list()
            .await
            .into_iter()
            .find(|repo| repo.name == name)
            .ok_or_else(|| {
                Error::Missing(format!(
                    "no repository is named {name}; call list_repos to see the names"
                ))
            })
    }

    /// Adds a repo to a session that is `running`, `waiting` or `review`:
    /// a worktree on the session's branch for `write`, the clone itself for
    /// `live` and `read`. Returns once the repo is ready, its setup command
    /// included. `Missing` for an unknown repo; `Conflict` in any other
    /// status, when the repo is already attached and when it has no clone.
    /// A repo attached `read`, other than the primary, can be attached again
    /// in `write` mode: the worktree then takes the place of the read entry.
    pub async fn attach_repo(
        &self,
        session_id: &str,
        request: AttachRepoRequest,
    ) -> Result<SessionRepo> {
        self.attach(session_id, request, None).await
    }

    async fn attach(
        &self,
        session_id: &str,
        request: AttachRepoRequest,
        agent_id: Option<String>,
    ) -> Result<SessionRepo> {
        let status = self.get(session_id).await?.session.status;
        if !takes_repos(status) {
            return Err(no_attaching(status));
        }
        self.command(session_id, |reply| Command::Attach {
            request,
            agent_id,
            reply,
        })
        .await
    }

    /// Creates a session and returns it as soon as its prompt is recorded,
    /// with status `queued`. Its repos are then prepared and its lead agent
    /// started in the background, or its workflow when it names one; all of
    /// it shows up as events. With every slot taken it stays `queued` until
    /// one is free (the "queue" semantics in `calin-proto/src/api.rs`).
    /// `Invalid` also for a workflow that is unknown or does not validate.
    ///
    /// With `issue`, the issue is fetched first (`Invalid` when its repo or
    /// the issue is unknown, `Conflict` when GitHub cannot be asked), its
    /// repo is attached as the primary repo unless `repos` lists it, and
    /// its text follows the prompt in what the agent is handed (the
    /// transcript keeps the prompt as written).
    pub async fn create_session(&self, request: CreateSessionRequest) -> Result<SessionDetail> {
        self.create(request, None, BTreeMap::new()).await
    }

    /// [`Self::create_session`], for an automation when `automation_id` is set,
    /// working on `branches` (by repo id) instead of its own branch where given.
    pub(crate) async fn create(
        &self,
        mut request: CreateSessionRequest,
        automation_id: Option<String>,
        branches: BTreeMap<String, String>,
    ) -> Result<SessionDetail> {
        // An issue can stand in for the prompt: the web app offers "extra
        // instructions (optional)" once one is picked (integrations spec, section 2).
        let blank_prompt = request.prompt.trim().is_empty();
        let from_issues = issues_asked(&mut request)?;
        if blank_prompt && from_issues.is_empty() {
            return Err(Error::Invalid("the prompt must not be blank".to_owned()));
        }
        // `None` for the built-in `quick`, however the request spells it.
        let workflow = self
            .inner
            .workflows
            .resolve(request.workflow.as_deref())
            .await?;
        let role = self.lead_role(request.role.take()).await?;
        if let Some(role) = &role {
            let (runner, model) = (&mut request.runner, &mut request.model);
            apply_role(role, runner, model, &mut request.effort);
        }
        let (runner, model, effort) = self.runner_and_model(&mut request).await?;
        let agent = match &role {
            Some(role) => {
                let named = role.agent.clone();
                self.inner
                    .role_agent(&role.name, named, runner.id())
                    .await?
            }
            None => None,
        };
        let (issues, context) = self
            .start_from_issues(from_issues, &mut request, blank_prompt)
            .await?;
        // The first issue is the session's own; the others are linked below.
        let issue = issues.first().cloned();
        // A given title stands; else the first issue names the task; else its prompt does.
        let title = filled(request.title.take()).unwrap_or_else(|| {
            default_title(issue.as_ref().map_or(&request.prompt, |issue| &issue.title))
        });
        let attachments = self.staged(&request.attachments).await?;
        let permission_mode = match request.permission_mode {
            Some(named) => named,
            None => default_permission_mode(&self.settings().await),
        };
        // Before anything is created: every repo must exist, once.
        let reservation = self
            .inner
            .repos
            .reserve_named(request.repos.iter().map(|repo| repo.repo_id.as_str()))
            .await?;
        let session = self
            .inner
            .store
            .create_session(NewSession {
                title,
                prompt: request.prompt,
                // The runner that actually runs, which in dry run is the mock.
                runner: runner.id().to_owned(),
                permission_mode,
                workflow: workflow.as_ref().map(|workflow| workflow.id().to_owned()),
                model,
                effort,
                auto_resume: request.auto_resume,
                task_preferences: request.task_preferences,
                advisor: request.advisor,
                role: role.as_ref().map(|role| role.name.clone()),
                instructions: role.and_then(|role| filled(Some(role.instructions))),
                agent,
                repos: request.repos,
                dispatch: None,
                issue,
                context,
                automation_id,
                attachments: attachments.clone(),
                branches,
            })
            .await?;
        if let Err(err) = self.take_attachments(&session.id, attachments).await {
            // The session exists by now; its agent is told the paths anyway.
            tracing::error!(session = %session.id, %err, "could not keep the attachments");
        }
        if let Err(err) = self.link_started_from(&session.id, &issues).await {
            // The session exists by now; its agent has every issue's text anyway.
            tracing::error!(session = %session.id, %err, "could not link the other issues");
        }
        // The workflow as it is now: a later edit of its file changes
        // nothing for this session.
        self.command(&session.id, |reply| Command::Start {
            runner,
            reservation,
            brief: None,
            workflow: workflow.map(Box::new),
            reply,
        })
        .await
    }

    /// The role a lead is started in: the one named, else the settings' lead
    /// role when it is one of the roles. `Invalid` for a name no role has.
    async fn lead_role(&self, named: Option<String>) -> Result<Option<Role>> {
        let settings = self.settings().await;
        let roles = settings::roles(&settings);
        match filled(named) {
            Some(name) => find_role(&roles, &name).map(Some),
            None => {
                let lead = settings::lead_role(&settings);
                Ok(roles.into_iter().find(|role| role.name == lead))
            }
        }
    }

    /// The runner, model and effort a request names, else the settings'
    /// defaults (a default runner this server does not have is passed over).
    async fn runner_and_model(
        &self,
        request: &mut CreateSessionRequest,
    ) -> Result<(Arc<dyn Runner>, Option<String>, Option<Effort>)> {
        let settings = self.settings().await;
        let named = filled(request.runner.take()).or_else(|| {
            settings
                .default_runner
                .filter(|id| self.inner.registry.resolve(Some(id)).is_some())
        });
        let runner = self.runner(named.as_deref())?;
        // Keyed by the name asked for: in dry run every runner is the mock.
        let key = named.unwrap_or_else(|| runner.id().to_owned());
        let model =
            filled(request.model.take()).or_else(|| settings.default_models.get(&key).cloned());
        if let Some(model) = &model {
            check_model(model)?;
        }
        let effort = request
            .effort
            .take()
            .or_else(|| settings.default_efforts.get(&key).copied());
        Ok((runner, model, effort))
    }

    /// The runner a request names, or the default one for a blank name.
    fn runner(&self, requested: Option<&str>) -> Result<Arc<dyn Runner>> {
        let requested = requested.filter(|id| !id.trim().is_empty());
        self.inner.registry.resolve(requested).ok_or_else(|| {
            Error::Invalid(format!("unknown runner {}", requested.unwrap_or_default()))
        })
    }

    /// For a request that names issues: fetches each, puts their repos first
    /// (the first issue's repo ahead of the others) unless the request lists
    /// them, and gives a blank prompt something to show. Returns the issues
    /// in order and their text for the agent.
    async fn start_from_issues(
        &self,
        from: Vec<FromIssue>,
        request: &mut CreateSessionRequest,
        blank_prompt: bool,
    ) -> Result<(Vec<IssueRef>, Option<String>)> {
        if from.is_empty() {
            return Ok((Vec::new(), None));
        }
        let mut details = Vec::with_capacity(from.len());
        for one in &from {
            // The request names something that is not there: its fault, not the state's.
            let detail = self
                .issue(&one.repo_id, one.number)
                .await
                .map_err(|err| match err {
                    Error::Missing(what) => Error::Invalid(what),
                    other => other,
                })?;
            details.push(detail);
        }
        put_first(
            &mut request.repos,
            from.iter().map(|one| one.repo_id.as_str()),
        );
        if blank_prompt {
            // The transcript needs something to show.
            request.prompt = match details.as_slice() {
                [only] => format!("Work on issue #{}: {}", only.issue.number, only.issue.title),
                many => format!(
                    "Work on issues {}",
                    many.iter()
                        .map(|detail| format!("#{}: {}", detail.issue.number, detail.issue.title))
                        .collect::<Vec<_>>()
                        .join(", ")
                ),
            };
        }
        let context = briefing::issues_context(&details);
        let issues = from
            .into_iter()
            .zip(details)
            .map(|(one, detail)| IssueRef {
                repo_id: one.repo_id,
                number: detail.issue.number,
                title: detail.issue.title,
                url: detail.issue.url,
            })
            .collect();
        Ok((issues, Some(context)))
    }

    /// Records the issues beyond the first, which `Session.issue` holds, as
    /// `started_from` links that nobody can remove (GitHub work spec, section 1).
    async fn link_started_from(&self, session_id: &str, issues: &[IssueRef]) -> Result<()> {
        for issue in issues.iter().skip(1) {
            let link = WorkLink {
                session_id: session_id.to_owned(),
                repo_id: issue.repo_id.clone(),
                kind: WorkKind::Issue,
                number: issue.number,
                url: issue.url.clone(),
                title: issue.title.clone(),
                origin: LinkOrigin::StartedFrom,
                branch: None,
                linked_at: now_ms(),
            };
            let event = EventDraft::new(EventBody::WorkLinked { link });
            self.inner.store.append(session_id, event).await?;
        }
        Ok(())
    }

    /// Sends user text to the session's lead agent. It starts a turn right
    /// away, or after the current one when the agent is busy. On a `failed`
    /// or `cancelled` session the agent is started again and continues its
    /// conversation.
    pub async fn send_message(&self, session_id: &str, text: &str) -> Result<()> {
        self.send_message_with(session_id, text, &[]).await
    }

    /// [`Self::send_message`] with staged uploads (workspace spec, section 1).
    /// The text may be blank when at least one file goes with it.
    pub async fn send_message_with(
        &self,
        session_id: &str,
        text: &str,
        attachment_ids: &[String],
    ) -> Result<()> {
        self.send_follow_up(session_id, text, attachment_ids, None)
            .await
            .map(|_| ())
    }

    pub async fn send_follow_up(
        &self,
        session_id: &str,
        text: &str,
        attachment_ids: &[String],
        idle: Option<calin_proto::IdleChoice>,
    ) -> Result<Option<calin_proto::IdleOffer>> {
        if text.trim().is_empty() && attachment_ids.is_empty() {
            return Err(Error::Invalid("the message must not be blank".to_owned()));
        }
        let status = self.unarchived(session_id).await?.status;
        if !takes_messages(status) {
            return Err(closed(status));
        }
        let attachments = self.staged(attachment_ids).await?;
        let text = text.to_owned();
        self.command(session_id, |reply| Command::Message {
            text,
            attachments,
            idle,
            reply,
        })
        .await
    }

    /// Checks an upload and keeps it until a message names it.
    pub async fn stage_attachment(&self, name: String, bytes: Vec<u8>) -> Result<Attachment> {
        let store = self.inner.attachments.clone();
        blocking(move || store.stage(&name, &bytes, std::time::SystemTime::now())).await
    }

    /// Forgets an upload no message named.
    pub async fn unstage_attachment(&self, id: &str) -> Result<()> {
        let (store, id) = (self.inner.attachments.clone(), id.to_owned());
        blocking(move || store.unstage(&id)).await
    }

    /// The staged uploads `ids` names, within the limits of one message.
    async fn staged(&self, ids: &[String]) -> Result<Vec<Attachment>> {
        if ids.is_empty() {
            return Ok(Vec::new());
        }
        let (store, ids) = (self.inner.attachments.clone(), ids.to_vec());
        blocking(move || store.staged(&ids)).await
    }

    /// Moves checked uploads into the session's folder.
    async fn take_attachments(&self, session_id: &str, attachments: Vec<Attachment>) -> Result<()> {
        if attachments.is_empty() {
            return Ok(());
        }
        let (store, id) = (self.inner.attachments.clone(), session_id.to_owned());
        blocking(move || store.take(&id, &attachments)).await
    }

    /// One attachment of the session, with its bytes.
    pub async fn attachment(&self, session_id: &str, id: &str) -> Result<(Attachment, Vec<u8>)> {
        self.get(session_id).await?;
        let (store, session, id) = (
            self.inner.attachments.clone(),
            session_id.to_owned(),
            id.to_owned(),
        );
        blocking(move || {
            let (attachment, path) = store.find(&session, &id)?;
            Ok((attachment, std::fs::read(path)?))
        })
        .await
    }

    /// The attachments the session still has.
    pub async fn attachments(&self, session_id: &str) -> Result<Vec<Attachment>> {
        self.get(session_id).await?;
        let (store, session) = (self.inner.attachments.clone(), session_id.to_owned());
        blocking(move || Ok(store.list(&session))).await
    }

    /// Deletes one attachment of the session and records it.
    pub async fn delete_attachment(&self, session_id: &str, id: &str) -> Result<()> {
        self.get(session_id).await?;
        let (store, session, owned) = (
            self.inner.attachments.clone(),
            session_id.to_owned(),
            id.to_owned(),
        );
        blocking(move || store.delete(&session, &owned)).await?;
        self.record_deleted(session_id, vec![id.to_owned()]).await
    }

    async fn record_deleted(&self, session_id: &str, attachment_ids: Vec<String>) -> Result<()> {
        let draft = EventDraft::new(EventBody::AttachmentsDeleted { attachment_ids });
        self.command(session_id, |reply| Command::Record { draft, reply })
            .await
    }

    /// Deletes every attachment of the session; records it when there were any.
    async fn delete_all_attachments(&self, session_id: &str) -> Result<()> {
        let (store, session) = (self.inner.attachments.clone(), session_id.to_owned());
        let ids = blocking(move || {
            let ids: Vec<String> = store.list(&session).into_iter().map(|a| a.id).collect();
            for id in &ids {
                store.delete(&session, id)?;
            }
            Ok(ids)
        })
        .await?;
        if ids.is_empty() {
            return Ok(());
        }
        self.record_deleted(session_id, ids).await
    }

    async fn read_worktrees<T: Send + 'static>(
        &self,
        reads: impl IntoIterator<Item = impl Future<Output = Result<T>> + Send + 'static>,
    ) -> Result<Vec<T>> {
        let mut tasks = JoinSet::new();
        for (index, read) in reads.into_iter().enumerate() {
            let slot = self
                .inner
                .worktree_slots
                .clone()
                .acquire_owned()
                .await
                .map_err(std::io::Error::other)?;
            tasks.spawn(async move {
                let _slot = slot;
                (index, read.await)
            });
        }
        let mut found = Vec::with_capacity(tasks.len());
        while let Some(joined) = tasks.join_next().await {
            found.push(joined.map_err(std::io::Error::other)?);
        }
        found.sort_unstable_by_key(|(index, _)| *index);
        found.into_iter().map(|(_, result)| result).collect()
    }

    /// Every worktree Calin created that is still on disk, newest session
    /// first (workspace spec, section 2).
    pub async fn worktrees(&self) -> Result<Vec<WorktreeInfo>> {
        let reads = self.list().await?.into_iter().map(|session| {
            let manager = self.clone();
            async move {
                let detail = manager.get(&session.id).await?;
                let mut found = Vec::new();
                for repo in &detail.repos {
                    if let Some(info) = manager.worktree_info(&detail, repo).await {
                        found.push(info);
                    }
                }
                Ok(found)
            }
        });
        Ok(self
            .read_worktrees(reads)
            .await?
            .into_iter()
            .flatten()
            .collect())
    }

    /// One repo of a session as the clean-up page lists it, when it has a
    /// worktree on disk.
    async fn worktree_info(
        &self,
        detail: &SessionDetail,
        repo: &SessionRepo,
    ) -> Option<WorktreeInfo> {
        let branch = repo
            .branch
            .clone()
            .filter(|_| repo.mode == RepoMode::Write)?;
        let clone = self.clone_path(&repo.repo_id).await?;
        let (path, wanted) = (PathBuf::from(&repo.path), branch.clone());
        let base = repo.base_ref.clone();
        let looked = blocking(move || {
            Ok(calin_git::worktree_summary(
                &clone,
                &path,
                &wanted,
                base.as_deref(),
            )?)
        })
        .await;
        let status = match looked {
            Ok(status) => status?,
            Err(err) => {
                tracing::warn!(session = %detail.session.id, repo = %repo.name, %err, "could not look at a worktree");
                return None;
            }
        };
        Some(WorktreeInfo {
            session_id: detail.session.id.clone(),
            session_title: detail.session.title.clone(),
            session_status: detail.session.status,
            last_activity: detail.session.updated_at,
            session_repo_id: repo.id.clone(),
            repo_id: repo.repo_id.clone(),
            repo_name: repo.name.clone(),
            branch,
            path: repo.path.clone(),
            size_bytes: self.worktree_size(&repo.path),
            uncommitted: status.uncommitted,
            unpushed: status.unpushed,
            upstream: status.upstream,
            pull_requests: self.worktree_pull_requests(detail, repo),
        })
    }

    /// The pull requests of one repo of a session, from the links projection
    /// (github-work spec, section 1): those it opened, with their recorded
    /// state, and those linked by branch or by hand, with the state the work
    /// watcher last read, or open while it read none (workspace spec, section 2).
    fn worktree_pull_requests(
        &self,
        detail: &SessionDetail,
        repo: &SessionRepo,
    ) -> Vec<PullRequest> {
        let seen = self.inner.board.seen_pulls(&repo.repo_id);
        pull_requests_of(detail, repo, Some(&seen))
    }

    /// A worktree's size as last measured; `None` while it is unknown. Never
    /// waits for a walk: one is started in the background when none is fresh.
    fn worktree_size(&self, path: &str) -> Option<u64> {
        let lookup = self
            .inner
            .worktree_sizes
            .lookup(Path::new(path), Instant::now());
        if lookup == Lookup::Measure {
            let (cache, path) = (self.inner.worktree_sizes.clone(), PathBuf::from(path));
            tokio::task::spawn_blocking(move || {
                let bytes = calin_git::size_within(&path, WALK_LIMIT);
                cache.record(path, bytes, Instant::now());
            });
        }
        shown(lookup)
    }

    /// Removes the worktrees asked for, each on its own: one refusal does
    /// not stop the others (workspace spec, section 2).
    pub async fn remove_worktrees(
        &self,
        request: RemoveWorktreesRequest,
    ) -> Result<RemoveWorktreesResult> {
        let mut result = RemoveWorktreesResult {
            removed: Vec::new(),
            refused: Vec::new(),
        };
        for worktree in request.worktrees {
            let outcome = self
                .remove_worktree(&worktree, request.discard_unsaved)
                .await;
            match outcome {
                Ok(()) => result.removed.push(worktree),
                Err(err) => {
                    let reason = cleanup::reason_of(&err, "remove a worktree");
                    result.refused.push(WorktreeRefusal { worktree, reason });
                }
            }
        }
        if request.delete_attachments {
            let mut sessions: Vec<&str> = result
                .removed
                .iter()
                .map(|w| w.session_id.as_str())
                .collect();
            sessions.sort_unstable();
            sessions.dedup();
            for session_id in sessions {
                // The worktrees are gone either way: say what was removed.
                if let Err(err) = self.delete_all_attachments(session_id).await {
                    tracing::error!(session = %session_id, %err, "could not delete the attachments");
                }
            }
        }
        Ok(result)
    }

    async fn remove_worktree(&self, worktree: &WorktreeRef, discard_unsaved: bool) -> Result<()> {
        self.get(&worktree.session_id).await?;
        let session_repo_id = worktree.session_repo_id.clone();
        self.command(&worktree.session_id, |reply| Command::RemoveWorktree {
            session_repo_id,
            discard: if discard_unsaved {
                crate::cleanup::Unsaved::ANY
            } else {
                crate::cleanup::Unsaved::default()
            },
            commits_kept: false,
            reply,
        })
        .await
    }

    /// Puts a deleted worktree back on its branch.
    pub async fn restore_worktree(
        &self,
        session_id: &str,
        session_repo_id: &str,
    ) -> Result<SessionRepo> {
        self.get(session_id).await?;
        let session_repo_id = session_repo_id.to_owned();
        self.command(session_id, |reply| Command::RestoreWorktree {
            session_repo_id,
            reply,
        })
        .await
    }

    /// Runs a repo's setup command again in the session's worktree of it.
    /// Refused while the session's agent works (the session would wait on
    /// it, Stop included) and while another Retry of the session is on its
    /// way (workspace spec, section 2).
    pub async fn rerun_setup(&self, session_id: &str, session_repo_id: &str) -> Result<()> {
        let status = self.get(session_id).await?.session.status;
        if !status.is_settled() {
            return Err(Error::Conflict(
                "the session is at work: retry the setup once its turn ended".to_owned(),
            ));
        }
        let Some(_retry) = Retrying::start(&self.inner.retrying, session_id) else {
            return Err(Error::Conflict(
                "a setup of this session is already running again".to_owned(),
            ));
        };
        let session_repo_id = session_repo_id.to_owned();
        self.command(session_id, |reply| Command::RerunSetup {
            session_repo_id,
            reply,
        })
        .await
    }

    /// The clone a registered repo lives in.
    pub(crate) async fn clone_path(&self, repo_id: &str) -> Option<PathBuf> {
        self.inner
            .repos
            .get(repo_id)
            .await
            .map(|repo| PathBuf::from(repo.path))
    }

    /// Asks the agent to end its current turn. The session returns to
    /// `review` when the agent has done so.
    pub async fn interrupt(&self, session_id: &str) -> Result<()> {
        let status = self.get(session_id).await?.session.status;
        // A turn may be waiting for a slot; the driver knows whether one is.
        if !has_turn(status) && status != SessionStatus::Queued {
            return Err(no_turn(status));
        }
        self.command(session_id, |reply| Command::Interrupt { reply })
            .await
    }

    /// Takes back the user's message `input_id` while it still waits in
    /// Calin, and stages its files again for the message box (the
    /// "Messages" semantics in `calin-proto/src/api.rs`).
    pub async fn withdraw_message(
        &self,
        session_id: &str,
        input_id: &str,
    ) -> Result<WithdrawnMessage> {
        self.get(session_id).await?;
        let input_id = input_id.to_owned();
        let mut withdrawn = self
            .command(session_id, |reply| Command::Withdraw { input_id, reply })
            .await?;
        let sent = std::mem::take(&mut withdrawn.attachments);
        let (store, id) = (self.inner.attachments.clone(), session_id.to_owned());
        withdrawn.attachments = blocking(move || Ok(store.give_back(&id, &sent))).await?;
        Ok(withdrawn)
    }

    /// [`Self::resume`], or with a runner named, goes on with a lead on that
    /// runner (and model): from the turn held for a limit, or after the
    /// session failed or was stopped. A new runner gets a new lead in the
    /// same worktrees, handed a summary; the same runner keeps its
    /// conversation. `Conflict` in any other state and for a runner this
    /// server does not have, `Invalid` for a model that cannot be one.
    pub async fn resume_on(&self, session_id: &str, request: ResumeRequest) -> Result<()> {
        let Some(runner) = filled(request.runner) else {
            return self.resume(session_id).await;
        };
        let model = filled(request.model);
        if let Some(model) = &model {
            check_model(model)?;
        }
        let session = self.unarchived(session_id).await?;
        if !matches!(
            session.status,
            SessionStatus::Waiting | SessionStatus::Failed | SessionStatus::Cancelled
        ) {
            return Err(Error::Conflict(format!(
                "the session is {}: only a waiting, failed or stopped session resumes",
                status_name(session.status)
            )));
        }
        if session.status == SessionStatus::Failed
            && let Some(workflow) = session.workflow
            && self.inner.store.workflow_run(session_id).await?.is_none()
        {
            return Err(Error::Conflict(format!(
                "The workflow {workflow} never started. Start a new task with that workflow to run its steps."
            )));
        }
        self.disarm_auto_resume(session_id);
        self.command(session_id, |reply| Command::ResumeOn {
            runner,
            model,
            reply,
        })
        .await
    }

    /// Runs the turn the session holds because its lead's allowance ran out
    /// (integrations spec, section 1). 409 unless it waits on that.
    pub async fn resume(&self, session_id: &str) -> Result<()> {
        // The user got there first: nothing is left for the timer to do.
        self.disarm_auto_resume(session_id);
        self.resume_with(session_id, false).await
    }

    /// [`Self::resume`], also for the timer of automatic resume.
    async fn resume_with(&self, session_id: &str, automatic: bool) -> Result<()> {
        let status = self.unarchived(session_id).await?.status;
        if status != SessionStatus::Waiting {
            return Err(Error::Conflict(format!(
                "the session is {}: only a waiting session resumes",
                status_name(status)
            )));
        }
        self.command(session_id, |reply| Command::Resume { automatic, reply })
            .await
    }

    /// Archives the session, or unarchives it (workspace spec, section 5):
    /// a `session_archived` event. Archiving one whose agent may still act
    /// is a `Conflict`; asking for what already is changes nothing.
    pub async fn set_archived(&self, session_id: &str, archived: bool) -> Result<()> {
        self.command_existing(session_id, |reply| Command::SetArchived { archived, reply })
            .await
    }

    async fn archive_change_needed(&self, session_id: &str, archived: bool) -> Result<bool> {
        let session = self.get(session_id).await?.session;
        if session.archived == archived {
            return Ok(false);
        }
        if archived && !session.status.is_settled() {
            return Err(Error::Conflict(format!(
                "the session is {}: stop it or let it finish before archiving it",
                status_name(session.status)
            )));
        }
        // A child still at work would report into the archived session and
        // wake it out of sight: the whole tree must be over.
        if archived
            && let Some(busy) = self
                .descendants(session_id)
                .await?
                .into_iter()
                .find(|child| !child.status.is_settled())
        {
            return Err(Error::Conflict(format!(
                "its child session \"{}\" is {}: let it finish before archiving",
                busy.title,
                status_name(busy.status)
            )));
        }
        Ok(true)
    }

    async fn unarchived(&self, session_id: &str) -> Result<Session> {
        let session = self.get(session_id).await?.session;
        if session.archived {
            return Err(Error::Conflict(
                "the session is archived: unarchive it first".to_owned(),
            ));
        }
        Ok(session)
    }

    /// Sets the model for the lead's next turn. None restores the runner's default.
    pub async fn set_model(&self, session_id: &str, model: Option<String>) -> Result<()> {
        if let Some(model) = &model {
            check_model(model)?;
        }
        self.unarchived(session_id).await?;
        self.command(session_id, |reply| Command::SetModel { model, reply })
            .await
    }

    /// Sets the effort for the lead's next turn. None restores the runner's default.
    pub async fn set_effort(&self, session_id: &str, effort: Option<Effort>) -> Result<()> {
        self.unarchived(session_id).await?;
        self.command(session_id, |reply| Command::SetEffort { effort, reply })
            .await
    }

    /// `PUT /sessions/{id}/advisor`: lets the lead of a root session use its
    /// advisor, or not, from its next start; a running agent is not
    /// restarted. An `advisor_changed` event unless unchanged. `Conflict`
    /// for a child session, which never has one.
    pub async fn set_advisor(&self, session_id: &str, enabled: bool) -> Result<()> {
        if self
            .get(session_id)
            .await?
            .session
            .parent_session_id
            .is_some()
        {
            return Err(Error::Conflict(
                "a child session never has an advisor: it is the task's option".to_owned(),
            ));
        }
        self.command(session_id, |reply| Command::SetAdvisor { enabled, reply })
            .await
    }

    /// Renames the session: a `session_renamed` event. `Invalid` unless the
    /// title is one line, not blank, at most 200 characters.
    pub async fn rename(&self, session_id: &str, title: &str) -> Result<()> {
        let title = title.trim();
        if title.is_empty() || title.contains(['\n', '\r']) || title.chars().count() > 200 {
            return Err(Error::Invalid(
                "the title must be one line of at most 200 characters".to_owned(),
            ));
        }
        let session = self.get(session_id).await?.session;
        if session.title == title {
            return Ok(());
        }
        let event = EventBody::SessionRenamed {
            title: title.to_owned(),
        };
        self.inner
            .store
            .append(session_id, EventDraft::new(event))
            .await?;
        Ok(())
    }

    /// Pins the session to the top of the task list, or unpins it: a
    /// `session_pinned` event. Any state, archived included; asking for
    /// what already is changes nothing.
    pub async fn set_pinned(&self, session_id: &str, pinned: bool) -> Result<()> {
        if self.get(session_id).await?.session.pinned == pinned {
            return Ok(());
        }
        let event = EventDraft::new(EventBody::SessionPinned { pinned });
        self.inner.store.append(session_id, event).await?;
        Ok(())
    }

    /// Ends the session's agent and cancels the session, after doing the
    /// same to every session dispatched from it that is still at work.
    pub async fn stop(&self, session_id: &str) -> Result<()> {
        let status = self.get(session_id).await?.session.status;
        if is_closed(status) {
            return Err(closed(status));
        }
        // Deepest first, so that no child is left running under a parent
        // that is gone.
        self.stop_descendants(session_id).await?;
        self.stop_one(session_id, StopBy::User).await
    }

    async fn stop_descendants(&self, session_id: &str) -> Result<()> {
        for descendant in self.descendants(session_id).await?.into_iter().rev() {
            if descendant.status.is_settled() {
                continue;
            }
            match self.stop_one(&descendant.id, StopBy::Ancestor).await {
                // It ended on its own meanwhile.
                Ok(()) | Err(Error::Conflict(_)) => {}
                Err(err) => return Err(err),
            }
        }
        Ok(())
    }

    async fn stop_one(&self, session_id: &str, by: StopBy) -> Result<()> {
        self.command(session_id, |reply| Command::Stop { by, reply })
            .await
    }

    /// Cancels, at once, a child session the agent dispatched
    /// (`cancel_child`): the child stops and reports that it was stopped,
    /// as when the user stops it, then every session below it still at
    /// work stops without a report. The child goes first, so that one that
    /// came to rest meanwhile is refused with everything below it intact.
    ///
    /// `Missing` for an id that is no session of the agent's team;
    /// `Conflict` for the agent's own session, for any session the agent
    /// did not dispatch itself, and for a child that already came to rest
    /// or is over.
    pub async fn agent_cancel_child(&self, agent: &AgentRef, child_id: &str) -> Result<()> {
        let child_id = child_id.trim();
        let sessions = self.inner.store.sessions().await?;
        let child = own_child(&sessions, agent, child_id)?;
        let dispatched_by = self.inner.store.setup(&child.id).await?.dispatch;
        if dispatched_by.is_none_or(|dispatch| dispatch.agent_id != agent.agent_id) {
            return Err(Error::Conflict(format!(
                "{} (\"{}\") was dispatched by another agent of your session: only the agent \
                 that dispatched a session may cancel it",
                child.id, child.title
            )));
        }
        self.stop_one(child_id, StopBy::Parent).await?;
        self.stop_descendants(child_id).await
    }

    /// Every session dispatched from this one, directly or not: a parent
    /// before its children.
    async fn descendants(&self, session_id: &str) -> Result<Vec<Session>> {
        let mut sessions = self.inner.store.sessions().await?;
        // Oldest first, which is the order they were dispatched in.
        sessions.reverse();
        let mut found: Vec<Session> = Vec::new();
        let mut parents = vec![session_id.to_owned()];
        while let Some(parent) = parents.pop() {
            for session in &sessions {
                if session.parent_session_id.as_deref() == Some(parent.as_str()) {
                    parents.push(session.id.clone());
                    found.push(session.clone());
                }
            }
        }
        Ok(found)
    }

    /// Starts a child session for the agent: a new session with the
    /// parent's runner and permission mode, whose prompt is `brief` and
    /// whose branch in each given repo starts at the parent's current commit
    /// there (the "Child sessions" semantics in `calin-proto/src/api.rs`).
    /// `repos` names a subset of the parent's `write` repos; all of them
    /// when `None`.
    ///
    /// `Invalid` for a blank title or brief and for a repo that is not
    /// attached `write`; `Missing` for a repo the parent does not have;
    /// `Conflict` when the agent's session is a child whose role is not the
    /// planner, when it is three levels below the root, when four children
    /// of it are still running, and when it is over.
    pub async fn agent_dispatch(
        &self,
        agent: &AgentRef,
        title: &str,
        brief: &str,
        repos: Option<Vec<String>>,
    ) -> Result<Dispatched> {
        self.agent_dispatch_on(agent, title, brief, repos, ChildSpec::default())
            .await
    }

    /// [`Self::agent_dispatch`] on the runner, model and effort named,
    /// where the session's would otherwise run.
    pub async fn agent_dispatch_on(
        &self,
        agent: &AgentRef,
        title: &str,
        brief: &str,
        repos: Option<Vec<String>>,
        spec: ChildSpec,
    ) -> Result<Dispatched> {
        let ChildSpec {
            mut runner,
            mut model,
            mut effort,
            role,
        } = spec;
        let role = match filled(role) {
            Some(name) => Some(find_role(&settings::roles(&self.settings().await), &name)?),
            None => None,
        };
        if let Some(role) = &role {
            apply_role(role, &mut runner, &mut model, &mut effort);
        }
        let (title, brief) = (title.trim().to_owned(), brief.trim().to_owned());
        if title.is_empty() || title.contains(['\n', '\r']) {
            return Err(Error::Invalid(
                "the title must be one line that is not blank".to_owned(),
            ));
        }
        if brief.is_empty() {
            return Err(Error::Invalid("the brief must not be blank".to_owned()));
        }
        let model = filled(model);
        if let Some(model) = &model {
            check_model(model)?;
        }
        let agent_id = agent.agent_id.clone();
        self.command(&agent.session_id, |reply| Command::Dispatch {
            agent_id,
            title,
            brief,
            repos,
            with: driver::ChildWith {
                runner: filled(runner),
                model,
                effort,
                agent: role.as_ref().and_then(|role| role.agent.clone()),
                role: role.as_ref().map(|role| role.name.clone()),
                instructions: role.and_then(|role| filled(Some(role.instructions))),
                cause: None,
            },
            reply,
        })
        .await
    }

    /// Sends a note, or with `question` a question, for the agent: to
    /// `parent` (the agent that dispatched its session), to `user` (a note
    /// only: questions to the user go through `ask_user`), or to another
    /// session of its team by id. `Invalid` for a blank text, `Missing` for
    /// a recipient that is not in the agent's team.
    pub async fn agent_send_message(
        &self,
        agent: &AgentRef,
        to: &str,
        text: &str,
        question: bool,
    ) -> Result<NoteOutcome> {
        if text.trim().is_empty() {
            return Err(Error::Invalid("the message must not be blank".to_owned()));
        }
        let to = match to.trim() {
            "" => {
                return Err(Error::Invalid(
                    "the recipient must be `parent`, `user` or the id of a session of your team"
                        .to_owned(),
                ));
            }
            "user" if question => {
                return Err(Error::Invalid(
                    "a question to the user goes through ask_user, which waits for the answer"
                        .to_owned(),
                ));
            }
            "user" => NoteTarget::User,
            "parent" => NoteTarget::Parent,
            id => NoteTarget::Session(id.to_owned()),
        };
        let kind = match question {
            true => MessageKind::Question,
            false => MessageKind::Note,
        };
        let (agent_id, text) = (agent.agent_id.clone(), text.trim().to_owned());
        self.command(&agent.session_id, |reply| Command::Note {
            agent_id,
            to,
            kind,
            text,
            reply,
        })
        .await
    }

    async fn root_session(&self, agent: &AgentRef, action: &str) -> Result<SessionDetail> {
        let detail = self.get(&agent.session_id).await?;
        if detail.session.parent_session_id.is_some() {
            return Err(Error::Conflict(format!(
                "only the lead of the team {action}: this is a child session"
            )));
        }
        Ok(detail)
    }

    /// Records the task's steps as the agent declares them (`set_steps`):
    /// the full list, in order. Only the lead of a root session declares
    /// them (`Conflict` for a child). `Invalid` for more than 50 steps, a
    /// title that is blank, not one line or longer than 200 characters, a
    /// title twice, or a detail longer than 2000.
    pub async fn agent_set_steps(&self, agent: &AgentRef, steps: Vec<Step>) -> Result<()> {
        self.root_session(agent, "declares the steps").await?;
        let steps = checked_steps(steps)?;
        if !steps.is_empty() && steps.iter().all(|step| step.state == StepState::Done) {
            self.nothing_at_work_below(&agent.session_id).await?;
        }
        let draft = EventDraft::new(EventBody::StepsSet { steps }).agent(agent.agent_id.clone());
        self.command(&agent.session_id, |reply| Command::Record { draft, reply })
            .await
    }

    pub async fn set_todo(&self, session_id: &str, todo: SetTodoRequest) -> Result<()> {
        self.command_existing(session_id, |reply| Command::SetTodo { todo, reply })
            .await
    }

    async fn nothing_at_work_below(&self, session_id: &str) -> Result<()> {
        let below = self.descendants(session_id).await?;
        let by_id: HashMap<_, _> = below
            .iter()
            .map(|session| (session.id.as_str(), session))
            .collect();
        let at_work: Vec<String> = below
            .iter()
            .filter(|session| !session.status.is_settled())
            .map(|session| {
                let line = at_work_line(session);
                let parent = session.parent_session_id.as_deref();
                match parent.and_then(|id| by_id.get(id)) {
                    Some(parent) => format!(
                        "{line}, dispatched by \"{}\" ({}). Ask that session with send_message to cancel this child",
                        parent.title, parent.id
                    ),
                    None => line,
                }
            })
            .collect();
        if at_work.is_empty() {
            return Ok(());
        }
        Err(Error::Conflict(format!(
            "the steps cannot all be done while sessions of your team are still at work: {}. \
             Wait for their reports, or use cancel_child on an active direct child, then \
             mark the steps done",
            at_work.join("; ")
        )))
    }

    /// Names the task as its lead summarizes the request (`name_task`): a
    /// `session_renamed` event by the agent. Only while the title is still
    /// the first line of the prompt: a title the user gave or changed, an
    /// issue's title and an earlier name all stand, and the answer is then
    /// `false`. `Conflict` for a child session, `Invalid` for a title that is
    /// blank, not one line or longer than 60 characters.
    pub async fn agent_name_task(&self, agent: &AgentRef, title: &str) -> Result<bool> {
        let title = title.trim();
        if title.is_empty()
            || title.contains(['\n', '\r'])
            || title.chars().count() > TASK_NAME_CHARS
        {
            return Err(Error::Invalid(format!(
                "the title must be one line of at most {TASK_NAME_CHARS} characters"
            )));
        }
        let session = self.root_session(agent, "names the task").await?.session;
        if session.title != default_title(&session.prompt) {
            return Ok(false);
        }
        let event = EventBody::SessionRenamed {
            title: title.to_owned(),
        };
        let event = EventDraft::new(event).agent(agent.agent_id.clone());
        self.inner.store.append(&agent.session_id, event).await?;
        Ok(true)
    }

    /// Keeps `summary` as what the agent's child session reports when it
    /// next reaches `review` or `failed`. `Conflict` when the session was
    /// not dispatched by another, `Invalid` for a blank summary.
    pub async fn agent_report(&self, agent: &AgentRef, summary: &str) -> Result<()> {
        if summary.trim().is_empty() {
            return Err(Error::Invalid("the summary must not be blank".to_owned()));
        }
        let summary = summary.trim().to_owned();
        self.command(&agent.session_id, |reply| Command::Report {
            summary,
            reply,
        })
        .await
    }

    /// Puts a question of the agent's to the user and returns its id. The
    /// session waits; the answer is the agent's next input. `Conflict` while
    /// another question of the session is open, `Invalid` for a blank one.
    pub async fn agent_ask_user(
        &self,
        agent: &AgentRef,
        question: &str,
        options: Vec<String>,
    ) -> Result<String> {
        if question.trim().is_empty() {
            return Err(Error::Invalid("the question must not be blank".to_owned()));
        }
        let (agent_id, question) = (agent.agent_id.clone(), question.trim().to_owned());
        let options = options
            .into_iter()
            .map(|option| option.trim().to_owned())
            .filter(|option| !option.is_empty())
            .collect();
        self.command(&agent.session_id, |reply| Command::Ask {
            agent_id,
            question,
            options,
            reply,
        })
        .await
    }

    /// Answers a question an agent put to the user. `Invalid` for a blank
    /// answer, `Missing` when the session never asked such a question,
    /// `Conflict` when it was already answered.
    pub async fn answer_question(
        &self,
        session_id: &str,
        question_id: &str,
        answer: &str,
    ) -> Result<()> {
        self.answer(session_id, question_id, answer, None).await
    }

    /// [`Self::answer_question`] with the note that goes with the decision
    /// at a workflow gate. A gate only takes `approve` or `reject`
    /// (`Invalid` otherwise); the comment of any other question is dropped.
    pub async fn answer(
        &self,
        session_id: &str,
        question_id: &str,
        answer: &str,
        comment: Option<String>,
    ) -> Result<()> {
        self.get(session_id).await?;
        if answer.trim().is_empty() {
            return Err(Error::Invalid("the answer must not be blank".to_owned()));
        }
        let (question_id, answer) = (question_id.to_owned(), answer.trim().to_owned());
        self.command(session_id, |reply| Command::Answer {
            question_id,
            answer,
            comment,
            reply,
        })
        .await
    }

    /// The graph of the whole tree the session belongs to, as it was at
    /// `at` (Unix milliseconds) or as it is now.
    pub async fn graph(&self, session_id: &str, at: Option<i64>) -> Result<Graph> {
        self.inner.store.graph(session_id, at).await
    }

    /// Every agent of the team the session belongs to: each session of its
    /// tree with its lead, the root first.
    pub async fn team(&self, session_id: &str) -> Result<Vec<TeamMember>> {
        self.inner.store.team(session_id).await
    }

    /// `GET /runners`: what each runner's CLI says about itself, the
    /// settings' default runner first and its default models marked, with
    /// the output prices the catalog knows.
    pub async fn runners(&self) -> Vec<RunnerInfo> {
        let mut runners = self.inner.runners(&self.settings().await).await;
        let prices = self.inner.store.output_prices().await;
        let prices = prices.unwrap_or_else(|error| {
            tracing::warn!(%error, "could not read the model prices");
            HashMap::new()
        });
        for runner in &mut runners {
            for model in &mut runner.models {
                let key = (runner.id.clone(), model.id.clone());
                model.output_price = prices.get(&key).copied();
            }
        }
        runners
    }

    /// The roles a new install starts with, for the settings' "Restore".
    pub fn default_roles(&self) -> Vec<Role> {
        settings::roles(&Settings::default())
    }

    /// The whole system prompt an agent started in `role` is given, as the
    /// lead of a task or as a child, before any repo is attached: what the
    /// settings show as "What this role is told". `Missing` for a role the
    /// settings do not have.
    pub async fn role_prompt(&self, role: &str, as_child: bool) -> Result<String> {
        let settings = self.settings().await;
        let found = settings::roles(&settings)
            .into_iter()
            .find(|one| one.name == role)
            .ok_or_else(|| Error::Missing(format!("no role is named {role}")))?;
        let runner = found
            .runner
            .clone()
            .or_else(|| settings.default_runner.clone())
            .or_else(|| self.inner.registry.ids().into_iter().next())
            .unwrap_or_default();
        let child = as_child.then_some(briefing::ChildOf {
            parent_title: "the task's lead",
            can_dispatch: found.can_dispatch == Some(true),
        });
        let prompt = Prompt {
            repos: &[],
            cwd: Path::new("<the session's worktree>"),
            artifacts: Path::new("<the session's artifacts folder>"),
            tools: true,
            child,
            role: Some((&found.name, &found.instructions)),
            own: (&runner, found.model.as_deref(), found.effort),
        };
        Ok(self.inner.system_prompt(prompt).await)
    }

    /// What an agent chooses from before it dispatches (`team_options`):
    /// its team's roles, runners, models and current limits, then what each
    /// session of the team spent and where it stands.
    pub async fn agent_team_options(&self, agent: &AgentRef) -> Result<String> {
        let session = self.get(&agent.session_id).await?.session;
        let own = (
            session.runner.as_str(),
            session.model.as_deref(),
            session.effort,
        );
        let mut text = self.inner.team_roster(own).await.trim_start().to_owned();
        text.push_str("\nSpent so far:\n");
        let team = self
            .inner
            .store
            .team_with_cost(&agent.session_id, TeamCost::Reported)
            .await?;
        for member in team {
            text.push_str(&briefing::member_line(&member));
        }
        Ok(text)
    }

    pub fn is_root_planner(&self, agent: &AgentRef) -> bool {
        self.inner
            .drivers()
            .get(&agent.session_id)
            .and_then(|d| d.planner_id.as_ref())
            == Some(&agent.agent_id)
    }

    pub fn take_compaction_suggestions(&self, agent: &AgentRef) -> Vec<String> {
        let mut drivers = self.inner.drivers();
        let Some(driver) = drivers
            .get_mut(&agent.session_id)
            .filter(|driver| driver.planner_id.as_ref() == Some(&agent.agent_id))
        else {
            return vec![];
        };
        driver
            .compaction_suggestions
            .iter_mut()
            .filter_map(|(target, suggestion)| suggestion.take_note(target))
            .collect()
    }

    pub async fn agent_decide_compaction(
        &self,
        agent: &AgentRef,
        target: &str,
        decision: CompactionDecision,
    ) -> Result<()> {
        if !self.is_root_planner(agent) {
            return Err(Error::Conflict(
                "Only the root planner can decide on compaction.".into(),
            ));
        }
        if self.get(target).await?.session.root_session_id != agent.session_id {
            return Err(Error::Conflict("That session is outside your team.".into()));
        }
        let (reply, answer) = oneshot::channel();
        self.inner
            .drivers()
            .get(target)
            .ok_or_else(no_longer_active)?
            .commands
            .send(Command::DecideCompaction {
                planner_id: agent.agent_id.clone(),
                decision,
                reply,
            })
            .map_err(|_| no_longer_active())?;
        answer.await.unwrap_or_else(|_| Err(no_longer_active()))
    }

    /// The timeline of the whole tree the session belongs to.
    pub async fn timeline(&self, session_id: &str) -> Result<Timeline> {
        self.inner.store.timeline(session_id).await
    }

    /// Answers a permission request. `Missing` when the session never had
    /// such a request, `Conflict` when it was already answered.
    pub async fn resolve_permission(
        &self,
        session_id: &str,
        request_id: &str,
        decision: PermissionDecision,
        message: Option<String>,
    ) -> Result<()> {
        self.get(session_id).await?;
        let request_id = request_id.to_owned();
        self.command(session_id, |reply| Command::Permission {
            request_id,
            decision,
            message,
            reply,
        })
        .await
    }

    /// What agents spent in `[from, to)` (Unix milliseconds; the last 30
    /// days by default, at most 366, or since the first record for
    /// `from=0`), narrowed by `filter`, in total and broken down `by` day
    /// (or week or month, for a long range) in the server's time zone, root
    /// session, primary repo, runner, model or role (integrations spec,
    /// section 1). `Invalid` for a range that ends before it starts.
    pub async fn usage(
        &self,
        from: Option<i64>,
        to: Option<i64>,
        by: UsageBy,
        filter: UsageFilter,
    ) -> Result<Usage> {
        let query = self.usage_query(from, to, by, filter)?;
        self.inner.store.usage(query).await
    }

    /// What one root session spent in the same range and filters, by role
    /// and agent. `NotFound` for a session that is not a root.
    pub async fn session_usage(
        &self,
        session_id: &str,
        from: Option<i64>,
        to: Option<i64>,
        filter: UsageFilter,
    ) -> Result<UsageSession> {
        let query = self.usage_query(from, to, UsageBy::Day, filter)?;
        self.inner
            .store
            .session_usage(query, session_id.to_owned())
            .await
    }

    fn usage_query(
        &self,
        from: Option<i64>,
        to: Option<i64>,
        by: UsageBy,
        filter: UsageFilter,
    ) -> Result<UsageQuery> {
        let now = self.inner.config.clock.now_ms();
        let (from, to) = resolve_range(from, to, now)?;
        let zone = self.inner.config.time_zone.clone();
        Ok(UsageQuery {
            from,
            to,
            by,
            zone,
            filter,
        })
    }

    /// The newest plan limits of each runner: what an agent reported, or what
    /// the runner's CLI said when asked. Answers at once with what is known; a
    /// report older than five minutes starts a question in the background.
    pub fn limits(&self) -> Vec<RunnerLimits> {
        self.ask_limits();
        self.inner.limits.newest()
    }

    /// Like [`Self::limits`] but asks every runner that can report its limits
    /// now, whatever the age of its report, and waits for the answers (each
    /// question has its own time limit). A question already running is waited
    /// for, not doubled; a runner forced less than ten seconds ago is not
    /// asked again. What the CLIs could not answer stays as it was.
    pub async fn limits_fresh(&self) -> Vec<RunnerLimits> {
        let Ok(runtime) = tokio::runtime::Handle::try_current() else {
            return self.inner.limits.newest();
        };
        let inner = &self.inner;
        let (mut started, mut running) = (Vec::new(), Vec::new());
        for runner in inner.registry.limit_runners() {
            let Some(question) = runner.limits_now() else {
                continue;
            };
            let id = runner.id().to_owned();
            let asked_at = inner.config.clock.now_ms();
            match inner.limits.begin_forced_question(&id, asked_at) {
                Forced::Started => {
                    started.push(self.spawn_question(&runtime, id, question, asked_at));
                }
                Forced::Running => running.push(id),
                Forced::TooSoon => {}
            }
        }
        for question in started {
            // A panicked question has nothing to add.
            let _ = question.await;
        }
        // A question another request started ends within its own time limit.
        let _ = tokio::time::timeout(WAIT_FOR_RUNNING, async {
            while running.iter().any(|id| inner.limits.is_asking(id)) {
                tokio::time::sleep(Duration::from_millis(20)).await;
            }
        })
        .await;
        inner.limits.newest()
    }

    /// Asks each runner that can report its limits with no agent (integrations
    /// spec, section 1) for them, in the background: only those with nothing
    /// newer than five minutes, one question at a time per runner. No session
    /// is involved, so nothing is logged; a failure is a debug line.
    fn ask_limits(&self) {
        let Ok(runtime) = tokio::runtime::Handle::try_current() else {
            return;
        };
        let inner = &self.inner;
        for runner in inner.registry.limit_runners() {
            let Some(question) = runner.limits_now() else {
                continue;
            };
            let id = runner.id().to_owned();
            let asked_at = inner.config.clock.now_ms();
            if inner.limits.begin_question(&id, asked_at) {
                self.spawn_question(&runtime, id, question, asked_at);
            }
        }
    }

    /// Puts a question the board allowed, and ends it when it is answered or failed.
    fn spawn_question(
        &self,
        runtime: &tokio::runtime::Handle,
        runner: String,
        question: calin_agents::LimitsFuture,
        asked_at: i64,
    ) -> tokio::task::JoinHandle<()> {
        let inner = Arc::downgrade(&self.inner);
        runtime.spawn(async move {
            let found = question.await;
            let Some(inner) = inner.upgrade() else {
                return;
            };
            let now = inner.config.clock.now_ms();
            match found {
                Ok(windows) => {
                    inner.limits.answer(&runner, windows, asked_at, now);
                }
                Err(why) => tracing::debug!(%runner, %why, "no plan limits from the CLI"),
            }
            inner.limits.end_question(&runner, now);
        })
    }

    /// Why pull requests cannot be opened from this server (`gh` is missing
    /// or not signed in), or `None` when they can. Always `None` in dry run.
    /// Asks `gh` at most once a minute.
    pub async fn github_problem(&self) -> Option<String> {
        self.inner.github_problem(false).await
    }

    /// How long what GitHub said of a repo outside shipping is good for, and
    /// how often the watcher reads it again. `None` when that is off: in dry
    /// run, and when the settings say 0 minutes.
    pub(crate) async fn refresh_interval(&self) -> Option<Duration> {
        if self.inner.registry.dry_run() {
            return None;
        }
        let minutes = self.inner.settings.get().await.github_refresh_minutes?;
        (minutes > 0).then(|| Duration::from_secs(u64::from(minutes) * 60))
    }

    /// Delivers a session that is in `review` or `shipping`: commits what is
    /// uncommitted in each `write` repo that differs from its base, pushes
    /// the session's branch and opens a pull request per repo, or updates
    /// the ones there are. Returns as soon as that is under way; every step
    /// shows as an event (the semantics in `calin-proto/src/api.rs`).
    ///
    /// `Conflict` in any other status, while another ship of the session is
    /// running, and with the reason when GitHub cannot be used. `Invalid`
    /// for a title of more than one line.
    pub async fn ship(&self, session_id: &str, request: ShipRequest) -> Result<()> {
        let status = self.get(session_id).await?.session.status;
        let title = filled(request.title);
        // It becomes the subject of a commit and the title of a pull request.
        if title
            .as_ref()
            .is_some_and(|title| title.contains(['\n', '\r']))
        {
            return Err(Error::Invalid("the title must be a single line".to_owned()));
        }
        if !ships(status) {
            return Err(no_shipping(status));
        }
        if let Some(problem) = self.inner.github_problem(true).await {
            return Err(Error::Conflict(format!(
                "pull requests cannot be opened: {problem}"
            )));
        }
        let (body, draft) = (request.body, request.draft.unwrap_or(true));
        self.command(session_id, |reply| Command::Ship {
            title,
            body,
            draft,
            reply,
        })
        .await
    }

    /// Looks at the pull requests of a `shipping` session now instead of at
    /// the next tick, in the background. `Conflict` in any other status.
    pub async fn refresh_pull_requests(&self, session_id: &str) -> Result<()> {
        let status = self.get(session_id).await?.session.status;
        if status != SessionStatus::Shipping {
            return Err(Error::Conflict(format!(
                "pull requests are only watched while the session is shipping; it is {}",
                status_name(status)
            )));
        }
        let (manager, session_id) = (self.clone(), session_id.to_owned());
        tokio::spawn(async move { manager.look_at_pull_requests(&session_id).await });
        Ok(())
    }

    /// Looks at the session's pull requests on GitHub, records the ones
    /// that changed, and ends the session as `done` once all of them are
    /// merged or closed. Returns when that is on record. A session that is
    /// not `shipping` is left alone, as is every session in dry run.
    pub(crate) async fn poll_pull_requests(&self, session_id: &str) -> Result<()> {
        self.command(session_id, |reply| Command::Poll { reply })
            .await
    }

    /// [`Self::poll_pull_requests`] for callers with nobody to tell: a look
    /// that fails is tried again at the next tick.
    async fn look_at_pull_requests(&self, session_id: &str) {
        if let Err(err) = self.poll_pull_requests(session_id).await {
            tracing::warn!(session = %session_id, %err, "could not look at the session's pull requests");
        }
    }

    /// Ends every agent without recording anything, for a clean exit. The
    /// sessions that were running are failed by the recovery of the next start.
    pub async fn shutdown(&self) {
        let watcher = {
            let slot = self.inner.watcher.lock();
            slot.unwrap_or_else(PoisonError::into_inner).take()
        };
        if let Some(watcher) = watcher {
            watcher.abort();
        }
        self.inner.scheduler.stop();
        let drivers: Vec<DriverHandle> = self.inner.drivers().drain().map(|(_, d)| d).collect();
        for driver in drivers {
            // A driver ends, and drops its agent, when its command queue closes.
            drop(driver.commands);
            let _ = driver.task.await;
        }
    }

    /// Every session, newest first.
    pub async fn list(&self) -> Result<Vec<Session>> {
        self.inner.store.sessions().await
    }

    /// A session, its agents, its repo set and its pull requests.
    pub async fn get(&self, session_id: &str) -> Result<SessionDetail> {
        self.inner.store.session(session_id).await
    }

    /// Runs `save`, the user's write of a file of `repo` and its record,
    /// apart from the end of the agent's turn, then brings the snapshot of
    /// that file up to date: the agent is never credited with the user's
    /// save. `path` names the file once it is saved.
    pub(crate) async fn user_save<T>(
        &self,
        session_id: &str,
        repo: &SessionRepo,
        save: impl Future<Output = Result<T>>,
        path: impl FnOnce(&T) -> &str,
    ) -> Result<T> {
        let Some(mut tracker) = unreported::current(&self.inner.trackers, session_id).await else {
            return save.await;
        };
        let saved = save.await?;
        if let Err(err) = tracker.saved(repo, path(&saved)).await {
            tracing::warn!(session = %session_id, repo = %repo.name, %err, "could not take the user's save into the snapshot");
        }
        Ok(saved)
    }

    async fn command_existing(
        &self,
        session_id: &str,
        make: impl FnOnce(Reply) -> Command,
    ) -> Result<()> {
        if !self.inner.drivers().contains_key(session_id) {
            self.get(session_id).await?;
        }
        self.command(session_id, make).await
    }

    /// Hands a command to the session's driver, starting one if the session
    /// has none (after a restart, or once its agent exited).
    async fn command<T>(
        &self,
        session_id: &str,
        make: impl FnOnce(Reply<T>) -> Command,
    ) -> Result<T> {
        let (reply, answer) = oneshot::channel();
        self.post(session_id, make(reply));
        // A driver that ended before answering could not go on.
        answer.await.unwrap_or_else(|_| Err(no_longer_active()))
    }

    /// Queues a command on the session's driver without waiting for what
    /// comes of it. Commands posted to one session are handled in the order
    /// they were posted.
    fn post(&self, session_id: &str, command: Command) {
        let mut drivers = self.inner.drivers();
        let driver = drivers
            .entry(session_id.to_owned())
            .or_insert_with(|| self.spawn_driver(session_id));
        if let Err(returned) = driver.commands.send(command) {
            // The driver died without retiring, which takes a panic. Replace it.
            let driver = self.spawn_driver(session_id);
            let _ = driver.commands.send(returned.0);
            drivers.insert(session_id.to_owned(), driver);
        }
    }

    fn spawn_driver(&self, session_id: &str) -> DriverHandle {
        let (sender, commands) = mpsc::unbounded_channel();
        let driver = Driver::new(Arc::clone(&self.inner), session_id.to_owned(), commands);
        DriverHandle {
            commands: sender,
            task: tokio::spawn(driver.run()),
            planner_id: None,
            compaction_suggestions: BTreeMap::new(),
        }
    }

    /// A session that was queued, preparing, running or waiting when the
    /// process started lost its agent with the previous process, and a
    /// permission request left open has nobody waiting for its answer.
    async fn recover(&self) -> Result<()> {
        let store = &self.inner.store;
        let mut open = by_session(store.open_permissions(None).await?, |r| &r.session_id);
        let mut asked = by_session(store.open_questions(None).await?, |q| &q.session_id);
        let mut compactions = store.open_compactions().await?;
        for session in store.sessions().await? {
            // Waiting on a limit, nothing runs: no agent was lost, and the
            // session goes on by itself or by the user's word.
            let lost = at_work(session.status) && !auto_resume::waits_on_limit(&session);
            if let Err(err) = self.rearm_after_restart(&session).await {
                tracing::warn!(session = %session.id, %err, "could not arm automatic resume");
            }
            let requests = open.remove(&session.id).unwrap_or_default();
            // A question only outlives its agent with the session: one that
            // is not lost keeps its question for the user to answer.
            let questions = asked
                .remove(&session.id)
                .filter(|_| lost)
                .unwrap_or_default();
            // A session at rest that the index shows working has a subagent
            // or a command left running: its process died with the server.
            let background = !lost && session.attention == Some(Attention::Working);
            let compaction = compactions.remove(&session.id);
            if !lost && !background && requests.is_empty() && compaction.is_none() {
                continue;
            }
            match settle_restarted(
                store,
                &session.id,
                lost,
                background,
                requests,
                questions,
                compaction,
            )
            .await
            {
                Ok(()) => {
                    tracing::info!(session = %session.id, "settled a session cut short by a restart");
                }
                // One broken session must not keep the server from starting.
                Err(err) => {
                    tracing::error!(session = %session.id, %err, "could not recover the session");
                }
            }
        }
        Ok(())
    }
}

/// What a store lists, grouped by the session it belongs to.
fn by_session<T>(items: Vec<T>, session_id: impl Fn(&T) -> &String) -> HashMap<String, Vec<T>> {
    let mut grouped: HashMap<String, Vec<T>> = HashMap::new();
    for item in items {
        grouped
            .entry(session_id(&item).clone())
            .or_default()
            .push(item);
    }
    grouped
}

/// Closes what a restart left open in a session: its permission requests,
/// and, when the session was at work (`lost`), its questions, its workflow
/// run, its agents and the session itself.
async fn settle_restarted(
    store: &Store,
    session_id: &str,
    lost: bool,
    background: bool,
    requests: Vec<OpenPermission>,
    questions: Vec<OpenQuestion>,
    compaction: Option<OpenCompaction>,
) -> Result<()> {
    if let Some(request) = compaction {
        if !lost
            && let Some(id) = &request.agent_id
            && store
                .session(session_id)
                .await?
                .agents
                .iter()
                .any(|a| a.id == *id && a.status == AgentStatus::Running)
        {
            let idle = EventBody::AgentStatus {
                status: AgentStatus::Idle,
            };
            close(
                store,
                session_id,
                idle,
                request.event_id.clone(),
                request.agent_id.clone(),
            )
            .await?;
        }
        let failed = EventBody::Compaction {
            action: calin_proto::CompactionAction::Failed,
            context: None,
        };
        close(
            store,
            session_id,
            failed,
            request.event_id,
            request.agent_id,
        )
        .await?;
    }
    for request in requests {
        let closing = expired(request.request_id);
        close(
            store,
            session_id,
            closing,
            request.event_id,
            request.agent_id,
        )
        .await?;
    }
    if !lost {
        // At rest, but background work may have been left running: it went
        // with the agent's process, so the task is not "working" for ever.
        if background {
            fail_agents(store, session_id, true).await?;
        }
        return Ok(());
    }
    for question in questions {
        let closing = unanswered(question.question_id);
        close(
            store,
            session_id,
            closing,
            question.event_id,
            question.agent_id,
        )
        .await?;
    }
    cut_workflow_run(store, session_id).await?;
    fail_agents(store, session_id, false).await?;
    let failed = EventBody::SessionStatus {
        status: SessionStatus::Failed,
        reason: Some(RESTART_REASON.to_owned()),
    };
    let failed = store.append(session_id, EventDraft::new(failed)).await?;
    report_restart(store, session_id, &failed.id).await
}

/// Appends `body`, which closes the event `opened`, as the agent that opened it.
async fn close(
    store: &Store,
    session_id: &str,
    body: EventBody,
    opened: String,
    agent_id: Option<String>,
) -> Result<()> {
    let mut closing = EventDraft::new(body).parent(Some(opened));
    closing.agent_id = agent_id;
    store.append(session_id, closing).await?;
    Ok(())
}

/// A workflow run is not resumed: it ends where the restart cut it, so that
/// its picture agrees with the session's.
async fn cut_workflow_run(store: &Store, session_id: &str) -> Result<()> {
    let run = store.workflow_run(session_id).await?;
    let Some(run) = run.filter(|run| run.status == WorkflowStatus::Running) else {
        return Ok(());
    };
    let active = run
        .nodes
        .into_iter()
        .filter(|node| node.state == NodeRunState::Active);
    for node in active {
        let cut = EventBody::WorkflowNode {
            node_id: node.id,
            phase: NodePhase::Finished,
            port: None,
            outcome: Some(format!("stopped: {RESTART_REASON}")),
        };
        store.append(session_id, EventDraft::new(cut)).await?;
    }
    let finished = EventBody::WorkflowFinished {
        status: WorkflowStatus::Failed,
        reason: Some(RESTART_REASON.to_owned()),
    };
    store.append(session_id, EventDraft::new(finished)).await?;
    Ok(())
}

/// Every agent of the session that had not ended fails with the restart; with
/// `subagents_only`, only the subagents (a session at rest keeps its lead).
async fn fail_agents(store: &Store, session_id: &str, subagents_only: bool) -> Result<()> {
    for agent in store.session(session_id).await?.agents {
        if agent_ended(agent.status) || (subagents_only && agent.kind != AgentKind::Subagent) {
            continue;
        }
        let failed = EventBody::AgentStatus {
            status: AgentStatus::Failed,
        };
        let failed = EventDraft::new(failed).agent(agent.id);
        store.append(session_id, failed).await?;
    }
    Ok(())
}

/// A child session the restart failed tells the agent that dispatched it,
/// as its report would have (the "Child sessions" semantics in
/// `calin-proto/src/api.rs`). Nobody runs to hand it over now: the parent's
/// driver finds it in the log and hands it to its agent with the next input
/// (`Driver::unheard_reports`). Children are recovered before their parents
/// (newest first), so the report precedes the parent's own closing events.
async fn report_restart(store: &Store, session_id: &str, failed: &str) -> Result<()> {
    let Some(dispatch) = store.setup(session_id).await?.dispatch else {
        return Ok(());
    };
    let agents = store.session(session_id).await?.agents;
    let lead = agents
        .into_iter()
        .rev()
        .find(|agent| agent.role == driver::LEAD_ROLE);
    let from = lead.map_or_else(|| dispatch.lead_agent_id.clone(), |agent| agent.id);
    let message = AgentMessage {
        id: ulid::Ulid::generate().to_string(),
        kind: MessageKind::Report,
        from_session_id: session_id.to_owned(),
        from_agent_id: Some(from.clone()),
        to_session_id: dispatch.parent_session_id.clone(),
        to_agent_id: Some(dispatch.agent_id),
        body: briefing::child_failed_report(RESTART_REASON, None),
        in_reply_to: Some(dispatch.message_id),
        ts: now_ms(),
    };
    let sent = EventBody::MessageSent {
        message: message.clone(),
    };
    let sent = EventDraft::new(sent)
        .agent(from)
        .parent(Some(failed.to_owned()));
    let sent = store.append(session_id, sent).await?;
    let received = EventDraft::new(EventBody::MessageReceived { message });
    store
        .append(
            &dispatch.parent_session_id,
            received.parent(Some(sent.id.clone())),
        )
        .await?;
    Ok(())
}

/// Looks at the pull requests of every `shipping` session, at once and then
/// every `every`: also the sessions that were shipping when the server was
/// last stopped. Ends with the manager or its store.
async fn watch(inner: Weak<Inner>, every: Duration) {
    // An interval cannot be zero.
    let mut ticks = tokio::time::interval(every.max(Duration::from_millis(1)));
    // A slow round is followed by a full wait, not by a burst.
    ticks.set_missed_tick_behavior(MissedTickBehavior::Delay);
    loop {
        ticks.tick().await;
        let Some(inner) = inner.upgrade() else {
            return;
        };
        let manager = SessionManager { inner };
        let Ok(sessions) = manager.inner.store.sessions().await else {
            return;
        };
        for session in sessions {
            if session.status == SessionStatus::Shipping {
                let manager = manager.clone();
                // Each on its own: a slow `gh` for one session holds up no other.
                tokio::spawn(async move { manager.look_at_pull_requests(&session.id).await });
            }
        }
        // What could not be read when a turn ended.
        manager.wake_opened();
        // Then the rest of GitHub's state, repo by repo (GitHub work spec, section 4).
        manager.watch_work().await;
    }
}

/// True while the session can be delivered: its agent is done for now, and
/// nothing says the work is over (the semantics in `calin-proto/src/api.rs`).
fn ships(status: SessionStatus) -> bool {
    matches!(status, SessionStatus::Review | SessionStatus::Shipping)
}

fn no_shipping(status: SessionStatus) -> Error {
    Error::Conflict(format!(
        "a session can only be shipped while it is in review or shipping; it is {}",
        status_name(status)
    ))
}

/// True once the session is over for good or until the user continues it.
fn is_closed(status: SessionStatus) -> bool {
    matches!(
        status,
        SessionStatus::Done | SessionStatus::Failed | SessionStatus::Cancelled
    )
}

/// Everything but `done` takes a message: a `failed` or `cancelled` session
/// is continued by one (the semantics in `calin-proto/src/api.rs`).
fn takes_messages(status: SessionStatus) -> bool {
    status != SessionStatus::Done
}

/// True while a repo can join the session: its agent is at work or waits for
/// the next message (the semantics in `calin-proto/src/api.rs`).
fn takes_repos(status: SessionStatus) -> bool {
    matches!(
        status,
        SessionStatus::Running | SessionStatus::Waiting | SessionStatus::Review
    )
}

fn no_attaching(status: SessionStatus) -> Error {
    Error::Conflict(format!(
        "a repo can only be attached while the session is running, waiting or in review; it is {}",
        status_name(status)
    ))
}

/// The issues a request names, in order: `issue` first, then `issues`, each
/// once. `Invalid` beyond [`MAX_FROM_ISSUES`].
fn issues_asked(request: &mut CreateSessionRequest) -> Result<Vec<FromIssue>> {
    let mut asked: Vec<FromIssue> = Vec::new();
    for one in request
        .issue
        .take()
        .into_iter()
        .chain(request.issues.drain(..))
    {
        if !asked.contains(&one) {
            asked.push(one);
        }
    }
    if asked.len() > MAX_FROM_ISSUES {
        return Err(Error::Invalid(format!(
            "a session starts from at most {MAX_FROM_ISSUES} issues, not {}",
            asked.len()
        )));
    }
    Ok(asked)
}

/// Adds the repos first, in order, the first of them as the session's
/// primary one, unless the list has one already: then it stays where it is.
fn put_first<'a>(repos: &mut Vec<AttachRepoRequest>, repo_ids: impl IntoIterator<Item = &'a str>) {
    let mut at = 0;
    for repo_id in repo_ids {
        if repos.iter().any(|repo| repo.repo_id == repo_id) {
            continue;
        }
        let added = AttachRepoRequest {
            repo_id: repo_id.to_owned(),
            mode: None,
        };
        repos.insert(at, added);
        at += 1;
    }
}

/// Queued, preparing, running or waiting: a session still at work, whose
/// agent a restart takes with it.
fn at_work(status: SessionStatus) -> bool {
    matches!(
        status,
        SessionStatus::Queued
            | SessionStatus::Preparing
            | SessionStatus::Running
            | SessionStatus::Waiting
    )
}

/// True while an agent's turn is in progress.
fn has_turn(status: SessionStatus) -> bool {
    matches!(status, SessionStatus::Running | SessionStatus::Waiting)
}

fn status_name(status: SessionStatus) -> String {
    format!("{status:?}").to_lowercase()
}

fn at_work_line(session: &Session) -> String {
    let status = status_name(session.status);
    format!("{} (\"{}\", {status})", session.id, session.title)
}

fn teammates<'a>(
    sessions: &'a [Session],
    root: &str,
    caller: &str,
) -> impl DoubleEndedIterator<Item = &'a Session> + Clone {
    sessions
        .iter()
        .filter(move |s| s.root_session_id == root && s.id != caller)
}

fn own_child<'a>(sessions: &'a [Session], agent: &AgentRef, id: &str) -> Result<&'a Session> {
    if id == agent.session_id {
        return Err(Error::Conflict(
            "that is your own session: cancel_child cancels a child session you dispatched"
                .to_owned(),
        ));
    }
    let own = sessions
        .iter()
        .find(|session| session.id == agent.session_id);
    let target = own.and_then(|caller| {
        teammates(sessions, &caller.root_session_id, &caller.id).find(|session| session.id == id)
    });
    let Some(target) = target else {
        let at_work: Vec<String> = sessions
            .iter()
            .rev()
            .filter(|session| session.parent_session_id.as_deref() == Some(&agent.session_id))
            .filter(|session| !session.status.is_settled())
            .map(at_work_line)
            .collect();
        let at_work = match at_work.is_empty() {
            true => "You have no child session at work.".to_owned(),
            false => format!("Your child sessions at work: {}.", at_work.join(", ")),
        };
        return Err(Error::Missing(format!(
            "{id} is not a child session you dispatched. {at_work}"
        )));
    };
    let parent = target.parent_session_id.as_deref();
    if parent == Some(agent.session_id.as_str()) {
        return Ok(target);
    }
    let dispatched_you = own.and_then(|own| own.parent_session_id.as_deref()) == Some(id);
    let why = match parent.and_then(|parent| sessions.iter().find(|s| s.id == parent)) {
        _ if dispatched_you => {
            "is the session that dispatched you: report to it, or send it a note".to_owned()
        }
        Some(parent) => format!(
            "was dispatched by \"{}\" (session {}), not by you: only the agent that \
             dispatched a session may cancel it. Ask that session with send_message",
            parent.title, parent.id
        ),
        None => "is the task's lead session: only the user can stop it".to_owned(),
    };
    Err(Error::Conflict(format!(
        "{} (\"{}\") {why}",
        target.id, target.title
    )))
}

fn closed(status: SessionStatus) -> Error {
    Error::Conflict(format!("the session is {}", status_name(status)))
}

fn no_turn(status: SessionStatus) -> Error {
    Error::Conflict(format!(
        "there is no turn to interrupt: the session's status is {}",
        status_name(status)
    ))
}

fn no_longer_active() -> Error {
    Error::Conflict("the session is no longer active".to_owned())
}

/// The closing of a request nobody answered in time.
fn expired(request_id: String) -> EventBody {
    EventBody::PermissionResolved {
        request_id,
        decision: PermissionDecision::Deny,
        by: DecisionSource::Expired,
        message: Some(EXPIRED_MESSAGE.to_owned()),
    }
}

/// The pull requests of `repo` in `detail`: those recorded, then those only
/// linked, each once, their state from `seen` (the watcher's last read).
fn pull_requests_of(
    detail: &SessionDetail,
    repo: &SessionRepo,
    seen: Option<&[WorkPullRequest]>,
) -> Vec<PullRequest> {
    let mut found: Vec<PullRequest> = detail
        .pull_requests
        .iter()
        .filter(|pull| pull.session_repo_id == repo.id)
        .map(|pull| {
            seen.unwrap_or_default()
                .iter()
                .find(|now| {
                    now.number == pull.number
                        && now.url == pull.url
                        && watch::supersedes(now, pull.state, pull.updated_at)
                })
                .map_or_else(|| pull.clone(), |now| session_pulls::refreshed(pull, now))
        })
        .collect();
    let linked = detail
        .links
        .iter()
        .filter(|link| link.kind == WorkKind::PullRequest && link.repo_id == repo.repo_id);
    for link in linked {
        if found.iter().any(|pull| pull.number == link.number) {
            continue;
        }
        let now = seen.and_then(|pulls| pulls.iter().find(|pull| pull.number == link.number));
        found.push(linked_pull_request(link, &repo.id, now));
    }
    found
}

/// A pull request linked to a session that the session did not open: its
/// state as GitHub last told the watcher, or open with nothing known (so the
/// worktree is never taken as safe to delete on a guess).
fn linked_pull_request(
    link: &WorkLink,
    session_repo_id: &str,
    seen: Option<&WorkPullRequest>,
) -> PullRequest {
    PullRequest {
        session_repo_id: session_repo_id.to_owned(),
        number: link.number,
        url: link.url.clone(),
        title: seen.map_or_else(|| link.title.clone(), |pull| pull.title.clone()),
        state: seen.map_or(PullRequestState::Open, |pull| pull.state),
        checks: seen.map_or(CheckState::None, |pull| pull.checks),
        review: seen.map_or(ReviewState::None, |pull| pull.review),
        updated_at: seen.map_or(link.linked_at, |pull| pull.updated_at),
    }
}

/// The closing of a question the user never answered: the session ended first.
fn unanswered(question_id: String) -> EventBody {
    EventBody::QuestionAnswered {
        question_id,
        answer: String::new(),
        by: DecisionSource::Expired,
    }
}

/// A session's setup Retry on its way; the session is free for another one
/// when this is dropped, whatever the Retry's outcome.
struct Retrying<'a> {
    set: &'a Mutex<std::collections::HashSet<String>>,
    session_id: String,
}

impl<'a> Retrying<'a> {
    fn start(set: &'a Mutex<std::collections::HashSet<String>>, session_id: &str) -> Option<Self> {
        // One insert or one remove per critical section.
        let fresh = set
            .lock()
            .unwrap_or_else(PoisonError::into_inner)
            .insert(session_id.to_owned());
        fresh.then(|| Self {
            set,
            session_id: session_id.to_owned(),
        })
    }
}

impl Drop for Retrying<'_> {
    fn drop(&mut self) {
        self.set
            .lock()
            .unwrap_or_else(PoisonError::into_inner)
            .remove(&self.session_id);
    }
}

#[cfg(test)]
mod tests;

/// At most this many steps, and these lengths.
const MAX_STEPS: usize = 50;
const MAX_STEP_TITLE: usize = 200;
const MAX_STEP_DETAIL: usize = 2000;

/// `steps` trimmed, within the limits of [`SessionManager::agent_set_steps`].
fn checked_steps(steps: Vec<Step>) -> Result<Vec<Step>> {
    if steps.len() > MAX_STEPS {
        return Err(Error::Invalid(format!("at most {MAX_STEPS} steps")));
    }
    let mut checked: Vec<Step> = Vec::with_capacity(steps.len());
    for step in steps {
        let title = step.title.trim().to_owned();
        if title.is_empty()
            || title.contains(['\n', '\r'])
            || title.chars().count() > MAX_STEP_TITLE
        {
            return Err(Error::Invalid(format!(
                "a step's title must be one line of at most {MAX_STEP_TITLE} characters"
            )));
        }
        if checked.iter().any(|other| other.title == title) {
            return Err(Error::Invalid(format!(
                "the step \"{title}\" is listed twice"
            )));
        }
        let detail = filled(step.detail);
        if detail
            .as_ref()
            .is_some_and(|d| d.chars().count() > MAX_STEP_DETAIL)
        {
            return Err(Error::Invalid(format!(
                "a step's detail must be at most {MAX_STEP_DETAIL} characters"
            )));
        }
        check_todos(&step.todos)?;
        checked.push(Step {
            title,
            state: step.state,
            detail,
            todos: step.todos,
        });
    }
    Ok(checked)
}

fn check_todos(todos: &[StepTodo]) -> Result<()> {
    let mut ids = std::collections::HashSet::new();
    for todo in todos {
        let (id, text) = match todo {
            StepTodo::Agent { id, text, .. } | StepTodo::Manual { id, text, .. } => (id, text),
        };
        if id.trim().is_empty() || text.trim().is_empty() || !ids.insert(id) {
            return Err(Error::Invalid(
                "each todo needs text and a unique, nonblank id within its step".into(),
            ));
        }
    }
    Ok(())
}

/// The role called `name`. `Invalid`, naming the roles there are, otherwise.
fn find_role(roles: &[Role], name: &str) -> Result<Role> {
    let found = roles.iter().find(|role| role.name == name).cloned();
    found.ok_or_else(|| {
        let names: Vec<&str> = roles.iter().map(|role| role.name.as_str()).collect();
        Error::Invalid(format!(
            "no role is named {name}; the roles are: {}",
            names.join(", ")
        ))
    })
}

/// A role's runner, model and effort fill in what is not named. Its model
/// and effort go only with its own runner: they mean nothing to another.
fn apply_role(
    role: &Role,
    runner: &mut Option<String>,
    model: &mut Option<String>,
    effort: &mut Option<Effort>,
) {
    if filled(runner.clone()).is_none() {
        runner.clone_from(&role.runner);
    }
    if role.runner.is_none() || *runner == role.runner {
        if filled(model.clone()).is_none() {
            model.clone_from(&role.model);
        }
        if effort.is_none() {
            *effort = role.effort;
        }
    }
}

/// A model name reaches a CLI's command line: letters, digits and `.-_:/[]`
/// only, and never a leading `-` that could read as an option.
pub(crate) fn check_model(model: &str) -> Result<()> {
    let allowed = |c: char| c.is_ascii_alphanumeric() || ".-_:/[]".contains(c);
    if model.is_empty()
        || model.len() > 128
        || model.starts_with('-')
        || !model.chars().all(allowed)
    {
        return Err(Error::Invalid(format!("{model:?} is not a model name")));
    }
    Ok(())
}

#[cfg(test)]
mod model_name_tests {
    use super::check_model;

    #[test]
    fn model_names_cannot_read_as_options() {
        for good in [
            "opus",
            "gpt-6.2-sol",
            "claude-opus-4-6[1m]",
            "us.anthropic.x:0",
        ] {
            assert!(check_model(good).is_ok(), "{good}");
        }
        let long = "m".repeat(129);
        for bad in [
            "--dangerously-skip-permissions",
            "-x",
            "a b",
            "a;b",
            "",
            long.as_str(),
        ] {
            assert!(check_model(bad).is_err(), "{bad}");
        }
    }
}
