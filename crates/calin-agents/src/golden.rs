//! Golden tests over recorded fixtures, shared by every runner that has some.

use std::collections::BTreeMap;
use std::path::{Path, PathBuf};

use serde_json::{Value, json};

use crate::runner::{RunnerOutput, ToolAccess};

/// Set to `1` to rewrite the expected files from what the runner produces now.
const ENV_BLESS: &str = "CALIN_BLESS";

/// `fixtures/<runner>`.
pub(crate) fn fixtures_dir(runner: &str) -> PathBuf {
    Path::new(env!("CARGO_MANIFEST_DIR"))
        .join("../../fixtures")
        .join(runner)
}

/// Every recording of `runner`, as `<cli version>/<name>.jsonl`; at least `min`.
pub(crate) fn fixtures(runner: &str, min: usize) -> Vec<PathBuf> {
    let mut found = Vec::new();
    for version in std::fs::read_dir(fixtures_dir(runner)).unwrap() {
        let version = version.unwrap().path();
        if !version.is_dir() || version.file_name().unwrap() == "scenarios" {
            continue;
        }
        for file in std::fs::read_dir(&version).unwrap() {
            let file = file.unwrap().path();
            let name = file.file_name().unwrap().to_string_lossy().into_owned();
            if name.ends_with(".jsonl") && !name.ends_with(".expected.jsonl") {
                found.push(file);
            }
        }
    }
    found.sort();
    assert!(found.len() >= min, "fixtures are missing: {found:?}");
    found
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(crate) enum Dir {
    /// Written to the CLI's stdin.
    In,
    /// Printed by the CLI.
    Out,
}

pub(crate) fn records(path: &Path) -> Vec<(Dir, Value)> {
    std::fs::read_to_string(path)
        .unwrap()
        .lines()
        .map(|line| {
            let record: Value = serde_json::from_str(line).unwrap();
            let dir = match record["dir"].as_str() {
                Some("in") => Dir::In,
                Some("out") => Dir::Out,
                other => panic!("unknown direction {other:?} in {}", path.display()),
            };
            (dir, record["msg"].clone())
        })
        .collect()
}

pub(crate) fn to_json(output: &RunnerOutput) -> Value {
    match output {
        RunnerOutput::CompactionAvailable(available) => {
            json!({ "compaction_available": available })
        }
        RunnerOutput::Event(body) => json!({ "event": body }),
        RunnerOutput::PermissionRequest(ask) => {
            let access = match &ask.access {
                ToolAccess::Files { paths, write } => json!({ "files": paths, "write": write }),
                ToolAccess::Orchestrator => json!("orchestrator"),
                ToolAccess::Other => json!("other"),
                ToolAccess::Escalation => json!("escalation"),
            };
            let mut line = json!({ "permission_request": ask.request, "access": access });
            // Only when a subagent asks, so the lead's lines stay as they were.
            if let Some(key) = &ask.subagent {
                line["subagent"] = json!(key);
            }
            line
        }
        RunnerOutput::PermissionVoid(request) => json!({ "permission_void": request }),
        RunnerOutput::SubagentStarted(start) => json!({ "subagent_started": {
            "key": start.key,
            "parent": start.parent,
            "role": start.role,
            "description": start.description,
            "item_id": start.item_id,
        } }),
        RunnerOutput::SubagentEvent { key, body } => {
            json!({ "subagent_event": { "key": key, "event": body } })
        }
        RunnerOutput::SubagentEnded { key, ok } => {
            json!({ "subagent_ended": { "key": key, "ok": ok } })
        }
        RunnerOutput::NativeSession { id, model } => {
            json!({ "native_session": { "id": id, "model": model } })
        }
        RunnerOutput::Retry(retry) => json!({ "retry": format!("{retry:?}") }),
        RunnerOutput::Limits(windows) => json!({ "limits": windows }),
        RunnerOutput::LimitReached(hit) => {
            json!({ "limit_reached": { "window": hit.window, "resets_at": hit.resets_at } })
        }
        RunnerOutput::InputTaken => json!("input_taken"),
        RunnerOutput::TurnEnded => json!("turn_ended"),
        RunnerOutput::Exited(exit) => json!({ "exited": format!("{exit:?}") }),
    }
}

/// One line with sorted keys, whatever order the JSON library keeps.
pub(crate) fn canonical(value: &Value) -> String {
    fn sorted(value: &Value) -> Value {
        match value {
            Value::Object(map) => {
                let entries: BTreeMap<&String, Value> = map
                    .iter()
                    .map(|(key, value)| (key, sorted(value)))
                    .collect();
                Value::Object(entries.into_iter().map(|(k, v)| (k.clone(), v)).collect())
            }
            Value::Array(items) => Value::Array(items.iter().map(sorted).collect()),
            other => other.clone(),
        }
    }
    sorted(value).to_string()
}

/// Compares what a recording produced with `<name>.expected.jsonl`, or
/// rewrites that file when `CALIN_BLESS=1`.
pub(crate) fn check(fixture: &Path, outputs: &[RunnerOutput]) {
    let produced: Vec<Value> = outputs.iter().map(to_json).collect();
    let expected_path = fixture.with_extension("expected.jsonl");
    if std::env::var(ENV_BLESS).is_ok_and(|value| value == "1") {
        let text: String = produced.iter().map(|v| canonical(v) + "\n").collect();
        std::fs::write(&expected_path, text).unwrap();
        return;
    }
    let expected: Vec<Value> = std::fs::read_to_string(&expected_path)
        .unwrap_or_else(|err| {
            panic!(
                "{}: {err}; run the tests with {ENV_BLESS}=1 to create it",
                expected_path.display()
            )
        })
        .lines()
        .map(|line| serde_json::from_str(line).unwrap())
        .collect();
    for (index, (got, want)) in produced.iter().zip(&expected).enumerate() {
        assert_eq!(
            got,
            want,
            "{} differs at output {}; rerun with {ENV_BLESS}=1 if the change is intended",
            fixture.display(),
            index + 1
        );
    }
    assert_eq!(
        produced.len(),
        expected.len(),
        "{} yields a different number of outputs",
        fixture.display()
    );
}
