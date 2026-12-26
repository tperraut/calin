//! The Claude Code runner: one long-lived `claude -p` process per agent,
//! spoken to over its stream-json protocol.

mod context;
pub(crate) mod mapper;
mod output;
mod output_limits;
mod tools;
pub(crate) mod usage;

use std::ffi::{OsStr, OsString};
use std::path::{Path, PathBuf};
use std::time::Duration;

use calin_proto::PermissionMode;

pub use output_limits::{OutputLimits, claude_config_dir};

use crate::process;
use crate::runner::{AgentHandle, DiscoveryFuture, LimitsFuture, Runner, RunnerError, StartParams};

pub const CLAUDE_RUNNER_ID: &str = "claude";
/// Path of the CLI to run instead of `claude` on `PATH`.
const ENV_BIN: &str = "CALIN_CLAUDE_BIN";

/// Set to `1`, the CLI leaves its advisor tool out.
const ENV_NO_ADVISOR: &str = "CLAUDE_CODE_DISABLE_ADVISOR_TOOL";

const DEFAULT_BIN: &str = "claude";

/// Shorter than the orchestrator's own patience with a stopping agent, so
/// that `Exited` still reaches it.
const DEFAULT_STOP_GRACE: Duration = Duration::from_secs(3);

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct ClaudeConfig {
    /// The CLI to run. `None` means `claude`, looked up on `PATH`.
    pub bin: Option<PathBuf>,
    /// The model of agents whose start names none. `None` keeps the CLI's own default.
    pub model: Option<String>,
    /// How long a stopped agent has to exit after its input closed, before it is killed.
    pub stop_grace: Duration,
    /// The server's own environment turns the advisor off, so every agent
    /// inherits that and no setting of a task can turn it on.
    pub advisor_off_in_server: bool,
    /// How much tool output the model receives inline.
    pub output: OutputLimits,
}

impl Default for ClaudeConfig {
    fn default() -> Self {
        Self {
            bin: None,
            model: None,
            stop_grace: DEFAULT_STOP_GRACE,
            advisor_off_in_server: false,
            output: OutputLimits::default(),
        }
    }
}

impl ClaudeConfig {
    /// Reads `CALIN_CLAUDE_BIN`, the advisor's variable and the output
    /// limits' ([`OutputLimits`]). Only the binary's wiring calls this;
    /// everything else receives a config, so tests never touch the process
    /// environment.
    pub fn from_env() -> Self {
        Self {
            output: OutputLimits::from_env(),
            ..Self::from_values(
                std::env::var_os(ENV_BIN),
                std::env::var_os(ENV_NO_ADVISOR).as_deref(),
            )
        }
    }

    fn from_values(bin: Option<OsString>, no_advisor: Option<&OsStr>) -> Self {
        Self {
            bin: bin.filter(|path| !path.is_empty()).map(PathBuf::from),
            // The CLI documents `1`; any other spelling is not taken to turn it off.
            advisor_off_in_server: no_advisor.is_some_and(|value| value == "1"),
            ..Self::default()
        }
    }

    /// The program to execute: the configured path, else `claude` on `PATH`.
    pub fn binary(&self) -> &Path {
        self.bin.as_deref().unwrap_or(Path::new(DEFAULT_BIN))
    }
}

#[derive(Clone, Debug)]
pub struct ClaudeRunner {
    config: ClaudeConfig,
}

impl ClaudeRunner {
    pub fn new(config: ClaudeConfig) -> Self {
        Self { config }
    }

    /// The version of the CLI, or `None` when it cannot be run. Runs
    /// `claude --version` and blocks for it: a few milliseconds, at startup.
    pub fn probe(&self) -> Option<String> {
        parse_version(&process::output_of(self.config.binary(), &["--version"])?)
    }
}

impl Runner for ClaudeRunner {
    fn id(&self) -> &str {
        CLAUDE_RUNNER_ID
    }

    fn model(&self) -> Option<String> {
        self.config.model.clone()
    }

    /// Verified on CLI 2.1.333: a message written during a turn is read
    /// after the running tool call returns, in the same turn.
    fn takes_input_mid_turn(&self) -> bool {
        true
    }

    fn advisor_problem(&self) -> Option<String> {
        self.config.advisor_off_in_server.then(|| {
            format!(
                "{ENV_NO_ADVISOR}=1 is set in the environment of this server, so no agent has an advisor"
            )
        })
    }

    fn discover(&self) -> DiscoveryFuture {
        crate::discovery::claude(self.config.binary().to_owned())
    }

    fn limits_now(&self) -> Option<LimitsFuture> {
        Some(crate::discovery::claude_limits(
            self.config.binary().to_owned(),
            crate::discovery::LIMITS_LIMIT,
        ))
    }

    fn start_needs_blocking_io(&self) -> bool {
        true
    }

    fn start(&self, params: StartParams) -> Result<AgentHandle, RunnerError> {
        if !params.cwd.is_dir() {
            return Err(RunnerError::Start(format!(
                "the working directory {} does not exist",
                params.cwd.display()
            )));
        }
        let limits = self.config.output.for_start(&params.cwd);
        let launch = process::Launch {
            program: self.config.binary().to_owned(),
            args: command_args(&self.config, &params, limits),
            cwd: params.cwd.clone(),
            env: command_env(&params, limits),
            stop_grace: self.config.stop_grace,
            tap: None,
        };
        let mapper = mapper::Mapper::new(params.cwd, format!("claude-{}", params.start_seq));
        process::spawn(launch, mapper, &params.prompt)
    }
}

/// The CLI's arguments for a long-lived agent that takes its turns on stdin.
fn command_args(
    config: &ClaudeConfig,
    params: &StartParams,
    limits: output_limits::Applied,
) -> Vec<OsString> {
    let mut args: Vec<OsString> = [
        "-p",
        "--input-format",
        "stream-json",
        "--output-format",
        "stream-json",
        "--verbose",
        "--include-partial-messages",
        // Each user message is echoed when the CLI reads it: how a message
        // written mid-turn is known to be taken (`RunnerOutput::InputTaken`).
        "--replay-user-messages",
        // Permission prompts arrive as control requests on stdout.
        "--permission-prompt-tool",
        "stdio",
        "--permission-mode",
        cli_permission_mode(params.permission_mode),
    ]
    .into_iter()
    .map(OsString::from)
    .collect();
    if let Some(model) = params.model.as_ref().or(config.model.as_ref()) {
        args.extend(["--model".into(), model.into()]);
    }
    // `claude --help` (2.1.333): "--effort <level>  Effort level for the
    // current session". It holds for the process: a change restarts it.
    if let Some(effort) = params.effort {
        args.extend(["--effort".into(), effort.as_str().into()]);
    }
    // `claude --help` (2.1.333): "--agent <agent>  Agent for the current
    // session". An unknown name makes the CLI print the agents it has and
    // exit, so the orchestrator only passes names it has listed.
    if let Some(agent) = &params.agent {
        args.extend(["--agent".into(), agent.into()]);
    }
    if let Some(conversation) = &params.resume {
        args.extend(["--resume".into(), conversation.into()]);
    }
    for dir in &params.add_dirs {
        args.extend(["--add-dir".into(), dir.into()]);
    }
    if let Some(url) = &params.tool_endpoint {
        // Verified on CLI 2.1.332: the tools appear as `mcp__calin__<tool>`.
        let config = serde_json::json!({
            "mcpServers": { tools::TOOL_SERVER: { "type": "http", "url": url } },
        });
        args.extend(["--mcp-config".into(), config.to_string().into()]);
    }
    if let Some(text) = params
        .system_prompt
        .as_ref()
        .filter(|text| !text.is_empty())
    {
        args.extend(["--append-system-prompt".into(), text.into()]);
    }
    if let Some(settings) = limits.settings() {
        args.extend(["--settings".into(), settings.into()]);
    }
    args
}

/// The CLI's environment on top of the server's. Without the advisor the
/// CLI starts with `CLAUDE_CODE_DISABLE_ADVISOR_TOOL=1` (verified on 2.1.333:
/// the `/advisor` command is gone from its `init` line). With it the variable
/// stays unset, so the user's own Claude Code settings decide.
fn command_env(params: &StartParams, limits: output_limits::Applied) -> Vec<(OsString, OsString)> {
    let advisor = (!params.advisor).then(|| (ENV_NO_ADVISOR.into(), "1".into()));
    advisor
        .into_iter()
        .chain(limits.env())
        .chain(params.env.iter().cloned())
        .collect()
}

/// The CLI mode that asks exactly when Calin's mode wants to be asked.
///
/// `autonomous` still runs the CLI in `default`: every request reaches the
/// orchestrator, which allows it by policy and records it. The CLI's own
/// bypass mode would leave nothing to record.
fn cli_permission_mode(mode: PermissionMode) -> &'static str {
    match mode {
        PermissionMode::Ask | PermissionMode::Autonomous => "default",
        PermissionMode::AcceptEdits => "acceptEdits",
    }
}

/// `2.1.332` out of `2.1.332 (Claude Code)`.
fn parse_version(output: &str) -> Option<String> {
    let version = output.split_whitespace().next()?;
    version
        .starts_with(|c: char| c.is_ascii_digit())
        .then(|| version.to_owned())
}

#[cfg(test)]
mod tests {
    use super::*;

    fn args(config: &ClaudeConfig, params: &StartParams) -> Vec<String> {
        command_args(config, params, output_limits::Applied::default())
            .into_iter()
            .map(|arg| arg.into_string().unwrap())
            .collect()
    }

    #[test]
    fn a_plain_start_uses_the_verified_command_shape() {
        let args = args(&ClaudeConfig::default(), &StartParams::default());
        assert_eq!(
            args.join(" "),
            "-p --input-format stream-json --output-format stream-json --verbose \
             --include-partial-messages --replay-user-messages --permission-prompt-tool stdio \
             --permission-mode default"
        );
    }

    #[test]
    fn model_resume_and_directories_are_passed_on() {
        let config = ClaudeConfig {
            model: Some("sonnet".into()),
            ..ClaudeConfig::default()
        };
        let mut params = StartParams {
            permission_mode: PermissionMode::AcceptEdits,
            resume: Some("conversation-1".into()),
            add_dirs: vec!["/repos/a".into(), "/repos/b".into()],
            ..StartParams::default()
        };
        let tail = |args: Vec<String>| args[10..].join(" ");
        assert_eq!(
            tail(args(&config, &params)),
            "--permission-mode acceptEdits --model sonnet --resume conversation-1 \
             --add-dir /repos/a --add-dir /repos/b"
        );

        // The start's model wins over the runner's.
        params.model = Some("haiku".into());
        assert!(tail(args(&config, &params)).contains("--model haiku --resume"));
        params.effort = Some(calin_proto::Effort::Xhigh);
        assert!(tail(args(&config, &params)).contains("--model haiku --effort xhigh --resume"));
    }

    #[test]
    fn an_agent_is_passed_as_one_argument_and_none_adds_nothing() {
        let params = StartParams {
            agent: Some("reviewer".into()),
            ..StartParams::default()
        };
        let named = args(&ClaudeConfig::default(), &params);
        assert_eq!(
            named[10..],
            ["--permission-mode", "default", "--agent", "reviewer"]
        );
        let plain = args(&ClaudeConfig::default(), &StartParams::default());
        assert!(!plain.iter().any(|arg| arg == "--agent"));
    }

    #[test]
    fn the_advisor_is_off_unless_the_start_asks_for_it_and_only_the_environment_differs() {
        let off = command_env(&StartParams::default(), output_limits::Applied::default());
        assert_eq!(
            off,
            [(
                OsString::from("CLAUDE_CODE_DISABLE_ADVISOR_TOOL"),
                OsString::from("1")
            )]
        );
        let on = StartParams {
            advisor: true,
            ..StartParams::default()
        };
        assert!(command_env(&on, output_limits::Applied::default()).is_empty());
        let config = ClaudeConfig::default();
        assert_eq!(args(&config, &on), args(&config, &StartParams::default()));
    }

    #[test]
    fn the_tool_endpoint_and_the_system_prompt_are_passed_as_single_arguments() {
        let prompt = "You run inside Calin.\nRepos: \"api\" at /repos/api --not-a-flag";
        let params = StartParams {
            tool_endpoint: Some("http://127.0.0.1:4680/api/v1/mcp/abc123".into()),
            system_prompt: Some(prompt.into()),
            add_dirs: vec!["/repos/a".into()],
            ..StartParams::default()
        };
        let args = args(&ClaudeConfig::default(), &params);
        assert_eq!(
            args[12..],
            [
                "--add-dir",
                "/repos/a",
                "--mcp-config",
                r#"{"mcpServers":{"calin":{"type":"http","url":"http://127.0.0.1:4680/api/v1/mcp/abc123"}}}"#,
                "--append-system-prompt",
                prompt,
            ]
        );
        // The server name is what makes its tools `mcp__calin__<tool>`.
        let config: serde_json::Value = serde_json::from_str(&args[15]).unwrap();
        assert_eq!(config["mcpServers"][tools::TOOL_SERVER]["type"], "http");

        // Without either, nothing is added; an empty prompt is no prompt.
        let bare = StartParams {
            system_prompt: Some(String::new()),
            ..StartParams::default()
        };
        let args = self::args(&ClaudeConfig::default(), &bare);
        assert!(!args.iter().any(|arg| arg == "--mcp-config"));
        assert!(!args.iter().any(|arg| arg == "--append-system-prompt"));
    }

    #[test]
    fn output_limits_go_last_as_one_settings_argument_and_beside_the_advisor_variable() {
        let limits = output_limits::Applied {
            bash_chars: Some(16_000),
            mcp_tokens: Some(10_000),
        };
        let params = StartParams {
            system_prompt: Some("You run inside Calin.".into()),
            ..StartParams::default()
        };
        let args: Vec<String> = command_args(&ClaudeConfig::default(), &params, limits)
            .into_iter()
            .map(|arg| arg.into_string().unwrap())
            .collect();
        assert_eq!(
            args[args.len() - 4..],
            [
                "--append-system-prompt",
                "You run inside Calin.",
                "--settings",
                r#"{"bashOutputMaxChars":16000}"#
            ]
        );
        assert_eq!(
            command_env(&StartParams::default(), limits),
            [
                ("CLAUDE_CODE_DISABLE_ADVISOR_TOOL".into(), "1".into()),
                ("MAX_MCP_OUTPUT_TOKENS".into(), "10000".into()),
            ]
        );
        let advisor = StartParams {
            advisor: true,
            ..StartParams::default()
        };
        assert_eq!(
            command_env(&advisor, limits),
            [("MAX_MCP_OUTPUT_TOKENS".into(), "10000".into())]
        );
    }

    #[test]
    fn every_calin_mode_has_a_cli_mode_that_still_asks() {
        assert_eq!(cli_permission_mode(PermissionMode::Ask), "default");
        assert_eq!(
            cli_permission_mode(PermissionMode::AcceptEdits),
            "acceptEdits"
        );
        assert_eq!(cli_permission_mode(PermissionMode::Autonomous), "default");
    }

    #[test]
    fn the_binary_comes_from_the_config_then_the_environment_value_then_path() {
        assert_eq!(ClaudeConfig::default().binary(), Path::new("claude"));
        assert_eq!(
            ClaudeConfig::from_values(None, None).binary(),
            Path::new("claude")
        );
        assert_eq!(
            ClaudeConfig::from_values(Some("".into()), None).binary(),
            Path::new("claude")
        );
        let from_env = ClaudeConfig::from_values(Some("/opt/claude".into()), None);
        assert_eq!(from_env.binary(), Path::new("/opt/claude"));
        let explicit = ClaudeConfig {
            bin: Some("/usr/local/bin/claude".into()),
            ..from_env
        };
        assert_eq!(explicit.binary(), Path::new("/usr/local/bin/claude"));
    }

    #[test]
    fn a_server_that_turns_the_advisor_off_is_reported_as_a_problem() {
        let free = ClaudeRunner::new(ClaudeConfig::from_values(None, None));
        assert_eq!(free.advisor_problem(), None);
        let other = ClaudeRunner::new(ClaudeConfig::from_values(None, Some("0".as_ref())));
        assert_eq!(other.advisor_problem(), None);
        let off = ClaudeRunner::new(ClaudeConfig::from_values(None, Some("1".as_ref())));
        assert!(
            off.advisor_problem()
                .unwrap()
                .contains("CLAUDE_CODE_DISABLE_ADVISOR_TOOL")
        );
    }

    #[test]
    fn versions_are_read_from_the_cli_banner() {
        assert_eq!(
            parse_version("2.1.332 (Claude Code)\n").as_deref(),
            Some("2.1.332")
        );
        assert_eq!(parse_version("2.1.332").as_deref(), Some("2.1.332"));
        assert_eq!(parse_version("command not found"), None);
        assert_eq!(parse_version(""), None);
    }

    #[cfg(unix)]
    #[test]
    fn the_probe_reports_the_version_of_a_cli_that_runs() {
        let fake = crate::testing::FakeCli::new(&[]);
        assert_eq!(
            ClaudeRunner::new(fake.config()).probe().as_deref(),
            Some("2.1.332")
        );

        // Something executable that is not the CLI.
        let dir = tempfile::tempdir().unwrap();
        let other = dir.path().join("claude");
        crate::testing::write_executable(
            &other,
            "#!/bin/sh\necho 'usage: other [options]'\nexit 2\n",
        );
        let runner = ClaudeRunner::new(ClaudeConfig {
            bin: Some(other),
            ..ClaudeConfig::default()
        });
        assert_eq!(runner.probe(), None);
    }

    #[test]
    fn a_missing_binary_is_not_available() {
        let runner = ClaudeRunner::new(ClaudeConfig {
            bin: Some("/nonexistent/calin/claude".into()),
            ..ClaudeConfig::default()
        });
        assert_eq!(runner.probe(), None);
    }
}
