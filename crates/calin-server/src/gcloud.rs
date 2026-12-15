//! Google Cloud sign-in: whether `gcloud` is installed and signed in, and a
//! `gcloud auth login` the web app starts and answers.
//!
//! Every command has a fixed argument list: nothing from a request reaches
//! it. The access token is never read: its command's output goes to null.

use std::path::{Path, PathBuf};
use std::process::Stdio;
use std::sync::{Arc, Mutex, MutexGuard, PoisonError};
use std::time::{Duration, Instant};

use axum::Json;
use axum::extract::State;
use axum::http::StatusCode;
use calin_proto::{
    GcloudLogin, GcloudLoginCodeRequest, GcloudLoginState, GcloudStatus, StartGcloudLoginRequest,
};
use tokio::io::{AsyncBufReadExt, AsyncWriteExt, BufReader};
use tokio::process::{ChildStdin, Command};
use tokio::sync::mpsc;
use tokio_util::sync::CancellationToken;

use crate::AppState;
use crate::api::{ApiFailure, ApiJson, ApiResult};

/// How long a probe is reused.
const PROBE_TTL: Duration = Duration::from_secs(60);
/// How long each probe command may run.
const PROBE_TIMEOUT: Duration = Duration::from_secs(15);
/// How long a sign-in waits for the user.
const LOGIN_TIMEOUT: Duration = Duration::from_secs(5 * 60);
/// How long the last output of a finished sign-in is waited for: a process it
/// started may still hold the pipe open.
const DRAIN: Duration = Duration::from_secs(1);
/// The only page a sign-in link may point to.
const LOGIN_URL_PREFIX: &str = "https://accounts.google.com/";
const MAX_PROBLEM_CHARS: usize = 300;
const MAX_CODE_CHARS: usize = 512;
const NOT_COMPLETED: &str = "The sign-in was not completed in 5 minutes.";

#[derive(Clone)]
struct Probe {
    installed: bool,
    account: Option<String>,
    signed_in: bool,
}

enum Login {
    Waiting {
        id: u64,
        url: Option<String>,
        /// Present when the sign-in ends with a code from the user.
        codes: Option<mpsc::Sender<String>>,
        cancel: CancellationToken,
    },
    Failed {
        problem: String,
    },
}

impl Login {
    fn wire(&self) -> GcloudLogin {
        match self {
            Self::Waiting { url, codes, .. } => GcloudLogin {
                state: GcloudLoginState::Waiting,
                url: url.clone(),
                needs_code: codes.is_some(),
                problem: None,
            },
            Self::Failed { problem } => GcloudLogin {
                state: GcloudLoginState::Failed,
                url: None,
                needs_code: false,
                problem: Some(problem.clone()),
            },
        }
    }
}

#[derive(Default)]
struct Shared {
    probed: Option<(Instant, Probe)>,
    login: Option<Login>,
    next_id: u64,
}

struct Inner {
    bin: PathBuf,
    /// Cancelled when the server shuts down: a waiting sign-in is stopped.
    shutdown: CancellationToken,
    shared: Mutex<Shared>,
}

/// The server's `gcloud`: its probe and its one sign-in.
#[derive(Clone)]
pub(crate) struct Gcloud {
    inner: Arc<Inner>,
}

/// What one `gcloud auth login` holds while it runs.
struct Running {
    id: u64,
    child: tokio::process::Child,
    stdin: ChildStdin,
    stdout: tokio::io::Lines<BufReader<tokio::process::ChildStdout>>,
    stderr: tokio::io::Lines<BufReader<tokio::process::ChildStderr>>,
    codes: mpsc::Receiver<String>,
    cancel: CancellationToken,
}

enum Ended {
    Signed,
    Failed(String),
}

impl Gcloud {
    pub(crate) fn new(bin: impl Into<PathBuf>, shutdown: CancellationToken) -> Self {
        Self {
            inner: Arc::new(Inner {
                bin: bin.into(),
                shutdown,
                shared: Mutex::default(),
            }),
        }
    }

    fn lock(&self) -> MutexGuard<'_, Shared> {
        // Every critical section is a read or an assignment.
        self.inner
            .shared
            .lock()
            .unwrap_or_else(PoisonError::into_inner)
    }

    async fn probe(&self) -> Probe {
        let cached = self
            .lock()
            .probed
            .as_ref()
            .filter(|(at, _)| at.elapsed() < PROBE_TTL)
            .map(|(_, probe)| probe.clone());
        if let Some(probe) = cached {
            return probe;
        }
        let probe = probe(&self.inner.bin).await;
        self.lock().probed = Some((Instant::now(), probe.clone()));
        probe
    }

    async fn status(&self) -> GcloudStatus {
        let probe = self.probe().await;
        GcloudStatus {
            installed: probe.installed,
            account: probe.account,
            signed_in: probe.signed_in,
            login: self.lock().login.as_ref().map(Login::wire),
        }
    }

    async fn start(&self, remote: bool) -> ApiResult<GcloudStatus> {
        if !self.probe().await.installed {
            return Err(ApiFailure::new(
                StatusCode::CONFLICT,
                "gcloud is not installed on this machine",
            ));
        }
        {
            let mut shared = self.lock();
            if !matches!(shared.login, Some(Login::Waiting { .. })) {
                shared.next_id += 1;
                let (running, login) = self.spawn(shared.next_id, remote)?;
                shared.login = Some(login);
                tokio::spawn(self.clone().watch(running));
            }
        }
        Ok(self.status().await)
    }

    fn spawn(&self, id: u64, remote: bool) -> ApiResult<(Running, Login)> {
        let mut command = Command::new(&self.inner.bin);
        command.args(["auth", "login"]);
        if remote {
            command.arg("--no-launch-browser");
        }
        let mut child = command
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::piped())
            .kill_on_drop(true)
            .spawn()
            .map_err(|_| ApiFailure::new(StatusCode::CONFLICT, "gcloud could not be started"))?;
        let (Some(stdin), Some(stdout), Some(stderr)) =
            (child.stdin.take(), child.stdout.take(), child.stderr.take())
        else {
            return Err(ApiFailure::new(
                StatusCode::INTERNAL_SERVER_ERROR,
                "internal error",
            ));
        };
        let (sender, codes) = mpsc::channel(1);
        let cancel = CancellationToken::new();
        let running = Running {
            id,
            child,
            stdin,
            stdout: BufReader::new(stdout).lines(),
            stderr: BufReader::new(stderr).lines(),
            codes,
            cancel: cancel.clone(),
        };
        let login = Login::Waiting {
            id,
            url: None,
            codes: remote.then_some(sender),
            cancel,
        };
        Ok((running, login))
    }

    async fn send_code(&self, code: &str) -> ApiResult<GcloudStatus> {
        let code = code.trim();
        if code.is_empty()
            || code.chars().count() > MAX_CODE_CHARS
            || code.chars().any(|c| c.is_control() || c.is_whitespace())
        {
            return Err(ApiFailure::new(
                StatusCode::BAD_REQUEST,
                "the code must be one word of at most 512 characters",
            ));
        }
        let sent = match &self.lock().login {
            Some(Login::Waiting {
                codes: Some(codes), ..
            }) => codes.try_send(code.to_owned()).is_ok(),
            _ => false,
        };
        if !sent {
            return Err(ApiFailure::new(
                StatusCode::CONFLICT,
                "no sign-in is waiting for a code",
            ));
        }
        Ok(self.status().await)
    }

    async fn cancel(&self) -> GcloudStatus {
        {
            let mut shared = self.lock();
            if let Some(Login::Waiting { cancel, .. }) = shared.login.take() {
                cancel.cancel();
            }
            shared.probed = None;
        }
        self.status().await
    }

    /// Reads the sign-in's output until it ends, is stopped or times out.
    async fn watch(self, mut run: Running) {
        let deadline = tokio::time::sleep(LOGIN_TIMEOUT);
        tokio::pin!(deadline);
        let mut problem = None;
        let (mut stdout_open, mut stderr_open) = (true, true);
        let ended = loop {
            tokio::select! {
                line = run.stdout.next_line(), if stdout_open => match line {
                    Ok(Some(line)) => self.read_url(run.id, &line),
                    _ => stdout_open = false,
                },
                line = run.stderr.next_line(), if stderr_open => match line {
                    Ok(Some(line)) => {
                        self.read_url(run.id, &line);
                        remember(&mut problem, &line);
                    }
                    _ => stderr_open = false,
                },
                Some(code) = run.codes.recv() => {
                    // The process may have ended already: `wait` says so next.
                    let _ = run.stdin.write_all(format!("{code}\n").as_bytes()).await;
                    let _ = run.stdin.flush().await;
                }
                status = run.child.wait() => {
                    if stderr_open {
                        let _ = tokio::time::timeout(DRAIN, async {
                            while let Ok(Some(line)) = run.stderr.next_line().await {
                                remember(&mut problem, &line);
                            }
                        })
                        .await;
                    }
                    break match status {
                        Ok(status) if status.success() => Ended::Signed,
                        _ => Ended::Failed(
                            problem.unwrap_or_else(|| "gcloud stopped without a message.".to_owned()),
                        ),
                    };
                }
                () = &mut deadline => {
                    let _ = run.child.kill().await;
                    break Ended::Failed(NOT_COMPLETED.to_owned());
                }
                () = run.cancel.cancelled() => {
                    let _ = run.child.kill().await;
                    return;
                }
                () = self.inner.shutdown.cancelled() => {
                    let _ = run.child.kill().await;
                    return;
                }
            }
        };
        let mut shared = self.lock();
        if matches!(shared.login, Some(Login::Waiting { id, .. }) if id == run.id) {
            shared.login = match ended {
                Ended::Signed => None,
                Ended::Failed(problem) => Some(Login::Failed { problem }),
            };
            shared.probed = None;
        }
    }

    fn read_url(&self, id: u64, line: &str) {
        let Some(link) = line
            .split_whitespace()
            .find(|word| word.starts_with(LOGIN_URL_PREFIX))
        else {
            return;
        };
        if let Some(Login::Waiting {
            id: current, url, ..
        }) = &mut self.lock().login
            && *current == id
            && url.is_none()
        {
            *url = Some(link.to_owned());
        }
    }
}

/// Keeps `line` as the reason the sign-in failed, unless it is blank or holds the link.
fn remember(problem: &mut Option<String>, line: &str) {
    let line = line.trim();
    if !line.is_empty() && !line.contains(LOGIN_URL_PREFIX) {
        *problem = Some(line.chars().take(MAX_PROBLEM_CHARS).collect());
    }
}

async fn probe(bin: &Path) -> Probe {
    let mut probe = Probe {
        installed: succeeds(bin, &["--version"]).await,
        account: None,
        signed_in: false,
    };
    if probe.installed {
        probe.account = account(bin).await;
        probe.signed_in =
            probe.account.is_some() && succeeds(bin, &["auth", "print-access-token"]).await;
    }
    probe
}

fn command(bin: &Path, args: &[&str]) -> Command {
    let mut command = Command::new(bin);
    command
        .args(args)
        .stdin(Stdio::null())
        .stderr(Stdio::null())
        .kill_on_drop(true);
    command
}

/// Whether the command exits 0. Its output is thrown away, never read.
async fn succeeds(bin: &Path, args: &[&str]) -> bool {
    let status = command(bin, args).stdout(Stdio::null()).status();
    matches!(
        tokio::time::timeout(PROBE_TIMEOUT, status).await,
        Ok(Ok(status)) if status.success()
    )
}

async fn account(bin: &Path) -> Option<String> {
    let args = [
        "auth",
        "list",
        "--filter=status:ACTIVE",
        "--format=value(account)",
    ];
    let output = tokio::time::timeout(PROBE_TIMEOUT, command(bin, &args).output())
        .await
        .ok()?
        .ok()?;
    if !output.status.success() {
        return None;
    }
    String::from_utf8_lossy(&output.stdout)
        .lines()
        .map(str::trim)
        .find(|line| !line.is_empty())
        .map(str::to_owned)
}

/// `GET /gcloud`.
pub(crate) async fn status(State(state): State<AppState>) -> Json<GcloudStatus> {
    Json(state.gcloud.status().await)
}

/// `POST /gcloud/login`.
pub(crate) async fn start_login(
    State(state): State<AppState>,
    ApiJson(body): ApiJson<StartGcloudLoginRequest>,
) -> ApiResult<Json<GcloudStatus>> {
    Ok(Json(state.gcloud.start(body.remote).await?))
}

/// `POST /gcloud/login/code`.
pub(crate) async fn login_code(
    State(state): State<AppState>,
    ApiJson(body): ApiJson<GcloudLoginCodeRequest>,
) -> ApiResult<Json<GcloudStatus>> {
    Ok(Json(state.gcloud.send_code(&body.code).await?))
}

/// `DELETE /gcloud/login`.
pub(crate) async fn cancel_login(State(state): State<AppState>) -> Json<GcloudStatus> {
    Json(state.gcloud.cancel().await)
}
