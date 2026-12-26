//! The tool endpoint agents call: the Model Context Protocol over HTTP, as
//! far as a handful of tools need it. One JSON-RPC 2.0 message per POST, one JSON
//! response, no session and no stream (the semantics in
//! `calin-proto/src/api.rs`). What the tools do is `calin-core`'s business.

use axum::Json;
use axum::body::Bytes;
use axum::extract::{Path, State};
use axum::http::header::HOST;
use axum::http::request::Parts;
use axum::http::{Extensions, HeaderMap, StatusCode};
use axum::response::{IntoResponse, Response};
use calin_core::{AgentRef, AgentRepo, ChildSpec, CompactionDecision, NoteOutcome};
use calin_proto::{Effort, RepoCommandKey, RepoMode, SessionRepo, Step};
use serde_json::{Value, json};

use crate::AppState;
use crate::api::ApiFailure;
use crate::auth::peer_ip;
use crate::guard::{is_forwarded, is_loopback_authority};
use crate::private::{PrivateArrival, ThroughPrivateOrigin};

/// The protocol revisions this endpoint speaks, newest first. Nothing it
/// uses differs between them.
const VERSIONS: [&str; 4] = ["2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"];

const LIST_REPOS: &str = "list_repos";
const ATTACH_REPO: &str = "attach_repo";
const LINK_PULL_REQUEST: &str = "link_pull_request";
const DISPATCH: &str = "dispatch";
const CANCEL_CHILD: &str = "cancel_child";
const SEND_MESSAGE: &str = "send_message";
const REPORT: &str = "report";
const ASK_USER: &str = "ask_user";
const SET_STEPS: &str = "set_steps";
const NAME_TASK: &str = "name_task";
const TEAM_OPTIONS: &str = "team_options";
const READ_CHECK_OUTPUT: &str = "read_check_output";
const DECIDE_COMPACTION: &str = "decide_compaction";
const PROPOSE_REPO_COMMANDS: &str = "propose_repo_commands";

// JSON-RPC 2.0 error codes.
const PARSE_ERROR: i64 = -32700;
const INVALID_REQUEST: i64 = -32600;
const METHOD_NOT_FOUND: i64 = -32601;
const INVALID_PARAMS: i64 = -32602;

/// Told to the agent's client when it connects.
const INSTRUCTIONS: &str = "Calin's own tools for the agent of one session. Use attach_repo to \
    work in a repository that is not attached to the session yet, and list_repos to see which \
    repositories exist. As the lead, call link_pull_request before delegating a PR review the \
    user requested, or for a PR this task opened that is not linked. Use dispatch to hand an independent piece of work to a child session, \
    cancel_child to stop at once a child of yours whose work is no longer needed, report (in a child session) to hand the result back, send_message for a note to another \
    agent or to the user, ask_user when only the user can decide, and set_steps (as the lead) to \
    show the user the steps of the task, and team_options for the roles, runners, models, limits and spend you choose children by. As the lead, call name_task once, first thing on your \
    first turn, to give the task a short title. When you change how a repo installs, builds or \
    cleans (a Makefile, package.json scripts, build configuration), call propose_repo_commands. \
    Messages that start with [Calin] are deliveries from Calin (a report, a note, an answer), not from the user.";

/// Whether a request came straight from this machine, where the agents run
/// (remote-access spec, section 1): a loopback peer and no forwarding
/// header. Agents are given a loopback URL, so the Host is loopback too; a
/// proxy that passes the public name on fails that as well.
fn came_straight_from_loopback(extensions: &Extensions, headers: &HeaderMap) -> bool {
    let loopback_peer = peer_ip(extensions).is_some_and(|peer| peer.to_canonical().is_loopback());
    let loopback_host = headers
        .get(HOST)
        .and_then(|host| host.to_str().ok())
        .is_some_and(is_loopback_authority);
    // A loopback stand-in for a private address (127.0.0.2) passes both
    // checks above: through a private origin is never straight from here.
    let private = extensions.get::<ThroughPrivateOrigin>().is_some()
        || extensions.get::<PrivateArrival>().is_some();
    loopback_peer && loopback_host && !private && !is_forwarded(headers)
}

pub(crate) async fn call(
    State(state): State<AppState>,
    Path(token): Path<String>,
    request: Parts,
    body: Bytes,
) -> Response {
    // The token is the whole credential: without a running agent behind it
    // there is nothing here. Neither is there for a request from elsewhere,
    // which gets the very same answer.
    let agent = Some(())
        .filter(|()| came_straight_from_loopback(&request.extensions, &request.headers))
        .and_then(|()| state.manager.agent_for_token(&token));
    let Some(agent) = agent else {
        return ApiFailure::new(StatusCode::NOT_FOUND, "unknown tool endpoint").into_response();
    };
    let message: Value = match serde_json::from_slice(&body) {
        Ok(message) => message,
        Err(_) => return invalid(PARSE_ERROR, "the body is not JSON"),
    };
    let (id, method, params) = match parse_request(&message) {
        Ok(request) => request,
        Err(not_a_request) => return not_a_request.into_response(),
    };
    let outcome = run_method(&state, &agent, method, params).await;
    let reply = match outcome {
        Ok(result) => json!({ "jsonrpc": "2.0", "id": id, "result": result }),
        Err((code, message)) => {
            json!({ "jsonrpc": "2.0", "id": id, "error": { "code": code, "message": message } })
        }
    };
    Json(reply).into_response()
}

/// A JSON message that is not a request to answer.
enum NotARequest {
    /// A notification, or a response to a request this server never makes:
    /// acknowledged, never answered.
    Acknowledged,
    /// Not one JSON-RPC message.
    Invalid,
}

impl IntoResponse for NotARequest {
    fn into_response(self) -> Response {
        match self {
            Self::Acknowledged => StatusCode::ACCEPTED.into_response(),
            Self::Invalid => invalid(INVALID_REQUEST, "expected one JSON-RPC message"),
        }
    }
}

/// The id, method and params of a request.
fn parse_request(message: &Value) -> Result<(&Value, &str, &Value), NotARequest> {
    // Batches left the protocol in 2025-06-18; nothing sends them here.
    let Some(method) = message.get("method").and_then(Value::as_str) else {
        if message.is_object() && message.get("id").is_some() {
            return Err(NotARequest::Acknowledged);
        }
        return Err(NotARequest::Invalid);
    };
    let Some(id) = message.get("id").filter(|id| !id.is_null()) else {
        return Err(NotARequest::Acknowledged);
    };
    Ok((id, method, message.get("params").unwrap_or(&Value::Null)))
}

async fn run_method(
    state: &AppState,
    agent: &AgentRef,
    method: &str,
    params: &Value,
) -> Result<Value, (i64, String)> {
    match method {
        "initialize" => Ok(initialize(params)),
        "ping" => Ok(json!({})),
        "tools/list" => Ok(
            json!({ "tools": tools(state.manager.is_root_planner(agent), state.manager.check_output_enabled(agent).await) }),
        ),
        "tools/call" => call_tool(state, agent, params).await,
        _ => Err((METHOD_NOT_FOUND, format!("method not found: {method}"))),
    }
}

/// A message that cannot be answered by id: the transport says so.
fn invalid(code: i64, message: &str) -> Response {
    let reply = json!({
        "jsonrpc": "2.0", "id": null, "error": { "code": code, "message": message },
    });
    (StatusCode::BAD_REQUEST, Json(reply)).into_response()
}

fn initialize(params: &Value) -> Value {
    let wanted = params.get("protocolVersion").and_then(Value::as_str);
    // The client's revision when this endpoint speaks it, else the newest it does.
    let version = wanted
        .filter(|wanted| VERSIONS.contains(wanted))
        .unwrap_or(VERSIONS[0]);
    json!({
        "protocolVersion": version,
        "capabilities": { "tools": {} },
        "serverInfo": { "name": "calin", "version": env!("CARGO_PKG_VERSION") },
        "instructions": INSTRUCTIONS,
    })
}

/// The tool definitions. The descriptions are written for a model: they say
/// when to call the tool, not how it is built.
fn tools(planner: bool, check_output: bool) -> Value {
    let mut list = json!([
        {
            "name": LIST_REPOS,
            "description": "List every git repository Calin knows on this machine: its name, \
                whether it is already attached to your session (and at which path), and \
                whether it can be attached. Call this when you need a repository and are not \
                sure of its name.",
            "inputSchema": {
                "type": "object",
                "properties": {},
                "additionalProperties": false,
            },
        },
        {
            "name": ATTACH_REPO,
            "description": "Attach a repository to your session so that you can work in it, \
                and get the absolute path to work in. Call this whenever the task needs a \
                repository that is not attached yet, instead of searching the disk for a \
                clone or cloning it yourself. It can take a while when the repository has \
                a setup command.",
            "inputSchema": {
                "type": "object",
                "properties": {
                    "name": {
                        "type": "string",
                        "description": "The repository's name, as list_repos shows it.",
                    },
                    "mode": {
                        "type": "string",
                        "enum": ["write", "read"],
                        "description": "write (the default): a private git worktree on this \
                            session's branch, which you may edit. read: the user's own \
                            checkout, for reading only. A repository attached read can be \
                            attached again with write when you need to edit it.",
                    },
                },
                "required": ["name"],
                "additionalProperties": false,
            },
        },
        {
            "name": LINK_PULL_REQUEST,
            "description": "Only the task's lead can link a pull request to the root session. \
                Use it when the user explicitly asks for a review, or for a pull request this \
                task opened that Calin did not link by itself. Give either url or both repo and \
                number. The base repo must be in the catalog. Repeating the call keeps the \
                existing link. Nothing changes on GitHub.",
            "inputSchema": {
                "type": "object",
                "properties": {
                    "url": { "type": "string", "description": "https://github.com/owner/repo/pull/123" },
                    "repo": { "type": "string", "description": "Base repo name from list_repos or GitHub owner/repo." },
                    "number": { "type": "integer", "minimum": 1, "maximum": u32::MAX },
                },
                "additionalProperties": false,
            },
        },
        {
            "name": DISPATCH,
            "description": "Start a child session: another agent that works on its own, with \
                a fresh context, on its own branch of each repository it is given (the \
                branch starts at your current commit there). Use it for an independent \
                piece of work that can proceed in parallel with yours, or that needs a fresh \
                context. The child knows nothing of this conversation, so the brief must \
                stand on its own. It returns the child's id at once; the child's report is \
                delivered to you later as a message, in your turn or as the start of the next, so after \
                dispatching finish what you can do yourself and end your turn instead of \
                waiting or polling. How many children run at a time, and which roles may \
                dispatch, is in Your team in your system prompt. Uncommitted changes in your worktree are not given to the child: \
                commit first if it needs them.",
            "inputSchema": {
                "type": "object",
                "properties": {
                    "title": {
                        "type": "string",
                        "description": "A short name for the child session, on one line. \
                            It also names the child's branch.",
                    },
                    "brief": {
                        "type": "string",
                        "description": "Everything the child needs to do the work without \
                            asking: the goal, the files or areas involved, constraints, \
                            what done looks like, and what to report back.",
                    },
                    "repos": {
                        "type": "array",
                        "items": { "type": "string" },
                        "description": "Names of the repositories to give the child: a \
                            subset of the repositories attached to your session in write \
                            mode. All of those when omitted.",
                    },
                    "role": {
                        "type": "string",
                        "description": "The child's role from Calin's settings, for example \
                            `coder`, `reviewer` or `tester`: it gives the child the role's \
                            instructions, and its runner, model and effort unless you name \
                            them here. An unknown role is refused with the list of roles.",
                    },
                    "runner": {
                        "type": "string",
                        "description": "The agent CLI the child runs on, for example `claude` \
                            or `codex`, to have another agent do or review the work. Yours \
                            when omitted.",
                    },
                    "model": {
                        "type": "string",
                        "description": "The model the child runs on. Yours when omitted and \
                            the runner is yours, else that runner's default.",
                    },
                    "effort": {
                        "type": "string",
                        "enum": ["low", "medium", "high", "xhigh"],
                        "description": "How hard the child thinks: more effort for hard \
                            design or review, less for mechanical work. Yours when omitted \
                            and the runner is yours, else that runner's default.",
                    },
                },
                "required": ["title", "brief"],
                "additionalProperties": false,
            },
        },
        {
            "name": CANCEL_CHILD,
            "description": "Cancel, at once, a child session you dispatched that is still at \
                work: its agent stops, so do the sessions it dispatched that are still at \
                work, and its report (cancelled, with its branch names) is delivered to you \
                like any child's. What it committed stays on its branch. Use it when the \
                child's work is no longer needed or went the wrong way; to change what a \
                child does, send it a note instead. Refused for a child that already came \
                to rest or is over, and for any session you did not dispatch yourself.",
            "inputSchema": {
                "type": "object",
                "properties": {
                    "session_id": {
                        "type": "string",
                        "description": "The child's id, as dispatch returned it.",
                    },
                },
                "required": ["session_id"],
                "additionalProperties": false,
            },
        },
        {
            "name": SEND_MESSAGE,
            "description": "Send a note, or a question, to another participant: `parent` \
                (the agent that dispatched this session, when it is a child session), the id \
                of any other session of your team (a child you dispatched, a sibling \
                dispatched by the same parent, or the root session), or `user`. A message to \
                an agent is delivered as its next input and may start a turn there; with \
                `question` it is marked as a question, which that agent answers with \
                send_message to you. A note to the user only shows in the transcript and \
                does not wait for an answer: use ask_user to ask the user. A child's final \
                result goes through report, not through this.",
            "inputSchema": {
                "type": "object",
                "properties": {
                    "to": {
                        "type": "string",
                        "description": "`parent`, `user`, or the id of a session of your team \
                            (as dispatch returned it, or as a message from it names it).",
                    },
                    "text": { "type": "string", "description": "The note or the question." },
                    "question": {
                        "type": "boolean",
                        "description": "True for a question to another agent, which it \
                            answers with send_message. Not for `user`.",
                    },
                },
                "required": ["to", "text"],
                "additionalProperties": false,
            },
        },
        {
            "name": REPORT,
            "description": "In a child session only: hand your result to the agent that \
                dispatched you. Call it once when your work is done or you cannot go on, \
                with what you did, what you verified and what is left open, then end your \
                turn. Commit your work first: the report is delivered with your branch \
                names, and only commits can be merged from them.",
            "inputSchema": {
                "type": "object",
                "properties": {
                    "summary": {
                        "type": "string",
                        "description": "The result, written for an agent that has not \
                            seen your work.",
                    },
                },
                "required": ["summary"],
                "additionalProperties": false,
            },
        },
        {
            "name": ASK_USER,
            "description": "Ask the user a question when you are blocked on a decision only \
                they can make: a choice between real alternatives, something only they \
                know, or their consent to something that cannot be undone. The session \
                waits for them. The tool returns at once and you must then end your turn: \
                the answer arrives as your next message. One question at a time. Do not \
                use it for what you can find out or decide yourself.",
            "inputSchema": {
                "type": "object",
                "properties": {
                    "question": {
                        "type": "string",
                        "description": "The question, with what the user needs to know to \
                            answer it.",
                    },
                    "options": {
                        "type": "array",
                        "items": { "type": "string" },
                        "description": "Suggested answers, when there are natural choices. \
                            The user may still answer in their own words.",
                    },
                },
                "required": ["question"],
                "additionalProperties": false,
            },
        },
        {
            "name": SET_STEPS,
            "description": "As the lead of the task (not in a child session): declare its \
                steps, so the user sees where the work stands. Call it once you have a plan, \
                then again whenever a step starts, ends, fails or waits on the user. Always \
                send the whole list, in order; a step keeps its timing as long as its title \
                stays the same. Include todos for the work in each active step. Keep each id \
                stable within its step and reuse it only for the same action. Set done for \
                agent items. Only the user checks manual items. If manual items block a step, \
                mark them blocking, set the step to needs_user and wait for Calin to resume you. \
                Calin refuses to mark all steps done while any team session is still at work \
                and names the sessions that are still working.",
            "inputSchema": {
                "type": "object",
                "properties": {
                    "steps": {
                        "type": "array",
                        "maxItems": 50,
                        "items": {
                            "type": "object",
                            "properties": {
                                "title": {
                                    "type": "string",
                                    "description": "One short line, for example `Implement \
                                        the export route`.",
                                },
                                "state": {
                                    "type": "string",
                                    "enum": ["pending", "running", "done", "failed", "needs_user"],
                                },
                                "detail": {
                                    "type": "string",
                                    "description": "Optional: what is happening or what went \
                                        wrong, in a sentence or two.",
                                },
                                "todos": {
                                    "type": "array",
                                    "items": {
                                        "oneOf": [
                                            todo_schema("agent", "done"),
                                            todo_schema("manual", "blocking"),
                                        ],
                                    },
                                },
                            },
                            "required": ["title", "state"],
                            "additionalProperties": false,
                        },
                    },
                },
                "required": ["steps"],
                "additionalProperties": false,
            },
        },
        {
            "name": READ_CHECK_OUTPUT,
            "description": "Read up to 4096 bytes of a saved workflow check from this session. Use the id in its preview and a byte offset. Stop when the next offset equals the total.",
            "inputSchema": {
                "type": "object",
                "properties": {
                    "id": { "type": "string" },
                    "offset": { "type": "integer", "minimum": 0 },
                    "limit": { "type": "integer", "minimum": 1, "maximum": calin_core::SessionManager::CHECK_OUTPUT_PAGE },
                },
                "required": ["id", "offset"],
                "additionalProperties": false,
            },
        },
        {
            "name": TEAM_OPTIONS,
            "description": "What you choose a child by, as it is now: each role with its \
                description and hint, each runner with its models and current limits, and \
                what each session of your team has spent so far and where it stands. Call it \
                before a round of dispatches when limits or spend matter; your system prompt \
                has the same list as it was when you started.",
            "inputSchema": {
                "type": "object",
                "properties": {},
                "additionalProperties": false,
            },
        },
        {
            "name": DECIDE_COMPACTION,
            "description": "Respond to a context suggestion for yourself or a descendant. Compact only when safe to summarize older messages. Calin waits for the turn to finish. Defer keeps the choice open. Decline dismisses this suggestion.",
            "inputSchema": {
                "type": "object",
                "properties": {
                    "session_id": { "type": "string", "description": "Session id from the suggestion." },
                    "decision": { "type": "string", "enum": ["compact", "defer", "decline"] },
                },
                "required": ["session_id", "decision"],
                "additionalProperties": false,
            },
        },
        {
            "name": NAME_TASK,
            "description": "As the lead of the task (not in a child session): give the task \
                the short title the user sees in lists and tabs. Call it once, first thing on \
                your first turn, with a summary of what the user asked for. A title the user \
                chose, or the title of the task's issue, is kept as it is.",
            "inputSchema": {
                "type": "object",
                "properties": {
                    "title": {
                        "type": "string",
                        "maxLength": 60,
                        "description": "One line of at most 60 characters that says what the \
                            task is, for example `Export invoices as CSV`. No final period.",
                    },
                },
                "required": ["title"],
                "additionalProperties": false,
            },
        },
        {
            "name": PROPOSE_REPO_COMMANDS,
            "description": "Propose new commands for a repository: `setup` (run in each new \
                worktree before the agent starts), `checks` (validate a change) or `clean` \
                (run in a worktree when its task is archived, before Calin deletes its \
                build folders). Call it when you change how the repository installs, builds \
                or cleans, for example its Makefile, its package.json scripts or its build \
                configuration. Nothing is changed: the user sees the proposal in Calin's \
                Settings and accepts or rejects it. A `clean` must delete only what a build \
                or an install makes again, never a tracked file. Give only the commands you \
                propose to change; an empty string or list proposes removing one.",
            "inputSchema": {
                "type": "object",
                "properties": {
                    "repo": {
                        "type": "string",
                        "description": "The repository's name, as list_repos shows it.",
                    },
                    "setup": { "type": "string", "description": "One shell command, one line." },
                    "checks": {
                        "type": "array",
                        "items": { "type": "string" },
                        "description": "Shell commands, one line each, run in order.",
                    },
                    "clean": { "type": "string", "description": "One shell command, one line." },
                    "reason": {
                        "type": "string",
                        "description": "Why, in a sentence or two, for the user who decides.",
                    },
                },
                "required": ["repo", "reason"],
                "additionalProperties": false,
            },
        },
    ]);
    if let Some(tools) = list.as_array_mut() {
        tools.retain(|tool| {
            (planner || tool["name"] != DECIDE_COMPACTION)
                && (check_output || tool["name"] != READ_CHECK_OUTPUT)
        });
    }
    list
}

/// Runs a tool. A tool that cannot do what was asked still answers, with
/// `isError` and words the model can act on; only a call that names no tool
/// of this server is a protocol error.
async fn call_tool(
    state: &AppState,
    agent: &AgentRef,
    params: &Value,
) -> Result<Value, (i64, String)> {
    let name = params
        .get("name")
        .and_then(Value::as_str)
        .unwrap_or_default();
    let arguments = params.get("arguments").unwrap_or(&Value::Null);
    let mut outcome = match name {
        LIST_REPOS => list_repos(state, agent).await,
        ATTACH_REPO => attach_repo(state, agent, arguments).await,
        LINK_PULL_REQUEST => link_pull_request(state, agent, arguments).await,
        DISPATCH => dispatch(state, agent, arguments).await,
        CANCEL_CHILD => cancel_child(state, agent, arguments).await,
        SEND_MESSAGE => send_message(state, agent, arguments).await,
        REPORT => report(state, agent, arguments).await,
        ASK_USER => ask_user(state, agent, arguments).await,
        SET_STEPS => set_steps(state, agent, arguments).await,
        NAME_TASK => name_task(state, agent, arguments).await,
        TEAM_OPTIONS => team_options(state, agent).await,
        READ_CHECK_OUTPUT if state.manager.check_output_enabled(agent).await => {
            read_check_output(state, agent, arguments).await
        }
        DECIDE_COMPACTION => decide_compaction(state, agent, arguments).await,
        PROPOSE_REPO_COMMANDS => propose_repo_commands(state, agent, arguments).await,
        _ => return Err((INVALID_PARAMS, format!("unknown tool: {name}"))),
    };
    if let Ok(text) = &mut outcome {
        for note in state.manager.take_compaction_suggestions(agent) {
            text.push_str("\n\n");
            text.push_str(&note);
        }
    }
    Ok(tool_result(outcome))
}

/// A tool's answer as the protocol carries it: its text, and whether it
/// is an error.
fn tool_result(outcome: Result<String, String>) -> Value {
    let (text, is_error) = match outcome {
        Ok(text) => (text, false),
        Err(text) => (text, true),
    };
    json!({ "content": [{ "type": "text", "text": text }], "isError": is_error })
}

/// What went wrong, for the model. A refusal says why in its own words;
/// anything else is the server's fault and is only logged.
fn failure(err: calin_core::Error) -> String {
    if err.is_refusal() {
        return err.to_string();
    }
    tracing::error!(%err, "a tool call failed");
    "Calin could not do this because of an internal error. Tell the user.".to_owned()
}

fn mode_name(mode: RepoMode) -> &'static str {
    match mode {
        RepoMode::Write => "write",
        RepoMode::Read => "read",
        RepoMode::Live => "live",
    }
}

async fn list_repos(state: &AppState, agent: &AgentRef) -> Result<String, String> {
    let repos = state.manager.agent_repos(agent).await.map_err(failure)?;
    if repos.is_empty() {
        return Ok("Calin knows no repository on this machine yet.".to_owned());
    }
    let mut text = String::from("Repositories Calin knows:\n");
    for AgentRepo { repo, attached } in repos {
        let state = match attached {
            Some(attached) => {
                let primary = if attached.primary { ", primary" } else { "" };
                let mode = mode_name(attached.mode);
                format!(
                    "attached to this session ({mode}{primary}) at {}",
                    attached.path
                )
            }
            None if repo.available => "not attached; call attach_repo to work in it".to_owned(),
            None if repo.cloning => "being cloned; not ready to attach yet".to_owned(),
            None => "not cloned on this machine; the user has to clone it in Calin \
                     before it can be attached"
                .to_owned(),
        };
        text.push_str(&format!("- {}: {state}\n", repo.name));
    }
    Ok(text)
}

async fn attach_repo(
    state: &AppState,
    agent: &AgentRef,
    arguments: &Value,
) -> Result<String, String> {
    let name = arguments.get("name").and_then(Value::as_str).map(str::trim);
    let Some(name) = name.filter(|name| !name.is_empty()) else {
        return Err("attach_repo needs the repository's name in `name`.".to_owned());
    };
    let mode = mode_argument(arguments)?;
    let attached = state.manager.agent_attach_repo(agent, name, mode).await;
    let repo = attached.map_err(|err| match err {
        calin_core::Error::Missing(_) => {
            format!("No repository is named {name}. Call list_repos to see the names.")
        }
        other => failure(other),
    })?;
    Ok(attached_text(repo))
}

async fn link_pull_request(
    state: &AppState,
    agent: &AgentRef,
    arguments: &Value,
) -> Result<String, String> {
    let target = serde_json::from_value(arguments.clone()).map_err(|_| {
        "link_pull_request needs only `url` or both `repo` and a positive integer `number`."
            .to_owned()
    })?;
    let link = state
        .manager
        .agent_link_pull_request(agent, target)
        .await
        .map_err(failure)?;
    Ok(format!("Linked {} to this session.", link.url))
}

/// `attach_repo`'s optional `mode`: `write` or `read`.
fn mode_argument(arguments: &Value) -> Result<Option<RepoMode>, String> {
    match arguments.get("mode") {
        None | Some(Value::Null) => Ok(None),
        Some(Value::String(mode)) if mode == "write" => Ok(Some(RepoMode::Write)),
        Some(Value::String(mode)) if mode == "read" => Ok(Some(RepoMode::Read)),
        Some(other) => Err(format!(
            "`mode` must be \"write\" or \"read\", not {other}."
        )),
    }
}

/// Where the model works in a repository it just attached.
fn attached_text(repo: SessionRepo) -> String {
    match repo.mode {
        RepoMode::Read => format!(
            "Attached {} read-only. Read it at: {}\nEdits there are refused: to edit it, \
             call attach_repo again with mode write.",
            repo.name, repo.path
        ),
        _ => format!(
            "Attached {} in {} mode. Work in it at: {}\nIt is a git worktree on this \
             session's branch{}. Edit the repository only there, never in the user's own \
             checkout.",
            repo.name,
            mode_name(repo.mode),
            repo.path,
            repo.branch
                .map(|branch| format!(" ({branch})"))
                .unwrap_or_default()
        ),
    }
}

/// A required text argument: `Err` with what to tell the model when it is
/// absent, not a string or blank.
fn text_argument<'a>(arguments: &'a Value, tool: &str, key: &str) -> Result<&'a str, String> {
    match arguments.get(key).and_then(Value::as_str).map(str::trim) {
        Some(text) if !text.is_empty() => Ok(text),
        _ => Err(format!("{tool} needs `{key}`: a string that is not blank.")),
    }
}

/// An optional list of strings. `Err` when the argument is anything else.
fn list_argument(arguments: &Value, key: &str) -> Result<Option<Vec<String>>, String> {
    let wrong = || format!("`{key}` must be a list of strings.");
    match arguments.get(key) {
        None | Some(Value::Null) => Ok(None),
        Some(Value::Array(items)) => items
            .iter()
            .map(|item| item.as_str().map(str::to_owned).ok_or_else(wrong))
            .collect::<Result<Vec<String>, String>>()
            .map(Some),
        Some(_) => Err(wrong()),
    }
}

/// An optional text argument; anything but a string is as good as absent.
fn optional_text(arguments: &Value, key: &str) -> Option<String> {
    arguments
        .get(key)
        .and_then(Value::as_str)
        .map(str::to_owned)
}

fn status_name(status: calin_proto::SessionStatus) -> String {
    format!("{status:?}").to_lowercase()
}

async fn dispatch(state: &AppState, agent: &AgentRef, arguments: &Value) -> Result<String, String> {
    let title = text_argument(arguments, DISPATCH, "title")?;
    let brief = text_argument(arguments, DISPATCH, "brief")?;
    let repos = list_argument(arguments, "repos")?;
    let spec = ChildSpec {
        runner: optional_text(arguments, "runner"),
        model: optional_text(arguments, "model"),
        effort: effort_argument(arguments)?,
        role: optional_text(arguments, "role"),
    };
    let dispatched = state
        .manager
        .agent_dispatch_on(agent, title, brief, repos, spec);
    let dispatched = dispatched.await.map_err(failure)?;
    let on = match &dispatched.session.model {
        Some(model) => format!("{} · {model}", dispatched.session.runner),
        None => dispatched.session.runner.clone(),
    };
    let mut text = format!(
        "Dispatched child session \"{}\" (id {}) on {on}.\n",
        dispatched.session.title, dispatched.session.id
    );
    if dispatched.repos.is_empty() {
        text.push_str("It was given no repository: it works in an empty folder of its own.\n");
    } else {
        let starts: Vec<String> = dispatched
            .repos
            .iter()
            .map(|repo| format!("{} (commit {})", repo.name, short(&repo.commit)))
            .collect();
        text.push_str(&format!(
            "It works on a branch of its own that starts at your current commit in: {}.\n",
            starts.join(", ")
        ));
    }
    let dirty: Vec<&str> = dispatched
        .repos
        .iter()
        .filter(|repo| repo.dirty)
        .map(|repo| repo.name.as_str())
        .collect();
    if !dirty.is_empty() {
        text.push_str(&format!(
            "Note: your worktree of {} has uncommitted changes. The child does not have \
             them, because it started from your last commit. If it needs them, commit them \
             and tell the child with send_message to merge your branch; next time, commit \
             before you dispatch.\n",
            dirty.join(", ")
        ));
    }
    text.push_str(
        "Its report will be delivered to you as a message when it finishes. Do not wait or \
         poll for it: finish what you can do yourself, then end your turn.",
    );
    Ok(text)
}

/// `dispatch`'s optional `effort`.
fn effort_argument(arguments: &Value) -> Result<Option<Effort>, String> {
    match arguments.get("effort") {
        None | Some(Value::Null) => Ok(None),
        Some(effort) => serde_json::from_value(effort.clone())
            .map(Some)
            .map_err(|_| {
                format!(
                    "`effort` must be \"low\", \"medium\", \"high\" or \"xhigh\", not {effort}."
                )
            }),
    }
}

/// A commit id, as short as people write them.
fn short(commit: &str) -> &str {
    commit.get(..10).unwrap_or(commit)
}

async fn cancel_child(
    state: &AppState,
    agent: &AgentRef,
    arguments: &Value,
) -> Result<String, String> {
    let child = text_argument(arguments, CANCEL_CHILD, "session_id")?;
    let cancelled = state.manager.agent_cancel_child(agent, child).await;
    cancelled.map_err(failure)?;
    Ok(
        "Cancelled. The child and the sessions it still had at work have stopped. Its report \
         (cancelled) is delivered to you as a message, with its branch names."
            .to_owned(),
    )
}

async fn send_message(
    state: &AppState,
    agent: &AgentRef,
    arguments: &Value,
) -> Result<String, String> {
    let to = text_argument(arguments, SEND_MESSAGE, "to")?;
    let text = text_argument(arguments, SEND_MESSAGE, "text")?;
    let question = match arguments.get("question") {
        None | Some(Value::Null) => false,
        Some(Value::Bool(question)) => *question,
        Some(_) => return Err("`question` must be true or false.".to_owned()),
    };
    let sent = state
        .manager
        .agent_send_message(agent, to, text, question)
        .await;
    Ok(match sent.map_err(failure)? {
        NoteOutcome::Shown => "Noted for the user. It shows in the transcript; the user is not \
            asked to answer. Use ask_user when you need an answer."
            .to_owned(),
        NoteOutcome::Delivered => {
            "Sent. It is delivered to that agent as its next input.".to_owned()
        }
        NoteOutcome::Unread(status) => format!(
            "Recorded, but that session is {}: nobody will act on the note.",
            status_name(status)
        ),
    })
}

async fn report(state: &AppState, agent: &AgentRef, arguments: &Value) -> Result<String, String> {
    let summary = text_argument(arguments, REPORT, "summary")?;
    let kept = state.manager.agent_report(agent, summary).await;
    kept.map_err(failure)?;
    Ok(
        "Recorded. It is delivered to the agent that dispatched you, with your branch names, \
         when this turn ends. End your turn now."
            .to_owned(),
    )
}

fn todo_schema(kind: &str, flag: &str) -> Value {
    json!({
        "type": "object",
        "properties": {
            "kind": { "type": "string", "const": kind },
            "id": { "type": "string" },
            "text": { "type": "string" },
            (flag): { "type": "boolean" },
        },
        "required": ["kind", "id", "text", flag],
        "additionalProperties": false,
    })
}

async fn set_steps(
    state: &AppState,
    agent: &AgentRef,
    arguments: &Value,
) -> Result<String, String> {
    let steps = arguments.get("steps").cloned().unwrap_or(Value::Null);
    let steps: Vec<Step> = serde_json::from_value(steps).map_err(|_| {
        "set_steps needs `steps`: a list of objects with `title`, `state` (pending, running, \
         done, failed or needs_user), optional `detail` and optional `todos`. Each todo needs \
         `id`, `text`, and either kind agent with `done` or kind manual with `blocking`."
            .to_owned()
    })?;
    let count = steps.len();
    let kept = state.manager.agent_set_steps(agent, steps).await;
    kept.map_err(failure)?;
    Ok(format!("Recorded {count} steps. The user sees them now."))
}

async fn read_check_output(
    state: &AppState,
    agent: &AgentRef,
    arguments: &Value,
) -> Result<String, String> {
    let id = text_argument(arguments, READ_CHECK_OUTPUT, "id")?;
    let offset = arguments["offset"]
        .as_u64()
        .ok_or("Expected a non-negative byte offset")?;
    let limit = match arguments.get("limit") {
        None => calin_core::SessionManager::CHECK_OUTPUT_PAGE,
        Some(value) => value
            .as_u64()
            .and_then(|n| usize::try_from(n).ok())
            .ok_or("Expected a byte count")?,
    };
    state
        .manager
        .read_check_output(agent, id, offset, limit)
        .await
        .map_err(str::to_owned)
}

async fn team_options(state: &AppState, agent: &AgentRef) -> Result<String, String> {
    state
        .manager
        .agent_team_options(agent)
        .await
        .map_err(failure)
}

async fn decide_compaction(
    state: &AppState,
    agent: &AgentRef,
    arguments: &Value,
) -> Result<String, String> {
    let target = text_argument(arguments, DECIDE_COMPACTION, "session_id")?;
    let (decision, reply) = match text_argument(arguments, DECIDE_COMPACTION, "decision")? {
        "compact" => (
            CompactionDecision::Compact,
            "Requested compaction at a safe turn boundary.",
        ),
        "defer" => (
            CompactionDecision::Defer,
            "Deferred. You can decide again later.",
        ),
        "decline" => (CompactionDecision::Decline, "Dismissed this suggestion."),
        _ => return Err("Choose compact, defer or decline.".into()),
    };
    state
        .manager
        .agent_decide_compaction(agent, target, decision)
        .await
        .map_err(failure)?;
    Ok(reply.to_owned())
}

async fn name_task(
    state: &AppState,
    agent: &AgentRef,
    arguments: &Value,
) -> Result<String, String> {
    let title = text_argument(arguments, NAME_TASK, "title")?;
    let named = state.manager.agent_name_task(agent, title).await;
    Ok(if named.map_err(failure)? {
        "The task has this title now. Carry on with the work."
    } else {
        "The task keeps the title it has: the user or its issue chose it. Carry on with the work."
    }
    .to_owned())
}

async fn ask_user(state: &AppState, agent: &AgentRef, arguments: &Value) -> Result<String, String> {
    let question = text_argument(arguments, ASK_USER, "question")?;
    let options = list_argument(arguments, "options")?.unwrap_or_default();
    let asked = state.manager.agent_ask_user(agent, question, options).await;
    let id = asked.map_err(failure)?;
    Ok(format!(
        "The question was put to the user (question {id}). End your turn now: the answer \
         arrives as your next message."
    ))
}

async fn propose_repo_commands(
    state: &AppState,
    agent: &AgentRef,
    arguments: &Value,
) -> Result<String, String> {
    let repo = text_argument(arguments, PROPOSE_REPO_COMMANDS, "repo")?;
    let reason = text_argument(arguments, PROPOSE_REPO_COMMANDS, "reason")?;
    let mut edits = Vec::new();
    for (key, name) in [
        (RepoCommandKey::Setup, "setup"),
        (RepoCommandKey::Clean, "clean"),
    ] {
        match arguments.get(name) {
            None | Some(Value::Null) => {}
            Some(Value::String(command)) => edits.push((key, vec![command.clone()])),
            Some(_) => return Err(format!("`{name}` must be a string.")),
        }
    }
    if let Some(checks) = list_argument(arguments, "checks")? {
        edits.push((RepoCommandKey::Checks, checks));
    }
    edits.sort_by_key(|(key, _)| *key);
    let proposed = state
        .manager
        .agent_propose_repo_commands(agent, repo, edits, reason)
        .await;
    proposed.map_err(failure)?;
    Ok(format!(
        "Proposed. Nothing changed yet: the user reviews it in Calin's Settings → Projects and \
         accepts or rejects it. Carry on with the work; do not edit {repo}'s entry in \
         repos.yaml yourself."
    ))
}
