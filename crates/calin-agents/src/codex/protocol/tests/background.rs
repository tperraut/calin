//! Subagents and commands left running, against codex-cli 0.179.0 recordings.

use super::*;
use crate::runner::SubagentStart;

fn outputs_of(name: &str) -> Vec<RunnerOutput> {
    replay(
        &golden::fixtures_dir("codex")
            .join("0.179.0")
            .join(format!("{name}.jsonl")),
    )
    .0
}

/// What starts and ends in the background, and the turns' ends between
/// them. Entries are numbered in the order they start.
fn timeline(outputs: &[RunnerOutput]) -> Vec<String> {
    let mut keys: Vec<&str> = Vec::new();
    let mut lines = Vec::new();
    let number = |keys: &[&str], key: &str| 1 + keys.iter().position(|k| *k == key).unwrap();
    for output in outputs {
        match output {
            RunnerOutput::SubagentStarted(start) => {
                keys.push(&start.key);
                let by = start.parent.as_deref().map_or_else(String::new, |parent| {
                    format!(" (by {})", number(&keys, parent))
                });
                lines.push(format!(
                    "{} {}: {}{by}",
                    keys.len(),
                    start.role,
                    start.description
                ));
            }
            RunnerOutput::SubagentEnded { key, ok } => {
                let how = if *ok { "done" } else { "failed" };
                lines.push(format!("{} {how}", number(&keys, key)));
            }
            RunnerOutput::TurnEnded => lines.push("turn ended".into()),
            _ => {}
        }
    }
    lines
}

/// The tool items that completed, each with whose it is and how it ended.
fn completed_tools(outputs: &[RunnerOutput]) -> Vec<(bool, String, ItemStatus)> {
    outputs
        .iter()
        .filter_map(|output| match output {
            RunnerOutput::Event(EventBody::ItemCompleted { item }) => Some((false, item)),
            RunnerOutput::SubagentEvent {
                body: EventBody::ItemCompleted { item },
                ..
            } => Some((true, item)),
            _ => None,
        })
        .filter_map(|(subagents, item)| match &item.content {
            ItemContent::Tool { title, .. } => Some((subagents, title.clone(), item.status)),
            _ => None,
        })
        .collect()
}

fn shell(command: &str) -> String {
    format!("/bin/bash -lc '{command}'")
}

#[test]
fn a_subagent_runs_a_tool_of_its_own_and_ends() {
    for (name, description) in [
        ("subagent", None),
        (
            "subagent-v1",
            Some("Run `echo from-the-subagent` in the shell and reply with its output only."),
        ),
    ] {
        let outputs = outputs_of(name);
        let lines = timeline(&outputs);
        assert_eq!(lines.len(), 3, "{name}: {lines:?}");
        assert!(lines[0].starts_with("1 subagent: "), "{name}: {lines:?}");
        assert_eq!(lines[1..], ["1 done", "turn ended"], "{name}");
        if let Some(description) = description {
            assert_eq!(lines[0], format!("1 subagent: {description}"));
        }
        assert!(completed_tools(&outputs).contains(&(
            true,
            shell("echo from-the-subagent"),
            ItemStatus::Completed
        )));
    }
}

#[test]
fn a_subagent_is_tied_to_the_call_that_started_it() {
    for name in ["subagent", "subagent-v1"] {
        let outputs = outputs_of(name);
        let position = |wanted: &dyn Fn(&RunnerOutput) -> bool| outputs.iter().position(wanted);
        let started = position(&|o| matches!(o, RunnerOutput::SubagentStarted(_))).unwrap();
        let RunnerOutput::SubagentStarted(SubagentStart { item_id, .. }) = &outputs[started] else {
            unreachable!();
        };
        let call = position(&|o| {
            matches!(o, RunnerOutput::Event(EventBody::ItemStarted { item })
                if Some(&item.id) == item_id.as_ref()
                    && matches!(&item.content, ItemContent::Tool { tool_kind: ToolKind::Task, .. }))
        });
        assert!(call.is_some_and(|call| call < started), "{name}");
    }
}

#[test]
fn a_subagent_still_running_when_the_turn_ends_goes_on() {
    assert_eq!(
        timeline(&outputs_of("parallel-subagents")),
        [
            "1 subagent: quick",
            "2 subagent: slow",
            "1 done",
            "turn ended",
            "2 done"
        ]
    );
    let lines = timeline(&outputs_of("parallel-subagents-v1"));
    assert!(lines[0].contains("sleep 20; echo slow"), "{lines:?}");
    assert!(lines[1].contains("echo quick"), "{lines:?}");
    assert_eq!(lines[2..], ["2 done", "turn ended", "1 done"]);
}

#[test]
fn a_second_task_runs_the_subagent_again() {
    for name in ["subagent-again", "subagent-again-v1"] {
        let lines = timeline(&outputs_of(name));
        assert_eq!(lines.len(), 5, "{name}: {lines:?}");
        assert!(lines[0].starts_with("1 subagent: "), "{name}: {lines:?}");
        assert_eq!(lines[1], "1 done", "{name}");
        assert!(lines[2].starts_with("2 subagent: "), "{name}: {lines:?}");
        assert_eq!(lines[3..], ["2 done", "turn ended"], "{name}");
    }
}

#[test]
fn a_stopped_subagent_did_not_finish_its_work() {
    assert_eq!(
        timeline(&outputs_of("stop-subagent"))[1..],
        ["1 failed", "turn ended"]
    );
    let outputs = outputs_of("stop-subagent-v1");
    assert_eq!(
        timeline(&outputs)[1..],
        [
            format!("2 shell: {}", shell("sleep 40; echo slow")),
            "1 failed".into(),
            "2 failed".into(),
            "turn ended".into()
        ]
    );
}

#[test]
fn an_interrupt_leaves_the_subagent_running_until_it_is_done() {
    assert_eq!(
        timeline(&outputs_of("interrupt-subagent"))[1..],
        ["turn ended", "turn ended", "1 done"]
    );
}

#[test]
fn a_nested_subagent_can_outlive_the_one_that_started_it() {
    assert_eq!(
        timeline(&outputs_of("nested-subagents")),
        [
            "1 subagent: outer",
            "2 subagent: inner (by 1)",
            "1 done",
            "turn ended",
            "2 done"
        ]
    );
}

#[test]
fn a_command_still_running_when_the_turn_ends_ends_with_its_process() {
    let outputs = outputs_of("background-command");
    let command = shell("sleep 12; echo finished");
    assert_eq!(
        timeline(&outputs),
        [
            format!("1 shell: {command}"),
            "turn ended".into(),
            "1 done".into()
        ]
    );
    assert_eq!(
        completed_tools(&outputs),
        [(false, command, ItemStatus::Completed)]
    );
}

#[test]
fn a_background_command_can_end_while_a_later_turn_runs_one_in_the_foreground() {
    assert_eq!(
        timeline(&outputs_of("background-command-later-turn")),
        [
            format!("1 shell: {}", shell("sleep 14; echo finished")),
            "turn ended".into(),
            "1 done".into(),
            "turn ended".into()
        ]
    );
}

#[test]
fn a_command_the_agent_went_on_without_is_in_the_background_during_the_turn() {
    let outputs = outputs_of("background-command-awaited");
    assert_eq!(
        timeline(&outputs),
        [
            format!("1 shell: {}", shell("sleep 8; echo finished")),
            "1 done".into(),
            "turn ended".into()
        ]
    );
    let output = outputs.iter().find_map(|output| match output {
        RunnerOutput::Event(EventBody::ItemCompleted { item }) => match &item.content {
            ItemContent::Tool { output, .. } => output.clone(),
            _ => None,
        },
        _ => None,
    });
    assert_eq!(output.as_deref(), Some("finished\n"));
}

#[test]
fn a_command_outlives_the_subagent_that_started_it() {
    let lines = timeline(&outputs_of("subagent-background-command"));
    assert_eq!(
        lines[1..],
        [
            format!("2 shell: {}", shell("sleep 15; echo finished")),
            "1 done".into(),
            "turn ended".into(),
            "2 done".into()
        ]
    );
}

#[test]
fn an_interrupted_command_runs_on_in_the_background() {
    let outputs = outputs_of("interrupt-command");
    assert_eq!(
        timeline(&outputs),
        [
            format!("1 shell: {}", shell("sleep 20")),
            "turn ended".into(),
            "1 done".into(),
            "turn ended".into()
        ]
    );
    assert_eq!(
        completed_tools(&outputs),
        [(false, shell("sleep 20"), ItemStatus::Failed)]
    );
}

#[test]
fn a_resumed_thread_brings_back_nothing_that_ran_before() {
    assert_eq!(timeline(&outputs_of("resume-subagent")), ["turn ended"]);
}

#[test]
fn a_subagents_request_carries_its_key() {
    let outputs = outputs_of("subagent-permission");
    let key = outputs.iter().find_map(|output| match output {
        RunnerOutput::SubagentStarted(start) => Some(start.key.clone()),
        _ => None,
    });
    let asked: Vec<_> = outputs
        .iter()
        .filter_map(|output| match output {
            RunnerOutput::PermissionRequest(ask) => Some(ask.subagent.clone()),
            _ => None,
        })
        .collect();
    assert!(key.is_some());
    assert!(!asked.is_empty());
    assert!(asked.iter().all(|subagent| *subagent == key), "{asked:?}");
}

fn say(codex: &mut Codex, method: &str, params: Value) -> Reply {
    codex.line(&json!({ "method": method, "params": params }).to_string())
}

fn spawn_child(codex: &mut Codex) {
    say(
        codex,
        "item/completed",
        json!({ "threadId": "t1", "item": {
            "type": "subAgentActivity", "id": "call", "kind": "started",
            "agentPath": "/root/child", "agentThreadId": "child",
        } }),
    );
}

fn child_turn_started() -> Value {
    json!({ "threadId": "child", "turn": { "id": "c1" } })
}

#[test]
fn a_subagent_whose_turn_starts_before_its_call_is_known_is_reported_with_the_call() {
    let mut codex = started(PermissionMode::Ask);
    let early = say(&mut codex, "turn/started", child_turn_started());
    assert_eq!(early.outputs, []);
    let reply = say(
        &mut codex,
        "item/completed",
        json!({ "threadId": "t1", "item": {
            "type": "collabAgentToolCall", "id": "call", "tool": "spawnAgent",
            "status": "completed", "prompt": "Look around", "receiverThreadIds": ["child"],
        } }),
    );
    assert_eq!(timeline(&reply.outputs), ["1 subagent: Look around"]);
}

#[test]
fn a_subagent_whose_thread_goes_away_is_over() {
    for (method, params) in [
        ("thread/closed", json!({ "threadId": "child" })),
        (
            "thread/status/changed",
            json!({ "threadId": "child", "status": { "type": "notLoaded" } }),
        ),
    ] {
        let mut codex = started(PermissionMode::Ask);
        spawn_child(&mut codex);
        say(&mut codex, "turn/started", child_turn_started());
        let gone = say(&mut codex, method, params);
        assert_eq!(
            gone.outputs,
            [RunnerOutput::SubagentEnded {
                key: "c1".into(),
                ok: false
            }]
        );
        assert_eq!(codex.finish(), []);
    }
}

#[test]
fn a_command_left_running_by_a_thread_that_goes_away_is_over_once() {
    let mut codex = started(PermissionMode::Ask);
    spawn_child(&mut codex);
    say(&mut codex, "turn/started", child_turn_started());
    let command = json!({ "threadId": "child", "item": {
        "type": "commandExecution", "id": "b", "command": "sleep 99", "status": "completed",
    } });
    say(&mut codex, "item/started", command.clone());
    say(
        &mut codex,
        "turn/completed",
        json!({ "threadId": "child", "turn": { "id": "c1", "status": "completed" } }),
    );
    let gone = say(&mut codex, "thread/closed", json!({ "threadId": "child" }));
    assert_eq!(
        gone.outputs,
        [RunnerOutput::SubagentEnded {
            key: "codex-1-b".into(),
            ok: false
        }]
    );
    assert_eq!(say(&mut codex, "item/completed", command).outputs, []);
}

#[test]
fn what_still_runs_when_the_process_exits_is_over() {
    let mut codex = started(PermissionMode::Ask);
    spawn_child(&mut codex);
    say(&mut codex, "turn/started", child_turn_started());
    for (thread, id) in [("t1", "a"), ("child", "b")] {
        say(
            &mut codex,
            "item/started",
            json!({ "threadId": thread, "item": {
                "type": "commandExecution", "id": id, "command": "sleep 99", "status": "inProgress",
            } }),
        );
    }
    say(
        &mut codex,
        "turn/completed",
        json!({ "threadId": "t1", "turn": { "id": "u1", "status": "completed" } }),
    );
    let ended = codex.finish();
    let keys: Vec<_> = ended
        .iter()
        .filter_map(|output| match output {
            RunnerOutput::SubagentEnded { key, ok: false } => Some(key.as_str()),
            _ => None,
        })
        .collect();
    assert_eq!(keys, ["codex-1-a", "c1"]);
    assert!(matches!(
        &ended[1],
        RunnerOutput::SubagentEvent { key, body: EventBody::ItemCompleted { item } }
            if key == "c1" && item.status == ItemStatus::Failed
    ));
}

#[test]
fn commands_started_side_by_side_are_not_in_the_background() {
    let mut codex = started(PermissionMode::Ask);
    let command = |id: &str| {
        json!({ "threadId": "t1", "item": {
            "type": "commandExecution", "id": id, "command": "make", "status": "inProgress",
        } })
    };
    let usage = json!({ "threadId": "t1", "tokenUsage": { "total": {}, "last": {} } });
    let mut outputs = say(&mut codex, "item/started", command("a")).outputs;
    outputs.extend(say(&mut codex, "thread/tokenUsage/updated", usage).outputs);
    outputs.extend(say(&mut codex, "item/started", command("b")).outputs);
    assert_eq!(timeline(&outputs), [""; 0]);
}

#[test]
fn a_subagents_unanswered_request_is_declined_when_the_turn_ends() {
    let mut codex = started(PermissionMode::Ask);
    spawn_child(&mut codex);
    say(&mut codex, "turn/started", child_turn_started());
    for (id, thread) in [(7, "child"), (8, "t1")] {
        codex.line(
            &json!({
                "id": id, "method": "item/commandExecution/requestApproval",
                "params": { "threadId": thread, "itemId": "i", "command": "touch x" },
            })
            .to_string(),
        );
    }
    let ended = say(
        &mut codex,
        "turn/completed",
        json!({ "threadId": "t1", "turn": { "id": "u1", "status": "completed" } }),
    );
    assert_eq!(
        ended.writes,
        [json!({ "id": 7, "result": { "decision": "decline" } })]
    );
    assert_eq!(
        codex.decide("codex-1-request-7", PermissionDecision::Allow, None, &[]),
        None
    );
}

fn tokens(outputs: &[RunnerOutput]) -> Vec<(u64, u64)> {
    outputs
        .iter()
        .filter_map(|output| match output {
            RunnerOutput::Event(EventBody::Usage {
                tokens_in,
                tokens_out,
                ..
            }) => Some((*tokens_in, *tokens_out)),
            _ => None,
        })
        .collect()
}

/// The input tokens of every thread of a recording, as each last said.
fn recorded_tokens(name: &str) -> u64 {
    let path = golden::fixtures_dir("codex")
        .join("0.179.0")
        .join(format!("{name}.jsonl"));
    let mut totals = HashMap::new();
    for (_, message) in records(&path) {
        if message["method"] == "thread/tokenUsage/updated" {
            let params = &message["params"];
            totals.insert(
                params["threadId"].as_str().unwrap().to_owned(),
                params["tokenUsage"]["total"]["inputTokens"]
                    .as_u64()
                    .unwrap(),
            );
        }
    }
    totals.values().sum()
}

#[test]
fn a_subagents_tokens_count_once_in_the_process_totals() {
    for name in [
        "subagent",
        "subagent-v1",
        "parallel-subagents",
        "nested-subagents",
    ] {
        let outputs = outputs_of(name);
        let readings = tokens(&outputs);
        assert_eq!(readings.last().unwrap().0, recorded_tokens(name), "{name}");
        assert!(readings.is_sorted(), "{name}: {readings:?}");
    }
}

#[test]
fn a_resumed_threads_earlier_tokens_are_not_counted_again() {
    let inputs: Vec<u64> = tokens(&outputs_of("resume-subagent"))
        .iter()
        .map(|(input, _)| *input)
        .collect();
    assert_eq!(
        inputs,
        [
            0,
            recorded_tokens("resume-subagent") - recorded_tokens("stop-subagent")
        ]
    );
}

/// The child's shell call `id` starts; with `asks`, it waits for an answer.
fn child_command(codex: &mut Codex, thread: &str, id: &str, asks: bool) {
    say(
        codex,
        "item/started",
        json!({ "threadId": thread, "item": {
            "type": "commandExecution", "id": id, "command": "touch x",
            "processId": null, "status": "inProgress",
        } }),
    );
    if asks {
        codex.line(
            &json!({
                "id": 7, "method": "item/commandExecution/requestApproval",
                "params": { "threadId": thread, "itemId": id, "command": "touch x" },
            })
            .to_string(),
        );
    }
}

fn turn_over(thread: &str, turn: &str, status: &str) -> Value {
    json!({ "threadId": thread, "turn": { "id": turn, "status": status } })
}

#[test]
fn a_subagent_that_ends_with_a_request_open_has_it_declined_once() {
    let interrupted = (
        "turn/completed",
        turn_over("child", "c1", "interrupted"),
        true,
    );
    let mut asked_before_its_call_is_known = interrupted.clone();
    asked_before_its_call_is_known.2 = false;
    for (method, params, known) in [
        interrupted,
        asked_before_its_call_is_known,
        ("thread/closed", json!({ "threadId": "child" }), true),
    ] {
        let mut codex = started(PermissionMode::Ask);
        if known {
            spawn_child(&mut codex);
        }
        say(&mut codex, "turn/started", child_turn_started());
        child_command(&mut codex, "child", "i", true);
        if !known {
            spawn_child(&mut codex);
        }
        let ended = say(&mut codex, method, params);
        assert_eq!(
            ended.writes,
            [json!({ "id": 7, "result": { "decision": "decline" } })],
            "{method}"
        );
        assert_eq!(
            ended.outputs[0],
            RunnerOutput::PermissionVoid("codex-1-request-7".into()),
            "{method} known={known}"
        );
        assert_eq!(
            codex.decide("codex-1-request-7", PermissionDecision::Allow, None, &[]),
            None
        );
        let lead = say(
            &mut codex,
            "turn/completed",
            turn_over("t1", "u1", "completed"),
        );
        assert_eq!(lead.writes, [] as [Value; 0], "{method}");
    }
}

#[test]
fn a_command_that_was_not_allowed_is_not_left_in_the_background() {
    for (thread, turn) in [("child", "c1"), ("t1", "u1")] {
        for (answer, status, left) in [
            (None, "interrupted", false),
            (None, "completed", false),
            (Some(PermissionDecision::Deny), "interrupted", false),
            (Some(PermissionDecision::Allow), "interrupted", true),
        ] {
            let mut codex = started(PermissionMode::Ask);
            spawn_child(&mut codex);
            say(&mut codex, "turn/started", child_turn_started());
            child_command(&mut codex, thread, "i", true);
            if let Some(answer) = answer {
                codex.decide("codex-1-request-7", answer, None, &[]);
            }
            let outputs = say(
                &mut codex,
                "turn/completed",
                turn_over(thread, turn, status),
            )
            .outputs;
            let case = format!("{thread} {answer:?} {status}");
            let shells = outputs
                .iter()
                .filter(|o| matches!(o, RunnerOutput::SubagentStarted(_)))
                .count();
            assert_eq!(shells, usize::from(left), "{case}");
            assert_eq!(
                completed_tools(&outputs),
                [(thread == "child", "touch x".into(), ItemStatus::Failed)],
                "{case}"
            );
        }
    }
}

#[test]
fn everything_still_open_is_over_when_the_leads_thread_goes_away() {
    for (method, params) in [
        ("thread/closed", json!({ "threadId": "t1" })),
        (
            "thread/status/changed",
            json!({ "threadId": "t1", "status": { "type": "notLoaded" } }),
        ),
    ] {
        let mut codex = started(PermissionMode::Ask);
        spawn_child(&mut codex);
        say(&mut codex, "turn/started", child_turn_started());
        child_command(&mut codex, "t1", "a", false);
        say(
            &mut codex,
            "turn/completed",
            turn_over("t1", "u1", "completed"),
        );
        child_command(&mut codex, "child", "b", true);
        let gone = say(&mut codex, method, params);
        assert_eq!(
            gone.writes,
            [json!({ "id": 7, "result": { "decision": "decline" } })]
        );
        let ended: Vec<_> = gone
            .outputs
            .iter()
            .filter_map(|output| match output {
                RunnerOutput::SubagentEnded { key, ok: false } => Some(key.as_str()),
                _ => None,
            })
            .collect();
        assert_eq!(ended, ["codex-1-a", "c1"], "{method}");
        assert_eq!(codex.finish(), [], "{method}");
    }
}

#[test]
fn a_command_cut_by_the_end_of_the_leads_thread_does_not_start_again() {
    let mut codex = started(PermissionMode::Ask);
    child_command(&mut codex, "t1", "a", false);
    let gone = say(&mut codex, "thread/closed", json!({ "threadId": "t1" }));
    assert_eq!(
        completed_tools(&gone.outputs),
        [(false, "touch x".into(), ItemStatus::Failed)]
    );
    let after = say(
        &mut codex,
        "turn/completed",
        turn_over("t1", "u1", "interrupted"),
    );
    assert_eq!(after.outputs, [RunnerOutput::TurnEnded]);
}

#[test]
fn a_change_of_the_leads_thread_that_keeps_it_loaded_ends_nothing() {
    let mut codex = started(PermissionMode::Ask);
    child_command(&mut codex, "t1", "a", false);
    say(
        &mut codex,
        "turn/completed",
        turn_over("t1", "u1", "completed"),
    );
    let idle = json!({ "threadId": "t1", "status": { "type": "idle" } });
    assert_eq!(say(&mut codex, "thread/status/changed", idle).outputs, []);
}

#[test]
fn a_resumed_threads_total_goes_on_from_what_the_agent_reported() {
    let usage = |input: u64, cached: u64, output: u64| {
        json!({
            "inputTokens": input, "cachedInputTokens": cached,
            "cacheWriteInputTokens": 0, "outputTokens": output,
        })
    };
    for (cached_before, cached_after) in [(Some(850), [850, 1150]), (None, [0, 300])] {
        let reported_tokens = TokenTotals {
            input: 1900,
            output: 190,
            cache_read: cached_before,
            cache_write: cached_before.map(|_| 0),
        };
        let opening = Opening {
            reported_tokens,
            ..opening(PermissionMode::Ask)
        };
        let mut codex = Codex::new(opening, PREFIX.into());
        let mut reading = |turn: &str, total: Value, last: Value| {
            let params = json!({
                "threadId": "t1", "turnId": turn,
                "tokenUsage": { "total": total, "last": last },
            });
            say(&mut codex, "thread/tokenUsage/updated", params).outputs
        };
        let repeated = reading("u0", usage(1000, 400, 100), usage(300, 100, 20));
        let answered = reading("u0", usage(1500, 700, 150), usage(500, 300, 50));
        for (outputs, total, cached) in [
            (repeated, (1900, 190), cached_after[0]),
            (answered, (2400, 240), cached_after[1]),
        ] {
            assert_eq!(tokens(&outputs), [total]);
            assert!(matches!(
                outputs[0],
                RunnerOutput::Event(EventBody::Usage { cache_read: Some(read), cache_write: Some(0), .. })
                    if read == cached
            ));
        }
    }
}
