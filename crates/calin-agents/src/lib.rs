//! The runner interface and its implementations.
//!
//! A runner starts an agent for a session and speaks in `calin_proto::EventBody`
//! values plus a few lifecycle signals. It never touches the store and never
//! assigns event ids, sequence numbers or timestamps: that is the
//! orchestrator's job (`calin-core`).

mod claude;
mod codex;
mod discovery;
#[cfg(test)]
mod golden;
mod mock;
mod process;
mod prose;
mod registry;
mod runner;
#[cfg(all(test, unix))]
mod testing;

pub use claude::{CLAUDE_RUNNER_ID, ClaudeConfig, ClaudeRunner, OutputLimits, claude_config_dir};
pub use codex::{CODEX_RUNNER_ID, CodexConfig, CodexRunner};
pub use mock::{MOCK_RUNNER_ID, MockConfig, MockRunner};
pub use registry::{RegistryConfig, RunnerRegistry};
pub use runner::{
    AgentHandle, AgentIo, DirGrant, Discovery, DiscoveryFuture, Exit, LimitReached, LimitsFuture,
    PermissionAsk, Retry, Runner, RunnerError, RunnerInput, RunnerOutput, StartParams,
    SubagentStart, TokenTotals, ToolAccess, cut_status,
};
