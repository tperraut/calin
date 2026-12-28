//! The HTTP side of Calin: REST under `/api/v1`, the event WebSocket, the
//! terminal socket and the embedded web app. Handlers stay thin and call
//! `calin-core`.

mod account;
mod api;
mod assets;
mod auth;
mod confirm;
mod gcloud;
mod guard;
mod headers;
mod home;
mod integrations;
mod machine;
mod mcp;
mod memory;
mod notify;
mod private;
mod push;
mod term;
mod work;
mod ws;

#[cfg(test)]
mod tests;

use std::ffi::OsString;
use std::future::Future;
use std::net::SocketAddr;
use std::path::PathBuf;
use std::sync::Arc;

use axum::Router;
use axum::extract::DefaultBodyLimit;
use axum::handler::Handler;
use axum::http::Method;
use axum::routing::{MethodFilter, MethodRouter, get, on, post};
use calin_core::SessionManager;
use tokio::net::TcpListener;
use tokio_util::sync::CancellationToken;

/// How many uploads are read at once: each holds up to 20 MB in memory.
const UPLOADS_AT_ONCE: usize = 4;

pub use assets::Assets;
pub use auth::{AUTH_FILE, SignIn, SignInError};
pub use calin_auth::{BrowsersLoaded, PairedBrowsers};
pub use private::PrivateNetwork;

/// The file under the data directory that lists the paired browsers (local mode).
pub const BROWSERS_FILE: &str = "browsers.json";
pub use push::{PUSH_KEY_FILE, PUSH_SUBSCRIPTIONS_FILE, Push, PushError, PushSetup, vapid_subject};

/// Where agents reach Calin's tools, under [`API_ROOT`]: the token of one
/// agent follows.
const MCP_PATH: &str = "/mcp";
const MCP_ROUTE: &str = "/mcp/{token}";
const HEALTH_ROUTE: &str = "/health";
const API_ROOT: &str = "/api/v1";
/// The two routes sign-in treats differently, as full paths. A test holds
/// them to the constants above.
const API_HEALTH: &str = "/api/v1/health";
const API_MCP_PREFIX: &str = "/api/v1/mcp/";

/// What the handlers share.
#[derive(Clone)]
pub struct AppState {
    manager: SessionManager,
    assets: Assets,
    /// Cancelled on shutdown so open WebSockets end and the server can drain.
    shutdown: CancellationToken,
    /// What a terminal runs; the user's interactive shell when `None`.
    terminal_command: Option<Arc<term::TerminalCommand>>,
    terminals: term::Terminals,
    /// The `gcloud` command and the sign-in the web app started with it.
    gcloud: gcloud::Gcloud,
    /// Public mode. `None` is local mode: loopback only, nobody signs in.
    sign_in: Option<Arc<SignIn>>,
    /// Web Push, in public mode. `None` in local mode, where it does not exist.
    push: Option<Arc<Push>>,
    /// Private network mode: local mode plus trusted private origins.
    private: Option<Arc<PrivateNetwork>>,
    /// Confirmation tokens and paired browsers (GitHub work spec, section 7).
    confirming: confirm::Confirming,
    /// Who has which session open on an event socket.
    viewers: push::Viewers,
    /// Uploads read into memory at once; more wait their turn (workspace spec, section 1).
    uploads: Arc<tokio::sync::Semaphore>,
}

impl AppState {
    /// A state serving the web app that was embedded at compile time, in
    /// local mode.
    pub fn new(manager: SessionManager) -> Self {
        let terminals = term::Terminals::default();
        // An archived task's build folders stay while a shell may build in them.
        let open = terminals.clone();
        manager.set_terminal_check(move |session_id| open.session_has_open(session_id));
        let shutdown = CancellationToken::new();
        Self {
            manager,
            assets: Assets::embedded(),
            gcloud: gcloud::Gcloud::new("gcloud", shutdown.clone()),
            shutdown,
            terminal_command: None,
            terminals,
            sign_in: None,
            push: None,
            private: None,
            viewers: push::Viewers::default(),
            uploads: Arc::new(tokio::sync::Semaphore::new(UPLOADS_AT_ONCE)),
            confirming: confirm::Confirming::in_memory(),
        }
    }

    /// Runs `program` with `args` in every terminal instead of the user's
    /// shell. Tests use it to get a shell that reads no profile.
    pub fn with_terminal_command<I, S>(mut self, program: impl Into<OsString>, args: I) -> Self
    where
        I: IntoIterator<Item = S>,
        S: Into<OsString>,
    {
        self.terminal_command = Some(Arc::new(term::TerminalCommand {
            program: program.into(),
            args: args.into_iter().map(Into::into).collect(),
        }));
        self
    }

    /// Runs the Google Cloud CLI at `bin` instead of `gcloud` on `PATH`.
    pub fn with_gcloud_bin(mut self, bin: impl Into<PathBuf>) -> Self {
        self.gcloud = gcloud::Gcloud::new(bin, self.shutdown.clone());
        self
    }

    /// Serves `assets` instead of the embedded web app.
    pub fn with_assets(mut self, assets: Assets) -> Self {
        self.assets = assets;
        self
    }

    /// Public mode: every request to the API must be signed in.
    pub fn with_sign_in(mut self, sign_in: Arc<SignIn>) -> Self {
        self.sign_in = Some(sign_in);
        self
    }

    /// Web Push: the `/push` routes and the notifications. Public mode only;
    /// without sign-in the routes still answer 409.
    pub fn with_push(mut self, push: Arc<Push>) -> Self {
        self.push = Some(push);
        self
    }

    /// The browsers paired in local mode, kept in a file (`BROWSERS_FILE`).
    /// Without it they are kept in memory and a restart forgets them.
    pub fn with_paired_browsers(mut self, browsers: Arc<PairedBrowsers>) -> Self {
        self.confirming = confirm::Confirming::with_browsers(browsers);
        self
    }

    /// Private network mode: requests through `network`'s origins need a
    /// paired browser, and [`Server`] also listens on its addresses.
    pub fn with_private_network(mut self, network: Arc<PrivateNetwork>) -> Self {
        self.private = Some(network);
        self
    }

    pub fn manager(&self) -> &SessionManager {
        &self.manager
    }

    /// The names this server answers for, beside loopback.
    fn sites(&self) -> guard::Sites<'_> {
        guard::Sites {
            public: self.sign_in.as_deref().map(SignIn::site),
            private: self.private.as_deref().map_or(&[], PrivateNetwork::origins),
        }
    }
}

/// Who may call a route in public mode. Local mode asks nobody anything.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
enum Access {
    /// A browser session or a device token.
    SignedIn,
    /// `GET /health` answers everyone, and says less to a stranger.
    Anyone,
    /// The tool endpoint: its token is the credential, and it answers only
    /// to this machine.
    AgentToken,
    /// Signed in, and a confirmation token of the web app's page: an action
    /// an agent must not take by itself (GitHub work spec, section 7).
    Confirmed,
    /// Signed in, and in local mode a paired browser, with nothing to
    /// confirm: a route that makes an agent act, and the two sockets, which
    /// show every session and give a shell (GitHub work spec, 7.1).
    Paired,
}

/// The methods the API uses.
#[derive(Clone, Copy)]
enum Verb {
    Get,
    Post,
    Put,
    Delete,
}

/// One route of the API: a row of the table in `calin-proto/src/api.rs`.
struct ApiRoute {
    /// Read by the tests that walk the table.
    #[cfg_attr(not(test), allow(dead_code))]
    method: Method,
    /// Relative to [`API_ROOT`].
    path: &'static str,
    access: Access,
    handler: MethodRouter<AppState>,
}

/// A text of [`calin_core::MAX_EDIT_BYTES`] as JSON: escapes make the body larger than the text.
const WRITE_FILE_BODY_BYTES: usize = 2 * calin_core::MAX_EDIT_BYTES as usize;

impl ApiRoute {
    /// Accepts a body of up to `bytes` instead of axum's default of 2 MB.
    fn body_limit(mut self, bytes: usize) -> Self {
        self.handler = self.handler.layer(DefaultBodyLimit::max(bytes));
        self
    }
}

fn route<H, T>(verb: Verb, path: &'static str, access: Access, handler: H) -> ApiRoute
where
    H: Handler<T, AppState>,
    T: 'static,
{
    let (method, filter) = match verb {
        Verb::Get => (Method::GET, MethodFilter::GET),
        Verb::Post => (Method::POST, MethodFilter::POST),
        Verb::Put => (Method::PUT, MethodFilter::PUT),
        Verb::Delete => (Method::DELETE, MethodFilter::DELETE),
    };
    ApiRoute {
        method,
        path,
        access,
        handler: on(filter, handler),
    }
}

/// Every route under [`API_ROOT`], in the order of the contract's table.
/// The router is built from this list and from nothing else, and the tests
/// walk the same list: a route added here is checked for sign-in, and a
/// route cannot exist without being here.
fn api_routes() -> Vec<ApiRoute> {
    use Access::{AgentToken, Anyone, Confirmed, Paired, SignedIn};
    use Verb::{Delete, Get, Post, Put};
    const SESSION: &str = "/sessions/{id}";
    const AUTOMATION: &str = "/automations/{id}";
    const SESSION_ATTACHMENT: &str = "/sessions/{id}/attachments/{attachment_id}";
    vec![
        route(Get, HEALTH_ROUTE, Anyone, api::health),
        route(Get, "/gcloud", SignedIn, gcloud::status),
        // Starting `gcloud auth login` and answering it are a paired browser's.
        route(Post, "/gcloud/login", Paired, gcloud::start_login),
        route(Post, "/gcloud/login/code", Paired, gcloud::login_code),
        route(Delete, "/gcloud/login", Paired, gcloud::cancel_login),
        route(Get, "/me", SignedIn, account::me),
        route(Get, "/auth/sessions", SignedIn, account::list_auth_sessions),
        route(
            Delete,
            "/auth/sessions/{id}",
            SignedIn,
            account::revoke_auth_session,
        ),
        route(Get, "/tokens", SignedIn, account::list_device_tokens),
        route(Post, "/tokens", SignedIn, account::create_device_token),
        route(
            Delete,
            "/tokens/{id}",
            SignedIn,
            account::revoke_device_token,
        ),
        route(Get, "/push/key", SignedIn, push::key),
        route(
            Get,
            "/push/subscriptions",
            SignedIn,
            push::list_subscriptions,
        ),
        route(Post, "/push/subscriptions", SignedIn, push::subscribe),
        route(
            Delete,
            "/push/subscriptions/{id}",
            SignedIn,
            push::unsubscribe,
        ),
        route(Get, "/push/preferences", SignedIn, push::get_preferences),
        route(Put, "/push/preferences", SignedIn, push::set_preferences),
        route(Post, "/push/test", SignedIn, push::test),
        route(Get, "/settings", SignedIn, api::get_settings),
        // Settings hold the roles' instructions, which go into every new
        // agent's system prompt, and the default permission mode.
        route(Put, "/settings", Paired, api::update_settings),
        route(Get, "/repos", SignedIn, api::list_repos),
        route(Post, "/repos", SignedIn, api::register_repo),
        route(Post, "/repos/refresh", SignedIn, api::refresh_repos),
        route(Post, "/repos/{id}/clone", SignedIn, api::clone_repo),
        route(Delete, "/repos/{id}", SignedIn, api::remove_repo),
        // Commands Calin runs in worktrees (workspace spec, section 6, "Repo commands").
        route(Put, "/repos/{id}/commands", Paired, home::set_repo_commands),
        route(Get, "/repos/{id}/branches", SignedIn, api::repo_branches),
        // New tasks start from it (workspace spec, section 6, "A repo's default branch").
        route(
            Put,
            "/repos/{id}/default-branch",
            Paired,
            api::set_default_branch,
        ),
        route(
            Post,
            "/repos/{id}/default-branch/refresh",
            Paired,
            api::refresh_default_branch,
        ),
        route(Get, "/repo-sets", SignedIn, api::list_repo_sets),
        route(Get, "/repo-proposals", SignedIn, home::list_repo_proposals),
        // Never from an agent: a proposal is accepted by the user's paired browser.
        route(
            Post,
            "/repo-proposals/{id}/accept",
            Paired,
            home::accept_repo_proposal,
        ),
        route(
            Delete,
            "/repo-proposals/{id}",
            Paired,
            home::reject_repo_proposal,
        ),
        // Workspace spec, section 6: listing and scanning folders would be an
        // oracle on this machine, so only a paired browser may.
        route(Get, "/folders", Paired, home::list_folders),
        route(Post, "/home/preview", Paired, home::preview),
        route(Post, "/home/init", Paired, home::set_up),
        route(Post, "/home/scan", Paired, home::scan),
        route(Post, "/home/repos", Paired, home::add_repos),
        route(Get, "/home/status", SignedIn, home::status),
        route(Post, "/home/commit", Confirmed, home::commit),
        route(Get, "/home/pull", SignedIn, home::pull_status),
        // A pull rewrites the checkout and runs its git hooks (workspace spec, section 8).
        route(Post, "/home/pull", Paired, home::pull_now),
        route(
            Get,
            "/repos/{id}/issues",
            SignedIn,
            integrations::list_issues,
        ),
        route(
            Get,
            "/repos/{id}/issues/{number}",
            SignedIn,
            integrations::get_issue,
        ),
        route(Post, "/confirmations", SignedIn, confirm::confirm),
        route(Get, "/browser", SignedIn, confirm::browser_status),
        route(Post, "/browser/pair", SignedIn, confirm::pair_browser),
        // A code pairs another browser: only a paired one may make it (section 7).
        route(Post, "/browser/codes", Paired, confirm::pairing_code),
        // Section 7.2: who may make agents act here, and taking that away.
        route(Get, "/browsers", Paired, confirm::list_browsers),
        route(Delete, "/browsers/{id}", Paired, confirm::revoke_browser),
        route(Get, "/usage", SignedIn, integrations::usage),
        route(Get, "/usage/limits", SignedIn, integrations::limits),
        // Read-only, like /health: it starts nothing.
        route(Get, "/system/memory", SignedIn, memory::memory),
        route(
            Get,
            "/usage/sessions/{id}",
            SignedIn,
            integrations::session_usage,
        ),
        route(Get, "/runners", SignedIn, integrations::runners),
        // Read-only: they show roles and save nothing.
        route(
            Get,
            "/roles/defaults",
            SignedIn,
            integrations::default_roles,
        ),
        route(
            Get,
            "/roles/{name}/prompt",
            SignedIn,
            integrations::role_prompt,
        ),
        route(Get, "/catalog", SignedIn, integrations::catalog),
        // Like the session file reads below: SignedIn, not Paired (it starts nothing).
        route(Get, "/catalog/file", SignedIn, integrations::catalog_file),
        route(
            Get,
            "/automations",
            SignedIn,
            integrations::list_automations,
        ),
        route(
            Post,
            "/automations",
            Paired,
            integrations::create_automation,
        ),
        route(
            Get,
            "/automations/cron",
            SignedIn,
            integrations::cron_preview,
        ),
        route(Get, AUTOMATION, SignedIn, integrations::get_automation),
        route(Put, AUTOMATION, Paired, integrations::update_automation),
        route(
            Delete,
            AUTOMATION,
            SignedIn,
            integrations::delete_automation,
        ),
        route(
            Post,
            "/automations/{id}/run",
            Paired,
            integrations::run_automation,
        ),
        route(
            Get,
            "/automations/{id}/runs",
            SignedIn,
            integrations::automation_runs,
        ),
        route(Get, "/workflows", SignedIn, api::list_workflows),
        route(Post, "/workflows/check", SignedIn, api::check_workflow),
        route(
            Get,
            "/workflows/{id}/source",
            SignedIn,
            api::workflow_source,
        ),
        route(Put, "/workflows/{id}", Confirmed, api::save_workflow),
        route(Post, "/attachments", SignedIn, api::upload_attachment),
        route(
            Delete,
            "/attachments/{id}",
            Confirmed,
            api::unstage_attachment,
        ),
        route(Get, "/worktrees", SignedIn, api::list_worktrees),
        route(Post, "/worktrees/remove", Confirmed, api::remove_worktrees),
        // Read only, like the list: it fetches and changes nothing.
        route(Get, "/worktrees/cleanup", SignedIn, api::cleanup_plan),
        // Deletes branches: only a merged session branch, and only as the user confirmed it.
        route(Post, "/worktrees/cleanup", Confirmed, api::clean_up),
        route(Get, "/links", SignedIn, work::list_links),
        route(Get, "/work/issues", SignedIn, work::issues),
        route(
            Get,
            "/github/attachments/{id}",
            Paired,
            api::github_attachment,
        ),
        route(Get, "/work/pull-requests", SignedIn, work::pull_requests),
        route(Get, "/work/runs", SignedIn, work::runs),
        route(Get, "/project", SignedIn, work::project),
        route(Post, "/project/items", Confirmed, work::add_to_project),
        route(
            Post,
            "/project/items/{item_id}/status",
            Confirmed,
            work::move_project_item,
        ),
        route(
            Get,
            "/repos/{id}/pull-requests/{number}",
            SignedIn,
            work::pull_request,
        ),
        route(
            Get,
            "/repos/{id}/pull-requests/{number}/diff",
            SignedIn,
            work::pull_request_diff,
        ),
        route(
            Post,
            "/repos/{id}/issues/{number}/comments",
            Confirmed,
            work::comment_issue,
        ),
        route(
            Post,
            "/repos/{id}/issues/{number}/state",
            Confirmed,
            work::issue_state,
        ),
        route(
            Post,
            "/repos/{id}/pull-requests/{number}/comments",
            Confirmed,
            work::comment_pull_request,
        ),
        route(
            Post,
            "/repos/{id}/pull-requests/{number}/ready",
            Confirmed,
            work::mark_ready,
        ),
        route(
            Post,
            "/repos/{id}/pull-requests/{number}/reviewers",
            Confirmed,
            work::request_review,
        ),
        route(
            Post,
            "/repos/{id}/pull-requests/{number}/merge",
            Confirmed,
            work::merge,
        ),
        route(
            Post,
            "/repos/{id}/pull-requests/{number}/send-ci",
            Paired,
            work::send_ci,
        ),
        route(
            Post,
            "/repos/{id}/pull-requests/{number}/sessions",
            Paired,
            work::pull_request_session,
        ),
        route(
            Post,
            "/repos/{id}/runs/{run_id}/rerun",
            Confirmed,
            work::rerun,
        ),
        route(
            Post,
            "/repos/{id}/pull-requests/{number}/impact",
            Paired,
            work::start_impact,
        ),
        route(Get, "/sessions", SignedIn, api::list_sessions),
        route(Post, "/sessions", Paired, api::create_session),
        route(Get, SESSION, SignedIn, api::get_session),
        route(
            Get,
            "/sessions/{id}/conversation",
            Paired,
            api::conversation,
        ),
        route(Post, "/sessions/{id}/messages", Paired, api::send_message),
        // What the agent gets is the user's to change: a paired browser's, like sending.
        route(
            Post,
            "/sessions/{id}/inputs/{input_id}/withdraw",
            Paired,
            api::withdraw_message,
        ),
        route(
            Post,
            "/sessions/{id}/interrupt",
            SignedIn,
            api::interrupt_session,
        ),
        route(Post, "/sessions/{id}/stop", SignedIn, api::stop_session),
        route(Post, "/sessions/{id}/resume", Paired, api::resume_session),
        route(Post, "/sessions/{id}/archive", Paired, api::archive_session),
        route(
            Post,
            "/sessions/{id}/unarchive",
            Paired,
            api::unarchive_session,
        ),
        route(Put, "/sessions/{id}/model", Paired, api::set_model),
        route(Put, "/sessions/{id}/todo", Paired, api::set_todo),
        route(Put, "/sessions/{id}/effort", Paired, api::set_effort),
        route(
            Put,
            "/sessions/{id}/auto-resume",
            Paired,
            api::set_auto_resume,
        ),
        // It changes what an agent costs and can consult: a paired browser's choice.
        route(Put, "/sessions/{id}/advisor", Paired, api::set_advisor),
        // A title is quoted into what other agents of the team are handed.
        route(Put, "/sessions/{id}/title", Paired, api::rename_session),
        route(Post, "/sessions/{id}/pin", SignedIn, api::pin_session),
        route(Post, "/sessions/{id}/unpin", SignedIn, api::unpin_session),
        route(
            Post,
            "/sessions/{id}/permissions/{request_id}",
            Paired,
            api::resolve_permission,
        ),
        route(
            Post,
            "/sessions/{id}/questions/{question_id}",
            Paired,
            api::answer_question,
        ),
        route(Get, "/sessions/{id}/graph", SignedIn, api::session_graph),
        route(Get, "/sessions/{id}/team", SignedIn, api::session_team),
        route(
            Get,
            "/sessions/{id}/timeline",
            SignedIn,
            api::session_timeline,
        ),
        route(
            Get,
            "/sessions/{id}/workflow",
            SignedIn,
            api::session_workflow,
        ),
        route(Post, "/sessions/{id}/repos", SignedIn, api::attach_repo),
        route(Post, "/sessions/{id}/ship", Paired, api::ship_session),
        route(
            Post,
            "/sessions/{id}/pull-requests/refresh",
            SignedIn,
            api::refresh_pull_requests,
        ),
        route(Post, "/sessions/{id}/links", SignedIn, work::link),
        route(Get, "/sessions/{id}/report", SignedIn, work::impact_report),
        route(
            Get,
            "/sessions/{id}/pull-requests",
            SignedIn,
            work::session_pull_requests,
        ),
        route(Delete, "/sessions/{id}/links", SignedIn, work::unlink),
        route(
            Get,
            "/sessions/{id}/changes",
            SignedIn,
            api::session_changes,
        ),
        route(
            Get,
            "/sessions/{id}/artifacts",
            SignedIn,
            api::session_artifacts,
        ),
        route(
            Get,
            "/sessions/{id}/artifacts/file",
            SignedIn,
            api::get_artifact_file,
        ),
        route(
            Get,
            "/sessions/{id}/repos/{session_repo_id}/branches",
            SignedIn,
            api::comparison_branches,
        ),
        route(
            Get,
            "/sessions/{id}/repos/{session_repo_id}/diff",
            SignedIn,
            api::file_diff,
        ),
        route(
            Get,
            "/sessions/{id}/repos/{session_repo_id}/tree",
            SignedIn,
            api::tree,
        ),
        route(
            Get,
            "/sessions/{id}/repos/{session_repo_id}/file",
            SignedIn,
            api::read_file,
        ),
        route(
            Put,
            "/sessions/{id}/repos/{session_repo_id}/file",
            SignedIn,
            api::write_file,
        )
        .body_limit(WRITE_FILE_BODY_BYTES),
        route(
            Post,
            "/sessions/{id}/repos/{session_repo_id}/worktree",
            SignedIn,
            api::restore_worktree,
        ),
        route(
            Post,
            "/sessions/{id}/repos/{session_repo_id}/setup",
            SignedIn,
            api::rerun_setup,
        ),
        route(Get, SESSION_ATTACHMENT, SignedIn, api::get_attachment),
        route(
            Delete,
            SESSION_ATTACHMENT,
            Confirmed,
            api::delete_attachment,
        ),
        route(Get, "/sessions/{id}/terminals/ws", Paired, term::upgrade),
        route(Get, "/terminals/ws", Paired, term::upgrade_home),
        route(Get, "/ws", Paired, ws::upgrade),
        route(Post, MCP_ROUTE, AgentToken, mcp::call),
    ]
}

/// The whole application as a router, for `serve` and for tests that drive
/// it without a socket.
pub fn router(state: AppState) -> Router {
    use axum::middleware::{from_fn, from_fn_with_state};
    let mut api = Router::new();
    for route in api_routes() {
        // The layer added last runs first. `require_caller` is the second
        // lock on these routes; `auth::authenticate` below is the first.
        let handler = match route.access {
            Access::SignedIn => route.handler.route_layer(from_fn(auth::require_caller)),
            Access::Confirmed => route
                .handler
                .route_layer(from_fn(confirm::require_confirmation))
                .route_layer(from_fn(auth::require_caller)),
            Access::Paired => route
                .handler
                .route_layer(from_fn_with_state(
                    state.clone(),
                    confirm::require_paired_browser,
                ))
                .route_layer(from_fn(auth::require_caller)),
            Access::Anyone | Access::AgentToken => route.handler,
        };
        api = api.route(route.path, handler);
    }
    Router::new()
        .nest(API_ROOT, api)
        // Outside `/api/v1` because a browser navigates to them. 404 in local mode.
        .route("/auth/login", get(auth::login))
        .route("/auth/callback", get(auth::callback))
        .route("/auth/logout", post(auth::logout))
        // Everything else: a JSON 404 under `/api`, the web app otherwise.
        .fallback(assets::serve)
        .method_not_allowed_fallback(api::method_not_allowed)
        // Outermost last: the headers go on every answer, the guard refuses
        // before anyone is asked who they are.
        .layer(axum::middleware::from_fn_with_state(
            state.clone(),
            auth::authenticate,
        ))
        .layer(axum::middleware::from_fn_with_state(
            state.clone(),
            guard::guard,
        ))
        .layer(axum::middleware::from_fn_with_state(
            state.clone(),
            headers::security_headers,
        ))
        .with_state(state)
}

/// A bound listener that has not started serving yet, so the caller can
/// report the address before blocking on [`Server::run`].
pub struct Server {
    listener: TcpListener,
    state: AppState,
    /// Private network mode: each private address, bound or still to bind
    /// because it was on no interface at start.
    private: Vec<(SocketAddr, Option<TcpListener>)>,
}

impl Server {
    /// Binds `addr` (loopback) and, in private network mode, each private
    /// address that exists already; the others are bound once they do.
    pub async fn bind(addr: SocketAddr, state: AppState) -> std::io::Result<Self> {
        let listener = TcpListener::bind(addr).await?;
        // Only now is the port known, and with it the address agents are
        // given for Calin's tools. They run on this machine: loopback it is.
        let bound = listener.local_addr()?;
        state
            .manager
            .set_tool_endpoint(format!("http://{bound}{API_ROOT}{MCP_PATH}"));
        let mut private = Vec::new();
        if let Some(network) = state.private.as_deref() {
            for private_addr in network.listen_addrs() {
                private.push((private_addr, network.bind_at_start(private_addr).await?));
            }
        }
        Ok(Self {
            listener,
            state,
            private,
        })
    }

    /// The address actually bound, which matters when the port was 0.
    pub fn local_addr(&self) -> std::io::Result<SocketAddr> {
        self.listener.local_addr()
    }

    /// Serves until `shutdown` completes, then closes the WebSockets and
    /// lets requests in flight finish.
    pub async fn run(
        self,
        shutdown: impl Future<Output = ()> + Send + 'static,
    ) -> std::io::Result<()> {
        let sockets = self.state.shutdown.clone();
        let sign_in = self.state.sign_in.clone();
        let push = self.state.push.clone();
        let confirming = self.state.confirming.clone();
        // Ends with `sockets`, when the server shuts down.
        let notifications = notify::spawn(&self.state, None);
        let private_closing = sockets.clone();
        let mut private = Vec::new();
        if let Some(network) = self.state.private.clone() {
            for (addr, bound) in self.private {
                private.push(tokio::spawn(private::serve(
                    network.clone(),
                    addr,
                    bound,
                    router(self.state.clone()),
                    sockets.clone(),
                )));
            }
        }
        // With connection info: the tool endpoint and the sign-in rate limit
        // need the peer's address.
        let app = router(self.state).into_make_service_with_connect_info::<SocketAddr>();
        let served = axum::serve(self.listener, app)
            .with_graceful_shutdown(async move {
                shutdown.await;
                sockets.cancel();
            })
            .await;
        // Also when loopback stopped on an error rather than on `shutdown`.
        private_closing.cancel();
        for listener in private {
            let _ = listener.await;
        }
        if let Some(notifications) = notifications {
            let _ = notifications.await;
        }
        // "Last used" and "last sent" times reach their files at most every
        // 30 seconds otherwise.
        if let Some(push) = push {
            push.flush().await;
        }
        if let Some(sign_in) = sign_in {
            sign_in.flush().await;
        }
        // "Last seen" times of the paired browsers reach their file with the
        // next change to it otherwise.
        confirming.flush().await;
        served
    }
}

/// Binds `addr` and serves until `shutdown` completes.
pub async fn serve(
    addr: SocketAddr,
    state: AppState,
    shutdown: impl Future<Output = ()> + Send + 'static,
) -> std::io::Result<()> {
    Server::bind(addr, state).await?.run(shutdown).await
}
