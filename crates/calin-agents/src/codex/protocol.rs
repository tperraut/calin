//! Codex's app-server protocol (JSON-RPC 2.0, one message per line), as far
//! as Calin reads and writes it.
//!
//! [`Codex`] opens a thread in the agent's working directory, starts one turn
//! per user message and turns the server's notifications into
//! [`RunnerOutput`]s. Approval requests become permission requests. It does
//! no I/O, so recorded transcripts replay through it unchanged. What is
//! handled here was recorded from codex-cli 0.172.0 to 0.179.0 (see
//! `fixtures/codex/`) or read from the schema that CLI prints, as each
//! comment says.

mod background;
mod tokens;

use std::collections::{HashMap, HashSet};
use std::path::{Path, PathBuf};

use calin_proto::{
    Effort, EventBody, Item, ItemContent, ItemDelta, ItemStatus, LimitWindow, PermissionDecision,
    PermissionMode, PermissionRequest, PlanEntry, PlanStatus, ToolKind,
};
use serde_json::{Value, json};

use crate::process::{Protocol, Reply};
use crate::runner::{
    COMMAND_ROLE, DirGrant, LimitReached, PermissionAsk, Retry, RunnerOutput, StartParams,
    SubagentStart, TokenTotals, ToolAccess, event, event_of, one_line,
};

use background::Subagents;
use tokens::TokenMeter;

/// The name the orchestrator's tool server gets in the thread's config.
pub(crate) const TOOL_SERVER: &str = "calin";

/// An error shown in the transcript is a line or two, not a dump.
const ERROR_CHARS: usize = 500;

/// What stands for the tool endpoint wherever Codex would echo it.
const REDACTED: &str = "<calin tool endpoint>";

/// JSON-RPC: the method is unknown to this client.
const METHOD_NOT_FOUND: i64 = -32601;

/// What Codex calls the two windows of a ChatGPT plan, by length in minutes,
/// named the way the Claude runner names its own.
const WINDOW_NAMES: [(i64, &str); 2] = [(300, "five_hour"), (10_080, "seven_day")];

/// How the agent starts: the parts of [`StartParams`] the protocol needs.
#[derive(Clone, Default)]
pub(crate) struct Opening {
    pub cwd: PathBuf,
    pub add_dirs: Vec<PathBuf>,
    pub mode: PermissionMode,
    pub model: Option<String>,
    pub effort: Option<Effort>,
    pub resume: Option<String>,
    pub reported_tokens: TokenTotals,
    pub tool_endpoint: Option<String>,
    pub system_prompt: Option<String>,
}

/// The endpoint holds the agent's token, which must never reach a log.
impl std::fmt::Debug for Opening {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.debug_struct("Opening")
            .field("cwd", &self.cwd)
            .field("add_dirs", &self.add_dirs)
            .field("mode", &self.mode)
            .field("model", &self.model)
            .field("effort", &self.effort)
            .field("resume", &self.resume)
            .field("reported_tokens", &self.reported_tokens)
            .field(
                "tool_endpoint",
                &self.tool_endpoint.as_ref().map(|_| REDACTED),
            )
            .field("system_prompt", &self.system_prompt)
            .finish()
    }
}

impl Opening {
    pub(crate) fn of(params: &StartParams, model: Option<String>) -> Self {
        Self {
            cwd: params.cwd.clone(),
            add_dirs: params.add_dirs.clone(),
            mode: params.permission_mode,
            model,
            effort: params.effort,
            resume: params.resume.clone(),
            reported_tokens: params.reported_tokens,
            tool_endpoint: params.tool_endpoint.clone(),
            system_prompt: params.system_prompt.clone().filter(|text| !text.is_empty()),
        }
    }
}

/// A request this client sent and waits an answer for.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
enum Call {
    Initialize,
    Thread,
    Compact,
    Turn,
    Interrupt,
}

/// An approval request the server waits on.
#[derive(Debug)]
struct Pending {
    rpc_id: Value,
    kind: Approval,
    /// The thread that asks, when it is not the agent's own.
    thread: Option<String>,
    /// Codex's id of the item it is about.
    item: Option<String>,
}

#[derive(Debug)]
enum Approval {
    Command,
    FileChange,
    /// Extra sandbox permissions; an allow grants what was asked.
    Permissions(Value),
    /// A tool server asks the user something; Calin's own tools never do.
    Elicitation,
}

/// An item that started and did not complete.
#[derive(Debug)]
struct OpenItem {
    codex_id: String,
    item: Item,
    thread: String,
    /// The key of the subagent it belongs to; `None` for the lead's.
    owner: Option<String>,
    /// How many model answers ended since it started, its own included.
    answers: u32,
    /// Whether it was allowed to run; `None` when Codex did not ask.
    allowed: Option<bool>,
}

/// A command left running in the background, reported as a subagent.
#[derive(Debug)]
struct LeftCommand {
    codex_id: String,
    key: String,
    thread: String,
}

impl OpenItem {
    /// The command line, for a shell call that was not kept from running.
    fn running_command(&self) -> Option<&str> {
        match &self.item.content {
            ItemContent::Tool {
                tool_kind: ToolKind::Execute,
                title,
                ..
            } if self.allowed != Some(false) => Some(title),
            _ => None,
        }
    }
}

impl Pending {
    /// The answer to the request. Codex has no way to pass a denial's
    /// message on to the model.
    fn answer(self, allow: bool) -> Value {
        let result = match (self.kind, allow) {
            (Approval::Command | Approval::FileChange, true) => json!({ "decision": "accept" }),
            (Approval::Command | Approval::FileChange, false) => json!({ "decision": "decline" }),
            (Approval::Permissions(asked), true) => {
                json!({ "permissions": asked, "scope": "turn" })
            }
            (Approval::Permissions(_), false) => json!({ "permissions": {}, "scope": "turn" }),
            (Approval::Elicitation, true) => {
                json!({ "action": "accept", "content": {}, "_meta": null })
            }
            (Approval::Elicitation, false) => {
                json!({ "action": "decline", "content": null, "_meta": null })
            }
        };
        json!({ "id": self.rpc_id, "result": result })
    }
}

/// Translates one app-server process's output. Create one per process.
#[derive(Debug)]
pub(crate) struct Codex {
    opening: Opening,
    /// Namespace of the item and request ids minted here, unique per start
    /// within a session.
    id_prefix: String,
    next_id: u64,
    calls: HashMap<u64, Call>,
    thread: Option<String>,
    compact_unsupported: bool,
    /// The turn in progress, once the server named it.
    turn: Option<String>,
    /// The first turn's text, sent once the thread exists.
    prompt: Option<String>,
    /// An interrupt asked for before the turn had an id.
    interrupt_waiting: bool,
    /// Oldest first.
    open: Vec<OpenItem>,
    /// Codex ids of items completed here before Codex said they were over.
    cut: HashSet<String>,
    /// Oldest first.
    commands: Vec<LeftCommand>,
    subagents: Subagents,
    tokens: TokenMeter,
    /// Files each file-change item touches, for its permission request.
    patches: HashMap<String, Vec<PathBuf>>,
    pending: HashMap<String, Pending>,
    /// The last error the server reported for this turn without retrying.
    turn_error: Option<Value>,
    retrying_overload: bool,
    /// The newest rate-limit snapshot's windows.
    windows: Vec<LimitWindow>,
    /// Directories opened with an allow, writable from the next turn on.
    granted: Vec<PathBuf>,
}

impl Codex {
    pub(crate) fn new(opening: Opening, id_prefix: String) -> Self {
        Self {
            tokens: TokenMeter::new(opening.reported_tokens),
            opening,
            id_prefix,
            next_id: 0,
            calls: HashMap::new(),
            thread: None,
            compact_unsupported: false,
            turn: None,
            prompt: None,
            interrupt_waiting: false,
            open: Vec::new(),
            cut: HashSet::new(),
            commands: Vec::new(),
            subagents: Subagents::default(),
            patches: HashMap::new(),
            pending: HashMap::new(),
            turn_error: None,
            retrying_overload: false,
            windows: Vec::new(),
            granted: Vec::new(),
        }
    }

    fn request(&mut self, call: Call, method: &str, params: Value) -> Value {
        self.next_id += 1;
        self.calls.insert(self.next_id, call);
        json!({ "id": self.next_id, "method": method, "params": params })
    }

    /// `thread/start`, or `thread/resume` of the conversation to continue.
    fn thread_request(&mut self) -> Value {
        let o = &self.opening;
        let mut params = json!({
            "cwd": o.cwd,
            "approvalPolicy": approval_policy(o.mode),
            "sandbox": sandbox_mode(o.mode),
        });
        if let Some(model) = &o.model {
            params["model"] = json!(model);
        }
        if let Some(text) = &o.system_prompt {
            params["developerInstructions"] = json!(text);
        }
        if let Some(url) = &o.tool_endpoint {
            // One dotted key, so the user's own `mcp_servers` table is
            // extended, not replaced.
            params["config"] = json!({ format!("mcp_servers.{TOOL_SERVER}"): { "url": url } });
        }
        match o.resume.clone() {
            Some(thread) => {
                params["threadId"] = json!(thread);
                self.request(Call::Thread, "thread/resume", params)
            }
            None => self.request(Call::Thread, "thread/start", params),
        }
    }

    fn turn_request(&mut self, thread: &str, text: &str) -> Value {
        let mut params = json!({
            "threadId": thread,
            "input": [{ "type": "text", "text": text, "text_elements": [] }],
            "sandboxPolicy": self.sandbox_policy(),
            // Without it the model's reasoning is not summarized and the
            // transcript has none to show.
            "summary": "auto",
        });
        // Codex 0.172.0's `TurnStartParams.effort`: "for this turn and
        // subsequent turns". Sent on every turn, so a restart keeps it.
        if let Some(effort) = self.opening.effort {
            params["effort"] = json!(effort.as_str());
        }
        self.request(Call::Turn, "turn/start", params)
    }

    /// The sandbox of each turn: the session's directories are writable
    /// unless every edit has to be asked about; none at all in `autonomous`.
    fn sandbox_policy(&self) -> Value {
        let o = &self.opening;
        match o.mode {
            PermissionMode::Ask => return json!({ "type": "readOnly", "networkAccess": true }),
            PermissionMode::Autonomous => return json!({ "type": "dangerFullAccess" }),
            PermissionMode::AcceptEdits => {}
        }
        let roots: Vec<&PathBuf> = std::iter::once(&o.cwd)
            .chain(&o.add_dirs)
            .chain(&self.granted)
            .collect();
        json!({
            "type": "workspaceWrite",
            "writableRoots": roots,
            "networkAccess": true,
            "excludeTmpdirEnvVar": false,
            "excludeSlashTmp": false,
        })
    }

    fn interrupt_request(&mut self) -> Option<Value> {
        let (Some(thread), Some(turn)) = (self.thread.clone(), self.turn.clone()) else {
            self.interrupt_waiting = true;
            return None;
        };
        self.interrupt_waiting = false;
        Some(self.request(
            Call::Interrupt,
            "turn/interrupt",
            json!({ "threadId": thread, "turnId": turn }),
        ))
    }

    fn item_id(&self, codex_id: &str) -> String {
        format!("{}-{codex_id}", self.id_prefix)
    }

    /// The answer to one of this client's requests.
    fn response(&mut self, message: &Value, reply: &mut Reply) {
        let Some(call) = message["id"].as_u64().and_then(|id| self.calls.remove(&id)) else {
            return;
        };
        match message.get("error") {
            Some(error) => {
                if call == Call::Compact && error["code"] == METHOD_NOT_FOUND {
                    self.compact_unsupported = true;
                }
                refused(call, error, reply);
            }
            None => self.answered(call, &message["result"], reply),
        }
    }

    fn answered(&mut self, call: Call, result: &Value, reply: &mut Reply) {
        match call {
            Call::Initialize => {
                reply
                    .writes
                    .push(json!({ "method": "initialized", "params": {} }));
                let thread = self.thread_request();
                reply.writes.push(thread);
            }
            Call::Thread => self.thread_opened(result, reply),
            Call::Turn => {
                self.turn_named(&result["turn"]);
                if self.interrupt_waiting {
                    reply.writes.extend(self.interrupt_request());
                }
            }
            Call::Interrupt | Call::Compact => {}
        }
    }

    /// Announces the thread and sends the turn that waited for it.
    fn thread_opened(&mut self, result: &Value, reply: &mut Reply) {
        let Some(thread) = result["thread"]["id"].as_str().map(str::to_owned) else {
            return give_up("codex started no thread".to_owned(), reply);
        };
        let model = result["model"]
            .as_str()
            .filter(|m| !m.is_empty())
            .map(str::to_owned);
        reply.outputs.push(RunnerOutput::NativeSession {
            id: thread.clone(),
            model,
        });
        self.thread = Some(thread.clone());
        if let Some(prompt) = self.prompt.take() {
            let turn = self.turn_request(&thread, &prompt);
            reply.writes.push(turn);
        }
    }

    fn turn_named(&mut self, turn: &Value) {
        if let Some(id) = turn["id"].as_str() {
            self.turn = Some(id.to_owned());
            self.tokens.turn_started(id);
        }
    }

    /// True when a message names a thread that is not this agent's: a
    /// subagent's thread, multiplexed on the same connection.
    fn foreign(&self, params: &Value) -> bool {
        match (params["threadId"].as_str(), &self.thread) {
            (Some(theirs), Some(ours)) => theirs != ours,
            _ => false,
        }
    }

    fn notification(&mut self, method: &str, params: &Value, reply: &mut Reply) {
        if thread_unloaded(method, params) {
            return self.thread_gone(&str_of(params, "threadId"), reply);
        }
        if self.foreign(params) {
            return self.subagent_notification(method, params, reply);
        }
        let out = &mut reply.outputs;
        if method == "thread/tokenUsage/updated" {
            self.answered_once_more(&None, out);
            out.push(event(self.tokens.reading(params)));
            out.extend(context_usage(params));
            return;
        }
        if let Some(reported) = report(method, params) {
            self.remember_windows(&reported);
            return out.extend(reported);
        }
        match method {
            "item/completed" if params["item"]["type"] == "contextCompaction" => {
                out.push(RunnerOutput::observed_compaction());
            }
            "turn/completed" => {
                self.decline(|_| true, &mut reply.writes);
                self.pending.clear();
                self.turn_completed(&params["turn"], out);
            }
            _ if self.item_event(method, params, &None, out) => {}
            _ => self.turn_event(method, params, out),
        }
    }

    /// What another thread says. A thread that runs no known subagent is
    /// heard only on what it spends and on the commands it left running.
    fn subagent_notification(&mut self, method: &str, params: &Value, reply: &mut Reply) {
        let out = &mut reply.outputs;
        let thread = params["threadId"].as_str().unwrap_or_default();
        let owner = self.subagents.key_of(thread).map(str::to_owned);
        match method {
            "turn/started" => {
                if let Some(turn) = params["turn"]["id"].as_str() {
                    self.tokens.turn_started(turn);
                    self.subagents.turn_started(thread, turn, out);
                }
            }
            "turn/completed" => self.subagent_over(thread, &params["turn"], reply),
            "thread/tokenUsage/updated" => {
                if owner.is_some() {
                    self.answered_once_more(&owner, out);
                }
                out.push(event(self.tokens.reading(params)));
            }
            _ if owner.is_some() => {
                self.item_event(method, params, &owner, out);
            }
            "item/completed" => {
                self.late_completion(&params["item"], out);
            }
            _ => {}
        }
    }

    /// An item of the lead or of the subagent `owner` starts, grows or
    /// completes. False when the notification is about something else.
    fn item_event(
        &mut self,
        method: &str,
        params: &Value,
        owner: &Option<String>,
        out: &mut Vec<RunnerOutput>,
    ) -> bool {
        if let Some(make) = delta_kind(method) {
            self.delta(params, make, out);
            return true;
        }
        match method {
            "item/started" => self.item_started(params, owner, out),
            "item/completed" => self.item_completed(&params["item"], owner, out),
            "item/reasoning/summaryPartAdded" => self.part_added(params, out),
            _ => return false,
        }
        true
    }

    /// The model of `owner` finished an answer. The answer a command was
    /// called in is the first to finish after it started; a second one means
    /// the call returned and left the command running.
    fn answered_once_more(&mut self, owner: &Option<String>, out: &mut Vec<RunnerOutput>) {
        for open in self.open.iter_mut().filter(|open| open.owner == *owner) {
            open.answers += 1;
        }
        self.leave_running(owner, 2, out);
    }

    /// Reports the open commands of `owner` that saw at least `answers`
    /// model answers end as left running in the background.
    fn leave_running(&mut self, owner: &Option<String>, answers: u32, out: &mut Vec<RunnerOutput>) {
        let open = std::mem::take(&mut self.open);
        for item in &open {
            if item.owner == *owner && item.answers >= answers {
                self.leave(item, out);
            }
        }
        self.open = open;
    }

    /// Reports `open` as left running, once, when it is a command that runs.
    fn leave(&mut self, open: &OpenItem, out: &mut Vec<RunnerOutput>) {
        let Some(command) = open.running_command() else {
            return;
        };
        if self.has_left(&open.codex_id) {
            return;
        }
        self.commands.push(LeftCommand {
            codex_id: open.codex_id.clone(),
            key: open.item.id.clone(),
            thread: open.thread.clone(),
        });
        out.push(RunnerOutput::SubagentStarted(SubagentStart {
            key: open.item.id.clone(),
            parent: None,
            role: COMMAND_ROLE.to_owned(),
            description: one_line(command),
            item_id: Some(open.item.id.clone()),
        }));
    }

    /// Ends the command left running that `item` is about, if it is one.
    /// True when the item itself was completed here before.
    fn late_completion(&mut self, item: &Value, out: &mut Vec<RunnerOutput>) -> bool {
        let Some(codex_id) = item["id"].as_str() else {
            return false;
        };
        if let Some(index) = self
            .commands
            .iter()
            .position(|command| command.codex_id == codex_id)
        {
            out.push(RunnerOutput::SubagentEnded {
                key: self.commands.remove(index).key,
                ok: item_status(item) == ItemStatus::Completed,
            });
        }
        self.cut.remove(codex_id)
    }

    fn has_left(&self, codex_id: &str) -> bool {
        self.commands
            .iter()
            .any(|command| command.codex_id == codex_id)
    }

    /// Nothing more comes from a thread. The lead's takes everything that
    /// still runs with it: who would say that it ended is gone.
    fn thread_gone(&mut self, thread: &str, reply: &mut Reply) {
        if self.thread.as_deref() == Some(thread) {
            self.void(|_| true, reply);
            return self.close_everything(&mut reply.outputs);
        }
        self.subagent_over(thread, &Value::Null, reply);
        let gone = self
            .commands
            .extract_if(.., |command| command.thread == thread);
        reply
            .outputs
            .extend(gone.map(|command| RunnerOutput::SubagentEnded {
                key: command.key,
                ok: false,
            }));
    }

    /// The turn a subagent ran is over.
    fn subagent_over(&mut self, thread: &str, turn: &Value, reply: &mut Reply) {
        self.void(|asker| asker == thread, reply);
        let out = &mut reply.outputs;
        let Some(key) = self.subagents.turn_over(thread) else {
            return;
        };
        let ok = turn["status"] == "completed";
        let owner = Some(key.clone());
        self.close_turn(&owner, ok, out);
        if let Some(message) = error_text(&turn["error"]) {
            out.push(event_of(&owner, EventBody::Error { message }));
        }
        out.push(RunnerOutput::SubagentEnded { key, ok });
    }

    /// Declines the requests of the subagents whose thread is one of `threads`:
    /// a subagent that got no answer would wait forever. Returns their ids.
    fn decline(&mut self, threads: impl Fn(&str) -> bool, writes: &mut Vec<Value>) -> Vec<String> {
        let mut waiting: Vec<_> = self
            .pending
            .extract_if(|_, pending| pending.thread.as_deref().is_some_and(&threads))
            .collect();
        waiting.sort_unstable_by(|(a, _), (b, _)| a.cmp(b));
        let (ids, declined): (Vec<_>, Vec<_>) = waiting
            .into_iter()
            .map(|(id, pending)| (id, pending.answer(false)))
            .unzip();
        writes.extend(declined);
        ids
    }

    /// Declines requests while the lead's turn goes on, which does not void them.
    fn void(&mut self, threads: impl Fn(&str) -> bool, reply: &mut Reply) {
        let declined = self.decline(threads, &mut reply.writes);
        reply
            .outputs
            .extend(declined.into_iter().map(RunnerOutput::PermissionVoid));
    }

    /// A turn started, failed with an error, or completed.
    fn turn_event(&mut self, method: &str, params: &Value, out: &mut Vec<RunnerOutput>) {
        match method {
            "turn/started" => {
                self.turn_named(&params["turn"]);
                self.turn_error = None;
                self.retrying_overload = false;
            }
            "error" if self.turn.is_some() && self.turn.as_deref() == params["turnId"].as_str() => {
                let error = &params["error"];
                if params["willRetry"] == true {
                    let busy = overloaded(error);
                    self.retrying_overload |= busy;
                    out.push(RunnerOutput::Retry(if busy {
                        Retry::Overloaded
                    } else {
                        Retry::Other
                    }));
                } else {
                    self.turn_error = Some(error.clone());
                }
            }
            _ => {}
        }
    }

    /// Summary parts are joined by a blank line, as the completed item has them.
    fn part_added(&mut self, params: &Value, out: &mut Vec<RunnerOutput>) {
        if params["summaryIndex"]
            .as_u64()
            .is_some_and(|index| index > 0)
        {
            let params = json!({ "itemId": params["itemId"], "delta": "\n\n" });
            self.delta(&params, |text| ItemDelta::Reasoning { text }, out);
        }
    }

    fn item_started(
        &mut self,
        params: &Value,
        owner: &Option<String>,
        out: &mut Vec<RunnerOutput>,
    ) {
        let item = &params["item"];
        let Some(codex_id) = item["id"].as_str() else {
            return;
        };
        // Only a new answer of the model says something: the calls of the
        // answer before it have returned.
        if matches!(item["type"].as_str(), Some("agentMessage" | "reasoning")) {
            self.leave_running(owner, 1, out);
        }
        let Some(content) = self.content(item) else {
            return;
        };
        if let Some(paths) = patch_paths(&self.opening.cwd, item) {
            self.patches.insert(codex_id.to_owned(), paths);
        }
        let started = Item {
            id: self.item_id(codex_id),
            status: ItemStatus::Running,
            content,
        };
        out.push(event_of(
            owner,
            EventBody::ItemStarted {
                item: started.clone(),
            },
        ));
        self.subagents
            .assigned(item, owner.as_deref(), &started.id, out);
        self.open.push(OpenItem {
            codex_id: codex_id.to_owned(),
            item: started,
            thread: str_of(params, "threadId"),
            owner: owner.clone(),
            answers: 0,
            allowed: None,
        });
    }

    fn item_completed(
        &mut self,
        item: &Value,
        owner: &Option<String>,
        out: &mut Vec<RunnerOutput>,
    ) {
        if self.late_completion(item, out) {
            return;
        }
        let Some(codex_id) = item["id"].as_str() else {
            return;
        };
        let Some(content) = self.content(item) else {
            return;
        };
        let started = self.open.iter().position(|open| open.codex_id == codex_id);
        let id = self.item_id(codex_id);
        let owner = match started {
            Some(index) => self.open.remove(index).owner,
            None => owner.clone(),
        };
        if started.is_none() {
            // Some items only ever complete; they still get their start.
            out.push(event_of(
                &owner,
                EventBody::ItemStarted {
                    item: Item {
                        id: id.clone(),
                        status: ItemStatus::Running,
                        content: content.clone(),
                    },
                },
            ));
        }
        out.push(event_of(
            &owner,
            EventBody::ItemCompleted {
                item: Item {
                    id: id.clone(),
                    status: item_status(item),
                    content,
                },
            },
        ));
        self.subagents.assigned(item, owner.as_deref(), &id, out);
    }

    fn delta(
        &mut self,
        params: &Value,
        make: impl FnOnce(String) -> ItemDelta,
        out: &mut Vec<RunnerOutput>,
    ) {
        let (Some(codex_id), Some(text)) = (params["itemId"].as_str(), params["delta"].as_str())
        else {
            return;
        };
        let Some(open) = self.open.iter().find(|open| open.codex_id == codex_id) else {
            return;
        };
        if text.is_empty() {
            return;
        }
        out.push(event_of(
            &open.owner,
            EventBody::ItemDelta {
                item_id: open.item.id.clone(),
                delta: make(text.to_owned()),
            },
        ));
    }

    /// What an item shows, or `None` for items the transcript leaves out:
    /// the user's own message, and bookkeeping.
    fn content(&self, item: &Value) -> Option<ItemContent> {
        Some(match item["type"].as_str()? {
            "agentMessage" => ItemContent::Text {
                text: str_of(item, "text"),
            },
            "reasoning" => ItemContent::Reasoning {
                text: joined(&item["summary"]),
            },
            other => return tool_content(other, &self.opening.cwd, item),
        })
    }

    fn turn_completed(&mut self, turn: &Value, out: &mut Vec<RunnerOutput>) {
        self.close_turn(&None, turn["status"] == "completed", out);
        self.turn = None;
        self.interrupt_waiting = false;
        let earlier = self.turn_error.take().unwrap_or_default();
        let retrying = std::mem::take(&mut self.retrying_overload);
        if turn["status"] == "failed" {
            let message = error_text(&turn["error"])
                .or_else(|| error_text(&earlier))
                .unwrap_or_else(|| "the turn failed".to_owned());
            out.push(event(EventBody::Error { message }));
            if spent(&turn["error"]) || spent(&earlier) {
                out.push(RunnerOutput::LimitReached(self.full_window()));
            } else if overloaded(&turn["error"]) || overloaded(&earlier) {
                out.push(RunnerOutput::Retry(Retry::OverloadFailed));
            } else if retrying {
                out.push(RunnerOutput::Retry(Retry::Finished));
            }
        } else if retrying && turn["status"] != "interrupted" {
            out.push(RunnerOutput::Retry(Retry::Finished));
        }
        out.push(RunnerOutput::TurnEnded);
    }

    /// Keeps the newest snapshot's windows, to say which one ran out.
    fn remember_windows(&mut self, reported: &[RunnerOutput]) {
        if let Some(RunnerOutput::Limits(windows)) = reported.first() {
            self.windows.clone_from(windows);
        }
    }

    /// The window that ran out: the newest snapshot's fullest one.
    fn full_window(&self) -> LimitReached {
        let full = self
            .windows
            .iter()
            .filter(|window| window.used >= 1.0 || window.refused)
            .max_by_key(|window| window.resets_at.unwrap_or(i64::MAX));
        LimitReached {
            window: full.map(|window| window.name.clone()),
            resets_at: full.and_then(|window| window.resets_at),
        }
    }

    /// Completes what `owner` has open as its turn ends: a tool call cut
    /// short failed, text keeps what was written. A command still open runs
    /// on in the background, after an interrupt too (recorded in
    /// `interrupt-command`); its call returned unless the turn was cut.
    fn close_turn(&mut self, owner: &Option<String>, finished: bool, out: &mut Vec<RunnerOutput>) {
        let (own, others): (Vec<OpenItem>, Vec<OpenItem>) = std::mem::take(&mut self.open)
            .into_iter()
            .partition(|open| open.owner == *owner);
        self.open = others;
        for open in own {
            let returned =
                open.running_command().is_some() && (finished || self.has_left(&open.codex_id));
            self.leave(&open, out);
            let mut item = open.item;
            item.status = if returned {
                ItemStatus::Completed
            } else {
                crate::runner::cut_status(&item.content)
            };
            self.cut.insert(open.codex_id);
            out.push(event_of(owner, EventBody::ItemCompleted { item }));
        }
    }

    /// The process is gone and everything it ran with it.
    fn close_everything(&mut self, out: &mut Vec<RunnerOutput>) {
        for command in self.commands.drain(..) {
            out.push(RunnerOutput::SubagentEnded {
                key: command.key,
                ok: false,
            });
        }
        for open in self.open.drain(..) {
            let mut item = open.item;
            item.status = crate::runner::cut_status(&item.content);
            out.push(event_of(&open.owner, EventBody::ItemCompleted { item }));
        }
        for key in self.subagents.all_over() {
            out.push(RunnerOutput::SubagentEnded { key, ok: false });
        }
    }

    /// A request from the server: an approval, or something this client
    /// does not offer.
    fn server_request(&mut self, message: &Value, reply: &mut Reply) {
        let rpc_id = message["id"].clone();
        let params = &message["params"];
        let method = message["method"].as_str().unwrap_or_default();
        let Some(kind) = approval_kind(method, params) else {
            reply.writes.push(json!({
                "id": rpc_id,
                "error": { "code": METHOD_NOT_FOUND, "message": format!("calin does not handle {method}") },
            }));
            return;
        };
        let request_id = format!("{}-request-{}", self.id_prefix, rpc_text(&rpc_id));
        let (request, access) = match &kind {
            Approval::Command => (
                ask(
                    &request_id,
                    "shell",
                    ToolKind::Execute,
                    str_of(params, "command"),
                    params,
                ),
                ToolAccess::Other,
            ),
            Approval::FileChange => self.patch_ask(&request_id, params),
            Approval::Permissions(_) => (
                ask(
                    &request_id,
                    "permissions",
                    ToolKind::Other,
                    str_of(params, "reason"),
                    params,
                ),
                ToolAccess::Escalation,
            ),
            Approval::Elicitation => elicitation_ask(&request_id, params),
        };
        let request = PermissionRequest {
            item_id: params["itemId"].as_str().map(|id| self.item_id(id)),
            ..request
        };
        let thread = self.foreign(params).then(|| str_of(params, "threadId"));
        let subagent = thread
            .as_deref()
            .and_then(|thread| self.subagents.key_of(thread))
            .map(str::to_owned);
        let item = params["itemId"].as_str().map(str::to_owned);
        if let Some(open) = self.open_item(item.as_deref()) {
            open.allowed.get_or_insert(false);
        }
        self.pending.insert(
            request_id,
            Pending {
                rpc_id,
                kind,
                thread,
                item,
            },
        );
        reply
            .outputs
            .push(RunnerOutput::PermissionRequest(PermissionAsk {
                request,
                access,
                subagent,
            }));
    }

    fn open_item(&mut self, codex_id: Option<&str>) -> Option<&mut OpenItem> {
        self.open
            .iter_mut()
            .find(|open| Some(open.codex_id.as_str()) == codex_id)
    }

    /// A patch's request names the files its item touches.
    fn patch_ask(&self, request_id: &str, params: &Value) -> (PermissionRequest, ToolAccess) {
        let paths = params["itemId"]
            .as_str()
            .and_then(|id| self.patches.get(id))
            .cloned()
            .unwrap_or_default();
        let title = listed(&paths);
        (
            ask(request_id, "apply_patch", ToolKind::Edit, title, params),
            ToolAccess::Files { paths, write: true },
        )
    }
}

impl Protocol for Codex {
    fn name(&self) -> &'static str {
        "codex"
    }

    fn open(&mut self, prompt: &str) -> Vec<Value> {
        self.prompt = Some(prompt.to_owned());
        let initialize = self.request(
            Call::Initialize,
            "initialize",
            json!({
                "clientInfo": { "name": "calin", "title": "Calin", "version": env!("CARGO_PKG_VERSION") },
                "capabilities": { "experimentalApi": true },
            }),
        );
        vec![initialize]
    }

    fn line(&mut self, line: &str) -> Reply {
        let mut reply = Reply::default();
        // Nothing Codex says can carry the endpoint's token on into the log.
        let line = self.redact(line);
        let Ok(message) = serde_json::from_str::<Value>(&line) else {
            return reply;
        };
        match (message.get("id"), message["method"].as_str()) {
            (Some(_), Some(_)) => self.server_request(&message, &mut reply),
            (Some(_), None) => self.response(&message, &mut reply),
            (None, Some(method)) => {
                self.notification(method, &message["params"], &mut reply);
            }
            (None, None) => {}
        }
        reply
    }

    fn user_message(&mut self, text: &str) -> Vec<Value> {
        match self.thread.clone() {
            Some(thread) => vec![self.turn_request(&thread, text)],
            // Still starting: the text waits for the thread.
            None => {
                self.prompt = Some(text.to_owned());
                Vec::new()
            }
        }
    }

    fn can_compact(&self) -> bool {
        self.thread.is_some() && !self.compact_unsupported
    }

    fn compact(&mut self) -> Option<Value> {
        self.can_compact().then(|| {
            self.request(
                Call::Compact,
                "thread/compact/start",
                json!({"threadId": self.thread}),
            )
        })
    }

    fn decide(
        &mut self,
        request_id: &str,
        decision: PermissionDecision,
        _message: Option<String>,
        grants: &[DirGrant],
    ) -> Option<Value> {
        let pending = self.pending.remove(request_id)?;
        let allow = decision.allows();
        if allow {
            if let Some(open) = self.open_item(pending.item.as_deref()) {
                open.allowed = Some(true);
            }
            self.granted
                .extend(grants.iter().filter(|g| g.write).map(|g| g.dir.clone()));
        }
        Some(pending.answer(allow))
    }

    fn interrupt(&mut self) -> Vec<Value> {
        self.interrupt_request().into_iter().collect()
    }

    fn finish(&mut self) -> Vec<RunnerOutput> {
        let mut out = Vec::new();
        self.close_everything(&mut out);
        self.pending.clear();
        out
    }

    fn redact(&self, text: &str) -> String {
        match &self.opening.tool_endpoint {
            Some(url) if !url.is_empty() => text.replace(url.as_str(), REDACTED),
            _ => text.to_owned(),
        }
    }
}

/// A request of this client that the server refused.
fn refused(call: Call, error: &Value, reply: &mut Reply) {
    let text = clip(error["message"].as_str().unwrap_or("the request failed"));
    match call {
        Call::Initialize | Call::Thread => give_up(text, reply),
        Call::Turn | Call::Compact => {
            reply
                .outputs
                .push(event(EventBody::Error { message: text }));
            reply.outputs.push(RunnerOutput::TurnEnded);
        }
        Call::Interrupt => {}
    }
}

/// The agent cannot start: say why, and end it.
fn give_up(text: String, reply: &mut Reply) {
    reply.outputs.push(event(EventBody::Error {
        message: text.clone(),
    }));
    reply.fatal = Some(text);
}

/// True for a notification that nothing more comes from its thread.
fn thread_unloaded(method: &str, params: &Value) -> bool {
    method == "thread/closed"
        || (method == "thread/status/changed" && params["status"]["type"] == "notLoaded")
}

/// The delta a streaming notification carries, if it is one.
fn delta_kind(method: &str) -> Option<fn(String) -> ItemDelta> {
    Some(match method {
        "item/agentMessage/delta" => |text| ItemDelta::Text { text },
        "item/reasoning/summaryTextDelta" | "item/reasoning/textDelta" => {
            |text| ItemDelta::Reasoning { text }
        }
        "item/commandExecution/outputDelta" => |text| ItemDelta::Output { text },
        _ => return None,
    })
}

/// How full the context is. The newest model call carried the whole
/// conversation, so its size is the context's. Codex names no parts of it:
/// no categories.
fn context_usage(params: &Value) -> Option<RunnerOutput> {
    let usage = &params["tokenUsage"];
    Some(event(EventBody::ContextUsage {
        used_tokens: usage["last"]["totalTokens"].as_u64()?,
        max_tokens: usage["modelContextWindow"].as_u64()?,
        categories: Vec::new(),
        details: Vec::new(),
        estimated: false,
    }))
}

/// What a notification about the whole agent reports: its plan or the
/// plan's limits. `None` for any other notification.
fn report(method: &str, params: &Value) -> Option<Vec<RunnerOutput>> {
    match method {
        "turn/plan/updated" => {
            let entries = params["plan"]
                .as_array()
                .map(|steps| steps.iter().filter_map(plan_entry).collect())
                .unwrap_or_default();
            Some(vec![event(EventBody::PlanUpdated { entries })])
        }
        "account/rateLimits/updated" => {
            let windows = limit_windows(&params["rateLimits"]);
            Some(
                (!windows.is_empty())
                    .then_some(RunnerOutput::Limits(windows))
                    .into_iter()
                    .collect(),
            )
        }
        _ => None,
    }
}

fn approval_kind(method: &str, params: &Value) -> Option<Approval> {
    Some(match method {
        "item/commandExecution/requestApproval" => Approval::Command,
        "item/fileChange/requestApproval" => Approval::FileChange,
        "item/permissions/requestApproval" => Approval::Permissions(params["permissions"].clone()),
        "mcpServer/elicitation/request" => Approval::Elicitation,
        _ => return None,
    })
}

/// A tool server asking before a call; Calin's own server is the orchestrator.
fn elicitation_ask(request_id: &str, params: &Value) -> (PermissionRequest, ToolAccess) {
    let server = params["serverName"].as_str().unwrap_or_default();
    let access = if server == TOOL_SERVER {
        ToolAccess::Orchestrator
    } else {
        ToolAccess::Other
    };
    let name = format!("mcp__{server}");
    let title = str_of(params, "message");
    (
        ask(request_id, &name, ToolKind::Other, title, params),
        access,
    )
}

/// What a tool-like item shows, or `None` for an item that is not one.
fn tool_content(kind: &str, cwd: &Path, item: &Value) -> Option<ItemContent> {
    Some(match kind {
        "commandExecution" => tool(
            "shell",
            ToolKind::Execute,
            str_of(item, "command"),
            json!({ "command": item["command"], "cwd": item["cwd"] }),
            item["aggregatedOutput"].as_str().map(str::to_owned),
            Vec::new(),
        ),
        "fileChange" => file_change(cwd, item),
        "mcpToolCall" => mcp_call(item),
        "webSearch" => tool(
            "web_search",
            ToolKind::Fetch,
            str_of(item, "query"),
            json!({ "query": item["query"] }),
            None,
            Vec::new(),
        ),
        "collabAgentToolCall" if background::gives_task(item) => tool(
            "spawn_agent",
            ToolKind::Task,
            str_of(item, "prompt"),
            item.clone(),
            None,
            Vec::new(),
        ),
        "collabAgentToolCall" => tool(
            item["tool"].as_str().unwrap_or("agent"),
            ToolKind::Other,
            str_of(item, "prompt"),
            item.clone(),
            None,
            Vec::new(),
        ),
        "subAgentActivity" if background::gives_task(item) => tool(
            "spawn_agent",
            ToolKind::Task,
            background::description(item),
            item.clone(),
            None,
            Vec::new(),
        ),
        _ => return None,
    })
}

fn file_change(cwd: &Path, item: &Value) -> ItemContent {
    let paths = patch_paths(cwd, item).unwrap_or_default();
    let kind = if !paths.is_empty() && all_deletes(item) {
        ToolKind::Delete
    } else {
        ToolKind::Edit
    };
    let locations: Vec<String> = paths.iter().map(|p| p.display().to_string()).collect();
    tool(
        "apply_patch",
        kind,
        listed(&paths),
        json!({ "changes": item["changes"] }),
        None,
        locations,
    )
}

fn mcp_call(item: &Value) -> ItemContent {
    let server = item["server"].as_str().unwrap_or_default();
    let name = item["tool"].as_str().unwrap_or_default();
    let output = if !item["error"].is_null() {
        Some(error_text(&item["error"]).unwrap_or_default())
    } else {
        (!item["result"].is_null()).then(|| mcp_result_text(&item["result"]))
    };
    tool(
        &format!("mcp__{server}__{name}"),
        ToolKind::Other,
        name.to_owned(),
        item["arguments"].clone(),
        output,
        Vec::new(),
    )
}

fn listed(paths: &[PathBuf]) -> String {
    paths
        .iter()
        .map(|p| p.display().to_string())
        .collect::<Vec<_>>()
        .join(", ")
}

/// Calin's `ask` waits for the user on edits too, so the sandbox lets the
/// agent write nothing and every write becomes a request. `autonomous` is
/// the whole machine as the user, network included (design spec, Codex).
fn sandbox_mode(mode: PermissionMode) -> &'static str {
    match mode {
        PermissionMode::Ask => "read-only",
        PermissionMode::AcceptEdits => "workspace-write",
        PermissionMode::Autonomous => "danger-full-access",
    }
}

/// `untrusted` asks about every command Codex does not know to be harmless,
/// which is what `ask` and `accept_edits` want; every request reaches the
/// orchestrator, which decides it by policy and records it. `autonomous`
/// never asks: the user chose not to validate any step.
fn approval_policy(mode: PermissionMode) -> &'static str {
    match mode {
        PermissionMode::Ask | PermissionMode::AcceptEdits => "untrusted",
        PermissionMode::Autonomous => "never",
    }
}

fn tool(
    name: &str,
    tool_kind: ToolKind,
    title: String,
    input: Value,
    output: Option<String>,
    locations: Vec<String>,
) -> ItemContent {
    ItemContent::Tool {
        name: name.to_owned(),
        tool_kind,
        title,
        input,
        output,
        locations,
    }
}

fn ask(
    id: &str,
    tool_name: &str,
    tool_kind: ToolKind,
    title: String,
    input: &Value,
) -> PermissionRequest {
    PermissionRequest {
        id: id.to_owned(),
        tool_name: tool_name.to_owned(),
        tool_kind,
        title,
        input: input.clone(),
        item_id: None,
        asks_user: None,
    }
}

fn item_status(item: &Value) -> ItemStatus {
    match item["status"].as_str() {
        Some("failed") => ItemStatus::Failed,
        Some("declined") => ItemStatus::Declined,
        _ => ItemStatus::Completed,
    }
}

/// The absolute paths a file-change item touches, or `None` for another item.
fn patch_paths(cwd: &Path, item: &Value) -> Option<Vec<PathBuf>> {
    if item["type"].as_str() != Some("fileChange") {
        return None;
    }
    let changes = item["changes"].as_array()?;
    Some(
        changes
            .iter()
            .filter_map(|change| change["path"].as_str())
            .map(|path| cwd.join(path))
            .collect(),
    )
}

fn all_deletes(item: &Value) -> bool {
    item["changes"]
        .as_array()
        .is_some_and(|changes| changes.iter().all(|c| c["kind"]["type"] == "delete"))
}

fn plan_entry(step: &Value) -> Option<PlanEntry> {
    let status = match step["status"].as_str()? {
        "completed" => PlanStatus::Completed,
        "inProgress" => PlanStatus::InProgress,
        _ => PlanStatus::Pending,
    };
    Some(PlanEntry {
        content: step["step"].as_str()?.to_owned(),
        status,
    })
}

/// The plan's limit windows out of a rate-limit snapshot.
pub(crate) fn limit_windows(snapshot: &Value) -> Vec<LimitWindow> {
    let reached = !snapshot["rateLimitReachedType"].is_null();
    ["primary", "secondary"]
        .iter()
        .filter_map(|key| {
            let window = &snapshot[*key];
            let used = window["usedPercent"].as_f64()? / 100.0;
            let minutes = window["windowDurationMins"].as_i64();
            let name = minutes
                .and_then(|m| WINDOW_NAMES.iter().find(|(len, _)| *len == m))
                .map(|(_, name)| (*name).to_owned())
                .unwrap_or_else(|| match minutes {
                    Some(m) => format!("{m}_minutes"),
                    None => (*key).to_owned(),
                });
            Some(LimitWindow {
                name,
                used: used.clamp(0.0, 1.0),
                resets_at: window["resetsAt"].as_i64().map(|s| s * 1000),
                refused: reached && used >= 1.0,
            })
        })
        .collect()
}

fn joined(parts: &Value) -> String {
    parts
        .as_array()
        .map(|parts| {
            parts
                .iter()
                .filter_map(Value::as_str)
                .collect::<Vec<_>>()
                .join("\n\n")
        })
        .unwrap_or_default()
}

/// What a tool server returned, as text.
fn mcp_result_text(result: &Value) -> String {
    let text = result["content"]
        .as_array()
        .map(|blocks| {
            blocks
                .iter()
                .filter_map(|block| block["text"].as_str())
                .collect::<Vec<_>>()
                .join("\n")
        })
        .unwrap_or_default();
    if text.is_empty() {
        result.to_string()
    } else {
        text
    }
}

// Codex 0.178.0 core/src/responses_retry.rs:194-215 loses the typed overload on later retries.
fn overloaded(error: &Value) -> bool {
    let info = &error["codexErrorInfo"];
    if info == "serverOverloaded" {
        return true;
    }
    let disconnected = info["responseStreamDisconnected"].is_object();
    if disconnected
        && error["additionalDetails"]
            == "Selected model is at capacity. Please try a different model."
    {
        return true;
    }
    if !disconnected && info.get("httpConnectionFailed").is_none() && info != "other" {
        return false;
    }
    [&error["additionalDetails"], &error["message"]]
        .into_iter()
        .filter_map(Value::as_str)
        .any(|text| {
            let reason = text
                .split(", url:")
                .next()
                .unwrap_or_default()
                .to_ascii_lowercase()
                .replace("currently ", "");
            [
                "model is overloaded",
                "server overloaded",
                "server is overloaded",
            ]
            .iter()
            .any(|phrase| reason.contains(phrase))
        })
}

/// A turn error that says the plan's allowance is spent. `rateLimitExceeded`
/// is a throttle, not this. ⚠️ From the app-server schema (0.172.0) only:
/// no recording holds one.
fn spent(error: &Value) -> bool {
    error["codexErrorInfo"].as_str() == Some("usageLimitExceeded")
}

fn error_text(error: &Value) -> Option<String> {
    let message = error
        .as_str()
        .or_else(|| error["message"].as_str())
        .filter(|text| !text.trim().is_empty())?;
    Some(clip(message))
}

fn clip(text: &str) -> String {
    let text = text.trim();
    match text.char_indices().nth(ERROR_CHARS) {
        Some((cut, _)) => format!("{}…", &text[..cut]),
        None => text.to_owned(),
    }
}

fn str_of(value: &Value, key: &str) -> String {
    value[key].as_str().unwrap_or_default().to_owned()
}

fn rpc_text(id: &Value) -> String {
    match id {
        Value::String(text) => text.clone(),
        other => other.to_string(),
    }
}

#[cfg(test)]
mod tests;
