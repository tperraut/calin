//! Confirmed actions: what only the web app's own page may do, with a
//! single-use token (GitHub work spec, section 7).

use serde::{Deserialize, Serialize};
use ts_rs::TS;

use crate::{CleanupScope, CleanupTarget, IssueState, MergeMethod, WorkKind, WorktreeRef};

/// The header a confirmed action carries its token in.
pub const CONFIRM_HEADER: &str = "x-calin-confirm";
/// The header a paired browser's page sends its key in (local mode).
pub const BROWSER_KEY_HEADER: &str = "x-calin-browser-key";
/// The subprotocol the server answers on both WebSockets. A browser cannot
/// set a header on a handshake, so it offers this one and
/// [`SOCKET_KEY_PREFIX`] followed by its key (GitHub work spec, 7.1).
pub const SOCKET_PROTOCOL: &str = "calin";
/// The prefix of the subprotocol that carries a paired browser's key.
pub const SOCKET_KEY_PREFIX: &str = "calin-browser-key.";

/// What a confirmation token is bound to: one action on one thing. The
/// route of the action builds the same value from its request and refuses
/// the token unless the two are equal.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[serde(tag = "action", rename_all = "snake_case")]
#[ts(export)]
pub enum ConfirmAction {
    Merge {
        repo_id: String,
        number: u32,
        method: MergeMethod,
        head_sha: String,
    },
    Comment {
        repo_id: String,
        kind: WorkKind,
        number: u32,
    },
    IssueState {
        repo_id: String,
        number: u32,
        state: IssueState,
    },
    MarkReady {
        repo_id: String,
        number: u32,
    },
    RequestReview {
        repo_id: String,
        number: u32,
        reviewer: String,
    },
    Rerun {
        repo_id: String,
        #[ts(type = "number")]
        run_id: u64,
    },
    ProjectAdd {
        repo_id: String,
        kind: WorkKind,
        number: u32,
    },
    ProjectMove {
        item_id: String,
        status_id: String,
    },
    RemoveWorktrees {
        worktrees: Vec<WorktreeRef>,
        discard_unsaved: bool,
        delete_attachments: bool,
    },
    /// Removes worktrees and deletes merged session branches, exactly these,
    /// at these commits (workspace spec, section 2, "Cleaning up merged work").
    CleanUp {
        scope: CleanupScope,
        items: Vec<CleanupTarget>,
        discard_unsaved: bool,
    },
    DeleteAttachment {
        session_id: String,
        attachment_id: String,
    },
    /// A staged upload, not sent yet.
    ForgetAttachment {
        attachment_id: String,
    },
    SaveWorkflow {
        workflow_id: String,
        commit: bool,
    },
    /// Commits the home repo's `.calin/repos.yaml` alone (workspace spec, section 6).
    CommitHomeRepos {},
}

/// `POST /confirmations`: a token for one request of the action asked.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct Confirmation {
    pub token: String,
    /// Unix milliseconds.
    #[ts(type = "number")]
    pub expires_at: i64,
}

/// `GET /browser`: whether this browser may ask for confirmations.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct BrowserStatus {
    /// Public mode: the browser session is what counts, and there is no
    /// pairing.
    pub public: bool,
    /// Local mode: this browser holds a paired secret.
    pub paired: bool,
    /// Local mode: no browser is paired yet, so this one would pair at once.
    pub first: bool,
    /// The request came through a trusted private origin: until this
    /// browser pairs with a code, nothing else answers it (private network
    /// spec, section 4).
    #[serde(default)]
    pub private_origin: bool,
}

/// `POST /browser/pair`.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq, Default)]
#[ts(export)]
pub struct PairBrowserRequest {
    /// A pairing code from a paired browser; not needed by the first one.
    #[serde(default)]
    #[ts(optional)]
    pub code: Option<String>,
}

/// `POST /browser/pair`, when it paired: the half of the browser's secret
/// that the page keeps in its own storage and sends in the
/// `x-calin-browser-key` header; the other half is an `HttpOnly` cookie.
#[derive(Serialize, Deserialize, TS, Clone, PartialEq, Eq)]
#[ts(export)]
pub struct BrowserKey {
    pub key: String,
}

impl std::fmt::Debug for BrowserKey {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.write_str("BrowserKey(REDACTED)")
    }
}

/// `POST /browser/codes`: a code another browser types to pair.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct PairingCode {
    pub code: String,
    /// Unix milliseconds.
    #[ts(type = "number")]
    pub expires_at: i64,
}

/// How a paired browser came to be paired.
#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum PairedWith {
    /// The first browser to open Calin: no code.
    First,
    /// With a code a paired browser made.
    Code,
}

/// `GET /browsers`: one paired browser (local mode). Its secret and its
/// hash are never listed; `id` is what `DELETE /browsers/{id}` takes.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct PairedBrowserInfo {
    pub id: String,
    /// `None` for a browser paired before Calin recorded how.
    pub paired_with: Option<PairedWith>,
    /// Its `User-Agent` when it paired, when known.
    pub user_agent: Option<String>,
    /// Unix milliseconds.
    #[ts(type = "number")]
    pub paired_at: i64,
    /// Unix milliseconds, to the minute; `None` when not seen since Calin
    /// started recording it.
    #[ts(type = "number | null")]
    pub last_seen_at: Option<i64>,
    /// The browser that asked.
    pub current: bool,
}
