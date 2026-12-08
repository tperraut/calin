//! Pulling the home repo on a timer (workspace spec, section 8): what the
//! last pull said, when the next is due, and what is reloaded when it moved
//! the repo's `HEAD`.

use std::path::{Path, PathBuf};
use std::sync::{Mutex, MutexGuard, PoisonError, Weak};
use std::time::Duration;

use calin_git::{PullKind, PullOutcome};
use calin_proto::{HomePull, HomePullKind, HomePullOutcome, Settings};
use serde::{Deserialize, Serialize};
use tokio::time::MissedTickBehavior;

use super::{Inner, SessionManager};
use crate::error::{Error, Result};
use crate::json_file;
use crate::repos::blocking;

/// How often the home repo is pulled: the one place this number lives.
pub(crate) const HOME_PULL_EVERY: Duration = Duration::from_secs(5 * 60);
/// How long one pull may take before git and what it started are killed.
pub(crate) const HOME_PULL_LIMIT: Duration = Duration::from_secs(2 * 60);
/// How often the background task looks at the clock.
pub(crate) const HOME_PULL_POLL: Duration = Duration::from_secs(15);
/// What dry run shows in place of a hash: there is no pull and no remote.
const DRY_RUN_HEAD: &str = "dry-run";

/// The last pull that ended well, kept in `home-pull.json`.
#[derive(Clone, Debug, Default, Serialize, Deserialize)]
struct Good {
    last_pulled_at: i64,
    head: Option<String>,
}

#[derive(Default)]
struct Seen {
    running: bool,
    /// Pulls finished in this run: a caller that waited for another's pull
    /// can tell that its own is not needed.
    finished: u64,
    /// `None` until the first pull: due at once.
    next_at: Option<i64>,
    last_attempt_at: Option<i64>,
    outcome: Option<HomePullOutcome>,
    head: Option<String>,
    good: Option<Good>,
}

/// What the manager knows of the home repo's pull.
#[derive(Default)]
pub(crate) struct HomePullState {
    /// Held for a whole pull: only one runs at a time.
    one: tokio::sync::Mutex<()>,
    seen: Mutex<Seen>,
}

impl HomePullState {
    /// The state with what the last run kept in `path`.
    pub(crate) async fn load(path: PathBuf) -> Self {
        let good = blocking(move || Ok(read(&path))).await.unwrap_or_default();
        let state = Self::default();
        state.seen().good = good;
        state
    }

    fn seen(&self) -> MutexGuard<'_, Seen> {
        // Each critical section is one read or one change of plain fields.
        self.seen.lock().unwrap_or_else(PoisonError::into_inner)
    }
}

/// A missing or unreadable file is no last pull: the next one writes it.
fn read(path: &Path) -> Option<Good> {
    serde_json::from_slice(&std::fs::read(path).ok()?).ok()
}

/// The setting says on, or says nothing.
pub(crate) fn wanted(settings: &Settings) -> bool {
    settings.home_repo.is_some() && settings.home_pull != Some(false)
}

impl SessionManager {
    /// Where the pull stands. In dry run a made-up "up to date" that shows
    /// the page without a remote.
    pub async fn home_pull_status(&self) -> HomePull {
        let enabled = wanted(&self.settings().await);
        let now = self.inner.config.clock.now_ms();
        if self.inner.registry.dry_run() {
            return HomePull {
                enabled,
                running: false,
                last_attempt_at: Some(now),
                last_pulled_at: Some(now),
                head: Some(DRY_RUN_HEAD.to_owned()),
                outcome: Some(outcome_of(&PullKind::UpToDate)),
                next_at: enabled.then_some(now + millis(HOME_PULL_EVERY)),
            };
        }
        let seen = self.inner.home_pull.seen();
        HomePull {
            enabled,
            running: seen.running,
            last_attempt_at: seen.last_attempt_at,
            last_pulled_at: seen.good.as_ref().map(|good| good.last_pulled_at),
            head: seen
                .head
                .clone()
                .or_else(|| seen.good.as_ref().and_then(|good| good.head.clone())),
            outcome: seen.outcome.clone(),
            next_at: seen.next_at.filter(|_| enabled).map(|at| at.max(now)),
        }
    }

    /// Pulls the home repo now, whatever the setting says, and answers the
    /// status after it. A pull already running is waited for and its result
    /// is the answer. `Conflict` without a home repo; in dry run nothing runs.
    pub async fn pull_home_now(&self) -> Result<HomePull> {
        let home = self
            .settings()
            .await
            .home_repo
            .map(PathBuf::from)
            .ok_or_else(|| {
                Error::Conflict("no home repo is set: set one up in Settings first".to_owned())
            })?;
        if self.inner.registry.dry_run() {
            return Ok(self.home_pull_status().await);
        }
        let seen_before = self.inner.home_pull.seen().finished;
        let _one = self.inner.home_pull.one.lock().await;
        if self.inner.home_pull.seen().finished != seen_before {
            return Ok(self.home_pull_status().await);
        }
        self.inner.home_pull.seen().running = true;
        let limit = self.inner.config.home_pull_limit;
        let at = home.clone();
        let outcome = blocking(move || Ok(calin_git::pull_home(&at, limit)))
            .await
            // The blocking task itself failed: an outcome like any other.
            .unwrap_or_else(|err| PullOutcome {
                kind: PullKind::Failed {
                    message: err.to_string(),
                },
                head: None,
                moved: false,
            });
        let now = self.inner.config.clock.now_ms();
        if let Some(kept) = self.record(&outcome, now) {
            let path = self.inner.store.home().home_pull_path();
            if let Err(err) = blocking(move || json_file::write(&path, &kept)).await {
                tracing::warn!(%err, "could not keep the time of the last pull of the home repo");
            }
        }
        if outcome.moved {
            // What came in may be a new repo list or a new workflow.
            if let Err(err) = self.refresh_repos().await {
                tracing::warn!(%err, "could not read the home repo again after a pull");
            }
        }
        Ok(self.home_pull_status().await)
    }

    /// One look of the background task: pulls when the setting is on, a home
    /// repo is set, and the next pull is due by the clock. Never in dry run.
    pub(crate) async fn home_pull_tick(&self) {
        if self.inner.registry.dry_run() || !wanted(&self.settings().await) {
            return;
        }
        let now = self.inner.config.clock.now_ms();
        if self
            .inner
            .home_pull
            .seen()
            .next_at
            .is_some_and(|at| at > now)
        {
            return;
        }
        if let Err(err) = self.pull_home_now().await {
            tracing::warn!(%err, "could not pull the home repo");
        }
    }

    /// Takes the outcome into the status; what is new to keep on disk, when
    /// the pull ended well.
    fn record(&self, outcome: &PullOutcome, now: i64) -> Option<Good> {
        let mut seen = self.inner.home_pull.seen();
        seen.running = false;
        seen.finished += 1;
        seen.last_attempt_at = Some(now);
        seen.next_at = Some(now + millis(HOME_PULL_EVERY));
        seen.outcome = Some(outcome_of(&outcome.kind));
        if outcome.head.is_some() {
            seen.head = outcome.head.clone();
        }
        let well = matches!(outcome.kind, PullKind::UpToDate | PullKind::Pulled);
        let good = well.then(|| Good {
            last_pulled_at: now,
            head: outcome.head.clone(),
        });
        if good.is_some() {
            seen.good = good.clone();
        }
        good
    }
}

/// Pulls at once and then whenever the clock says it is due, checking every
/// `poll`. Ends with the manager.
pub(super) async fn run(inner: Weak<Inner>, poll: Duration) {
    let mut ticks = tokio::time::interval(poll.max(Duration::from_millis(1)));
    // A slow pull is followed by a full wait, not by a burst.
    ticks.set_missed_tick_behavior(MissedTickBehavior::Delay);
    loop {
        ticks.tick().await;
        let Some(inner) = inner.upgrade() else {
            return;
        };
        SessionManager { inner }.home_pull_tick().await;
    }
}

fn outcome_of(kind: &PullKind) -> HomePullOutcome {
    let (kind, message) = match kind {
        PullKind::UpToDate => (HomePullKind::UpToDate, None),
        PullKind::Pulled => (HomePullKind::Pulled, None),
        PullKind::NothingToPull { reason } => (HomePullKind::NothingToPull, Some(reason)),
        PullKind::Conflict { message } => (HomePullKind::Conflict, Some(message)),
        PullKind::Failed { message } => (HomePullKind::Failed, Some(message)),
    };
    HomePullOutcome {
        kind,
        message: message.cloned(),
    }
}

fn millis(duration: Duration) -> i64 {
    i64::try_from(duration.as_millis()).unwrap_or(i64::MAX)
}
