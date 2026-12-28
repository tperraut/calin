use std::collections::HashSet;

use super::*;
use crate::golden::{self, Dir, records};

mod background;

/// The working directory every scrubbed fixture was recorded in.
const FIXTURE_CWD: &str = "/work";

const PREFIX: &str = "codex-1";

#[test]
fn cached_input_is_already_in_the_codex_total() {
    let line = json!({"method":"thread/tokenUsage/updated","params":{"threadId":"t1","tokenUsage":{"total":{"inputTokens":120,"cachedInputTokens":90,"outputTokens":12}}}});
    let outputs = started(PermissionMode::Ask).line(&line.to_string()).outputs;
    assert!(matches!(
        outputs.as_slice(),
        [RunnerOutput::Event(EventBody::Usage {
            tokens_in: 120,
            tokens_out: 12,
            cache_read: Some(90),
            cache_write: None,
            ..
        })]
    ));
}

fn fixture(name: &str) -> PathBuf {
    let path = golden::fixtures_dir("codex")
        .join("0.172.0")
        .join(format!("{name}.jsonl"));
    assert!(path.is_file(), "no fixture {}", path.display());
    path
}

fn opening(mode: PermissionMode) -> Opening {
    Opening {
        cwd: FIXTURE_CWD.into(),
        mode,
        ..Opening::default()
    }
}

/// How the recording was started, read back from what was written.
fn recorded_opening(ins: &[Value]) -> Opening {
    let thread = ins
        .iter()
        .find(|m| {
            m["method"]
                .as_str()
                .is_some_and(|m| m.starts_with("thread/"))
        })
        .expect("a thread request");
    let params = &thread["params"];
    let mode = match (
        params["approvalPolicy"].as_str(),
        params["sandbox"].as_str(),
    ) {
        (Some("never"), _) => PermissionMode::Autonomous,
        (_, Some("workspace-write")) => PermissionMode::AcceptEdits,
        _ => PermissionMode::Ask,
    };
    Opening {
        model: params["model"].as_str().map(str::to_owned),
        resume: params["threadId"].as_str().map(str::to_owned),
        ..opening(mode)
    }
}

fn text_of(turn_start: &Value) -> String {
    turn_start["params"]["input"][0]["text"]
        .as_str()
        .unwrap()
        .to_owned()
}

/// Replays a recording the way the driver runs the protocol: the CLI's
/// lines in order, and the orchestrator's own inputs (later turns, an
/// interrupt, permission answers) where the recording has them. Returns the
/// outputs and every line the protocol wrote.
fn replay(path: &Path) -> (Vec<RunnerOutput>, Vec<Value>) {
    let records = records(path);
    let ins: Vec<Value> = records
        .iter()
        .filter(|(dir, _)| *dir == Dir::In)
        .map(|(_, m)| m.clone())
        .collect();
    let mut codex = Codex::new(recorded_opening(&ins), PREFIX.into());
    let first = ins.iter().find(|m| m["method"] == "turn/start").unwrap();
    let mut writes = codex.open(&text_of(first));
    let mut outputs = Vec::new();
    let mut turns = 0;
    for (dir, message) in records {
        match dir {
            Dir::Out => {
                let reply = codex.line(&message.to_string());
                assert_eq!(reply.fatal, None, "{}", path.display());
                outputs.extend(reply.outputs);
                writes.extend(reply.writes);
            }
            Dir::In => match message["method"].as_str() {
                Some("turn/start") => {
                    turns += 1;
                    if turns > 1 {
                        writes.extend(codex.user_message(&text_of(&message)));
                    }
                }
                Some("turn/interrupt") => writes.extend(codex.interrupt()),
                Some(_) => {}
                None => {
                    let id = format!("{PREFIX}-request-{}", rpc_text(&message["id"]));
                    let decision = match message["result"]["decision"].as_str() {
                        Some("accept") => PermissionDecision::Allow,
                        _ => PermissionDecision::Deny,
                    };
                    writes.extend(codex.decide(&id, decision, None, &[]));
                }
            },
        }
    }
    outputs.extend(codex.finish());
    (outputs, writes)
}

/// The client version changes with every release; nothing else may.
fn without_version(mut message: Value) -> Value {
    if message["method"] == "initialize" {
        message["params"]["clientInfo"]["version"] = json!("x");
    }
    message
}

#[test]
fn every_fixture_maps_to_its_expected_outputs() {
    for path in golden::fixtures("codex", 5) {
        let (outputs, _) = replay(&path);
        check_invariants(&path, &outputs);
        golden::check(&path, &outputs);
    }
}

#[test]
fn every_fixture_writes_what_was_recorded() {
    for path in golden::fixtures("codex", 5) {
        let (_, writes) = replay(&path);
        let recorded: Vec<Value> = records(&path)
            .into_iter()
            .filter(|(dir, _)| *dir == Dir::In)
            .map(|(_, m)| without_version(m))
            .collect();
        let writes: Vec<Value> = writes.into_iter().map(without_version).collect();
        assert_eq!(writes, recorded, "{}", path.display());
    }
}

/// Item ids are unique, every item starts before it changes, a subagent
/// says nothing before its start or after its end, the agent leaves nothing
/// open at a turn's end, and nothing at all outlives the process.
fn check_invariants(path: &Path, outputs: &[RunnerOutput]) {
    let mut started = HashSet::new();
    let mut open = HashSet::new();
    let mut open_in_subagents = HashSet::new();
    let mut keys = HashSet::new();
    let mut running = HashSet::new();
    for output in outputs {
        match output {
            RunnerOutput::SubagentStarted(start) => {
                assert!(keys.insert(&start.key), "{}: {start:?}", path.display());
                running.insert(&start.key);
            }
            RunnerOutput::SubagentEnded { key, .. } => {
                assert!(running.remove(key), "{}: {key}", path.display());
                assert!(
                    !open_in_subagents.iter().any(|(owner, _)| *owner == key),
                    "{}: {key} ended with {open_in_subagents:?}",
                    path.display()
                );
            }
            RunnerOutput::SubagentEvent { key, body } => {
                assert!(running.contains(key), "{}: {body:?}", path.display());
                match body {
                    EventBody::ItemStarted { item } => {
                        assert!(started.insert(item.id.clone()), "{}", path.display());
                        open_in_subagents.insert((key, item.id.clone()));
                    }
                    EventBody::ItemDelta { item_id, .. } => {
                        let item = (key, item_id.clone());
                        assert!(open_in_subagents.contains(&item), "{}", path.display());
                    }
                    EventBody::ItemCompleted { item } => {
                        let item = (key, item.id.clone());
                        assert!(open_in_subagents.remove(&item), "{}", path.display());
                    }
                    EventBody::Usage { .. } => panic!("{}: {body:?}", path.display()),
                    _ => {}
                }
            }
            RunnerOutput::Event(EventBody::ItemStarted { item }) => {
                assert!(
                    started.insert(item.id.clone()),
                    "{}: {}",
                    path.display(),
                    item.id
                );
                open.insert(item.id.clone());
            }
            RunnerOutput::Event(EventBody::ItemDelta { item_id, .. }) => {
                assert!(open.contains(item_id), "{}: {item_id}", path.display());
            }
            RunnerOutput::Event(EventBody::ItemCompleted { item }) => {
                assert!(open.remove(&item.id), "{}: {}", path.display(), item.id);
            }
            RunnerOutput::TurnEnded => {
                assert!(
                    open.is_empty(),
                    "{}: open at turn end {open:?}",
                    path.display()
                );
            }
            _ => {}
        }
    }
    assert!(running.is_empty(), "{}: {running:?}", path.display());
}

fn outputs_of(path: &str) -> Vec<RunnerOutput> {
    replay(&fixture(path)).0
}

#[test]
fn the_thread_is_announced_with_its_model() {
    let outputs = outputs_of("edit-file");
    let RunnerOutput::NativeSession { model, .. } = &outputs[0] else {
        panic!("{:?}", outputs[0]);
    };
    assert_eq!(model.as_deref(), Some("gpt-6-luna"));
}

#[test]
fn an_approved_patch_names_its_file_and_completes_as_an_edit() {
    let outputs = outputs_of("edit-file");
    let ask = outputs
        .iter()
        .find_map(|o| match o {
            RunnerOutput::PermissionRequest(ask) if ask.request.tool_name == "apply_patch" => {
                Some(ask)
            }
            _ => None,
        })
        .unwrap();
    assert_eq!(
        ask.access,
        ToolAccess::Files {
            paths: vec!["/work/notes.txt".into()],
            write: true
        }
    );
    let edit = outputs.iter().find_map(|o| match o {
        RunnerOutput::Event(EventBody::ItemCompleted { item }) => match &item.content {
            ItemContent::Tool {
                tool_kind: ToolKind::Edit,
                locations,
                ..
            } => Some((item.status, locations.clone())),
            _ => None,
        },
        _ => None,
    });
    assert_eq!(
        edit,
        Some((ItemStatus::Completed, vec!["/work/notes.txt".to_owned()]))
    );
}

#[test]
fn a_denied_patch_is_declined() {
    let outputs = outputs_of("deny-command");
    assert!(outputs.iter().any(|o| matches!(
        o,
        RunnerOutput::Event(EventBody::ItemCompleted { item })
            if item.status == ItemStatus::Declined
    )));
}

#[test]
fn an_interrupted_command_fails_and_the_next_turn_runs() {
    let outputs = outputs_of("interrupt");
    let turns = outputs
        .iter()
        .filter(|o| **o == RunnerOutput::TurnEnded)
        .count();
    assert_eq!(turns, 2);
    assert!(outputs.iter().any(|o| matches!(
        o,
        RunnerOutput::Event(EventBody::ItemCompleted { item })
            if item.status == ItemStatus::Failed
    )));
    assert!(
        !outputs
            .iter()
            .any(|o| matches!(o, RunnerOutput::Event(EventBody::Error { .. })))
    );
}

#[test]
fn an_unsupported_model_is_an_error_in_the_transcript() {
    let outputs = outputs_of("unknown-model");
    let error = outputs.iter().find_map(|o| match o {
        RunnerOutput::Event(EventBody::Error { message }) => Some(message.clone()),
        _ => None,
    });
    assert!(error.unwrap().contains("calin-no-such-model"));
    assert_eq!(outputs.last(), Some(&RunnerOutput::TurnEnded));
}

#[test]
fn limit_windows_are_named_like_the_claude_ones() {
    let snapshot = json!({
        "primary": { "usedPercent": 42.0, "windowDurationMins": 300, "resetsAt": 1_800_000_000 },
        "secondary": { "usedPercent": 100.0, "windowDurationMins": 10080, "resetsAt": null },
        "rateLimitReachedType": "rate_limit_reached",
    });
    let windows = limit_windows(&snapshot);
    assert_eq!(
        windows,
        [
            LimitWindow {
                name: "five_hour".into(),
                used: 0.42,
                resets_at: Some(1_800_000_000_000),
                refused: false,
            },
            LimitWindow {
                name: "seven_day".into(),
                used: 1.0,
                resets_at: None,
                refused: true,
            },
        ]
    );
    let odd = json!({ "primary": { "usedPercent": 5.0, "windowDurationMins": 60 } });
    assert_eq!(limit_windows(&odd)[0].name, "60_minutes");
    assert!(limit_windows(&json!({})).is_empty());
}

/// Lines in, outputs and writes out, starting from an open thread `t1`.
fn started(mode: PermissionMode) -> Codex {
    let mut codex = Codex::new(opening(mode), PREFIX.into());
    codex.open("go");
    let mut reply = codex.line(&json!({ "id": 1, "result": {} }).to_string());
    assert_eq!(reply.writes[1]["method"], "thread/start");
    reply = codex.line(
        &json!({ "id": 2, "result": { "thread": { "id": "t1" }, "model": "m" } }).to_string(),
    );
    assert_eq!(reply.writes[0]["method"], "turn/start");
    codex
}

#[test]
fn compaction_observed_only_on_this_threads_completed_item() {
    let mut codex = started(PermissionMode::Ask);
    for (thread, method, observed) in [
        ("t1", "item/started", false),
        ("t2", "item/completed", false),
        ("t1", "item/completed", true),
    ] {
        let line = json!({"method": method, "params": {"threadId": thread, "item": {"id":"c", "type":"contextCompaction"}}});
        let reply = codex.line(&line.to_string());
        let expected = event(EventBody::Compaction {
            action: calin_proto::CompactionAction::Observed,
            context: None,
        });
        assert_eq!(
            reply.outputs,
            observed.then_some(expected).into_iter().collect::<Vec<_>>()
        );
    }
}

#[test]
fn compaction_uses_the_open_thread_and_a_refusal_keeps_the_session_usable() {
    let mut codex = started(PermissionMode::Ask);
    let request = codex.compact().unwrap();
    assert_eq!(request["method"], "thread/compact/start");
    assert_eq!(request["params"], json!({"threadId":"t1"}));
    let refused = codex.line(
        &json!({"id":request["id"], "error":{"code":-32601,"message":"unknown method"}})
            .to_string(),
    );
    assert!(refused.fatal.is_none());
    assert_eq!(refused.outputs.last(), Some(&RunnerOutput::TurnEnded));
    assert_eq!(codex.compact(), None);
    let turn = codex.user_message("next");
    assert_eq!(turn[0]["params"]["sandboxPolicy"]["type"], "readOnly");
}

#[test]
fn each_mode_has_its_sandbox_and_approval_policy() {
    for (mode, policy, sandbox, turn_sandbox) in [
        (PermissionMode::Ask, "untrusted", "read-only", "readOnly"),
        (
            PermissionMode::AcceptEdits,
            "untrusted",
            "workspace-write",
            "workspaceWrite",
        ),
        // Autonomous: the whole machine, network included, and never a question.
        (
            PermissionMode::Autonomous,
            "never",
            "danger-full-access",
            "dangerFullAccess",
        ),
    ] {
        let mut codex = Codex::new(
            Opening {
                add_dirs: vec!["/other".into()],
                tool_endpoint: Some("http://127.0.0.1:1/api/v1/mcp/t".into()),
                system_prompt: Some("You run inside Calin.".into()),
                ..opening(mode)
            },
            PREFIX.into(),
        );
        codex.open("go");
        let reply = codex.line(&json!({ "id": 1, "result": {} }).to_string());
        let thread = &reply.writes[1]["params"];
        assert_eq!(thread["approvalPolicy"], policy);
        assert_eq!(thread["sandbox"], sandbox);
        assert_eq!(thread["developerInstructions"], "You run inside Calin.");
        assert_eq!(
            thread["config"]["mcp_servers.calin"]["url"],
            "http://127.0.0.1:1/api/v1/mcp/t"
        );
        let reply =
            codex.line(&json!({ "id": 2, "result": { "thread": { "id": "t1" } } }).to_string());
        let turn = &reply.writes[0]["params"];
        assert_eq!(turn["sandboxPolicy"]["type"], turn_sandbox);
        if mode == PermissionMode::AcceptEdits {
            assert_eq!(
                turn["sandboxPolicy"]["writableRoots"],
                json!(["/work", "/other"])
            );
        } else {
            assert!(turn["sandboxPolicy"].get("writableRoots").is_none());
        }
    }
}

#[test]
fn a_thread_that_cannot_start_ends_the_agent() {
    let mut codex = Codex::new(
        Opening {
            resume: Some("gone".into()),
            ..opening(PermissionMode::Ask)
        },
        PREFIX.into(),
    );
    codex.open("go");
    let reply = codex.line(&json!({ "id": 1, "result": {} }).to_string());
    assert_eq!(reply.writes[1]["method"], "thread/resume");
    let reply = codex.line(
        &json!({ "id": 2, "error": { "code": -32600, "message": "no rollout found for thread id gone" } })
            .to_string(),
    );
    assert_eq!(
        reply.fatal.as_deref(),
        Some("no rollout found for thread id gone")
    );
    assert!(matches!(
        &reply.outputs[0],
        RunnerOutput::Event(EventBody::Error { .. })
    ));
}

#[test]
fn an_interrupt_before_the_turn_is_known_waits_for_it() {
    let mut codex = started(PermissionMode::Ask);
    assert!(codex.interrupt().is_empty());
    let reply = codex.line(&json!({ "id": 3, "result": { "turn": { "id": "u1" } } }).to_string());
    assert_eq!(reply.writes[0]["method"], "turn/interrupt");
    assert_eq!(
        reply.writes[0]["params"],
        json!({ "threadId": "t1", "turnId": "u1" })
    );
}

#[test]
fn another_threads_messages_are_left_out() {
    let mut codex = started(PermissionMode::Ask);
    let foreign = json!({
        "method": "turn/completed",
        "params": { "threadId": "child", "turn": { "id": "x", "status": "completed" } },
    });
    assert!(codex.line(&foreign.to_string()).outputs.is_empty());
    let own = json!({
        "method": "turn/completed",
        "params": { "threadId": "t1", "turn": { "id": "u1", "status": "failed", "error": null } },
    });
    let outputs = codex.line(&own.to_string()).outputs;
    assert_eq!(
        outputs,
        [
            event(EventBody::Error {
                message: "the turn failed".into()
            }),
            RunnerOutput::TurnEnded
        ]
    );
}

#[test]
fn permission_and_elicitation_requests_are_answered_in_their_own_shapes() {
    let mut codex = started(PermissionMode::Ask);
    let asked = json!({ "network": { "enabled": true }, "fileSystem": null });
    let reply = codex.line(
        &json!({
            "id": 7, "method": "item/permissions/requestApproval",
            "params": { "threadId": "t1", "itemId": "i1", "reason": "fetch", "permissions": asked },
        })
        .to_string(),
    );
    assert_eq!(reply.outputs.len(), 1);
    let allow = codex.decide("codex-1-request-7", PermissionDecision::Allow, None, &[]);
    assert_eq!(
        allow,
        Some(json!({ "id": 7, "result": { "permissions": asked, "scope": "turn" } }))
    );
    assert_eq!(
        codex.decide("codex-1-request-7", PermissionDecision::Allow, None, &[]),
        None
    );

    let reply = codex.line(
        &json!({
            "id": "e1", "method": "mcpServer/elicitation/request",
            "params": { "threadId": "t1", "serverName": "calin", "mode": "form", "message": "Run dispatch?" },
        })
        .to_string(),
    );
    let RunnerOutput::PermissionRequest(ask) = &reply.outputs[0] else {
        panic!("{:?}", reply.outputs);
    };
    assert_eq!(ask.access, ToolAccess::Orchestrator);
    assert_eq!(ask.request.title, "Run dispatch?");
    let deny = codex.decide("codex-1-request-e1", PermissionDecision::Deny, None, &[]);
    assert_eq!(
        deny.unwrap(),
        json!({ "id": "e1", "result": { "action": "decline", "content": null, "_meta": null } })
    );
}

#[test]
fn requests_this_client_does_not_offer_are_refused() {
    let mut codex = started(PermissionMode::Ask);
    let reply = codex.line(
        &json!({ "id": 9, "method": "account/chatgptAuthTokens/refresh", "params": {} })
            .to_string(),
    );
    assert!(reply.outputs.is_empty());
    assert_eq!(reply.writes[0]["id"], 9);
    assert_eq!(reply.writes[0]["error"]["code"], METHOD_NOT_FOUND);
}

#[test]
fn a_granted_directory_is_writable_from_the_next_turn() {
    let mut codex = started(PermissionMode::AcceptEdits);
    codex.line(
        &json!({
            "id": 4, "method": "item/commandExecution/requestApproval",
            "params": { "threadId": "t1", "itemId": "i1", "command": "ls /else" },
        })
        .to_string(),
    );
    let grant = DirGrant {
        dir: "/else".into(),
        write: true,
    };
    let allow = codex.decide(
        "codex-1-request-4",
        PermissionDecision::Allow,
        None,
        &[grant],
    );
    assert_eq!(allow.unwrap()["result"]["decision"], "accept");
    let turn = codex.user_message("again");
    assert_eq!(
        turn[0]["params"]["sandboxPolicy"]["writableRoots"],
        json!(["/work", "/else"])
    );
}

#[test]
fn a_message_before_the_thread_exists_becomes_its_first_turn() {
    let mut codex = Codex::new(opening(PermissionMode::Ask), PREFIX.into());
    codex.open("first");
    assert!(codex.user_message("instead").is_empty());
    codex.line(&json!({ "id": 1, "result": {} }).to_string());
    let reply = codex.line(&json!({ "id": 2, "result": { "thread": { "id": "t1" } } }).to_string());
    assert_eq!(text_of(&reply.writes[0]), "instead");
}

#[test]
fn reasoning_parts_are_separated_and_a_stream_cut_short_closes_its_items() {
    let mut codex = started(PermissionMode::Ask);
    let mut outputs = Vec::new();
    for message in [
        json!({ "method": "item/started", "params": { "threadId": "t1", "item": { "type": "reasoning", "id": "r", "summary": [] } } }),
        json!({ "method": "item/reasoning/summaryTextDelta", "params": { "itemId": "r", "delta": "a" } }),
        json!({ "method": "item/reasoning/summaryPartAdded", "params": { "itemId": "r", "summaryIndex": 1 } }),
        json!({ "method": "item/started", "params": { "threadId": "t1", "item": { "type": "commandExecution", "id": "c", "command": "ls", "cwd": "/work" } } }),
        json!({ "method": "turn/plan/updated", "params": { "threadId": "t1", "plan": [{ "step": "look", "status": "inProgress" }] } }),
    ] {
        outputs.extend(codex.line(&message.to_string()).outputs);
    }
    outputs.extend(codex.finish());
    let deltas: Vec<&ItemDelta> = outputs
        .iter()
        .filter_map(|o| match o {
            RunnerOutput::Event(EventBody::ItemDelta { delta, .. }) => Some(delta),
            _ => None,
        })
        .collect();
    assert_eq!(
        deltas,
        [
            &ItemDelta::Reasoning { text: "a".into() },
            &ItemDelta::Reasoning {
                text: "\n\n".into()
            }
        ]
    );
    assert!(outputs.contains(&event(EventBody::PlanUpdated {
        entries: vec![PlanEntry {
            content: "look".into(),
            status: PlanStatus::InProgress
        }]
    })));
    let closed: Vec<ItemStatus> = outputs
        .iter()
        .filter_map(|o| match o {
            RunnerOutput::Event(EventBody::ItemCompleted { item }) => Some(item.status),
            _ => None,
        })
        .collect();
    assert_eq!(closed, [ItemStatus::Completed, ItemStatus::Failed]);
}

fn completed_content(item: Value) -> ItemContent {
    let mut codex = started(PermissionMode::Ask);
    let outputs = codex
        .line(
            &json!({ "method": "item/completed", "params": { "threadId": "t1", "item": item } })
                .to_string(),
        )
        .outputs;
    let Some(RunnerOutput::Event(EventBody::ItemCompleted { item })) = outputs.last() else {
        panic!("{outputs:?}");
    };
    item.content.clone()
}

#[test]
fn tool_server_calls_and_searches_become_tool_items() {
    let call = completed_content(json!({
        "type": "mcpToolCall", "id": "m1", "server": "calin", "tool": "list_repos",
        "arguments": {}, "status": "completed",
        "result": { "content": [{ "type": "text", "text": "Calin knows 0 repos." }] },
    }));
    assert_eq!(
        call,
        tool(
            "mcp__calin__list_repos",
            ToolKind::Other,
            "list_repos".into(),
            json!({}),
            Some("Calin knows 0 repos.".into()),
            vec![]
        )
    );
    let failed = completed_content(json!({
        "type": "mcpToolCall", "id": "m2", "server": "calin", "tool": "dispatch",
        "arguments": null, "status": "failed", "error": { "message": "no such repo" }, "result": null,
    }));
    let ItemContent::Tool { output, .. } = failed else {
        panic!()
    };
    assert_eq!(output.as_deref(), Some("no such repo"));
    let odd = completed_content(json!({
        "type": "mcpToolCall", "id": "m3", "server": "s", "tool": "t", "result": { "structured": 1 },
    }));
    let ItemContent::Tool { output, .. } = odd else {
        panic!()
    };
    assert_eq!(output.as_deref(), Some(r#"{"structured":1}"#));

    let search = completed_content(json!({ "type": "webSearch", "id": "w1", "query": "calin" }));
    let ItemContent::Tool {
        tool_kind, title, ..
    } = search
    else {
        panic!()
    };
    assert_eq!((tool_kind, title.as_str()), (ToolKind::Fetch, "calin"));
    let spawn = completed_content(
        json!({ "type": "collabAgentToolCall", "id": "x1", "tool": "spawnAgent", "prompt": "look" }),
    );
    let ItemContent::Tool { tool_kind, .. } = spawn else {
        panic!()
    };
    assert_eq!(tool_kind, ToolKind::Task);
}

#[test]
fn a_patch_that_only_deletes_is_a_delete() {
    let content = completed_content(json!({
        "type": "fileChange", "id": "p1", "status": "completed",
        "changes": [{ "path": "/work/a.txt", "kind": { "type": "delete" }, "diff": "" }],
    }));
    let ItemContent::Tool {
        tool_kind,
        locations,
        ..
    } = content
    else {
        panic!()
    };
    assert_eq!(
        (tool_kind, locations),
        (ToolKind::Delete, vec!["/work/a.txt".to_owned()])
    );
    assert_eq!(
        plan_entry(&json!({ "step": "s", "status": "pending" })),
        Some(PlanEntry {
            content: "s".into(),
            status: PlanStatus::Pending
        })
    );
    assert_eq!(
        plan_entry(&json!({ "step": "s", "status": "completed" }))
            .unwrap()
            .status,
        PlanStatus::Completed
    );
}

#[test]
fn a_refused_turn_ends_it_with_the_reason() {
    let mut codex = started(PermissionMode::Ask);
    let reply = codex.line(&json!({ "id": 3, "error": { "message": "busy" } }).to_string());
    assert_eq!(
        reply.outputs,
        [
            event(EventBody::Error {
                message: "busy".into()
            }),
            RunnerOutput::TurnEnded
        ]
    );
    assert_eq!(reply.fatal, None);
    let mut codex = Codex::new(opening(PermissionMode::Ask), PREFIX.into());
    codex.open("go");
    let reply = codex.line(&json!({ "id": 1, "error": {} }).to_string());
    assert_eq!(reply.fatal.as_deref(), Some("the request failed"));
    let mut codex = Codex::new(opening(PermissionMode::Ask), PREFIX.into());
    codex.open("go");
    codex.line(&json!({ "id": 1, "result": {} }).to_string());
    let reply = codex.line(&json!({ "id": 2, "result": {} }).to_string());
    assert_eq!(reply.fatal.as_deref(), Some("codex started no thread"));
}

#[test]
fn the_tool_endpoint_never_shows_in_debug_output_or_what_codex_says() {
    let url = "http://127.0.0.1:4680/api/v1/mcp/secret-token";
    let opening = Opening {
        tool_endpoint: Some(url.into()),
        ..opening(PermissionMode::Ask)
    };
    let mut codex = Codex::new(opening, PREFIX.into());
    assert!(!format!("{codex:?}").contains("secret-token"));
    codex.open("go");
    let error = json!({ "id": 1, "error": { "message": format!("cannot reach {url}") } });
    let reply = codex.line(&error.to_string());
    let text = format!("{reply:?}");
    assert!(!text.contains("secret-token"), "{text}");
    assert!(text.contains(REDACTED));
    assert_eq!(
        codex.redact(&format!("stderr: {url}")),
        format!("stderr: {REDACTED}")
    );
}

#[test]
fn overload_retries_are_visible_and_scoped_to_the_active_turn() {
    let mut codex = started(PermissionMode::Ask);
    codex.line(r#"{"method":"turn/started","params":{"threadId":"t1","turn":{"id":"u1"}}}"#);
    let mut retry = json!({"method":"error","params":{
        "threadId":"t1","turnId":"u1","willRetry":true,"error":{
            "message":"Reconnecting... 1/2",
            "codexErrorInfo":{"responseStreamDisconnected":{"httpStatusCode":503}},
            "additionalDetails":"unexpected status 503 Service Unavailable: The model is overloaded., url: http://localhost/responses"
        }
    }});
    for (thread, turn) in [("other", "u1"), ("t1", "old")] {
        let mut stale = retry.clone();
        stale["params"]["threadId"] = json!(thread);
        stale["params"]["turnId"] = json!(turn);
        assert!(codex.line(&stale.to_string()).outputs.is_empty());
    }
    let outputs = codex.line(&retry.to_string()).outputs;
    assert_eq!(outputs, [RunnerOutput::Retry(Retry::Overloaded)]);
    retry["params"]["error"]["additionalDetails"] = json!("connection reset");
    let network = codex.line(&retry.to_string()).outputs;
    assert_eq!(network, [RunnerOutput::Retry(Retry::Other)]);
    retry["params"]["error"]["additionalDetails"] =
        json!("stream disconnected before completion: The model is overloaded.");
    for (info, expected) in [
        (json!("rateLimitExceeded"), Retry::Other),
        (
            json!({"responseStreamDisconnected":{"httpStatusCode":null}}),
            Retry::Overloaded,
        ),
        (json!("serverOverloaded"), Retry::Overloaded),
    ] {
        retry["params"]["error"]["codexErrorInfo"] = info;
        assert_eq!(
            codex.line(&retry.to_string()).outputs,
            [RunnerOutput::Retry(expected)]
        );
    }
    retry["params"]["error"]["codexErrorInfo"] = json!("other");
    retry["params"]["error"]["additionalDetails"] = json!("connection reset");
    assert_eq!(
        codex.line(&retry.to_string()).outputs,
        [RunnerOutput::Retry(Retry::Other)]
    );
    let done = json!({"method":"turn/completed","params":{"threadId":"t1","turn":{"id":"u1","status":"completed"}}});
    assert_eq!(
        codex.line(&done.to_string()).outputs,
        [
            RunnerOutput::Retry(Retry::Finished),
            RunnerOutput::TurnEnded
        ]
    );
}

#[test]
fn websocket_overload_keeps_its_meaning_when_codex_drops_the_error_code() {
    let mut codex = started(PermissionMode::Ask);
    codex.line(r#"{"method":"turn/started","params":{"threadId":"t1","turn":{"id":"u1"}}}"#);
    let capacity = "Selected model is at capacity. Please try a different model.";
    let disconnected = json!({"responseStreamDisconnected":{"httpStatusCode":null}});
    for (attempt, info, details, expected) in [
        (1, json!("serverOverloaded"), capacity, Retry::Overloaded),
        (2, disconnected.clone(), capacity, Retry::Overloaded),
        (3, disconnected.clone(), "connection reset", Retry::Other),
        (
            4,
            disconnected.clone(),
            "Previous model is at capacity. Connection reset.",
            Retry::Other,
        ),
        (5, json!("other"), capacity, Retry::Other),
        (
            6,
            disconnected,
            "Selected model is at capacity.",
            Retry::Other,
        ),
    ] {
        let retry = json!({"method":"error","params":{
            "threadId":"t1","turnId":"u1","willRetry":true,"error":{
                "message":format!("Reconnecting... {attempt}/6"),
                "codexErrorInfo":info, "additionalDetails":details,
            }
        }});
        assert_eq!(
            codex.line(&retry.to_string()).outputs,
            [RunnerOutput::Retry(expected)],
            "retry {attempt}"
        );
    }
}

#[test]
fn a_terminal_overload_counts_once_even_if_repeated_at_completion() {
    let error = json!({"message":"busy","codexErrorInfo":"serverOverloaded"});
    for (earlier, final_error) in [
        (true, Value::Null),
        (true, error.clone()),
        (false, error.clone()),
    ] {
        let mut codex = started(PermissionMode::Ask);
        codex.line(r#"{"method":"turn/started","params":{"threadId":"t1","turn":{"id":"u1"}}}"#);
        if earlier {
            let failed = json!({"method":"error","params":{"threadId":"t1","turnId":"u1","willRetry":false,"error":error}});
            assert!(codex.line(&failed.to_string()).outputs.is_empty());
        }
        let done = json!({"method":"turn/completed","params":{"threadId":"t1","turn":{"id":"u1","status":"failed","error":final_error}}});
        assert_eq!(
            codex.line(&done.to_string()).outputs,
            [
                event(EventBody::Error {
                    message: "busy".into()
                }),
                RunnerOutput::Retry(Retry::OverloadFailed),
                RunnerOutput::TurnEnded,
            ]
        );
    }
}

#[test]
fn a_turn_that_fails_on_the_usage_limit_says_which_window_ran_out() {
    let mut codex = started(PermissionMode::Ask);
    let send = |codex: &mut Codex, message: Value| codex.line(&message.to_string()).outputs;
    send(
        &mut codex,
        json!({ "method": "account/rateLimits/updated", "params": { "rateLimits": {
            "primary": { "usedPercent": 100, "windowDurationMins": 300, "resetsAt": 1_800_000_000 },
            "secondary": { "usedPercent": 40, "windowDurationMins": 10080, "resetsAt": 1_800_500_000 },
            "rateLimitReachedType": "rate_limit_reached",
        }}}),
    );
    send(
        &mut codex,
        json!({ "method": "turn/started", "params": { "threadId": "t1", "turn": { "id": "u1" } } }),
    );
    let error = json!({ "message": "You've hit your usage limit.", "codexErrorInfo": "usageLimitExceeded" });
    let retried = json!({ "threadId": "t1", "turnId": "u1", "willRetry": true, "error": { "message": "x", "codexErrorInfo": "usageLimitExceeded" } });
    assert_eq!(
        send(&mut codex, json!({ "method": "error", "params": retried })),
        [RunnerOutput::Retry(Retry::Other)]
    );
    send(
        &mut codex,
        json!({ "method": "error", "params": { "threadId": "t1", "turnId": "u1", "willRetry": false, "error": error } }),
    );
    let outputs = send(
        &mut codex,
        json!({ "method": "turn/completed", "params": { "threadId": "t1", "turn": { "id": "u1", "status": "failed", "error": null } } }),
    );
    assert_eq!(
        outputs,
        [
            event(EventBody::Error {
                message: "You've hit your usage limit.".into()
            }),
            RunnerOutput::LimitReached(LimitReached {
                window: Some("five_hour".into()),
                resets_at: Some(1_800_000_000_000),
            }),
            RunnerOutput::TurnEnded
        ]
    );
    // A throttle fails the turn and nothing more.
    let throttled = json!({ "method": "turn/completed", "params": { "threadId": "t1", "turn": {
        "id": "u2", "status": "failed",
        "error": { "message": "slow down", "codexErrorInfo": "rateLimitExceeded" },
    }}});
    let outputs = send(&mut codex, throttled);
    assert!(
        !outputs
            .iter()
            .any(|o| matches!(o, RunnerOutput::LimitReached(_)))
    );
    // Said in the turn's own error, with no snapshot that is full.
    let mut fresh = started(PermissionMode::Ask);
    let outputs = send(
        &mut fresh,
        json!({ "method": "turn/completed", "params": { "threadId": "t1", "turn": {
            "id": "u1", "status": "failed", "error": error,
        }}}),
    );
    assert!(outputs.contains(&RunnerOutput::LimitReached(LimitReached::default())));
}

#[test]
fn the_effort_goes_on_every_turn_and_only_when_set() {
    let turn = |effort: Option<Effort>| {
        let mut codex = Codex::new(
            Opening {
                effort,
                ..opening(PermissionMode::Ask)
            },
            PREFIX.into(),
        );
        codex.open("go");
        codex.line(&json!({ "id": 1, "result": {} }).to_string());
        let reply = codex.line(
            &json!({ "id": 2, "result": { "thread": { "id": "t1" }, "model": "m" } }).to_string(),
        );
        reply.writes[0]["params"].clone()
    };
    assert_eq!(turn(Some(Effort::Xhigh))["effort"], "xhigh");
    assert!(turn(None).get("effort").is_none());
}
