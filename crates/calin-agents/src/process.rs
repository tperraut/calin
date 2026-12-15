//! Runs an agent CLI as a child process and connects its pipes to an
//! [`AgentHandle`]. What the lines mean is the [`Protocol`]'s business; this
//! file only moves them.

use std::ffi::OsString;
use std::path::PathBuf;
use std::pin::Pin;
use std::process::{ExitStatus, Stdio};
use std::sync::{Arc, Mutex, PoisonError};
use std::time::Duration;

use serde_json::Value;
use tokio::io::{AsyncBufReadExt, AsyncReadExt, AsyncWriteExt, BufReader};
use tokio::process::{Child, ChildStderr, ChildStdin, ChildStdout, Command};
use tokio::sync::mpsc;
use tokio::task::JoinHandle;
use tokio::time::{Sleep, sleep, timeout};

use calin_proto::PermissionDecision;

use crate::runner::{AgentHandle, AgentIo, DirGrant, Exit, RunnerError, RunnerInput, RunnerOutput};

/// One CLI's line protocol: what its output lines mean and what to write to
/// it. Implementations do no I/O, so recorded transcripts replay through them.
pub(crate) trait Protocol: Send + 'static {
    /// The CLI's name, for the message of an agent that died.
    fn name(&self) -> &'static str;
    /// The lines that start the agent; `prompt` is the first turn's text.
    fn open(&mut self, prompt: &str) -> Vec<Value>;
    /// What one output line means, and what to write back right away.
    fn line(&mut self, line: &str) -> Reply;
    /// The lines that start another turn, or that hand the running turn
    /// one more message.
    fn user_message(&mut self, text: &str) -> Vec<Value>;
    fn can_compact(&self) -> bool;
    fn compact(&mut self) -> Option<Value>;
    /// True when the CLI says which texts it read, as
    /// [`RunnerOutput::InputTaken`] outputs of [`Protocol::line`].
    fn acknowledges_input(&self) -> bool {
        false
    }
    /// The line that answers a waiting permission request; `None` when no
    /// request with this id is waiting.
    fn decide(
        &mut self,
        request_id: &str,
        decision: PermissionDecision,
        message: Option<String>,
        grants: &[DirGrant],
    ) -> Option<Value>;
    /// The lines that end the current turn early.
    fn interrupt(&mut self) -> Vec<Value>;
    /// Completes whatever is still running, for a stream that ended early.
    fn finish(&mut self) -> Vec<RunnerOutput>;
    /// `text` the CLI wrote, without the secrets it was given, before it is
    /// shown to anyone.
    fn redact(&self, text: &str) -> String {
        text.to_owned()
    }
}

/// What a [`Protocol`] made of one output line.
#[derive(Debug, Default, PartialEq)]
pub(crate) struct Reply {
    pub outputs: Vec<RunnerOutput>,
    /// Lines to write to the CLI at once, for example answers to its requests.
    pub writes: Vec<Value>,
    /// The agent cannot go on: its input is closed and this is why it ended.
    pub fatal: Option<String>,
}

/// Lines read ahead of the protocol. Small: a full buffer stops the reader,
/// then the pipe fills and the CLI waits for the orchestrator to catch up.
const LINE_BUFFER: usize = 16;

/// How much of stderr is kept for the message of a failed agent.
const STDERR_TAIL: usize = 4 * 1024;

/// Time between asking a process group to terminate and killing it.
const TERM_GRACE: Duration = Duration::from_millis(500);

/// After the process is gone, how long its pipes may stay quiet before they
/// are given up: a stray grandchild can hold them open forever.
const DRAIN: Duration = Duration::from_millis(250);

pub(crate) struct Launch {
    pub program: PathBuf,
    pub args: Vec<OsString>,
    pub cwd: PathBuf,
    /// Set in the CLI's environment on top of the server's own.
    pub env: Vec<(OsString, OsString)>,
    /// Time a stopped agent has to exit by itself.
    pub stop_grace: Duration,
    /// Where to record both directions of the conversation, one
    /// `{"dir": "in" | "out", "msg": ...}` per line, for a fixture.
    pub tap: Option<PathBuf>,
}

/// Starts the CLI and the task that drives it. The first turn starts with `prompt`.
pub(crate) fn spawn<P: Protocol>(
    launch: Launch,
    protocol: P,
    prompt: &str,
) -> Result<AgentHandle, RunnerError> {
    let mut command = Command::new(&launch.program);
    command
        .args(&launch.args)
        .envs(launch.env.iter().map(|(key, value)| (key, value)))
        .current_dir(&launch.cwd)
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        // A backstop for a driver task that is dropped with its runtime.
        .kill_on_drop(true);
    // Its own group, so that the tools it spawned can be killed with it.
    #[cfg(unix)]
    command.process_group(0);
    let mut child = command
        .spawn()
        .map_err(|err| RunnerError::Start(format!("{}: {err}", launch.program.display())))?;
    let group = ProcessGroup::of(&child);
    let (Some(stdin), Some(stdout), Some(stderr)) =
        (child.stdin.take(), child.stdout.take(), child.stderr.take())
    else {
        // Cannot happen: all three were requested as pipes above.
        return Err(RunnerError::Start("the CLI started without pipes".into()));
    };

    let (lines_tx, lines) = mpsc::channel(LINE_BUFFER);
    tokio::spawn(read_lines(stdout, lines_tx));
    let stderr_tail = Arc::new(Mutex::new(Vec::new()));
    let stderr_reader = tokio::spawn(read_tail(stderr, Arc::clone(&stderr_tail)));

    let tap = match &launch.tap {
        Some(path) => Some(
            private_file(path)
                .map_err(|err| RunnerError::Start(format!("{}: {err}", path.display())))?,
        ),
        None => None,
    };
    let (handle, io) = AgentHandle::channel();
    let driver = Driver {
        io,
        child,
        group,
        stdin: Some(stdin),
        lines,
        stderr_tail,
        stderr_reader,
        protocol,
        tap,
        fatal: None,
        in_turn: false,
        unread: 0,
        heard: false,
        stopping: false,
        stop_grace: launch.stop_grace,
        escalation: None,
    };
    tokio::spawn(driver.run(prompt.to_owned()));
    Ok(handle)
}

struct Driver<P> {
    io: AgentIo,
    child: Child,
    group: ProcessGroup,
    /// `None` once closed, which is how the CLI is told to finish.
    stdin: Option<ChildStdin>,
    lines: mpsc::Receiver<Vec<u8>>,
    stderr_tail: Arc<Mutex<Vec<u8>>>,
    stderr_reader: JoinHandle<()>,
    protocol: P,
    /// Records the conversation for a fixture; only the recorder sets it.
    tap: Option<std::fs::File>,
    /// Why the protocol gave up on the agent, when it did.
    fatal: Option<String>,
    /// True from a user message written to the CLI until the `TurnEnded`
    /// after which it has no text left to read.
    in_turn: bool,
    /// Texts written to a CLI that acknowledges input and not read yet. The
    /// CLI reads each one in the running turn, or in one it starts itself.
    unread: usize,
    /// The CLI acknowledged a text at least once.
    heard: bool,
    /// True once the orchestrator asked for a stop: the exit is then expected.
    stopping: bool,
    stop_grace: Duration,
    /// Armed when the process has to go: first asked to terminate, then killed.
    escalation: Option<(Pin<Box<Sleep>>, Step)>,
}

/// What happens when the escalation timer fires.
#[derive(Clone, Copy)]
enum Step {
    Terminate,
    Kill,
}

/// The driver's loop ended because:
enum End {
    /// the process exited, or its status could not be read;
    Exited(Option<ExitStatus>),
    /// the orchestrator dropped the handle.
    Detached,
}

impl<P: Protocol> Driver<P> {
    async fn run(mut self, prompt: String) {
        self.in_turn = true;
        for line in self.protocol.open(&prompt) {
            self.write(&line).await;
        }
        self.handed();
        let status = match self.pump().await {
            End::Exited(status) => status,
            End::Detached => return self.abandon().await,
        };
        // The group outlives its leader when a tool left something running.
        self.group.kill();
        if !self.flush().await {
            return;
        }
        let exit = self.exit(status).await;
        let _ = self.io.outputs.send(RunnerOutput::Exited(exit)).await;
    }

    /// Forwards the lines the CLI wrote just before it went, then completes
    /// what the mapper still has open. False when nobody listens any more.
    async fn flush(&mut self) -> bool {
        while let Ok(Some(line)) = timeout(DRAIN, self.lines.recv()).await {
            if !self.forward(&line).await {
                return false;
            }
        }
        for output in self.protocol.finish() {
            if self.io.outputs.send(output).await.is_err() {
                return false;
            }
        }
        true
    }

    /// How the run ended: fine when it was stopped, or exited cleanly
    /// between turns; otherwise an error that quotes stderr.
    async fn exit(&mut self, status: Option<ExitStatus>) -> Exit {
        if self.stopping {
            return Exit::Ok;
        }
        if let Some(reason) = self.fatal.take() {
            return Exit::Error(reason);
        }
        if !self.in_turn && status.is_some_and(|s| s.success()) {
            return Exit::Ok;
        }
        let _ = timeout(DRAIN, &mut self.stderr_reader).await;
        Exit::Error(self.failure(status))
    }

    /// Moves lines and inputs until the process is gone or nobody listens.
    async fn pump(&mut self) -> End {
        let mut stdout_open = true;
        loop {
            tokio::select! {
                status = self.child.wait() => return End::Exited(status.ok()),
                line = self.lines.recv(), if stdout_open => match line {
                    Some(line) => {
                        if !self.forward(&line).await {
                            return End::Detached;
                        }
                    }
                    None => {
                        stdout_open = false;
                        // A CLI that closed its output is finished or broken:
                        // either way it does not get to linger.
                        self.escalate_after(self.stop_grace);
                    }
                },
                input = self.io.inputs.recv(), if !self.stopping => match input {
                    Some(input) => self.input(input).await,
                    None => return End::Detached,
                },
                step = expired(&mut self.escalation) => match step {
                    Step::Terminate => {
                        self.group.terminate();
                        self.escalation = Some((Box::pin(sleep(TERM_GRACE)), Step::Kill));
                    }
                    Step::Kill => self.group.kill(),
                },
            }
        }
    }

    async fn input(&mut self, input: RunnerInput) {
        match input {
            // Mid-turn only for a runner that takes it (see `Runner`): the
            // CLI reads it at its next step.
            RunnerInput::UserMessage(text) => self.hand(&text).await,
            RunnerInput::Compact => {
                if let Some(line) = self.protocol.compact() {
                    self.in_turn = true;
                    self.write(&line).await;
                } else {
                    let _ = self.io.outputs.send(RunnerOutput::TurnEnded).await;
                }
            }
            RunnerInput::PermissionDecision {
                request_id,
                decision,
                message,
                grants,
            } => {
                let response = self
                    .protocol
                    .decide(&request_id, decision, message, &grants);
                match response {
                    Some(response) => self.write(&response).await,
                    None => {
                        tracing::debug!(%request_id, "decision for a request that is not waiting")
                    }
                }
            }
            RunnerInput::Interrupt => self.interrupt().await,
            RunnerInput::Stop => {
                self.stopping = true;
                // Ending the turn first lets the CLI stop its tools and save
                // the conversation, so that it can be resumed.
                self.interrupt().await;
                self.stdin = None;
                self.escalate_after(self.stop_grace);
            }
        }
    }

    async fn hand(&mut self, text: &str) {
        self.in_turn = true;
        for line in self.protocol.user_message(text) {
            self.write(&line).await;
        }
        self.handed();
    }

    /// Counts a text written to a CLI that will say when it read it.
    fn handed(&mut self) {
        if self.protocol.acknowledges_input() {
            self.unread += 1;
        }
    }

    async fn interrupt(&mut self) {
        if self.in_turn {
            for line in self.protocol.interrupt() {
                self.write(&line).await;
            }
        }
    }

    /// Writes one line to the CLI. A CLI that no longer reads is on its way
    /// out, and its exit is what gets reported.
    async fn write(&mut self, message: &Value) {
        let Some(stdin) = &mut self.stdin else {
            return;
        };
        record(&mut self.tap, "in", message);
        let mut line = message.to_string().into_bytes();
        line.push(b'\n');
        let written = async {
            stdin.write_all(&line).await?;
            stdin.flush().await
        };
        if let Err(err) = written.await {
            tracing::debug!(%err, cli = self.protocol.name(), "could not write to the CLI");
            self.stdin = None;
        }
    }

    /// Maps one stdout line, writes back what it asks for and passes on what
    /// it yields. False when nobody listens.
    async fn forward(&mut self, line: &[u8]) -> bool {
        let line = String::from_utf8_lossy(line);
        if let Ok(message) = serde_json::from_str::<Value>(&line) {
            record(&mut self.tap, "out", &message);
        }
        let available = self.protocol.can_compact();
        let reply = self.protocol.line(&line);
        let current = self.protocol.can_compact();
        if available != current
            && self
                .io
                .outputs
                .send(RunnerOutput::CompactionAvailable(current))
                .await
                .is_err()
        {
            return false;
        }
        for write in &reply.writes {
            self.write(write).await;
        }
        if let Some(reason) = reply.fatal {
            self.fatal = Some(reason);
            self.stdin = None;
            self.escalate_after(self.stop_grace);
        }
        for output in reply.outputs {
            let turn_ended = output == RunnerOutput::TurnEnded;
            // The CLI can take a turn nobody asked for, when a background
            // task of its own reports back. Its events are passed on; its
            // end is not, because no user message is waiting for one.
            if turn_ended && !self.in_turn {
                continue;
            }
            if output == RunnerOutput::InputTaken {
                self.unread = self.unread.saturating_sub(1);
                self.heard = true;
            }
            if turn_ended && !self.heard && !self.taken_by_turn_end().await {
                return false;
            }
            if self.io.outputs.send(output).await.is_err() {
                return false;
            }
            if turn_ended {
                // A text still unread starts the CLI's next turn by itself.
                self.in_turn = self.unread > 0;
            }
        }
        true
    }

    /// A CLI that never echoed a text (one older than the echo, or a
    /// recording made without it) read what it was written by the end of
    /// the turn, as far as anyone can tell. False when nobody listens.
    async fn taken_by_turn_end(&mut self) -> bool {
        while self.unread > 0 {
            self.unread -= 1;
            if self
                .io
                .outputs
                .send(RunnerOutput::InputTaken)
                .await
                .is_err()
            {
                return false;
            }
        }
        true
    }

    fn escalate_after(&mut self, grace: Duration) {
        if self.escalation.is_none() {
            self.escalation = Some((Box::pin(sleep(grace)), Step::Terminate));
        }
    }

    /// Ends the process for a handle that was dropped.
    async fn abandon(mut self) {
        self.group.kill();
        let _ = self.child.start_kill();
        let _ = self.child.wait().await;
    }

    /// Why the agent died, for the user: what the CLI said last, else how it ended.
    fn failure(&self, status: Option<ExitStatus>) -> String {
        let tail = self
            .stderr_tail
            .lock()
            .unwrap_or_else(PoisonError::into_inner);
        let said = String::from_utf8_lossy(&tail);
        let said = said.trim();
        if !said.is_empty() {
            return self.protocol.redact(said);
        }
        match status {
            Some(status) => format!("{} ended unexpectedly ({status})", self.protocol.name()),
            None => format!("{} ended unexpectedly", self.protocol.name()),
        }
    }
}

/// A new file only its owner can read: a recording holds account details.
fn private_file(path: &std::path::Path) -> std::io::Result<std::fs::File> {
    let mut options = std::fs::OpenOptions::new();
    options.write(true).create(true).truncate(true);
    #[cfg(unix)]
    std::os::unix::fs::OpenOptionsExt::mode(&mut options, 0o600);
    options.open(path)
}

/// A CLI's `--version` or status answer takes milliseconds; slower is not it.
const PROBE_TIMEOUT: Duration = Duration::from_secs(5);

/// What `program args` prints on stdout when it exits successfully within
/// a few seconds; `None` otherwise. Blocks: for probes, off the runtime.
pub(crate) fn output_of(program: &std::path::Path, args: &[&str]) -> Option<String> {
    status_of(program, args).and_then(|(ok, out)| ok.then_some(out))
}

/// Whether `program args` exited successfully within a few seconds, and
/// what it printed on stdout; `None` when it could not run or hung. Blocks.
pub(crate) fn status_of(program: &std::path::Path, args: &[&str]) -> Option<(bool, String)> {
    use std::time::Instant;
    let mut child = std::process::Command::new(program)
        .args(args)
        .stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::null())
        .spawn()
        .ok()?;
    let deadline = Instant::now() + PROBE_TIMEOUT;
    loop {
        match child.try_wait() {
            Ok(Some(_)) => break,
            Ok(None) if Instant::now() < deadline => {
                std::thread::sleep(Duration::from_millis(5));
            }
            _ => {
                let _ = child.kill();
                let _ = child.wait();
                return None;
            }
        }
    }
    let output = child.wait_with_output().ok()?;
    let stdout = String::from_utf8_lossy(&output.stdout).into_owned();
    Some((output.status.success(), stdout))
}

/// What a short conversation with a CLI does after one of its lines.
pub(crate) enum Talk<T> {
    /// Write these lines and read on.
    Write(Vec<Value>),
    /// The answer: the conversation is over.
    Done(T),
    /// Read on.
    Wait,
}

/// Starts `program args` in `cwd`, writes `opening`, and feeds each JSON
/// line it prints to `on_line` until that returns [`Talk::Done`]. The
/// process is killed once the answer is in, after `limit`, or when it
/// exits first; the error says which. For probes such as a model list.
pub(crate) async fn converse<T>(
    program: &std::path::Path,
    args: &[&str],
    cwd: &std::path::Path,
    opening: Vec<Value>,
    mut on_line: impl FnMut(&Value) -> Talk<T>,
    limit: Duration,
) -> Result<T, String> {
    let mut command = Command::new(program);
    command
        .args(args)
        .current_dir(cwd)
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::null())
        .kill_on_drop(true);
    #[cfg(unix)]
    command.process_group(0);
    let mut child = command
        .spawn()
        .map_err(|err| format!("{}: {err}", program.display()))?;
    let group = ProcessGroup::of(&child);
    let (Some(mut stdin), Some(stdout)) = (child.stdin.take(), child.stdout.take()) else {
        return Err("the CLI started without pipes".into());
    };
    let talk = async {
        let mut lines = BufReader::new(stdout).lines();
        let mut pending = opening;
        loop {
            for line in pending.drain(..) {
                let text = format!("{line}\n");
                stdin
                    .write_all(text.as_bytes())
                    .await
                    .map_err(|err| format!("could not write to the CLI: {err}"))?;
            }
            stdin.flush().await.map_err(|err| err.to_string())?;
            let Some(line) = lines.next_line().await.map_err(|err| err.to_string())? else {
                return Err("the CLI exited without answering".to_owned());
            };
            let Ok(message) = serde_json::from_str::<Value>(&line) else {
                continue;
            };
            match on_line(&message) {
                Talk::Write(more) => pending = more,
                Talk::Done(answer) => return Ok(answer),
                Talk::Wait => {}
            }
        }
    };
    let answer = timeout(limit, talk)
        .await
        .unwrap_or_else(|_| Err("the CLI did not answer in time".to_owned()));
    // `group` kills what is left when it drops; the child is reaped here.
    drop(group);
    let _ = child.start_kill();
    let _ = child.wait().await;
    answer
}

/// Appends one line to the recording, when there is one. Recording is a
/// developer tool: a failed write only stops the recording.
fn record(tap: &mut Option<std::fs::File>, dir: &str, message: &Value) {
    use std::io::Write;
    if let Some(file) = tap {
        let line = serde_json::json!({ "dir": dir, "msg": message }).to_string();
        if writeln!(file, "{line}").is_err() {
            *tap = None;
        }
    }
}

/// Resolves with the step to take when the escalation timer fires; never, when none is armed.
async fn expired(escalation: &mut Option<(Pin<Box<Sleep>>, Step)>) -> Step {
    match escalation {
        Some((timer, step)) => {
            timer.await;
            let step = *step;
            *escalation = None;
            step
        }
        None => std::future::pending().await,
    }
}

async fn read_lines(stdout: ChildStdout, lines: mpsc::Sender<Vec<u8>>) {
    let mut reader = BufReader::new(stdout);
    loop {
        let mut line = Vec::new();
        match reader.read_until(b'\n', &mut line).await {
            Ok(0) | Err(_) => return,
            Ok(_) => {
                if lines.send(line).await.is_err() {
                    return;
                }
            }
        }
    }
}

/// Reads stderr to its end, so the CLI never blocks on it, and keeps the last of it.
async fn read_tail(mut stderr: ChildStderr, tail: Arc<Mutex<Vec<u8>>>) {
    let mut chunk = [0u8; 1024];
    loop {
        match stderr.read(&mut chunk).await {
            Ok(0) | Err(_) => return,
            Ok(n) => {
                let mut tail = tail.lock().unwrap_or_else(PoisonError::into_inner);
                tail.extend_from_slice(&chunk[..n]);
                let excess = tail.len().saturating_sub(STDERR_TAIL);
                tail.drain(..excess);
            }
        }
    }
}

/// The process group of the CLI. Killed when dropped, so that no path out of
/// the driver, a panic included, leaves a tool of the agent running.
struct ProcessGroup {
    #[cfg(unix)]
    leader: Option<rustix::process::Pid>,
}

impl ProcessGroup {
    #[cfg(unix)]
    fn of(child: &Child) -> Self {
        let leader = child
            .id()
            .and_then(|id| i32::try_from(id).ok())
            .and_then(rustix::process::Pid::from_raw);
        Self { leader }
    }

    #[cfg(not(unix))]
    fn of(_child: &Child) -> Self {
        Self {}
    }

    /// Asks every process of the group to exit.
    fn terminate(&self) {
        #[cfg(unix)]
        self.signal(rustix::process::Signal::TERM);
    }

    fn kill(&self) {
        #[cfg(unix)]
        self.signal(rustix::process::Signal::KILL);
    }

    #[cfg(unix)]
    fn signal(&self, signal: rustix::process::Signal) {
        if let Some(leader) = self.leader {
            // Fails when the group is already empty, which is the goal.
            let _ = rustix::process::kill_process_group(leader, signal);
        }
    }
}

impl Drop for ProcessGroup {
    fn drop(&mut self) {
        self.kill();
    }
}

#[cfg(all(test, unix))]
mod tests;
