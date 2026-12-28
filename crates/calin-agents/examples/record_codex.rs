//! Records a real Codex conversation, both directions, for a fixture, by
//! driving the Codex runner itself: what is recorded is exactly what Calin
//! sends and receives.
//!
//! ```sh
//! cargo run -p calin-agents --example record_codex -- \
//!     fixtures/codex/scenarios/<name>.json fixtures/raw/codex-<version>/<name>.jsonl
//! ```
//!
//! It costs plan usage: keep scenarios tiny. The raw file holds local paths
//! and account details; scrub it with `scripts/scrub-fixture.py --codex`.
//!
//! A scenario is a JSON object; only `turns` is required:
//!
//! ```json
//! {
//!   "files": {"notes.txt": "one\n"},   files created in the working directory first
//!   "turns": ["first prompt", "..."],  one user message each, sent after the previous turn ended
//!   "model": "gpt-6.2-luna",           default: the CLI's own
//!   "permission_mode": "ask",          ask, accept_edits or autonomous; default ask
//!   "permissions": ["allow", "deny"],  answers to permission requests in order; the last repeats
//!   "interrupt_after_secs": 6,         interrupt the first turn this long after it started
//!   "pause_secs": 10,                  keep listening this long after each turn before going on
//!   "resume_from": "edit-file",        continue that recording's thread, in its directory
//!   "timeout": 180                     give up after this many seconds
//! }
//! ```

use std::path::{Path, PathBuf};
use std::time::Duration;

use calin_agents::{CodexConfig, CodexRunner, Exit, Runner, RunnerOutput, StartParams};
use calin_proto::{PermissionDecision, PermissionMode};
use serde_json::Value;

#[tokio::main]
async fn main() -> Result<(), String> {
    let args: Vec<String> = std::env::args().skip(1).collect();
    let [scenario, out] = args.as_slice() else {
        return Err("usage: record_codex SCENARIO.json OUT.jsonl".into());
    };
    let scenario: Value = serde_json::from_str(&read(Path::new(scenario))?)
        .map_err(|err| format!("{scenario}: {err}"))?;
    let out = PathBuf::from(out);
    std::fs::create_dir_all(out.parent().unwrap_or(Path::new(".")))
        .map_err(|err| err.to_string())?;

    let (workdir, resume) = match scenario["resume_from"].as_str() {
        Some(name) => previous(&out.with_file_name(format!("{name}.jsonl")))?,
        None => (fresh_workdir(&scenario)?, None),
    };
    let turns: Vec<String> = scenario["turns"]
        .as_array()
        .ok_or("a scenario needs `turns`")?
        .iter()
        .filter_map(|t| t.as_str().map(str::to_owned))
        .collect();
    let mode = match scenario["permission_mode"].as_str().unwrap_or("ask") {
        "accept_edits" => PermissionMode::AcceptEdits,
        "autonomous" => PermissionMode::Autonomous,
        _ => PermissionMode::Ask,
    };
    let answers: Vec<String> = scenario["permissions"]
        .as_array()
        .map(|a| {
            a.iter()
                .filter_map(|v| v.as_str().map(str::to_owned))
                .collect()
        })
        .unwrap_or_else(|| vec!["allow".into()]);

    let runner = CodexRunner::new(CodexConfig {
        tap: Some(out.clone()),
        ..CodexConfig::from_env()
    });
    let mut handle = runner
        .start(StartParams {
            session_id: "record".into(),
            agent_id: "record".into(),
            prompt: turns[0].clone(),
            cwd: workdir.clone(),
            permission_mode: mode,
            model: scenario["model"].as_str().map(str::to_owned),
            resume,
            start_seq: 1,
            ..StartParams::default()
        })
        .map_err(|err| err.to_string())?;

    let timeout = Duration::from_secs(scenario["timeout"].as_u64().unwrap_or(180));
    let interrupt = scenario["interrupt_after_secs"]
        .as_u64()
        .map(Duration::from_secs);
    let mut interrupt_at = interrupt.map(|delay| tokio::time::Instant::now() + delay);
    let pause = Duration::from_secs(scenario["pause_secs"].as_u64().unwrap_or(0));
    let mut go_on_at = None;
    let mut next_turn = 1;
    let mut asked = 0;
    let deadline = tokio::time::Instant::now() + timeout;
    loop {
        let wake = interrupt_at.unwrap_or(deadline).min(deadline);
        let output = tokio::select! {
            output = handle.next_output() => output,
            () = tokio::time::sleep_until(go_on_at.unwrap_or(deadline)), if go_on_at.is_some() => {
                go_on_at = None;
                match turns.get(next_turn) {
                    Some(text) => handle.send_message(text.clone()),
                    None => handle.stop(),
                }
                .map_err(|err| err.to_string())?;
                next_turn += 1;
                continue;
            }
            () = tokio::time::sleep_until(wake) => {
                if interrupt_at.take().is_some() {
                    eprintln!("interrupting");
                    handle.interrupt().map_err(|err| err.to_string())?;
                    continue;
                }
                return Err("timed out".into());
            }
        };
        let Some(output) = output else { break };
        eprintln!("{output:?}");
        match output {
            RunnerOutput::PermissionRequest(ask) => {
                let answer = answers[asked.min(answers.len() - 1)].as_str();
                asked += 1;
                let decision = match answer {
                    "deny" => PermissionDecision::Deny,
                    _ => PermissionDecision::Allow,
                };
                handle
                    .resolve_permission(ask.request.id, decision, None)
                    .map_err(|err| err.to_string())?;
            }
            RunnerOutput::TurnEnded => go_on_at = Some(tokio::time::Instant::now() + pause),
            RunnerOutput::Exited(Exit::Error(message)) => return Err(message),
            RunnerOutput::Exited(Exit::Ok) => break,
            _ => {}
        }
    }
    // The directory is what the scrubber replaces and what a resume reuses.
    let meta = serde_json::json!({ "dir": "meta", "workdir": workdir });
    let text = read(&out)? + &meta.to_string() + "\n";
    std::fs::write(&out, text).map_err(|err| err.to_string())?;
    eprintln!("recorded {}", out.display());
    Ok(())
}

fn read(path: &Path) -> Result<String, String> {
    std::fs::read_to_string(path).map_err(|err| format!("{}: {err}", path.display()))
}

/// A new directory outside any repository, with the scenario's files.
fn fresh_workdir(scenario: &Value) -> Result<PathBuf, String> {
    let dir = std::env::temp_dir().join(format!("calin-record-{}", std::process::id()));
    std::fs::create_dir_all(&dir).map_err(|err| err.to_string())?;
    if let Some(files) = scenario["files"].as_object() {
        for (name, content) in files {
            std::fs::write(dir.join(name), content.as_str().unwrap_or_default())
                .map_err(|err| err.to_string())?;
        }
    }
    Ok(dir)
}

/// The directory and thread of an earlier recording.
fn previous(path: &Path) -> Result<(PathBuf, Option<String>), String> {
    let mut workdir = None;
    let mut thread = None;
    for line in read(path)?.lines() {
        let record: Value = serde_json::from_str(line).map_err(|err| err.to_string())?;
        if record["dir"] == "meta" {
            workdir = record["workdir"].as_str().map(PathBuf::from);
        }
        if let Some(id) = record["msg"]["result"]["thread"]["id"].as_str() {
            thread = Some(id.to_owned());
        }
    }
    match (workdir, thread) {
        (Some(dir), Some(thread)) => Ok((dir, Some(thread))),
        _ => Err(format!("{} names no directory or thread", path.display())),
    }
}
