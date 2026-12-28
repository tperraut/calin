//! What a Codex session is charged with, from what its app-server says to
//! the usage report: the real runner, over a CLI that plays a script.

use calin_agents::{CodexConfig, CodexRunner};
use calin_proto::{TaskMetrics, UsageBy};
use serde_json::{Value, json};

use super::*;
use crate::clock::now_ms;
use crate::store::UsageFilter;
use crate::testing::write_executable;

/// Each start for a session plays the next file beside the script, then
/// exits. Calin also asks the CLI for its plan limits and models: those
/// questions open with request 0, a session with request 1.
const CODEX: &str = r#"#!/bin/sh
read -r opening
case "$opening" in *'"id":1,'*) ;; *) exit 0 ;; esac
for play in "$0".*.play; do
  cat "$play"
  rm "$play"
  exit 0
done
"#;

/// Input, cached input and output tokens.
type Tokens = (u64, u64, u64);

fn notify(method: &str, params: Value) -> Value {
    json!({ "method": method, "params": params })
}

fn turn(thread: &str, turn: &str, phase: &str) -> Value {
    notify(
        &format!("turn/{phase}"),
        json!({ "threadId": thread, "turn": { "id": turn, "status": "completed" } }),
    )
}

/// `thread` spent `total` since it exists, `last` of it in its newest answer.
fn spent(thread: &str, turn: &str, total: Tokens, last: Tokens) -> Value {
    let usage = |(input, cached, output): Tokens| {
        json!({
            "inputTokens": input, "cachedInputTokens": cached,
            "cacheWriteInputTokens": 0, "outputTokens": output,
        })
    };
    notify(
        "thread/tokenUsage/updated",
        json!({
            "threadId": thread, "turnId": turn,
            "tokenUsage": { "total": usage(total), "last": usage(last) },
        }),
    )
}

fn gives_task(id: &str) -> Value {
    notify(
        "item/completed",
        json!({ "threadId": "lead", "item": {
            "type": "subAgentActivity", "id": id, "kind": "started",
            "agentPath": "/root/quick", "agentThreadId": "child",
        } }),
    )
}

/// One process that runs one turn of the lead, `id`, in which `said` happens.
/// `before` is what a resumed thread repeats first.
fn process(before: Option<Value>, id: &str, said: Vec<Value>) -> Vec<Value> {
    let opened = json!({ "thread": { "id": "lead" }, "model": "base" });
    let mut lines = vec![
        json!({ "id": 1, "result": {} }),
        json!({ "id": 2, "result": opened }),
    ];
    lines.extend(before);
    lines.push(json!({ "id": 3, "result": { "turn": { "id": id } } }));
    lines.push(turn("lead", id, "started"));
    lines.extend(said);
    lines.push(turn("lead", id, "completed"));
    lines
}

/// The lead's thread, 1000 tokens in, goes on in a new process.
fn resumed() -> Vec<Value> {
    process(
        Some(spent("lead", "l1", (1000, 400, 100), (300, 100, 20))),
        "l2",
        vec![spent("lead", "l2", (1500, 700, 150), (500, 300, 50))],
    )
}

/// Runs one session through `processes`, a message to each, and reports what
/// it used. `recorded` is appended to its log after the first.
async fn metrics(processes: Vec<Vec<Value>>, recorded: Option<EventBody>) -> TaskMetrics {
    let dir = TempDir::new().unwrap();
    let bin = dir.path().join("codex");
    write_executable(&bin, CODEX);
    for (index, lines) in processes.iter().enumerate() {
        let text: String = lines.iter().map(|line| format!("{line}\n")).collect();
        write_file(dir.path(), &format!("codex.{index}.play"), &text);
    }
    let mut registry = RunnerRegistry::new(RegistryConfig::default());
    registry.register(Arc::new(CodexRunner::new(CodexConfig {
        bin: Some(bin),
        ..CodexConfig::default()
    })));
    let store = Store::open(Home::new(dir.path().join("home")))
        .await
        .unwrap();
    let catalog = br#"{"openai":{"models":{"base":{"cost":
        {"input":2,"cache_read":1,"cache_write":3,"output":8}}}}}"#;
    store.set_model_prices(catalog.to_vec()).await.unwrap();
    let manager = SessionManager::start_with(store, registry, config())
        .await
        .unwrap();

    let created = manager.create_session(request("go", Some("codex"))).await;
    let id = created.unwrap().session.id;
    let exited = |event: &Event| {
        matches!(
            event.body,
            EventBody::AgentStatus {
                status: AgentStatus::Done
            }
        )
    };
    let mut seen = 0;
    for index in 0..processes.len() {
        if index > 0 {
            manager.send_message(&id, "more").await.unwrap();
        }
        let rested = events_until(&manager, &id, seen, is_status(SessionStatus::Review)).await;
        let last = rested.last().unwrap().seq;
        let gone = events_until(&manager, &id, last, exited).await;
        seen = gone.last().unwrap().seq;
        if index == 0
            && let Some(body) = recorded.clone()
        {
            let lead = manager.get(&id).await.unwrap().agents[0].id.clone();
            let draft = EventDraft::new(body).agent(lead);
            seen = manager.store().append(&id, draft).await.unwrap().seq;
        }
    }
    let until = Some(now_ms() + 60_000);
    let report = manager
        .usage(Some(0), until, UsageBy::Session, UsageFilter::default())
        .await
        .unwrap();
    report.analytics.unwrap().current
}

/// Fails unless exactly `tokens` were counted, at their price, with no reset.
fn assert_charged(metrics: &TaskMetrics, tokens: Tokens) {
    let (input, cached, output) = tokens;
    assert_eq!(
        (metrics.tokens_in, metrics.cache_read, metrics.tokens_out),
        (input, Some(cached), output)
    );
    assert_eq!(metrics.counter_resets, 0);
    let price = (input - cached) * 2 + cached + output * 8;
    let cost = metrics.cost_usd.expect("a known cost");
    assert!((cost - price as f64 / 1e6).abs() < 1e-12, "{cost}");
}

fn lead_alone() -> Vec<Value> {
    process(
        None,
        "l1",
        vec![
            spent("lead", "l1", (700, 300, 80), (700, 300, 80)),
            spent("lead", "l1", (1000, 400, 100), (300, 100, 20)),
        ],
    )
}

/// The lead spends 1000 tokens in and its subagent 900, in two tasks.
fn with_a_subagent() -> Vec<Value> {
    process(
        None,
        "l1",
        vec![
            spent("lead", "l1", (700, 300, 80), (700, 300, 80)),
            gives_task("call-1"),
            turn("child", "c1", "started"),
            spent("child", "c1", (600, 200, 60), (600, 200, 60)),
            turn("child", "c1", "completed"),
            gives_task("call-2"),
            turn("child", "c2", "started"),
            spent("child", "c2", (900, 450, 90), (300, 250, 30)),
            turn("child", "c2", "completed"),
            spent("lead", "l1", (1000, 400, 100), (300, 100, 20)),
        ],
    )
}

#[tokio::test]
async fn a_resumed_session_is_charged_what_its_thread_spent() {
    let metrics = metrics(vec![lead_alone(), resumed()], None).await;
    assert_charged(&metrics, (1500, 700, 150));
}

#[tokio::test]
async fn subagents_are_charged_once_in_the_process_that_ran_them() {
    let metrics = metrics(vec![with_a_subagent()], None).await;
    assert_charged(&metrics, (1900, 850, 190));
}

#[tokio::test]
async fn a_resumed_session_keeps_the_charge_of_its_subagents() {
    let metrics = metrics(vec![with_a_subagent(), resumed()], None).await;
    assert_charged(&metrics, (2400, 1150, 240));
}

/// The runner used to report the lead's thread alone, whatever its
/// subagents spent.
#[tokio::test]
async fn a_session_recorded_before_subagents_counted_goes_on_from_its_log() {
    let recorded = EventBody::Usage {
        cost_usd: 0.0,
        tokens_in: 1000,
        tokens_out: 100,
        cache_read: Some(400),
        cache_write: Some(0),
    };
    let metrics = metrics(
        vec![process(None, "l1", Vec::new()), resumed()],
        Some(recorded),
    )
    .await;
    assert_charged(&metrics, (1500, 700, 150));
}
