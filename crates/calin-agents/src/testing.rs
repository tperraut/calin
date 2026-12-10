//! A stand-in for an agent CLI, for tests that need a real process.

use std::io::Write;
use std::path::{Path, PathBuf};
use std::process::{Command, Stdio};

use serde_json::Value;
use tempfile::TempDir;

use crate::claude::ClaudeConfig;
use crate::codex::CodexConfig;

/// Plays the file `play` step by step. It answers `--version`, and records
/// its process id, directory, arguments, environment and every stdin line it
/// reads, all next to itself.
const SCRIPT: &str = r#"#!/bin/sh
dir=$(dirname "$0")
if [ "$1" = "--version" ]; then
  cat "$dir/version"
  exit 0
fi
echo $$ > "$dir/pid"
pwd > "$dir/cwd"
for arg in "$@"; do printf '%s\n' "$arg"; done > "$dir/args"
env > "$dir/env"
while IFS= read -r step <&3; do
  case "$step" in
    "O "*) printf '%s\n' "${step#O }" ;;
    "I") got=
      # A context question is read on the way: recordings made before it existed have no step for it.
      while IFS= read -r line; do
        printf '%s\n' "$line" >> "$dir/stdin"
        case "$line" in *get_context_usage*) ;; *) got=1; break ;; esac
      done
      [ -n "$got" ] || exit 0 ;;
    "E "*) printf '%s\n' "${step#E }" >&2 ;;
    "X "*) exit "${step#X }" ;;
    "S") sleep 1000 & echo $! > "$dir/child" ;;
    "H") trap '' TERM; while :; do sleep 1; done ;;
  esac
done 3< "$dir/play"
while IFS= read -r line; do printf '%s\n' "$line" >> "$dir/stdin"; done
exit 0
"#;

/// One step of the fake CLI's script.
#[derive(Clone, Debug)]
pub(crate) enum Step {
    /// Print this line on stdout.
    Out(String),
    /// Wait for one line on stdin; exit quietly if stdin closes instead.
    In,
    /// Print this line on stderr.
    Stderr(String),
    /// Exit with this status.
    Exit(i32),
    /// Leave a child process running in the background.
    Spawn,
    /// Ignore the request to terminate and a closed stdin, forever.
    Hang,
}

impl Step {
    pub(crate) fn out(message: &Value) -> Self {
        Self::Out(message.to_string())
    }
}

/// A fake CLI in a temporary directory of its own.
pub(crate) struct FakeCli {
    dir: TempDir,
    name: &'static str,
}

impl FakeCli {
    /// A fake `claude`. After the last step it reads stdin to its end and exits with 0.
    pub(crate) fn new(steps: &[Step]) -> Self {
        Self::named("claude", "2.1.332 (Claude Code)", steps)
    }

    /// A fake `codex`, like [`Self::new`].
    pub(crate) fn codex(steps: &[Step]) -> Self {
        Self::named("codex", "codex-cli 0.172.0", steps)
    }

    fn named(name: &'static str, version: &str, steps: &[Step]) -> Self {
        let dir = tempfile::tempdir().unwrap();
        let play: String = steps
            .iter()
            .map(|step| match step {
                Step::Out(line) => {
                    assert!(!line.contains('\n'), "one line per step");
                    format!("O {line}\n")
                }
                Step::In => "I\n".to_owned(),
                Step::Stderr(line) => format!("E {line}\n"),
                Step::Exit(status) => format!("X {status}\n"),
                Step::Spawn => "S\n".to_owned(),
                Step::Hang => "H\n".to_owned(),
            })
            .collect();
        std::fs::write(dir.path().join("play"), play).unwrap();
        std::fs::write(dir.path().join("version"), format!("{version}\n")).unwrap();
        let bin = dir.path().join(name);
        write_executable(&bin, SCRIPT);
        // macOS checks a new executable on its first run: about 100 ms, far
        // more when many tests start at once. Paid here, it no longer eats
        // into the time limit of the test that starts the fake.
        let version = Command::new(&bin).arg("--version").output().unwrap();
        assert!(version.status.success());
        Self { dir, name }
    }

    /// The steps of a recording: print what the CLI printed, wait where it was written to.
    pub(crate) fn replaying(fixture: &Path) -> Self {
        Self::new(&steps_of(fixture))
    }

    pub(crate) fn bin(&self) -> PathBuf {
        self.dir.path().join(self.name)
    }

    pub(crate) fn config(&self) -> ClaudeConfig {
        ClaudeConfig {
            bin: Some(self.bin()),
            ..ClaudeConfig::default()
        }
    }

    pub(crate) fn codex_config(&self) -> CodexConfig {
        CodexConfig {
            bin: Some(self.bin()),
            ..CodexConfig::default()
        }
    }

    /// A directory an agent can work in.
    pub(crate) fn workdir(&self) -> PathBuf {
        let path = self.dir.path().join("work");
        std::fs::create_dir_all(&path).unwrap();
        path
    }

    /// Where the fake keeps the lines it read from stdin.
    pub(crate) fn stdin_path(&self) -> PathBuf {
        self.dir.path().join("stdin")
    }

    /// Every line the fake has read from stdin so far, parsed.
    pub(crate) fn stdin(&self) -> Vec<Value> {
        self.lines("stdin")
            .iter()
            .map(|line| serde_json::from_str(line).unwrap())
            .collect()
    }

    /// [`Self::stdin`] without the context-usage questions, which the older
    /// recordings predate.
    pub(crate) fn stdin_but_context(&self) -> Vec<Value> {
        let mut lines = self.stdin();
        lines.retain(|line| line["request"]["subtype"] != "get_context_usage");
        lines
    }

    /// The arguments the fake was started with.
    pub(crate) fn args(&self) -> Vec<String> {
        self.lines("args")
    }

    /// The value of `name` in the environment the fake was started with.
    pub(crate) fn env_var(&self, name: &str) -> Option<String> {
        let prefix = format!("{name}=");
        self.lines("env")
            .into_iter()
            .find_map(|line| line.strip_prefix(&prefix).map(str::to_owned))
    }

    /// The directory the fake was started in.
    pub(crate) fn cwd(&self) -> PathBuf {
        PathBuf::from(&self.lines("cwd")[0])
    }

    /// The fake's process id, which is also its process group.
    pub(crate) fn pid(&self) -> u32 {
        self.lines("pid")[0].parse().unwrap()
    }

    /// The process a `Spawn` step left behind.
    pub(crate) fn child_pid(&self) -> u32 {
        self.lines("child")[0].parse().unwrap()
    }

    fn lines(&self, file: &str) -> Vec<String> {
        std::fs::read_to_string(self.dir.path().join(file))
            .unwrap_or_default()
            .lines()
            .map(str::to_owned)
            .collect()
    }
}

/// The steps that replay a recording.
pub(crate) fn steps_of(fixture: &Path) -> Vec<Step> {
    std::fs::read_to_string(fixture)
        .unwrap()
        .lines()
        .filter_map(|line| {
            let record: Value = serde_json::from_str(line).unwrap();
            match record["dir"].as_str() {
                Some("in") => Some(Step::In),
                Some("out") => Some(Step::out(&record["msg"])),
                Some("meta") => None,
                other => panic!("unknown direction {other:?}"),
            }
        })
        .collect()
}

/// Writes an executable without this process ever holding it open for
/// writing. Otherwise a test that forks at the wrong moment passes the open
/// file on to its child, and running the script fails with "text file busy".
pub(crate) fn write_executable(path: &Path, content: &str) {
    let mut writer = Command::new("/bin/sh")
        .args(["-c", r#"cat > "$0" && chmod 755 "$0""#])
        .arg(path)
        .stdin(Stdio::piped())
        .spawn()
        .unwrap();
    let mut stdin = writer.stdin.take().unwrap();
    stdin.write_all(content.as_bytes()).unwrap();
    drop(stdin);
    assert!(writer.wait().unwrap().success());
}
