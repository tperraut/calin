use serde::{Deserialize, Serialize};
use ts_rs::TS;

use crate::ToolKind;

/// An agent's request to use a tool, waiting for a decision.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct PermissionRequest {
    /// Unique within the session.
    pub id: String,
    pub tool_name: String,
    pub tool_kind: ToolKind,
    /// One line describing the call, for example the command or the file path.
    pub title: String,
    pub input: serde_json::Value,
    /// The tool item this request belongs to, when the runner knows it.
    pub item_id: Option<String>,
    /// False when Calin answers the request itself (the session's policy, or no turn to ask in):
    /// the next event for it is that answer, so a client draws no question. Absent in logs
    /// written before it existed, and by a runner: it then asks the user.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub asks_user: Option<bool>,
}

#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum PermissionDecision {
    Allow,
    Deny,
    /// Allow, and allow every later request of the same tool (by its name)
    /// in this session without asking. Calin answers those itself, by
    /// policy, so each call is still recorded; the agent CLI is only ever
    /// told `allow`, one request at a time.
    AllowSession,
}

impl PermissionDecision {
    /// Whether the call may go ahead.
    pub fn allows(self) -> bool {
        matches!(self, Self::Allow | Self::AllowSession)
    }
}

/// Who answered a permission request.
#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum DecisionSource {
    User,
    /// The session's permission mode answered without asking.
    Policy,
    /// Nobody answered before the turn ended, the agent exited or the session
    /// was interrupted or stopped. Always paired with `deny`.
    Expired,
}

#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct ResolvePermissionRequest {
    pub decision: PermissionDecision,
    /// Shown to the agent with a denial, so it can adapt.
    #[serde(default)]
    #[ts(optional)]
    pub message: Option<String>,
}
