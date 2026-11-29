//! What each runner offers: `GET /api/v1/runners`.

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
