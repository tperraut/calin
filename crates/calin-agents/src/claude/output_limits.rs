//! How much of a tool's output a Claude agent's model receives inline (tool
//! output spec, section 2). Past these limits the CLI saves the whole output
//! to a file and hands the model a preview and the path; Calin only lowers
//! the limits where the user set none.

use std::ffi::{OsStr, OsString};
use std::path::{Path, PathBuf};

use serde_json::Value;

/// The characters of shell output the model receives inline, unless the user set their own.
pub const DEFAULT_BASH_CHARS: u32 = 16_000;
/// The tokens of an MCP tool's result the model receives inline, unless the user set their own.
pub const DEFAULT_MCP_TOKENS: u32 = 10_000;

const ENV_BASH_CHARS: &str = "CALIN_BASH_OUTPUT_CHARS";
const ENV_MCP_TOKENS: &str = "CALIN_MCP_OUTPUT_TOKENS";

/// The CLI's setting and variables for the same limits (CLI 2.1.332: the
/// setting's description says values clamp to 4000-128000, and that
/// `BASH_MAX_OUTPUT_LENGTH` alone only sizes the read-back window).
const SETTING_BASH_CHARS: &str = "bashOutputMaxChars";
const CLI_ENV_BASH: &str = "BASH_MAX_OUTPUT_LENGTH";
pub(crate) const CLI_ENV_MCP: &str = "MAX_MCP_OUTPUT_TOKENS";
const BASH_CLAMP: (u32, u32) = (4_000, 128_000);

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct OutputLimits {
    /// `bashOutputMaxChars` for every agent; `None` leaves the CLI's own.
    pub bash_chars: Option<u32>,
    /// `MAX_MCP_OUTPUT_TOKENS` for every agent; `None` leaves the CLI's own.
    pub mcp_tokens: Option<u32>,
    /// Claude Code's configuration folder, whose `settings.json` may hold the user's own limits.
    pub config_dir: Option<PathBuf>,
}

impl Default for OutputLimits {
    fn default() -> Self {
        Self {
            bash_chars: Some(DEFAULT_BASH_CHARS),
            mcp_tokens: Some(DEFAULT_MCP_TOKENS),
            config_dir: None,
        }
    }
}

/// What one start of the CLI is given.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub(crate) struct Applied {
    pub bash_chars: Option<u32>,
    pub mcp_tokens: Option<u32>,
}

impl OutputLimits {
    /// Reads Calin's two variables, the CLI's own, and where its configuration folder is.
    pub(crate) fn from_env() -> Self {
        let var = std::env::var_os;
        Self::from_values(
            var(ENV_BASH_CHARS).as_deref(),
            var(ENV_MCP_TOKENS).as_deref(),
            [CLI_ENV_BASH, CLI_ENV_MCP]
                .map(|name| var(name).is_some_and(|value| !value.is_empty())),
            claude_config_dir(),
        )
    }

    /// `cli_env` says whether the server's environment sets the CLI's
    /// `BASH_MAX_OUTPUT_LENGTH` and `MAX_MCP_OUTPUT_TOKENS`: the agents
    /// inherit those, and Calin sets nothing in their place.
    fn from_values(
        bash: Option<&OsStr>,
        mcp: Option<&OsStr>,
        [cli_bash, cli_mcp]: [bool; 2],
        config_dir: Option<PathBuf>,
    ) -> Self {
        let bash_chars = limit(ENV_BASH_CHARS, bash, DEFAULT_BASH_CHARS)
            .map(|chars| chars.clamp(BASH_CLAMP.0, BASH_CLAMP.1))
            .filter(|_| !cli_bash);
        let mcp_tokens = limit(ENV_MCP_TOKENS, mcp, DEFAULT_MCP_TOKENS).filter(|_| !cli_mcp);
        Self {
            bash_chars,
            mcp_tokens,
            config_dir,
        }
    }

    /// The limits for an agent started in `cwd`: each one the user set in a
    /// settings file the CLI reads there is left to the CLI.
    pub(crate) fn for_start(&self, cwd: &Path) -> Applied {
        let files = [
            self.config_dir
                .as_ref()
                .map(|dir| dir.join("settings.json")),
            Some(cwd.join(".claude/settings.json")),
            Some(cwd.join(".claude/settings.local.json")),
        ];
        let settings: Vec<Value> = files
            .into_iter()
            .flatten()
            .filter_map(|path| std::fs::read(path).ok())
            .filter_map(|bytes| serde_json::from_slice(&bytes).ok())
            .collect();
        let sets = |check: &dyn Fn(&Value) -> bool| settings.iter().any(check);
        Applied {
            bash_chars: self.bash_chars.filter(|_| {
                !sets(&|value| {
                    value.get(SETTING_BASH_CHARS).is_some() || env_sets(value, CLI_ENV_BASH)
                })
            }),
            mcp_tokens: self
                .mcp_tokens
                .filter(|_| !sets(&|value| env_sets(value, CLI_ENV_MCP))),
        }
    }
}

impl Applied {
    /// The `--settings` value that carries the shell limit.
    pub(crate) fn settings(&self) -> Option<String> {
        self.bash_chars
            .map(|chars| serde_json::json!({ SETTING_BASH_CHARS: chars }).to_string())
    }

    pub(crate) fn env(&self) -> Option<(OsString, OsString)> {
        self.mcp_tokens
            .map(|tokens| (CLI_ENV_MCP.into(), tokens.to_string().into()))
    }
}

/// A settings file's `env` block names the variable.
fn env_sets(settings: &Value, name: &str) -> bool {
    settings.get("env").and_then(|env| env.get(name)).is_some()
}

/// Unset or empty: the default. `0`: none, the CLI's own. A positive
/// number: that. Anything else is reported and taken as unset.
fn limit(name: &str, value: Option<&OsStr>, default: u32) -> Option<u32> {
    let Some(value) = value.filter(|value| !value.is_empty()) else {
        return Some(default);
    };
    match value
        .to_str()
        .and_then(|text| text.trim().parse::<u32>().ok())
    {
        Some(0) => None,
        Some(number) => Some(number),
        None => {
            tracing::warn!(
                variable = name,
                "not a number of 0 or more; the default applies"
            );
            Some(default)
        }
    }
}

/// The configuration folder Claude Code reads: `CLAUDE_CONFIG_DIR`, else
/// `~/.claude`.
pub fn claude_config_dir() -> Option<PathBuf> {
    claude_dir_from(std::env::var_os("CLAUDE_CONFIG_DIR"), std::env::home_dir())
}

fn claude_dir_from(config_dir: Option<OsString>, user_home: Option<PathBuf>) -> Option<PathBuf> {
    match config_dir.filter(|dir| !dir.is_empty()) {
        Some(dir) => Some(PathBuf::from(dir)),
        None => user_home.map(|home| home.join(".claude")),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn values(bash: Option<&str>, mcp: Option<&str>, cli: [bool; 2]) -> OutputLimits {
        OutputLimits::from_values(bash.map(OsStr::new), mcp.map(OsStr::new), cli, None)
    }

    fn pair(limits: &OutputLimits) -> (Option<u32>, Option<u32>) {
        (limits.bash_chars, limits.mcp_tokens)
    }

    #[test]
    fn calins_variables_set_turn_off_or_keep_the_defaults() {
        let unset = values(None, None, [false; 2]);
        assert_eq!(unset, OutputLimits::default());
        assert_eq!(
            pair(&values(Some(""), Some(" "), [false; 2])),
            (Some(16_000), Some(10_000))
        );
        assert_eq!(
            pair(&values(Some("0"), Some("0"), [false; 2])),
            (None, None)
        );
        assert_eq!(
            pair(&values(Some("20000"), Some("4000"), [false; 2])),
            (Some(20_000), Some(4_000))
        );
        assert_eq!(
            pair(&values(Some("-5"), Some("lots"), [false; 2])),
            (Some(16_000), Some(10_000))
        );
        // The CLI clamps the shell limit; Calin says what the model will get.
        assert_eq!(pair(&values(Some("100"), None, [false; 2])).0, Some(4_000));
        assert_eq!(
            pair(&values(Some("999999"), None, [false; 2])).0,
            Some(128_000)
        );
    }

    #[test]
    fn the_clis_own_variables_in_the_servers_environment_win() {
        assert_eq!(
            pair(&values(None, None, [true, false])),
            (None, Some(10_000))
        );
        assert_eq!(
            pair(&values(Some("20000"), Some("2000"), [false, true])),
            (Some(20_000), None)
        );
    }

    #[test]
    fn a_limit_the_user_set_in_a_settings_file_is_left_to_the_cli() {
        let config = tempfile::tempdir().unwrap();
        let cwd = tempfile::tempdir().unwrap();
        let limits = OutputLimits {
            config_dir: Some(config.path().to_owned()),
            ..OutputLimits::default()
        };
        let both = Applied {
            bash_chars: Some(16_000),
            mcp_tokens: Some(10_000),
        };
        assert_eq!(limits.for_start(cwd.path()), both);

        // Broken, empty or unrelated files change nothing.
        std::fs::create_dir(cwd.path().join(".claude")).unwrap();
        std::fs::write(cwd.path().join(".claude/settings.json"), "{ not json").unwrap();
        std::fs::write(config.path().join("settings.json"), r#"{"model":"opus"}"#).unwrap();
        assert_eq!(limits.for_start(cwd.path()), both);

        // A lower limit of the user's is not raised, nor a higher one lowered.
        std::fs::write(
            config.path().join("settings.json"),
            r#"{"bashOutputMaxChars":8000}"#,
        )
        .unwrap();
        assert_eq!(limits.for_start(cwd.path()).bash_chars, None);
        std::fs::write(config.path().join("settings.json"), "{}").unwrap();
        let local = cwd.path().join(".claude/settings.local.json");
        std::fs::write(&local, r#"{"env":{"MAX_MCP_OUTPUT_TOKENS":"50000"}}"#).unwrap();
        assert_eq!(
            limits.for_start(cwd.path()),
            Applied {
                bash_chars: Some(16_000),
                mcp_tokens: None,
            }
        );
        std::fs::write(&local, r#"{"env":{"BASH_MAX_OUTPUT_LENGTH":"9000"}}"#).unwrap();
        assert_eq!(limits.for_start(cwd.path()).bash_chars, None);
    }

    #[test]
    fn the_applied_limits_become_one_setting_and_one_variable() {
        let applied = Applied {
            bash_chars: Some(16_000),
            mcp_tokens: Some(10_000),
        };
        assert_eq!(
            applied.settings().as_deref(),
            Some(r#"{"bashOutputMaxChars":16000}"#)
        );
        assert_eq!(
            applied.env(),
            Some(("MAX_MCP_OUTPUT_TOKENS".into(), "10000".into()))
        );
        assert_eq!(Applied::default().settings(), None);
        assert_eq!(Applied::default().env(), None);
    }

    #[test]
    fn the_configuration_folder_is_the_variable_else_dot_claude() {
        let home = Some(PathBuf::from("/home/me"));
        assert_eq!(
            claude_dir_from(Some("/custom".into()), home.clone()),
            Some(PathBuf::from("/custom"))
        );
        assert_eq!(
            claude_dir_from(Some("".into()), home.clone()),
            Some(PathBuf::from("/home/me/.claude"))
        );
        assert_eq!(
            claude_dir_from(None, home),
            Some(PathBuf::from("/home/me/.claude"))
        );
        assert_eq!(claude_dir_from(None, None), None);
    }
}
