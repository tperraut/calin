//! What each runner offers: `GET /api/v1/runners`; and what Claude Code reads from files:
//! `GET /api/v1/catalog`.

use serde::{Deserialize, Serialize};
use ts_rs::TS;

/// One model a runner's CLI lists.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct ModelInfo {
    /// What the CLI's model option takes, for example `sonnet` or `gpt-6.2-sol`.
    pub id: String,
    /// The CLI's name for it, for display.
    pub label: String,
    #[serde(default)]
    pub description: String,
    /// The one the runner uses when none is chosen, when the CLI says which.
    #[serde(default)]
    pub default: bool,
    /// US dollars per million output tokens in the public price catalog, when
    /// it knows the model: the app orders model families by it.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub output_price: Option<f64>,
}

/// A runner this server can start, with what its CLI last said about itself.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct RunnerInfo {
    /// The id sessions name it by, for example `claude`, `codex` or `mock`.
    pub id: String,
    /// True for the server's default runner, which is listed first.
    pub default: bool,
    /// Whether the CLI is signed in; absent when no probe could tell.
    pub signed_in: Option<bool>,
    /// The models the CLI lists, in its order. "Default", the runner's own
    /// choice, is always available and is never one of them. A failed probe
    /// keeps the last list.
    pub models: Vec<ModelInfo>,
    /// Unix milliseconds of the last probe that answered; absent when none did.
    #[ts(type = "number | null")]
    pub checked_at: Option<i64>,
    /// Why the last probe failed, when it did.
    pub problem: Option<String>,
}

/// What a catalog entry is.
#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, PartialEq, Eq, Hash, PartialOrd, Ord)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum CatalogKind {
    /// A subagent definition, `agents/<name>.md`. A role can run as one.
    Agent,
    /// A skill, `skills/<name>/SKILL.md`.
    Skill,
    /// A slash command, `commands/<name>.md`.
    Command,
}

/// Where a catalog entry comes from.
#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum CatalogSource {
    /// Claude Code's own folder on this machine (`~/.claude`).
    User,
    /// The home repo's `.claude` folder.
    Project,
    /// An installed Claude Code plugin.
    Plugin,
}

/// One agent, skill or slash command that Claude Code finds in files.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct CatalogEntry {
    pub kind: CatalogKind,
    /// What Claude Code calls it: the one `--agent` takes, or what follows
    /// the `/` of a skill or command. A plugin's entries read `plugin:name`.
    pub name: String,
    /// The description in the file's front matter; empty when it has none.
    pub description: String,
    pub source: CatalogSource,
    /// Absolute path of the file on this machine, links resolved: what an
    /// editor link opens. Shown to the same readers as a session repo's `path`.
    #[serde(default)]
    pub path: Option<String>,
}

/// The text of one catalog entry's file (`GET /catalog/file`).
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct CatalogFile {
    /// The whole file, or its first part when `truncated`.
    pub text: String,
    /// True when the file is larger than the server reads and `text` stops short.
    pub truncated: bool,
}
