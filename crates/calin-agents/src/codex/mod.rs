//! The Codex runner: one long-lived `codex app-server` process per agent,
//! spoken to over JSON-RPC on its stdio.

pub(crate) mod protocol;

use std::ffi::OsString;
use std::path::{Path, PathBuf};
use std::time::Duration;

use crate::process;
use crate::runner::{AgentHandle, DiscoveryFuture, LimitsFuture, Runner, RunnerError, StartParams};

pub const CODEX_RUNNER_ID: &str = "codex";

/// Path of the CLI to run instead of `codex` on `PATH`.
const ENV_BIN: &str = "CALIN_CODEX_BIN";

const DEFAULT_BIN: &str = "codex";

/// Shorter than the orchestrator's own patience with a stopping agent, so
/// that `Exited` still reaches it.
const DEFAULT_STOP_GRACE: Duration = Duration::from_secs(3);

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct CodexConfig {
    /// The CLI to run. `None` means `codex`, looked up on `PATH`.
    pub bin: Option<PathBuf>,
    /// The model of agents whose start names none. `None` keeps the CLI's own default.
    pub model: Option<String>,
    /// How long a stopped agent has to exit after its input closed, before it is killed.
    pub stop_grace: Duration,
    /// Records every agent's conversation to this file, for a fixture.
    /// Only the recorder sets it.
    pub tap: Option<PathBuf>,
}

impl Default for CodexConfig {
    fn default() -> Self {
        Self {
            bin: None,
            model: None,
            stop_grace: DEFAULT_STOP_GRACE,
            tap: None,
        }
    }
}

impl CodexConfig {
    /// Reads `CALIN_CODEX_BIN`. Only the binary's wiring calls this.
    pub fn from_env() -> Self {
        Self::from_values(std::env::var_os(ENV_BIN))
    }

    fn from_values(bin: Option<OsString>) -> Self {
        Self {
            bin: bin.filter(|path| !path.is_empty()).map(PathBuf::from),
            ..Self::default()
        }
    }

    /// The program to execute: the configured path, else `codex` on `PATH`.
    pub fn binary(&self) -> &Path {
        self.bin.as_deref().unwrap_or(Path::new(DEFAULT_BIN))
    }
}

#[derive(Clone, Debug)]
pub struct CodexRunner {
    config: CodexConfig,
}

impl CodexRunner {
    pub fn new(config: CodexConfig) -> Self {
        Self { config }
    }

    /// The version of the CLI, or `None` when it cannot be run. Blocks for
    /// `codex --version`: a few milliseconds.
    pub fn probe(&self) -> Option<String> {
        parse_version(&process::output_of(self.config.binary(), &["--version"])?)
    }
}

impl Runner for CodexRunner {
    fn id(&self) -> &str {
        CODEX_RUNNER_ID
    }

    fn model(&self) -> Option<String> {
        self.config.model.clone()
    }

    fn discover(&self) -> DiscoveryFuture {
        crate::discovery::codex(self.config.binary().to_owned())
    }

    fn limits_now(&self) -> Option<LimitsFuture> {
        Some(crate::discovery::codex_limits(
            self.config.binary().to_owned(),
            crate::discovery::LIMITS_LIMIT,
        ))
    }

    fn start(&self, params: StartParams) -> Result<AgentHandle, RunnerError> {
        if !params.cwd.is_dir() {
            return Err(RunnerError::Start(format!(
                "the working directory {} does not exist",
                params.cwd.display()
            )));
        }
        let launch = process::Launch {
            program: self.config.binary().to_owned(),
            args: vec!["app-server".into()],
            cwd: params.cwd.clone(),
            env: params.env.clone(),
            stop_grace: self.config.stop_grace,
            tap: self.config.tap.clone(),
        };
        let model = params.model.clone().or_else(|| self.config.model.clone());
        let codex = protocol::Codex::new(
            protocol::Opening::of(&params, model),
            format!("codex-{}", params.start_seq),
        );
        process::spawn(launch, codex, &params.prompt)
    }
}

/// `0.172.0` out of `codex-cli 0.172.0`.
fn parse_version(output: &str) -> Option<String> {
    let version = output.split_whitespace().nth(1)?;
    (output.starts_with("codex") && version.starts_with(|c: char| c.is_ascii_digit()))
        .then(|| version.to_owned())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn versions_are_read_from_the_cli_banner() {
        assert_eq!(
            parse_version("codex-cli 0.172.0\n").as_deref(),
            Some("0.172.0")
        );
        assert_eq!(parse_version("2.1.332 (Claude Code)"), None);
        assert_eq!(parse_version("codex-cli"), None);
        assert_eq!(parse_version(""), None);
    }

    #[test]
    fn the_binary_comes_from_the_config_then_the_environment_value_then_path() {
        assert_eq!(CodexConfig::default().binary(), Path::new("codex"));
        assert_eq!(
            CodexConfig::from_values(Some("".into())).binary(),
            Path::new("codex")
        );
        assert_eq!(
            CodexConfig::from_values(Some("/opt/codex".into())).binary(),
            Path::new("/opt/codex")
        );
    }

    #[cfg(unix)]
    #[tokio::test]
    async fn a_recording_replays_through_a_real_process() {
        use crate::runner::RunnerOutput;
        use crate::testing::{FakeCli, steps_of};
        use calin_proto::{PermissionDecision, PermissionMode};

        let fixture = crate::golden::fixtures_dir("codex").join("0.172.0/edit-file.jsonl");
        let fake = FakeCli::codex(&steps_of(&fixture));
        assert_eq!(
            CodexRunner::new(fake.codex_config()).probe().as_deref(),
            Some("0.172.0")
        );
        let mut handle = CodexRunner::new(fake.codex_config())
            .start(StartParams {
                prompt: "Show notes.txt with `cat notes.txt`, then change its only line from one to two with a patch. Answer in one short sentence.".into(),
                cwd: fake.workdir(),
                model: Some("gpt-6-luna".into()),
                permission_mode: PermissionMode::Ask,
                start_seq: 1,
                ..StartParams::default()
            })
            .unwrap();
        let mut outputs = Vec::new();
        loop {
            let output = tokio::time::timeout(Duration::from_secs(20), handle.next_output())
                .await
                .expect("the agent went quiet")
                .expect("the agent ended without saying so");
            match &output {
                RunnerOutput::PermissionRequest(ask) => handle
                    .resolve_permission(ask.request.id.clone(), PermissionDecision::Allow, None)
                    .unwrap(),
                RunnerOutput::TurnEnded => handle.stop().unwrap(),
                _ => {}
            }
            let exited = matches!(output, RunnerOutput::Exited(_));
            outputs.push(output);
            if exited {
                break;
            }
        }
        assert_eq!(
            outputs.last(),
            Some(&RunnerOutput::Exited(crate::runner::Exit::Ok))
        );
        let turns = outputs
            .iter()
            .filter(|o| **o == RunnerOutput::TurnEnded)
            .count();
        assert_eq!(turns, 1);
        let asked = outputs
            .iter()
            .filter(|o| matches!(o, RunnerOutput::PermissionRequest(_)))
            .count();
        assert_eq!(asked, 2);
        // What the fake read is what was recorded: the replay lined up.
        let written = std::fs::read_to_string(fake.stdin_path()).unwrap();
        assert_eq!(written.lines().count(), 6);
    }

    #[test]
    fn a_missing_binary_is_not_available() {
        let runner = CodexRunner::new(CodexConfig {
            bin: Some("/nonexistent/calin/codex".into()),
            ..CodexConfig::default()
        });
        assert_eq!(runner.probe(), None);
    }
}
