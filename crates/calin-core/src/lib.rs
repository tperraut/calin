//! Sessions, the store (SQLite index + NDJSON logs), the event bus, the
//! settings, the repo catalog and the session manager. No HTTP and no process
//! spawning here: git and setup commands run in `calin-git`, agents in
//! `calin-agents`.
//!
//! The log is the source of truth: an event is written to its session's log
//! before it is indexed or shown to anyone, and the index can always be
//! rebuilt from the logs.

mod attachments;
mod automations;
mod briefing;
mod claude_catalog;
mod cleanup;
mod clock;
mod error;
mod folders;
mod home;
pub mod home_init;
mod json_file;
mod limits;
mod manager;
mod policy;
mod repos;
mod settings;
mod store;
#[cfg(test)]
mod testing;
mod title;
mod tokens;
mod workflows;
mod workspace;
mod worktree_sizes;

pub use attachments::MAX_FILE_BYTES as MAX_ATTACHMENT_BYTES;
pub use calin_git::PullRequestStates;
pub use clock::{Clock, ManualClock, SharedClock, SystemClock, TimeZone};
pub use error::{Error, Result};
pub use home::{ENV_ARTIFACTS_DIR, ENV_HOME, Home, HomeError, resolve_home};
pub use manager::{
    AgentRepo, AutoResumeTiming, ChildSpec, CompactionDecision, Dispatched, DispatchedRepo,
    IdleHandoff, ManagerConfig, NoteOutcome, ReviewTarget, SessionManager,
};
pub use store::{
    Dispatch, EventDraft, Feed, LinkFilter, Live, LiveEnd, NewSession, OpenPermission,
    OpenQuestion, SessionSetup, Store, Subscription, UsageFilter,
};
pub use tokens::AgentRef;
pub use workspace::{MAX_EDIT_BYTES, MAX_FILE_BYTES};
