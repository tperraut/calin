//! What a runner's CLI says about itself: whether it is signed in, and the
//! models it offers. Each probe runs the CLI briefly, outside any repository.

use std::collections::HashSet;
use std::path::{Path, PathBuf};
use std::time::Duration;

use calin_proto::{LimitWindow, ModelInfo};
use serde_json::{Value, json};

use crate::claude::usage;
use crate::process::{self, Talk};
use crate::runner::{Discovery, DiscoveryFuture, LimitsFuture};

/// Starting a CLI to ask it one thing takes a few seconds; more is a hang.
const LIST_LIMIT: Duration = Duration::from_secs(20);

/// Asking a CLI for the plan's limits took about 1.5 s (Claude 2.1.333); more is a hang.
pub(crate) const LIMITS_LIMIT: Duration = Duration::from_secs(15);

/// At most this many models are kept: a longer list is a CLI gone wrong.
const MAX_MODELS: usize = 200;

/// At most this many pages of models: a longer list is a CLI gone wrong.
const MAX_PAGES: u64 = 10;

/// The id of Claude's model request.
const CLAUDE_REQUEST: &str = "calin-list-models";

/// Claude's headless mode with its control channel. `--safe-mode` keeps the
/// user's hooks, plugins and tool servers out of a probe that needs none of
/// them, and `--no-session-persistence` keeps it out of the resume list.
const CLAUDE_ARGS: &[&str] = &[
    "-p",
    "--input-format",
    "stream-json",
    "--output-format",
    "stream-json",
    "--verbose",
    "--safe-mode",
    "--no-session-persistence",
];

/// Claude Code: `claude auth status`, then a `list_models` control request
/// (both verified on CLI 2.1.332).
pub(crate) fn claude(bin: PathBuf) -> DiscoveryFuture {
    Box::pin(async move {
        let status = status_of(bin.clone(), &["auth", "status"]).await;
        let signed_in = status.and_then(|(_, out)| claude_signed_in(&out));
        let request = json!({
            "type": "control_request",
            "request_id": CLAUDE_REQUEST,
            "request": { "subtype": "list_models" },
        });
        let models = match ProbeDir::new() {
            Ok(dir) => process::converse(
                &bin,
                CLAUDE_ARGS,
                &dir.0,
                vec![request],
                claude_answer,
                LIST_LIMIT,
            )
            .await
            .and_then(|answer| answer),
            Err(err) => Err(err),
        };
        Discovery { signed_in, models }
    })
}

/// Claude's plan windows from one `get_usage` control request, which needs no
/// model call (verified on CLI 2.1.333, about 1.5 s, with and without `--model`).
pub(crate) fn claude_limits(bin: PathBuf, limit: Duration) -> LimitsFuture {
    Box::pin(async move {
        let request = json!({
            "type": "control_request",
            "request_id": usage::REQUEST_ID,
            "request": { "subtype": "get_usage" },
        });
        let dir = ProbeDir::new()?;
        process::converse(
            &bin,
            CLAUDE_ARGS,
            &dir.0,
            vec![request],
            usage_answer,
            limit,
        )
        .await
        .and_then(|answer| answer)
    })
}

fn usage_answer(line: &Value) -> Talk<Result<Vec<LimitWindow>, String>> {
    let response = &line["response"];
    if line["type"] != "control_response" || response["request_id"] != usage::REQUEST_ID {
        return Talk::Wait;
    }
    if response["subtype"] != "success" {
        let error = response["error"]
            .as_str()
            .unwrap_or("the CLI cannot report its limits");
        return Talk::Done(Err(error.to_owned()));
    }
    Talk::Done(usage::windows(&response["response"]))
}

/// Codex: `codex login status` (exit 0 when signed in), then `model/list`
/// on an app-server, page by page (verified on codex-cli 0.172.0).
pub(crate) fn codex(bin: PathBuf) -> DiscoveryFuture {
    Box::pin(async move {
        let signed_in = status_of(bin.clone(), &["login", "status"])
            .await
            .map(|(ok, _)| ok);
        let mut pages = CodexPages::default();
        let models = match ProbeDir::new() {
            Ok(dir) => process::converse(
                &bin,
                &["app-server"],
                &dir.0,
                vec![codex_initialize()],
                |line| pages.on_line(line),
                LIST_LIMIT,
            )
            .await
            .and_then(|answer| answer),
            Err(err) => Err(err),
        };
        Discovery { signed_in, models }
    })
}

/// Codex's plan windows from `account/rateLimits/read` on an app-server: no
/// turn and no model call (verified on codex-cli 0.172.0). The windows are
/// named and judged by the same code as the `account/rateLimits/updated` notification.
pub(crate) fn codex_limits(bin: PathBuf, limit: Duration) -> LimitsFuture {
    Box::pin(async move {
        let dir = ProbeDir::new()?;
        process::converse(
            &bin,
            &["app-server"],
            &dir.0,
            vec![codex_initialize()],
            codex_limits_answer,
            limit,
        )
        .await
        .and_then(|answer| answer)
    })
}

/// The id of the rate-limit request, after the initialize request's 0.
const CODEX_LIMITS_ID: u64 = 1;

fn codex_limits_answer(line: &Value) -> Talk<Result<Vec<LimitWindow>, String>> {
    let (Some(id), None) = (line["id"].as_u64(), line.get("method")) else {
        return Talk::Wait;
    };
    if let Some(error) = line.get("error") {
        let message = error["message"]
            .as_str()
            .unwrap_or("the CLI cannot report its limits");
        return Talk::Done(Err(message.to_owned()));
    }
    if id != CODEX_LIMITS_ID {
        return Talk::Write(vec![
            json!({ "method": "initialized", "params": {} }),
            json!({ "id": CODEX_LIMITS_ID, "method": "account/rateLimits/read" }),
        ]);
    }
    let windows = crate::codex::protocol::limit_windows(&line["result"]["rateLimits"]);
    Talk::Done(match windows.is_empty() {
        true => Err("the CLI's answer holds no plan limit window".to_owned()),
        false => Ok(windows),
    })
}

fn codex_initialize() -> Value {
    json!({
        "id": 0,
        "method": "initialize",
        "params": {
            "clientInfo": { "name": "calin", "title": "Calin", "version": env!("CARGO_PKG_VERSION") },
            "capabilities": { "experimentalApi": true },
        },
    })
}

/// A new empty directory only this user can enter, for one probe to run
/// in, removed when dropped: a CLI reads its working directory's settings,
/// and the shared temporary directory is anyone's to write to.
struct ProbeDir(PathBuf);

impl ProbeDir {
    fn new() -> Result<Self, String> {
        let nanos = std::time::SystemTime::now()
            .duration_since(std::time::UNIX_EPOCH)
            .map_or(0, |d| d.subsec_nanos());
        let name = format!("calin-probe-{}-{nanos}", std::process::id());
        let dir = std::env::temp_dir().join(name);
        let mut builder = std::fs::DirBuilder::new();
        #[cfg(unix)]
        std::os::unix::fs::DirBuilderExt::mode(&mut builder, 0o700);
        // `create` refuses a path that exists, so nobody else's directory is used.
        builder
            .create(&dir)
            .map_err(|err| format!("no directory to probe in: {err}"))?;
        Ok(Self(dir))
    }
}

impl Drop for ProbeDir {
    fn drop(&mut self) {
        let _ = std::fs::remove_dir_all(&self.0);
    }
}

/// `(exited successfully, stdout)` of a short command, off the runtime.
async fn status_of(bin: PathBuf, args: &'static [&'static str]) -> Option<(bool, String)> {
    tokio::task::spawn_blocking(move || process::status_of(Path::new(&bin), args))
        .await
        .ok()
        .flatten()
}

/// `claude auth status` prints JSON with `loggedIn`.
fn claude_signed_in(output: &str) -> Option<bool> {
    serde_json::from_str::<Value>(output).ok()?["loggedIn"].as_bool()
}

fn claude_answer(line: &Value) -> Talk<Result<Vec<ModelInfo>, String>> {
    let response = &line["response"];
    if line["type"] != "control_response" || response["request_id"] != CLAUDE_REQUEST {
        return Talk::Wait;
    }
    if response["subtype"] != "success" {
        let error = response["error"]
            .as_str()
            .unwrap_or("the CLI cannot list its models");
        return Talk::Done(Err(error.to_owned()));
    }
    Talk::Done(Ok(claude_models(&response["response"]["models"])))
}

fn claude_id(value: &Value) -> Option<&str> {
    value.as_str().filter(|id| !id.trim().is_empty())
}

fn resolved_model(entry: &Value) -> Option<&str> {
    claude_id(&entry["resolvedModel"]).filter(|id| *id != "default")
}

fn claude_models(list: &Value) -> Vec<ModelInfo> {
    let entries = list.as_array().map(Vec::as_slice).unwrap_or_default();
    let rows = entries
        .iter()
        .filter_map(|entry| Some((claude_id(&entry["value"])?, entry)));
    let choices = rows.clone().filter(|(id, _)| *id != "default");
    let default = rows
        .clone()
        .find(|(id, _)| *id == "default")
        .and_then(|(_, entry)| resolved_model(entry))
        .map(|target| {
            choices
                .clone()
                .find(|(_, entry)| resolved_model(entry) == Some(target))
                .map_or(target, |(id, _)| id)
        });
    let pinned = rows.filter_map(|(_, entry)| Some((resolved_model(entry)?, entry)));
    let mut seen = HashSet::new();
    choices
        .chain(pinned)
        .filter(|(id, _)| seen.insert(*id))
        .take(MAX_MODELS)
        .map(|(id, entry)| {
            let label = if entry["value"] == id {
                "displayName"
            } else {
                "resolvedModel"
            };
            model(id, entry, label, Some(id) == default)
        })
        .collect()
}

/// Codex's model list as it arrives, page by page.
#[derive(Default)]
struct CodexPages {
    models: Vec<ModelInfo>,
}

impl CodexPages {
    fn on_line(&mut self, line: &Value) -> Talk<Result<Vec<ModelInfo>, String>> {
        // Notifications and the server's own requests are not answers.
        let (Some(id), None) = (line["id"].as_u64(), line.get("method")) else {
            return Talk::Wait;
        };
        if let Some(error) = line.get("error") {
            let message = error["message"]
                .as_str()
                .unwrap_or("the CLI cannot list its models");
            return Talk::Done(Err(message.to_owned()));
        }
        if id == 0 {
            return Talk::Write(vec![
                json!({ "method": "initialized", "params": {} }),
                list_request(1, None),
            ]);
        }
        let result = &line["result"];
        let page = result["data"]
            .as_array()
            .map(Vec::as_slice)
            .unwrap_or_default();
        let room = MAX_MODELS.saturating_sub(self.models.len());
        self.models
            .extend(page.iter().filter_map(codex_model).take(room));
        match result["nextCursor"].as_str() {
            Some(cursor) if id < MAX_PAGES => Talk::Write(vec![list_request(id + 1, Some(cursor))]),
            _ => Talk::Done(Ok(std::mem::take(&mut self.models))),
        }
    }
}

fn list_request(id: u64, cursor: Option<&str>) -> Value {
    json!({ "id": id, "method": "model/list", "params": { "includeHidden": false, "cursor": cursor } })
}

fn codex_model(entry: &Value) -> Option<ModelInfo> {
    if entry["hidden"].as_bool().unwrap_or(false) {
        return None;
    }
    let id = entry["model"].as_str().filter(|id| !id.is_empty())?;
    let is_default = entry["isDefault"].as_bool().unwrap_or(false);
    Some(model(id, entry, "displayName", is_default))
}

fn model(id: &str, entry: &Value, label_key: &str, default: bool) -> ModelInfo {
    ModelInfo {
        id: id.to_owned(),
        label: entry[label_key].as_str().unwrap_or(id).to_owned(),
        description: entry["description"].as_str().unwrap_or_default().to_owned(),
        default,
        output_price: None,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    /// Trimmed from `list_models` on Claude Code 2.1.332.
    fn claude_list() -> Value {
        json!([
            { "value": "default", "resolvedModel": "claude-opus-5-5", "displayName": "Default (recommended)", "description": "Opus 5.5 · Best for everyday, complex tasks" },
            { "value": "opus", "resolvedModel": "claude-opus-5-5", "displayName": "Opus 5.5", "description": "For complex work and everyday tasks" },
            { "value": "sonnet", "resolvedModel": "claude-sonnet-5-5", "displayName": "Sonnet 5.5", "description": "Most efficient for simpler tasks" },
            { "value": "claude-opus-5", "resolvedModel": "claude-opus-5-5" },
        ])
    }

    #[test]
    fn claude_lists_its_models_without_its_own_default_entry() {
        let models = claude_models(&claude_list());
        let ids: Vec<(&str, bool)> = models.iter().map(|m| (m.id.as_str(), m.default)).collect();
        assert_eq!(
            ids,
            [
                ("opus", true),
                ("sonnet", false),
                ("claude-opus-5", false),
                ("claude-opus-5-5", false),
                ("claude-sonnet-5-5", false),
            ]
        );
        assert_eq!(models[0].label, "Opus 5.5");
        assert_eq!(models[2].label, "claude-opus-5");
        assert!(claude_models(&json!(null)).is_empty());
    }

    #[test]
    fn claude_tracks_alias_updates_and_prefers_explicit_rows() {
        let models = claude_models(&json!([
            {"value":"default","resolvedModel":"claude-opus-5-6"},
            {"value":"opus","resolvedModel":"claude-opus-5-6","displayName":"Opus"},
            {"value":"other","resolvedModel":"other-2"},
            {"value":"other-2","displayName":"Other 2","description":"Provider text"}
        ]));
        assert_eq!(models.len(), 4);
        assert_eq!(models[0].id, "opus");
        assert!(models[0].default);
        assert_eq!(models[2].label, "Other 2");
        assert_eq!(models[2].description, "Provider text");
        assert_eq!(models[3].id, "claude-opus-5-6");
        assert_eq!(models[3].label, "claude-opus-5-6");
        assert!(!models[3].default);
    }

    #[test]
    fn claude_keeps_a_resolution_only_available_on_default() {
        let models = claude_models(&json!([
            {"value":"default","resolvedModel":"new-1"},
            {"value":"other"},
            {"value":"empty","resolvedModel":""},
            {"value":"blank","resolvedModel":"  "},
            {"value":"invalid","resolvedModel":42},
            {"resolvedModel":"missing-value"},
            {"value":"","resolvedModel":"empty-value"},
            {"value":"reserved","resolvedModel":"default"}
        ]));
        assert_eq!(models.len(), 6);
        assert_eq!(models[5].id, "new-1");
        assert!(models[5].default);
    }

    #[test]
    fn claude_resolutions_only_fill_remaining_room() {
        let entries: Vec<_> = (0..MAX_MODELS)
            .map(|i| json!({"value":i.to_string(),"resolvedModel":"extra"}))
            .collect();
        let models = claude_models(&Value::Array(entries));
        assert_eq!(models.len(), MAX_MODELS);
        assert_eq!(models.last().unwrap().id, (MAX_MODELS - 1).to_string());
    }

    #[test]
    fn claude_answers_only_to_its_request() {
        let other = json!({ "type": "system", "subtype": "init" });
        assert!(matches!(claude_answer(&other), Talk::Wait));
        let answer = json!({
            "type": "control_response",
            "response": { "subtype": "success", "request_id": CLAUDE_REQUEST, "response": { "models": claude_list() } },
        });
        let Talk::Done(Ok(models)) = claude_answer(&answer) else {
            panic!()
        };
        assert_eq!(models.len(), 5);
        let refused = json!({
            "type": "control_response",
            "response": { "subtype": "error", "request_id": CLAUDE_REQUEST, "error": "Unsupported control request subtype: list_models" },
        });
        let Talk::Done(Err(error)) = claude_answer(&refused) else {
            panic!()
        };
        assert!(error.contains("Unsupported"));
    }

    #[test]
    fn each_probe_gets_a_private_directory_of_its_own() {
        let dir = ProbeDir::new().unwrap();
        let path = dir.0.clone();
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            let mode = std::fs::metadata(&path).unwrap().permissions().mode();
            assert_eq!(mode & 0o777, 0o700);
        }
        drop(dir);
        assert!(!path.exists());
    }

    #[test]
    fn claude_sign_in_is_read_from_its_status() {
        assert_eq!(
            claude_signed_in(r#"{"loggedIn": true, "authMethod": "claude.ai"}"#),
            Some(true)
        );
        assert_eq!(claude_signed_in(r#"{"loggedIn": false}"#), Some(false));
        assert_eq!(claude_signed_in("not json"), None);
    }

    #[test]
    fn codex_pages_are_read_until_there_is_no_cursor() {
        let mut pages = CodexPages::default();
        let notification = json!({ "method": "account/updated", "params": {} });
        assert!(matches!(pages.on_line(&notification), Talk::Wait));
        let Talk::Write(lines) = pages.on_line(&json!({ "id": 0, "result": {} })) else {
            panic!()
        };
        assert_eq!(lines[1], list_request(1, None));
        // Trimmed from `model/list` on codex-cli 0.172.0.
        let first = json!({ "id": 1, "result": { "nextCursor": "c2", "data": [
            { "model": "gpt-6.2-sol", "displayName": "GPT-6.2-Sol", "description": "Fast, go-to model for coding and everyday work.", "hidden": false, "isDefault": true },
            { "model": "gpt-hidden", "hidden": true },
        ] } });
        let Talk::Write(lines) = pages.on_line(&first) else {
            panic!()
        };
        assert_eq!(lines[0]["params"]["cursor"], "c2");
        let last = json!({ "id": 2, "result": { "nextCursor": null, "data": [{ "model": "gpt-6-luna", "displayName": "GPT-6-Luna" }] } });
        let Talk::Done(Ok(models)) = pages.on_line(&last) else {
            panic!()
        };
        let ids: Vec<(&str, bool)> = models.iter().map(|m| (m.id.as_str(), m.default)).collect();
        assert_eq!(ids, [("gpt-6.2-sol", true), ("gpt-6-luna", false)]);
    }

    #[test]
    fn codex_stops_on_an_error_or_too_many_pages() {
        let mut pages = CodexPages::default();
        let error = json!({ "id": 1, "error": { "message": "not signed in" } });
        let Talk::Done(Err(message)) = pages.on_line(&error) else {
            panic!()
        };
        assert_eq!(message, "not signed in");
        let endless = json!({ "id": MAX_PAGES, "result": { "nextCursor": "again", "data": [] } });
        assert!(matches!(pages.on_line(&endless), Talk::Done(Ok(_))));
    }

    /// What the CLI printed in a recording of `get_usage`, replayed through the answer.
    fn recorded_usage(name: &str) -> Result<Vec<LimitWindow>, String> {
        let path = crate::golden::fixtures_dir("claude-probes")
            .join("2.1.333")
            .join(format!("{name}.jsonl"));
        for (dir, line) in crate::golden::records(&path) {
            if dir == crate::golden::Dir::Out
                && let Talk::Done(answer) = usage_answer(&line)
            {
                return answer;
            }
        }
        panic!("{name} holds no answer");
    }

    #[test]
    fn a_recorded_usage_answer_becomes_the_plans_windows() {
        let windows = recorded_usage("usage").unwrap();
        let shown: Vec<_> = windows
            .iter()
            .map(|w| (w.name.as_str(), w.used, w.refused))
            .collect();
        assert_eq!(
            shown,
            [("five_hour", 0.415, false), ("seven_day", 0.165, false)]
        );
        assert_eq!(windows[0].resets_at, Some(1_767_243_600_000));
    }

    #[test]
    fn a_recorded_answer_of_a_signed_out_cli_is_a_failure_to_report() {
        let error = recorded_usage("usage-signed-out").unwrap_err();
        assert!(error.contains("no plan limits"), "{error}");
    }

    #[test]
    fn codex_limits_are_asked_after_the_handshake_and_read_like_its_notification() {
        let notification = json!({ "method": "account/updated", "params": {} });
        assert!(matches!(codex_limits_answer(&notification), Talk::Wait));
        let Talk::Write(lines) = codex_limits_answer(&json!({ "id": 0, "result": {} })) else {
            panic!()
        };
        assert_eq!(lines[1]["method"], "account/rateLimits/read");
        // Trimmed from `account/rateLimits/read` on codex-cli 0.172.0.
        let answer = json!({ "id": 1, "result": { "rateLimits": {
            "primary": { "usedPercent": 7, "windowDurationMins": 300, "resetsAt": 1_796_744_810 },
            "secondary": { "usedPercent": 100, "windowDurationMins": 10_080, "resetsAt": 1_797_331_610 },
            "rateLimitReachedType": "rate_limit_reached" } } });
        let Talk::Done(Ok(windows)) = codex_limits_answer(&answer) else {
            panic!()
        };
        let shown: Vec<_> = windows
            .iter()
            .map(|w| (w.name.as_str(), w.used, w.refused))
            .collect();
        assert_eq!(
            shown,
            [("five_hour", 0.07, false), ("seven_day", 1.0, true)]
        );
        assert_eq!(windows[0].resets_at, Some(1_796_744_810_000));
        let empty = json!({ "id": 1, "result": { "rateLimits": {} } });
        assert!(matches!(codex_limits_answer(&empty), Talk::Done(Err(_))));
        let error = json!({ "id": 1, "error": { "message": "not signed in" } });
        assert!(matches!(codex_limits_answer(&error), Talk::Done(Err(_))));
    }

    #[test]
    fn usage_answers_only_to_its_request() {
        let other = json!({ "type": "control_response", "response": { "request_id": "x", "subtype": "success" } });
        assert!(matches!(usage_answer(&other), Talk::Wait));
        let refused = json!({ "type": "control_response", "response": {
            "request_id": usage::REQUEST_ID, "subtype": "error", "error": "Unsupported control request subtype: get_usage" } });
        let Talk::Done(Err(error)) = usage_answer(&refused) else {
            panic!()
        };
        assert!(error.contains("Unsupported"));
    }

    #[cfg(unix)]
    mod spawned {
        use super::super::*;
        use crate::testing::{FakeCli, Step};

        const LIMIT: Duration = Duration::from_millis(1_500);

        fn answer(response: Value) -> Step {
            Step::out(&json!({ "type": "control_response", "response": {
                "subtype": "success", "request_id": usage::REQUEST_ID, "response": response } }))
        }

        async fn asked(
            steps: &[Step],
            limit: Duration,
        ) -> (Result<Vec<LimitWindow>, String>, FakeCli) {
            let fake = FakeCli::new(steps);
            let found = claude_limits(fake.bin(), limit).await;
            (found, fake)
        }

        #[tokio::test]
        async fn the_cli_is_asked_once_for_its_usage_in_an_empty_directory() {
            let usage = json!({ "rate_limits_available": true, "rate_limits": {
                "five_hour": { "utilization_precise": 25.0, "resets_at": "2026-01-01T05:00:00+00:00" } } });
            let steps = [
                Step::Out(r#"{"type":"system","subtype":"init"}"#.into()),
                Step::In,
                answer(usage),
            ];
            let (found, fake) = asked(&steps, LIMIT).await;
            let windows = found.unwrap();
            assert_eq!(
                (windows[0].name.as_str(), windows[0].used),
                ("five_hour", 0.25)
            );
            let sent = fake.stdin();
            assert_eq!(sent.len(), 1, "{sent:?}");
            assert_eq!(sent[0]["request"]["subtype"], "get_usage");
            assert!(fake.args().contains(&"--safe-mode".to_owned()));
            // The directory is removed once the probe is over.
            assert!(!fake.cwd().exists());
        }

        #[tokio::test]
        async fn garbage_is_skipped_and_a_cli_that_ends_without_an_answer_is_an_error() {
            let steps = [Step::Out("not json at all".into()), Step::In, Step::Exit(0)];
            let (found, _fake) = asked(&steps, LIMIT).await;
            assert!(found.unwrap_err().contains("without answering"));
        }

        #[tokio::test]
        async fn a_cli_that_fails_is_an_error() {
            let steps = [Step::Stderr("boom".into()), Step::Exit(3)];
            let (found, _fake) = asked(&steps, LIMIT).await;
            assert!(found.is_err());
            let missing = claude_limits("/nonexistent/calin/claude".into(), LIMIT).await;
            assert!(missing.is_err());
        }

        #[tokio::test]
        async fn a_cli_that_hangs_is_given_up_at_the_time_limit_and_killed() {
            let (found, fake) = asked(&[Step::Hang], Duration::from_millis(400)).await;
            assert!(found.unwrap_err().contains("in time"));
            let pid = fake.pid();
            // Killed with its group once the limit is over.
            for _ in 0..50 {
                if !calin_testkit::alive(pid) {
                    break;
                }
                tokio::time::sleep(Duration::from_millis(100)).await;
            }
            assert!(!calin_testkit::alive(pid), "the hung CLI is still running");
        }
    }
}
