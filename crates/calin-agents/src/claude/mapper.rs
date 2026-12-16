//! Claude Code's stream-json protocol, as far as Calin reads and writes it.
//!
//! [`Mapper`] turns the CLI's output lines into [`RunnerOutput`]s and builds
//! the lines the runner writes back. It does no I/O, so recorded transcripts
//! replay through it unchanged. What is handled here was recorded from CLI
//! 2.1.332 (see `fixtures/claude/`), except where a comment says otherwise.

use std::collections::{BTreeMap, HashMap, HashSet};
use std::path::PathBuf;

use calin_proto::{
    EventBody, Item, ItemContent, ItemStatus, LimitWindow, PermissionDecision, PermissionRequest,
    ToolKind,
};
use serde_json::{Value, json};

use super::{context, output, tools};
use crate::process::{Protocol, Reply};
use crate::prose::Prose;
use crate::runner::{
    COMMAND_ROLE, DirGrant, LimitReached, PermissionAsk, RunnerOutput, SubagentStart,
};

/// Told to the agent with a denial that carries no message of its own.
const DEFAULT_DENIAL: &str = "The user denied this request.";

/// An error shown in the transcript is a line or two, not a dump.
const ERROR_CHARS: usize = 500;

/// Translates one CLI process's output. Create one per process.
#[derive(Debug)]
pub(crate) struct Mapper {
    /// Where the agent works: relative tool paths are relative to it.
    cwd: PathBuf,
    /// Namespace of the item ids minted here, unique per start within a session.
    id_prefix: String,
    minted: u64,
    interrupts: u64,
    contexts: u64,
    can_compact: bool,
    /// The conversation id and model last announced.
    native: Option<(String, Option<String>)>,
    /// Streaming state per `parent_tool_use_id`: the lead agent's stream and
    /// each subagent's interleave on the same pipe. Ordered, so that closing
    /// them all is deterministic.
    scopes: BTreeMap<Option<String>, Scope>,
    /// The subagents that are running, oldest first. What arrives in the
    /// scope of one of their keys is theirs.
    subagents: Vec<Subagent>,
    /// The shell commands the agent left running in the background, by the
    /// id of the call that started each. They are reported as subagents
    /// with the role `shell`, so that the rest of Calin needs nothing new.
    commands: Vec<String>,
    /// Tool items that wait for their result, oldest first.
    running: Vec<ToolCall>,
    /// Every tool-use id that became an item, so none becomes one twice.
    started: HashSet<String>,
    /// Permission requests that wait for a decision, by request id.
    pending: HashMap<String, PendingPermission>,
    /// Tool-use ids whose request was denied through this mapper.
    denied: HashSet<String>,
    totals: Totals,
    /// The error already shown in this turn, so the result does not repeat it.
    turn_error: Option<String>,
    /// The window the newest `rate_limit_event` of this turn said refuses.
    refused: Option<LimitWindow>,
    /// The agent's task list, which the CLI reports one change at a time.
    tasks: tools::TaskList,
    saved: output::SavedOutputs,
}

#[derive(Debug, Default)]
struct Scope {
    /// The API message whose blocks are arriving as stream events. Complete
    /// `assistant` messages with this id repeat what was streamed.
    message_id: Option<String>,
    block: Option<Block>,
}

/// A subagent started by an `Agent` call. Its key is the call's tool-use id,
/// which is also the `parent_tool_use_id` of everything it produces.
#[derive(Debug)]
struct Subagent {
    key: String,
    /// The subagent that made the call; `None` when the lead did.
    parent: Option<String>,
    /// Runs in the background, so it does not end with its call: it was
    /// started with `run_in_background`, or the CLI said so when the call
    /// returned (it may decide that by itself).
    background: bool,
    /// Its call returned while it runs on: only a notification ends it now.
    detached: bool,
}

/// A text or thinking block being streamed.
#[derive(Debug)]
struct Block {
    /// The subagent whose block it is; `None` for the lead.
    owner: Option<String>,
    index: Option<u64>,
    prose: Prose,
    item_id: String,
    text: String,
    /// Reasoning starts with its first text: the CLI usually sends none.
    started: bool,
}

#[derive(Debug)]
struct ToolCall {
    /// The subagent that made the call; `None` when the lead did.
    owner: Option<String>,
    id: String,
    name: String,
    kind: ToolKind,
    title: String,
    input: Value,
    locations: Vec<String>,
}

impl ToolCall {
    fn item(&self, status: ItemStatus, output: Option<String>) -> Item {
        Item {
            id: self.id.clone(),
            status,
            content: ItemContent::Tool {
                name: self.name.clone(),
                tool_kind: self.kind,
                title: self.title.clone(),
                input: self.input.clone(),
                output,
                locations: self.locations.clone(),
            },
        }
    }
}

#[derive(Debug)]
struct PendingPermission {
    tool_use_id: Option<String>,
    /// Sent back as `updatedInput` on allow: the CLI runs what it is handed.
    input: Value,
}

#[derive(Debug, Default)]
struct Totals {
    cost_usd: f64,
    tokens_in: u64,
    tokens_out: u64,
    cache_read: Option<u64>,
    cache_write: Option<u64>,
}

impl Protocol for Mapper {
    fn name(&self) -> &'static str {
        "claude"
    }

    fn open(&mut self, prompt: &str) -> Vec<Value> {
        // Asked first, as recorded: the answer is the context before the prompt
        // (a resumed conversation's size, or the fixed cost of a new one).
        vec![self.context_request(), Self::user_message(prompt)]
    }

    fn line(&mut self, line: &str) -> Reply {
        let outputs = Mapper::line(self, line);
        // The window is as full as it will be once a turn ends.
        let writes = if outputs.contains(&RunnerOutput::TurnEnded) {
            vec![self.context_request()]
        } else {
            Vec::new()
        };
        Reply {
            outputs,
            writes,
            fatal: None,
        }
    }

    fn user_message(&mut self, text: &str) -> Vec<Value> {
        vec![Self::user_message(text)]
    }

    fn can_compact(&self) -> bool {
        self.can_compact
    }

    fn compact(&mut self) -> Option<Value> {
        self.can_compact.then(|| Self::user_message("/compact"))
    }

    fn acknowledges_input(&self) -> bool {
        true
    }

    fn decide(
        &mut self,
        request_id: &str,
        decision: PermissionDecision,
        message: Option<String>,
        grants: &[DirGrant],
    ) -> Option<Value> {
        self.permission_response_granting(request_id, decision, message, grants)
    }

    fn interrupt(&mut self) -> Vec<Value> {
        vec![self.interrupt_request()]
    }

    fn finish(&mut self) -> Vec<RunnerOutput> {
        Mapper::finish(self)
    }
}

impl Mapper {
    /// `id_prefix` must differ for every process of a session.
    pub(crate) fn new(cwd: PathBuf, id_prefix: String) -> Self {
        Self {
            cwd,
            id_prefix,
            minted: 0,
            interrupts: 0,
            contexts: 0,
            can_compact: false,
            native: None,
            scopes: BTreeMap::new(),
            subagents: Vec::new(),
            commands: Vec::new(),
            running: Vec::new(),
            started: HashSet::new(),
            pending: HashMap::new(),
            denied: HashSet::new(),
            totals: Totals::default(),
            turn_error: None,
            refused: None,
            tasks: tools::TaskList::default(),
            saved: output::SavedOutputs::default(),
        }
    }

    /// One line of the CLI's stdout. A line that is not JSON is skipped.
    pub(crate) fn line(&mut self, line: &str) -> Vec<RunnerOutput> {
        let line = line.trim();
        if line.is_empty() {
            return Vec::new();
        }
        match serde_json::from_str::<Value>(line) {
            Ok(message) => self.message(&message),
            Err(err) => {
                tracing::debug!(%err, "skipped a line from claude that is not JSON");
                Vec::new()
            }
        }
    }

    /// One parsed message of the CLI's stdout. Unknown types yield nothing.
    pub(crate) fn message(&mut self, message: &Value) -> Vec<RunnerOutput> {
        let mut out = Vec::new();
        match str_field(message, "type") {
            Some("system") => self.system(message, &mut out),
            Some("stream_event") => self.stream_event(message, &mut out),
            Some("assistant") => self.assistant(message, &mut out),
            Some("user") => self.user(message, &mut out),
            Some("control_request") => self.control_request(message, &mut out),
            Some("control_cancel_request") => self.cancel_request(message),
            Some("control_response") => self.control_response(message, &mut out),
            Some("result") => self.result(message, &mut out),
            Some("rate_limit_event") => self.rate_limits(message, &mut out),
            _ => {}
        }
        out
    }

    /// Completes whatever is still running, for a stream that ended without a
    /// `result`: the process died or was killed.
    pub(crate) fn finish(&mut self) -> Vec<RunnerOutput> {
        let mut out = Vec::new();
        self.close_all(true, &mut out);
        // A command still running when the process ends is over with it.
        for key in std::mem::take(&mut self.commands) {
            out.push(RunnerOutput::SubagentEnded { key, ok: false });
        }
        out
    }

    /// The stdin line that starts a turn.
    pub(crate) fn user_message(text: &str) -> Value {
        json!({
            "type": "user",
            "message": { "role": "user", "content": [{ "type": "text", "text": text }] },
        })
    }

    /// The stdin line that answers a permission request, or `None` when no
    /// request with this id is waiting.
    #[cfg(test)]
    pub(crate) fn permission_response(
        &mut self,
        request_id: &str,
        decision: PermissionDecision,
        message: Option<String>,
    ) -> Option<Value> {
        self.permission_response_granting(request_id, decision, message, &[])
    }

    /// Like [`Self::permission_response`]; an allow also opens `grants` to
    /// the CLI for the rest of its run, so it stops asking about them
    /// (recorded in `grant-directories`).
    pub(crate) fn permission_response_granting(
        &mut self,
        request_id: &str,
        decision: PermissionDecision,
        message: Option<String>,
        grants: &[DirGrant],
    ) -> Option<Value> {
        let pending = self.pending.remove(request_id)?;
        let response = match decision {
            // One call: what holds for the session, Calin applies itself.
            PermissionDecision::Allow | PermissionDecision::AllowSession => {
                let mut response = json!({ "behavior": "allow", "updatedInput": pending.input });
                if !grants.is_empty() {
                    response["updatedPermissions"] = grants.iter().map(permission_update).collect();
                }
                response
            }
            PermissionDecision::Deny => {
                self.denied.extend(pending.tool_use_id);
                let message = message.filter(|text| !text.trim().is_empty());
                json!({
                    "behavior": "deny",
                    "message": message.as_deref().unwrap_or(DEFAULT_DENIAL),
                })
            }
        };
        Some(json!({
            "type": "control_response",
            "response": { "subtype": "success", "request_id": request_id, "response": response },
        }))
    }

    /// The stdin line that ends the current turn. The CLI answers with a
    /// `result` whose `terminal_reason` starts with `aborted`.
    pub(crate) fn interrupt_request(&mut self) -> Value {
        self.interrupts += 1;
        json!({
            "type": "control_request",
            "request_id": format!("calin-interrupt-{}", self.interrupts),
            "request": { "subtype": "interrupt" },
        })
    }

    /// The stdin line that asks how full the context window is. The CLI
    /// answers without a model call, also while a turn runs (recorded in
    /// `context-usage`), with a `control_response` among the other output.
    pub(crate) fn context_request(&mut self) -> Value {
        self.contexts += 1;
        json!({
            "type": "control_request",
            "request_id": format!("{}{}", context::REQUEST_PREFIX, self.contexts),
            "request": { "subtype": "get_context_usage" },
        })
    }

    /// The answer to a context request. Any other answer, and a failed or odd
    /// one, is ignored: the figures are a nicety, never a reason to fail a turn.
    fn control_response(&mut self, message: &Value, out: &mut Vec<RunnerOutput>) {
        let response = message.get("response");
        let ours = response
            .and_then(|r| str_field(r, "request_id"))
            .is_some_and(|id| id.starts_with(context::REQUEST_PREFIX));
        if !ours {
            return;
        }
        let answer = response
            .filter(|r| str_field(r, "subtype") == Some("success"))
            .and_then(|r| r.get("response"))
            .and_then(context::usage);
        match answer {
            Some(body) => out.push(event(body)),
            None => tracing::debug!("ignored a context answer from claude that holds no usage"),
        }
    }

    fn system(&mut self, message: &Value, out: &mut Vec<RunnerOutput>) {
        // Statuses the CLI set without a task tool call. The shape is the one
        // in the CLI's own schema; no recording holds one.
        if str_field(message, "subtype") == Some("task_list_statuses") {
            let statuses = message.get("statuses").and_then(Value::as_array);
            let statuses = statuses.map(Vec::as_slice).unwrap_or_default();
            if let Some(entries) = self.tasks.set_statuses(statuses) {
                out.push(event(EventBody::PlanUpdated { entries }));
            }
            return;
        }
        match str_field(message, "subtype") {
            Some("compact_boundary") if parent_of(message).is_none() => {
                out.push(RunnerOutput::observed_compaction());
                return;
            }
            Some("task_notification") => return self.task_notification(message, out),
            Some("task_started") => return self.task_started(message, out),
            _ => {}
        }
        // `init` opens every turn; only a change is news.
        if str_field(message, "subtype") != Some("init") {
            return;
        }
        let Some(id) = str_field(message, "session_id") else {
            return;
        };
        self.can_compact = message["slash_commands"]
            .as_array()
            .is_some_and(|commands| commands.iter().any(|name| name == "compact"));
        let native = (
            id.to_owned(),
            str_field(message, "model").map(str::to_owned),
        );
        if self.native.as_ref() != Some(&native) {
            out.push(RunnerOutput::NativeSession {
                id: native.0.clone(),
                model: native.1.clone(),
            });
            self.native = Some(native);
        }
    }

    /// A shell command started in the background (recorded in
    /// `background-command`). A foreground command also announces itself
    /// but with `is_backgrounded` false; the call's own result ends it.
    fn task_started(&mut self, message: &Value, out: &mut Vec<RunnerOutput>) {
        let background = message.get("is_backgrounded").and_then(Value::as_bool) == Some(true);
        let (Some("local_bash"), true, Some(key)) = (
            str_field(message, "task_type"),
            background,
            str_field(message, "tool_use_id"),
        ) else {
            return;
        };
        if self.commands.iter().any(|command| command == key) {
            return;
        }
        self.commands.push(key.to_owned());
        out.push(RunnerOutput::SubagentStarted(SubagentStart {
            key: key.to_owned(),
            parent: None,
            role: COMMAND_ROLE.to_owned(),
            description: str_field(message, "description")
                .map_or_else(|| COMMAND_ROLE.to_owned(), tools::one_line),
            item_id: Some(key.to_owned()),
        }));
    }

    /// A task of the CLI's own is over. For a subagent that was left running
    /// in the background this is its end (recorded in `parallel-subagents`).
    /// One that ran in the foreground ends with the result of its call,
    /// which follows the notification (recorded in `subagent`).
    fn task_notification(&mut self, message: &Value, out: &mut Vec<RunnerOutput>) {
        let Some(key) = str_field(message, "tool_use_id") else {
            return;
        };
        let ok = str_field(message, "status") == Some("completed");
        if let Some(position) = self.commands.iter().position(|command| command == key) {
            self.commands.remove(position);
            out.push(RunnerOutput::SubagentEnded {
                key: key.to_owned(),
                ok,
            });
            return;
        }
        let background = |subagent: &Subagent| subagent.key == key && subagent.background;
        if self.subagents.iter().any(background) {
            self.end_subagent(key, ok, out);
        }
    }

    fn stream_event(&mut self, message: &Value, out: &mut Vec<RunnerOutput>) {
        let Some(event) = message.get("event") else {
            return;
        };
        let parent = parent_of(message);
        let index = event.get("index").and_then(Value::as_u64);
        let message_id = event
            .get("message")
            .and_then(|inner| str_field(inner, "id"))
            .or_else(|| str_field(message, "api_message_id"));
        self.enter_message(&parent, message_id, out);
        match str_field(event, "type") {
            Some("message_start" | "message_stop") => self.close_block(&parent, out),
            Some("content_block_start") => self.block_start(parent, index, event, out),
            Some("content_block_delta") => self.block_delta(&parent, index, event, out),
            Some("content_block_stop") => self.block_stop(&parent, index, out),
            _ => {}
        }
    }

    /// Notes the API message whose events arrive in `parent`'s scope. Another
    /// message: whatever the previous one left open is over.
    fn enter_message(
        &mut self,
        parent: &Option<String>,
        message_id: Option<&str>,
        out: &mut Vec<RunnerOutput>,
    ) {
        let Some(id) = message_id else {
            return;
        };
        let current = self
            .scopes
            .get(parent)
            .and_then(|s| s.message_id.as_deref());
        if current == Some(id) {
            return;
        }
        self.close_block(parent, out);
        self.scopes.entry(parent.clone()).or_default().message_id = Some(id.to_owned());
    }

    fn block_start(
        &mut self,
        parent: Option<String>,
        index: Option<u64>,
        event: &Value,
        out: &mut Vec<RunnerOutput>,
    ) {
        self.close_block(&parent, out);
        let block = event.get("content_block").unwrap_or(&Value::Null);
        // Tool calls become items from their complete message, which has the input.
        let Some((prose, initial)) = prose_in(block, &BLOCK_PROSE) else {
            return;
        };
        let item_id = self.mint_id();
        let owner = self.owner_of(&parent);
        let block = self.scopes.entry(parent).or_default().block.insert(Block {
            owner,
            index,
            prose,
            item_id,
            text: String::new(),
            started: false,
        });
        if prose == Prose::Text {
            block.start(out);
        }
        block.append(initial.unwrap_or_default(), out);
    }

    /// A chunk for the open block, if it is the block the delta names.
    fn block_delta(
        &mut self,
        parent: &Option<String>,
        index: Option<u64>,
        event: &Value,
        out: &mut Vec<RunnerOutput>,
    ) {
        let delta = event.get("delta").unwrap_or(&Value::Null);
        let Some((prose, chunk)) = prose_in(delta, &DELTA_PROSE) else {
            return;
        };
        let open = self.scopes.get_mut(parent).and_then(|s| s.block.as_mut());
        if let Some(block) = open.filter(|b| b.prose == prose && b.index == index) {
            block.append(chunk.unwrap_or_default(), out);
        }
    }

    fn block_stop(
        &mut self,
        parent: &Option<String>,
        index: Option<u64>,
        out: &mut Vec<RunnerOutput>,
    ) {
        let open = self.scopes.get(parent).and_then(|s| s.block.as_ref());
        if open.is_some_and(|block| block.index == index) {
            self.close_block(parent, out);
        }
    }

    fn assistant(&mut self, message: &Value, out: &mut Vec<RunnerOutput>) {
        let Some(inner) = message.get("message") else {
            return;
        };
        let blocks = inner.get("content").and_then(Value::as_array);
        let blocks = blocks.map(Vec::as_slice).unwrap_or_default();

        // The CLI words API failures as an assistant message. It is not the
        // model speaking, so it becomes an error instead of text.
        let synthetic = message.get("is_api_error_message").and_then(Value::as_bool) == Some(true)
            || str_field(message, "error").is_some();
        if synthetic {
            let text: Vec<&str> = blocks
                .iter()
                .filter_map(|block| str_field(block, "text"))
                .collect();
            self.error(&text.join("\n"), out);
            return;
        }

        let parent = parent_of(message);
        let owner = self.owner_of(&parent);
        let streamed = {
            let id = str_field(inner, "id");
            let streaming = self
                .scopes
                .get(&parent)
                .and_then(|s| s.message_id.as_deref());
            id.is_some() && id == streaming
        };
        for block in blocks {
            if let Some((prose, text)) = prose_in(block, &BLOCK_PROSE) {
                let text = text.unwrap_or_default();
                self.prose(&parent, &owner, prose, text, streamed, out);
            } else if str_field(block, "type") == Some("tool_use")
                && let (Some(id), Some(name)) = (str_field(block, "id"), str_field(block, "name"))
            {
                let input = block.get("input").cloned().unwrap_or_else(|| json!({}));
                self.start_tool(id, name, input, &owner, out);
            }
        }
    }

    /// A complete text or thinking block. When its message was streamed, the
    /// block only finishes the item its deltas built; otherwise it is the item.
    fn prose(
        &mut self,
        parent: &Option<String>,
        owner: &Option<String>,
        prose: Prose,
        text: &str,
        streamed: bool,
        out: &mut Vec<RunnerOutput>,
    ) {
        if streamed {
            let Some(scope) = self.scopes.get_mut(parent) else {
                return;
            };
            if let Some(mut block) = scope.block.take_if(|block| block.prose == prose) {
                // The complete text wins over the sum of the deltas.
                if !text.is_empty() {
                    if !block.started {
                        block.start(out);
                    }
                    block.text = text.to_owned();
                }
                block.complete(out);
            }
            return;
        }
        if text.is_empty() && prose == Prose::Reasoning {
            return;
        }
        let mut block = Block {
            owner: owner.clone(),
            index: None,
            prose,
            item_id: self.mint_id(),
            text: String::new(),
            started: false,
        };
        block.start(out);
        block.text = text.to_owned();
        block.complete(out);
    }

    /// Starts the item of a tool call made by `owner` (`None` for the lead).
    /// A call that starts a subagent announces it right after its item.
    fn start_tool(
        &mut self,
        id: &str,
        name: &str,
        input: Value,
        owner: &Option<String>,
        out: &mut Vec<RunnerOutput>,
    ) {
        if !self.started.insert(id.to_owned()) {
            return;
        }
        let view = tools::describe(name, &input, &self.cwd);
        let call = ToolCall {
            owner: owner.clone(),
            id: id.to_owned(),
            name: name.to_owned(),
            kind: view.kind,
            title: view.title,
            input,
            locations: view.locations,
        };
        out.push(event_of(
            owner,
            EventBody::ItemStarted {
                item: call.item(ItemStatus::Running, None),
            },
        ));
        if name == tools::PLAN_TOOL
            && let Some(entries) = tools::plan_entries(&call.input)
        {
            out.push(event_of(owner, EventBody::PlanUpdated { entries }));
        }
        if let Some(subagent) = tools::subagent(name, &call.input) {
            out.push(RunnerOutput::SubagentStarted(SubagentStart {
                key: id.to_owned(),
                parent: owner.clone(),
                role: subagent.role,
                description: subagent.description,
                item_id: Some(id.to_owned()),
            }));
            self.subagents.push(Subagent {
                key: id.to_owned(),
                parent: owner.clone(),
                background: subagent.background,
                detached: false,
            });
        }
        self.running.push(call);
    }

    fn user(&mut self, message: &Value, out: &mut Vec<RunnerOutput>) {
        // `--replay-user-messages`: the CLI echoes a text it was written when
        // it reads it, mid-turn at a tool boundary or at a turn's start
        // (observed on CLI 2.1.333).
        if message.get("isReplay").and_then(Value::as_bool) == Some(true) {
            if message.get("parent_tool_use_id").is_none_or(Value::is_null) {
                out.push(RunnerOutput::InputTaken);
            }
            return;
        }
        let blocks = message
            .get("message")
            .and_then(|inner| inner.get("content"))
            .and_then(Value::as_array);
        for block in blocks.map(Vec::as_slice).unwrap_or_default() {
            if str_field(block, "type") == Some("tool_result") {
                self.tool_result(message, block, out);
            }
        }
    }

    /// Completes the running call a `tool_result` block answers.
    fn tool_result(&mut self, message: &Value, block: &Value, out: &mut Vec<RunnerOutput>) {
        let Some(id) = str_field(block, "tool_use_id") else {
            return;
        };
        let Some(position) = self.running.iter().position(|call| call.id == id) else {
            tracing::debug!(
                tool_use_id = id,
                "result for a tool call that is not running"
            );
            return;
        };
        let call = self.running.remove(position);
        let status = self.result_status(message, block, id);
        let ok = status == ItemStatus::Completed;
        self.call_returned(id, ok, launched_in_background(message), out);
        let content = block.get("content").unwrap_or(&Value::Null);
        let result = message.get("tool_use_result").unwrap_or(&Value::Null);
        let output = tools::result_text(content);
        let plan = ok
            .then(|| self.tasks.apply(&call.name, &call.input, result, &output))
            .flatten();
        let read_path = if ok && call.name == "Read" {
            call.input.get("file_path").and_then(Value::as_str)
        } else {
            None
        };
        let measure = self
            .saved
            .measure(&call.id, &call.name, read_path, content, result);
        out.push(event_of(
            &call.owner,
            EventBody::ItemCompleted {
                item: call.item(status, Some(tools::capped(output))),
            },
        ));
        // After the call: the plan changed when the tool said so.
        if let Some(entries) = plan {
            out.push(event_of(&call.owner, EventBody::PlanUpdated { entries }));
        }
        out.push(event_of(&call.owner, measure));
    }

    /// Declined when its request was denied or refused, failed when the
    /// result says it is an error, completed otherwise.
    fn result_status(&mut self, message: &Value, block: &Value, id: &str) -> ItemStatus {
        let failed = block.get("is_error").and_then(Value::as_bool) == Some(true);
        if self.denied.remove(id) || rejected(message, id) {
            ItemStatus::Declined
        } else if failed {
            ItemStatus::Failed
        } else {
            ItemStatus::Completed
        }
    }

    /// What a returned call means for the subagent it ran, if it ran one.
    fn call_returned(&mut self, id: &str, ok: bool, launched: bool, out: &mut Vec<RunnerOutput>) {
        match self.subagents.iter_mut().find(|sub| sub.key == id) {
            // Launched in the background: its call is over, it is not.
            Some(subagent) if (subagent.background || launched) && ok => {
                subagent.background = true;
                subagent.detached = true;
            }
            // A subagent ends with the call that ran it.
            Some(_) => self.end_subagent(id, ok, out),
            None => {
                // Not a subagent, but its scope may have streamed.
                let scope = Some(id.to_owned());
                self.close_block(&scope, out);
                self.scopes.remove(&scope);
            }
        }
    }

    fn control_request(&mut self, message: &Value, out: &mut Vec<RunnerOutput>) {
        let (Some(request_id), Some(request)) =
            (str_field(message, "request_id"), message.get("request"))
        else {
            return;
        };
        if str_field(request, "subtype") != Some("can_use_tool") {
            tracing::debug!(
                subtype = str_field(request, "subtype"),
                "ignored a control request from claude"
            );
            return;
        }
        let Some(name) = str_field(request, "tool_name") else {
            return;
        };
        let input = request.get("input").cloned().unwrap_or_else(|| json!({}));
        let tool_use_id = str_field(request, "tool_use_id").map(str::to_owned);
        let asked = self
            .running
            .iter()
            .find(|call| Some(&call.id) == tool_use_id.as_ref());
        let owner = match asked {
            // Whoever made the call is who asks.
            Some(call) => call.owner.clone(),
            // The call is not known yet. Recorded requests name no scope
            // (they come after the call's message); one that did would name
            // it like every other message.
            None => self
                .owner_of(&parent_of(message))
                .or_else(|| self.owner_of(&parent_of(request))),
        };
        if let Some(id) = &tool_use_id {
            // The request normally follows the call's message. If it comes
            // first, the item starts here so that `item_id` points at one.
            self.start_tool(id, name, input.clone(), &owner, out);
        }
        let view = tools::describe(name, &input, &self.cwd);
        self.pending.insert(
            request_id.to_owned(),
            PendingPermission {
                tool_use_id: tool_use_id.clone(),
                input: input.clone(),
            },
        );
        out.push(RunnerOutput::PermissionRequest(PermissionAsk {
            request: PermissionRequest {
                id: request_id.to_owned(),
                tool_name: name.to_owned(),
                tool_kind: view.kind,
                title: view.title,
                input,
                item_id: tool_use_id,
                asks_user: None,
            },
            access: view.access,
            subagent: owner,
        }));
    }

    /// The CLI withdrawing a request of its own. Part of the SDK protocol;
    /// no recording holds one.
    fn cancel_request(&mut self, message: &Value) {
        if let Some(request_id) = str_field(message, "request_id") {
            self.pending.remove(request_id);
        }
    }

    /// The end of a turn: totals, the error if it failed, `TurnEnded`.
    fn result(&mut self, message: &Value, out: &mut Vec<RunnerOutput>) {
        self.close_all(false, out);
        self.count(message);
        out.push(event(EventBody::Usage {
            cost_usd: self.totals.cost_usd,
            cache_read: self.totals.cache_read,
            cache_write: self.totals.cache_write,
            tokens_in: self.totals.tokens_in,
            tokens_out: self.totals.tokens_out,
        }));

        let subtype = str_field(message, "subtype");
        let failed = message.get("is_error").and_then(Value::as_bool) == Some(true)
            || subtype.is_some_and(|subtype| subtype != "success");
        // An interrupted turn reports itself as an error, but it is what was asked for.
        let aborted = str_field(message, "terminal_reason")
            .is_some_and(|reason| reason.starts_with("aborted"));
        let refused = self.refused.take();
        if failed && !aborted {
            let text = failure(message, subtype);
            self.error(&text, out);
            out.extend(spent(refused, &text).map(RunnerOutput::LimitReached));
        }
        self.turn_error = None;
        out.push(RunnerOutput::TurnEnded);
    }

    /// Updates the running totals from a `result`.
    ///
    /// `total_cost_usd` and `modelUsage` are totals for the conversation, and
    /// a resumed process continues them. `modelUsage` is preferred over
    /// `usage`, which covers one turn and leaves out subagents.
    fn count(&mut self, message: &Value) {
        if let Some(cost) = message.get("total_cost_usd").and_then(Value::as_f64) {
            self.totals.cost_usd = self.totals.cost_usd.max(cost);
        }
        let tokens = |usage: &Value, key: &str| usage.get(key).and_then(Value::as_u64).unwrap_or(0);
        let models = message.get("modelUsage").and_then(Value::as_object);
        if let Some(models) = models.filter(|models| !models.is_empty()) {
            let (mut tokens_in, mut tokens_out) = (0, 0);
            for usage in models.values() {
                tokens_in += tokens(usage, "inputTokens")
                    + tokens(usage, "cacheReadInputTokens")
                    + tokens(usage, "cacheCreationInputTokens");
                tokens_out += tokens(usage, "outputTokens");
            }
            if tokens_in >= self.totals.tokens_in {
                let sum = |key: &str| {
                    models
                        .values()
                        .map(|m| m.get(key)?.as_u64())
                        .sum::<Option<u64>>()
                };
                self.totals.cache_read = sum("cacheReadInputTokens");
                self.totals.cache_write = sum("cacheCreationInputTokens");
                self.totals.tokens_in = tokens_in;
            }
            self.totals.tokens_out = self.totals.tokens_out.max(tokens_out);
        } else if let Some(usage) = message.get("usage") {
            let increment = |previous: Option<u64>, key: &str| {
                let base = if self.totals.tokens_in == 0 {
                    0
                } else {
                    previous?
                };
                base.checked_add(usage.get(key)?.as_u64()?)
            };
            self.totals.cache_read = increment(self.totals.cache_read, "cache_read_input_tokens");
            self.totals.cache_write =
                increment(self.totals.cache_write, "cache_creation_input_tokens");
            self.totals.tokens_in += tokens(usage, "input_tokens")
                + tokens(usage, "cache_read_input_tokens")
                + tokens(usage, "cache_creation_input_tokens");
            self.totals.tokens_out += tokens(usage, "output_tokens");
        }
    }

    /// Shows an error once per turn, however many messages repeat it.
    fn error(&mut self, text: &str, out: &mut Vec<RunnerOutput>) {
        let text = text.trim();
        let mut message: String = text.chars().take(ERROR_CHARS).collect();
        if text.chars().count() > ERROR_CHARS {
            message.push('…');
        }
        if message.is_empty() || self.turn_error.as_deref() == Some(&message) {
            return;
        }
        out.push(event(EventBody::Error {
            message: message.clone(),
        }));
        self.turn_error = Some(message);
    }

    fn close_block(&mut self, parent: &Option<String>, out: &mut Vec<RunnerOutput>) {
        if let Some(mut block) = self.scopes.get_mut(parent).and_then(|s| s.block.take()) {
            block.complete(out);
        }
    }

    /// The subagent output in the scope `parent` belongs to: the one whose
    /// call has that id, while it runs. Anything else is the lead's.
    fn owner_of(&self, parent: &Option<String>) -> Option<String> {
        let key = parent.as_deref()?;
        let running = self.subagents.iter().any(|subagent| subagent.key == key);
        running.then(|| key.to_owned())
    }

    /// True for a subagent that goes on when the turn ends: one whose
    /// background call returned, and the subagents below it.
    fn outlives_turn(&self, key: &str) -> bool {
        let mut next = Some(key);
        while let Some(key) = next {
            let Some(subagent) = self.subagents.iter().find(|sub| sub.key == key) else {
                return false;
            };
            if subagent.background && subagent.detached {
                return true;
            }
            next = subagent.parent.as_deref();
        }
        false
    }

    /// Ends a subagent: first the subagents it started, cut short, then
    /// what it left open (prose with what arrived, its tool calls as
    /// failed), then the subagent itself. The item of its own call is the
    /// caller's and completes after this.
    fn end_subagent(&mut self, key: &str, ok: bool, out: &mut Vec<RunnerOutput>) {
        if !self.subagents.iter().any(|subagent| subagent.key == key) {
            return;
        }
        let child_of = |subagent: &&Subagent| subagent.parent.as_deref() == Some(key);
        while let Some(child) = self.subagents.iter().find(child_of) {
            let child = child.key.clone();
            self.end_subagent(&child, false, out);
        }
        let owner = Some(key.to_owned());
        self.close_block(&owner, out);
        self.scopes.remove(&owner);
        let (own, others): (Vec<ToolCall>, Vec<ToolCall>) = std::mem::take(&mut self.running)
            .into_iter()
            .partition(|call| call.owner == owner);
        self.running = others;
        for call in own {
            // Nobody is left to act on an answer.
            self.pending
                .retain(|_, pending| pending.tool_use_id.as_deref() != Some(&call.id));
            let status = self.cut_status(&call);
            out.push(event_of(
                &owner,
                EventBody::ItemCompleted {
                    item: call.item(status, None),
                },
            ));
        }
        self.subagents.retain(|subagent| subagent.key != key);
        out.push(RunnerOutput::SubagentEnded {
            key: key.to_owned(),
            ok,
        });
    }

    /// How a call that never got its result ends: declined when its request
    /// was denied, failed otherwise.
    fn cut_status(&mut self, call: &ToolCall) -> ItemStatus {
        if self.denied.remove(&call.id) {
            ItemStatus::Declined
        } else {
            ItemStatus::Failed
        }
    }

    /// Completes what is open: prose with what arrived, tool calls as failed
    /// (or declined, when their request was denied), subagents as cut short.
    /// Also voids the permission requests nobody answered.
    ///
    /// At the end of a turn (`everything` is false) a subagent that was left
    /// running in the background stays, with what it has open: the CLI goes
    /// on reporting its work. At the end of the stream nothing stays.
    fn close_all(&mut self, everything: bool, out: &mut Vec<RunnerOutput>) {
        // Subagents first: the call that ran one completes after it ended.
        loop {
            let ends = |sub: &&Subagent| everything || !self.outlives_turn(&sub.key);
            let Some(key) = self.subagents.iter().find(ends).map(|sub| sub.key.clone()) else {
                break;
            };
            self.end_subagent(&key, false, out);
        }
        // Every subagent still here stays, and so does what is its own.
        for (parent, scope) in std::mem::take(&mut self.scopes) {
            if self.owner_of(&parent).is_some() {
                self.scopes.insert(parent, scope);
            } else if let Some(mut block) = scope.block {
                block.complete(out);
            }
        }
        let (kept, cut): (Vec<ToolCall>, Vec<ToolCall>) = std::mem::take(&mut self.running)
            .into_iter()
            .partition(|call| call.owner.is_some());
        self.running = kept;
        for call in cut {
            let status = self.cut_status(&call);
            out.push(event(EventBody::ItemCompleted {
                item: call.item(status, None),
            }));
        }
        self.denied.clear();
        self.pending.clear();
    }

    fn mint_id(&mut self) -> String {
        self.minted += 1;
        format!("{}-{}", self.id_prefix, self.minted)
    }
}

impl Block {
    fn start(&mut self, out: &mut Vec<RunnerOutput>) {
        self.started = true;
        out.push(event_of(
            &self.owner,
            EventBody::ItemStarted {
                item: Item {
                    id: self.item_id.clone(),
                    status: ItemStatus::Running,
                    content: self.prose.content(String::new()),
                },
            },
        ));
    }

    fn append(&mut self, chunk: &str, out: &mut Vec<RunnerOutput>) {
        if chunk.is_empty() {
            return;
        }
        if !self.started {
            self.start(out);
        }
        self.text.push_str(chunk);
        out.push(event_of(
            &self.owner,
            EventBody::ItemDelta {
                item_id: self.item_id.clone(),
                delta: self.prose.delta(chunk.to_owned()),
            },
        ));
    }

    /// Completes the item, if the block ever became one.
    fn complete(&mut self, out: &mut Vec<RunnerOutput>) {
        if !self.started {
            return;
        }
        self.started = false;
        out.push(event_of(
            &self.owner,
            EventBody::ItemCompleted {
                item: Item {
                    id: self.item_id.clone(),
                    status: ItemStatus::Completed,
                    content: self.prose.content(std::mem::take(&mut self.text)),
                },
            },
        ));
    }
}

impl Mapper {
    /// A `rate_limit_event`: the plan's windows (integrations spec, section 1).
    /// The refusing one is kept for the end of the turn.
    fn rate_limits(&mut self, message: &Value, out: &mut Vec<RunnerOutput>) {
        let windows = rate_limit_windows(message);
        if windows.is_empty() {
            return;
        }
        self.refused = windows.iter().find(|window| window.refused).cloned();
        out.push(RunnerOutput::Limits(windows));
    }
}

/// Whether a failed turn ran out of the plan's allowance, and which window
/// did (integrations spec, section 1): a window refused during the turn, or
/// the CLI's own words for it. ⚠️ Read from the CLI's code (2.1.332), never
/// recorded: no plan was exhausted to observe it.
fn spent(refused: Option<LimitWindow>, text: &str) -> Option<LimitReached> {
    let said = limit_text(text);
    if refused.is_none() && said.is_none() {
        return None;
    }
    let said = said.unwrap_or_default();
    Some(LimitReached {
        window: refused.as_ref().map(|w| w.name.clone()).or(said.window),
        resets_at: refused.and_then(|w| w.resets_at).or(said.resets_at),
    })
}

/// "You've hit your session limit · resets 3pm", or the older
/// "Claude AI usage limit reached|<epoch seconds>". "Rate limited" is a
/// throttle the CLI retries, not this.
fn limit_text(text: &str) -> Option<LimitReached> {
    let lower = text.to_lowercase();
    if let Some(at) = lower.find("usage limit reached") {
        let seconds = lower[at..]
            .split_once('|')
            .and_then(|(_, rest)| rest.trim().split(|c: char| !c.is_ascii_digit()).next())
            .and_then(|digits| digits.parse::<f64>().ok());
        return Some(LimitReached {
            window: None,
            resets_at: seconds.and_then(|s| epoch_ms(&json!(s))),
        });
    }
    let (_, rest) = lower.split_once("hit your ")?;
    let (kind, _) = rest.split_once("limit")?;
    let window = match kind.trim() {
        "session" | "5-hour" => Some("five_hour"),
        "weekly" => Some("seven_day"),
        "" | "usage" | "monthly" | "opus" | "sonnet" => None,
        _ => return None,
    };
    Some(LimitReached {
        window: window.map(str::to_owned),
        resets_at: None,
    })
}

/// The windows of a `rate_limit_event`. `unifiedWindows` holds every
/// window by name; without it, the event only describes the window it is
/// about, at its top level.
fn rate_limit_windows(message: &Value) -> Vec<LimitWindow> {
    let Some(info) = message
        .get("rate_limit_info")
        .filter(|info| info.is_object())
    else {
        return Vec::new();
    };
    let mut windows: Vec<LimitWindow> = info
        .get("unifiedWindows")
        .and_then(Value::as_object)
        .into_iter()
        .flatten()
        .filter_map(|(name, window)| limit_window(name, window))
        .collect();
    if windows.is_empty()
        && let Some(name) = str_field(info, "rateLimitType")
    {
        windows.extend(limit_window(name, info));
    }
    // The top level speaks for the window it names, whatever that one says.
    let top_refuses =
        str_field(info, "status").is_some_and(|status| !status.starts_with("allowed"));
    if top_refuses && let Some(name) = str_field(info, "rateLimitType") {
        for window in windows.iter_mut().filter(|window| window.name == name) {
            window.refused = true;
        }
    }
    windows
}

/// One window. `utilization` is the share used, from 0 to 1; a window that
/// says neither how much is used nor that it refuses is not worth showing.
/// Any status but an allowed one refuses (`allowed_warning` still allows).
fn limit_window(name: &str, window: &Value) -> Option<LimitWindow> {
    if name.trim().is_empty() || !window.is_object() {
        return None;
    }
    let refused = str_field(window, "status").is_some_and(|status| !status.starts_with("allowed"));
    let used = match window.get("utilization").and_then(Value::as_f64) {
        Some(used) if used.is_finite() => used.clamp(0.0, 1.0),
        _ if refused => 1.0,
        _ => return None,
    };
    Some(LimitWindow {
        name: name.to_owned(),
        used,
        resets_at: window.get("resetsAt").and_then(epoch_ms),
        refused,
    })
}

/// The CLI gives reset times in Unix seconds. A value already in
/// milliseconds (after the year 33658 in seconds) is taken as it is.
fn epoch_ms(value: &Value) -> Option<i64> {
    const MS_THRESHOLD: f64 = 1e12;
    let number = value
        .as_f64()
        .filter(|number| number.is_finite() && *number > 0.0)?;
    let ms = if number >= MS_THRESHOLD {
        number
    } else {
        number * 1000.0
    };
    // Far beyond any reset time; refuses what would not fit.
    (ms < 1e15).then_some(ms.round() as i64)
}

fn event(body: EventBody) -> RunnerOutput {
    RunnerOutput::Event(body)
}

/// An event of the subagent `owner`, or of the lead when there is none.
fn event_of(owner: &Option<String>, body: EventBody) -> RunnerOutput {
    match owner {
        Some(key) => RunnerOutput::SubagentEvent {
            key: key.clone(),
            body,
        },
        None => event(body),
    }
}

/// One entry of `updatedPermissions`, in the shape of the CLI's own
/// suggestions: a directory to work in, or a rule that allows reading below
/// one. A rule's path starts with `//` when it is absolute.
fn permission_update(grant: &DirGrant) -> Value {
    let dir = grant.dir.to_string_lossy();
    if grant.write {
        json!({ "type": "addDirectories", "directories": [dir], "destination": "session" })
    } else {
        json!({
            "type": "addRules",
            "rules": [{ "toolName": "Read", "ruleContent": format!("/{dir}/**") }],
            "behavior": "allow",
            "destination": "session",
        })
    }
}

fn str_field<'a>(value: &'a Value, key: &str) -> Option<&'a str> {
    value.get(key).and_then(Value::as_str)
}

/// Each prose `type` of a content block or a delta, its kind, and the field
/// that holds its text.
type ProseTypes = [(&'static str, Prose, &'static str); 2];

const BLOCK_PROSE: ProseTypes = [
    ("text", Prose::Text, "text"),
    ("thinking", Prose::Reasoning, "thinking"),
];

const DELTA_PROSE: ProseTypes = [
    ("text_delta", Prose::Text, "text"),
    ("thinking_delta", Prose::Reasoning, "thinking"),
];

/// The kind and text of a block or delta whose `type` is one of `types`.
fn prose_in<'a>(value: &'a Value, types: &ProseTypes) -> Option<(Prose, Option<&'a str>)> {
    let kind = str_field(value, "type")?;
    let (_, prose, field) = types.iter().find(|(name, ..)| *name == kind)?;
    Some((*prose, str_field(value, field)))
}

/// The subagent a message belongs to: the tool-use id of the call that runs it.
fn parent_of(message: &Value) -> Option<String> {
    str_field(message, "parent_tool_use_id").map(str::to_owned)
}

/// True when the `user` message that carries an `Agent` call's result says
/// the subagent was only launched and runs on (recorded in
/// `parallel-subagents`, where the CLI chose that without being asked).
fn launched_in_background(message: &Value) -> bool {
    let result = message.get("tool_use_result").unwrap_or(&Value::Null);
    str_field(result, "status") == Some("async_launched")
        || result.get("isAsync").and_then(Value::as_bool) == Some(true)
}

/// True when the `user` message says the call was refused at a permission
/// prompt, by the user or by a rule, rather than failed or interrupted.
fn rejected(message: &Value, tool_use_id: &str) -> bool {
    let meta = message.get("tool_result_meta").and_then(Value::as_array);
    meta.map(Vec::as_slice)
        .unwrap_or_default()
        .iter()
        .filter(|entry| str_field(entry, "id") == Some(tool_use_id))
        .filter_map(|entry| entry.get("permission_decision"))
        .any(|decision| str_field(decision, "decision") == Some("reject"))
}

/// A short account of why a `result` is an error.
fn failure(message: &Value, subtype: Option<&str>) -> String {
    if let Some(text) = str_field(message, "result").filter(|text| !text.trim().is_empty()) {
        return text.to_owned();
    }
    let errors: Vec<&str> = message
        .get("errors")
        .and_then(Value::as_array)
        .map(Vec::as_slice)
        .unwrap_or_default()
        .iter()
        .filter_map(Value::as_str)
        .collect();
    if !errors.is_empty() {
        return errors.join("\n");
    }
    match subtype {
        Some("error_max_turns") => "The agent reached its turn limit.".to_owned(),
        Some("error_max_budget_usd") => "The agent reached its budget.".to_owned(),
        Some(subtype) if subtype != "success" => {
            format!("The turn ended with an error ({subtype}).")
        }
        _ => "The turn ended with an error.".to_owned(),
    }
}

#[cfg(test)]
mod tests;
