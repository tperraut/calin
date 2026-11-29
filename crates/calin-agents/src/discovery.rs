//! What a runner's CLI says about itself: whether it is signed in, and the
//! models it offers. Each probe runs the CLI briefly, outside any repository.

use std::path::{Path, PathBuf};
use std::time::Duration;

use calin_proto::ModelInfo;
use serde_json::{Value, json};

use crate::process::{self, Talk};
use crate::runner::{Discovery, DiscoveryFuture};

/// Starting a CLI to ask it one thing takes a few seconds; more is a hang.
const LIST_LIMIT: Duration = Duration::from_secs(20);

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

/// Codex: `codex login status` (exit 0 when signed in), then `model/list`
/// on an app-server, page by page (verified on codex-cli 0.172.0).
pub(crate) fn codex(bin: PathBuf) -> DiscoveryFuture {
    Box::pin(async move {
        let signed_in = status_of(bin.clone(), &["login", "status"])
            .await
            .map(|(ok, _)| ok);
        let initialize = json!({
            "id": 0,
            "method": "initialize",
            "params": {
                "clientInfo": { "name": "calin", "title": "Calin", "version": env!("CARGO_PKG_VERSION") },
                "capabilities": { "experimentalApi": true },
            },
        });
        let mut pages = CodexPages::default();
        let models = match ProbeDir::new() {
            Ok(dir) => process::converse(
                &bin,
                &["app-server"],
                &dir.0,
                vec![initialize],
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

/// Claude's list without its own `default` entry; the model that entry
/// resolves to is marked as the default instead.
fn claude_models(list: &Value) -> Vec<ModelInfo> {
    let entries = list.as_array().map(Vec::as_slice).unwrap_or_default();
    let resolved = |entry: &Value| entry["resolvedModel"].as_str().map(str::to_owned);
    let default = entries
        .iter()
        .find(|entry| entry["value"] == "default")
        .and_then(resolved);
    let mut marked = false;
    entries
        .iter()
        .filter_map(|entry| {
            let id = entry["value"]
                .as_str()
                .filter(|id| !id.is_empty() && *id != "default")?;
            let is_default = !marked && default.is_some() && resolved(entry) == default;
            marked |= is_default;
            Some(model(id, entry, "displayName", is_default))
        })
        .take(MAX_MODELS)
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
            [("opus", true), ("sonnet", false), ("claude-opus-5", false)]
        );
        assert_eq!(models[0].label, "Opus 5.5");
        assert_eq!(models[2].label, "claude-opus-5");
        assert!(claude_models(&json!(null)).is_empty());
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
        assert_eq!(models.len(), 3);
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
}
