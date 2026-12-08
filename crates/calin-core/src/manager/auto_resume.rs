//! Automatic resume: a session that waits on a usage limit continues by
//! itself once the limit has reset (integrations spec, section 1). One
//! tokio task per such session sleeps until the due time, then asks the
//! manager to resume it the way the user's own resume does.

use std::collections::HashMap;
use std::sync::{Arc, Mutex, MutexGuard, PoisonError};
use std::time::Duration;

use calin_proto::{Attention, EventBody, Session, SessionStatus};
use tokio::task::JoinHandle;

use super::SessionManager;
use crate::error::{Error, Result};

/// When automatic resume acts. Every value has a working default; tests
/// shorten them.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct AutoResumeTiming {
    /// Added to the reset time, so that the window has surely reset.
    pub margin: Duration,
    /// The wait when no reset time is known.
    pub unknown_delay: Duration,
    /// How many unknown-reset waits in a row before the session is left
    /// to the user.
    pub unknown_tries: u32,
    /// The shortest wait, so that a limit hit again at once never loops.
    pub min_delay: Duration,
}

impl Default for AutoResumeTiming {
    fn default() -> Self {
        Self {
            margin: Duration::from_secs(45),
            unknown_delay: Duration::from_secs(30 * 60),
            unknown_tries: 4,
            min_delay: Duration::from_secs(60),
        }
    }
}

/// When a session is to be resumed, and how many waits in a row had no reset time.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(crate) struct Due {
    pub at_ms: i64,
    unknown: u32,
    /// The reset time was not known: the wait is the fixed one.
    pub guessed: bool,
}

struct Armed {
    due: Due,
    /// Finished once it fired; kept so that a limit hit again counts the
    /// unknown waits in a row.
    task: JoinHandle<()>,
}

/// The armed sessions, by id.
#[derive(Default)]
pub(crate) struct Timers(Mutex<HashMap<String, Armed>>);

impl Timers {
    fn lock(&self) -> MutexGuard<'_, HashMap<String, Armed>> {
        // Each critical section is one lookup and one insert.
        self.0.lock().unwrap_or_else(PoisonError::into_inner)
    }

    /// When `session_id` is due, if it is armed.
    #[cfg(test)]
    pub(crate) fn due(&self, session_id: &str) -> Option<i64> {
        self.lock().get(session_id).map(|armed| armed.due.at_ms)
    }

    fn drop_timer(&self, session_id: &str) {
        if let Some(armed) = self.lock().remove(session_id) {
            armed.task.abort();
        }
    }
}

/// True for a session that waits on a usage limit and may be resumed.
pub(crate) fn waits_on_limit(session: &Session) -> bool {
    session.status == SessionStatus::Waiting
        && session.attention == Some(Attention::Limit)
        && !session.archived
}

pub(crate) fn is_on(session: &Session) -> bool {
    session.auto_resume.unwrap_or(true)
}

impl SessionManager {
    /// When a session that just began waiting on a limit is to be resumed,
    /// or `None` when the user turned it off or the unknown-reset waits
    /// are used up. `reset_at` is when the refused window resets, if known.
    pub(crate) async fn auto_resume_due(
        &self,
        session_id: &str,
        reset_at: Option<i64>,
    ) -> Result<Option<Due>> {
        let session = self.inner.store.session(session_id).await?.session;
        let due = is_on(&session)
            .then(|| self.due_for(session_id, reset_at))
            .flatten();
        if due.is_none() {
            // Left to the user: nothing stays armed, and the count starts over.
            self.disarm_auto_resume(session_id);
        }
        Ok(due)
    }

    fn due_for(&self, session_id: &str, reset_at: Option<i64>) -> Option<Due> {
        let timing = self.inner.config.auto_resume;
        let now = self.inner.config.clock.now_ms();
        let millis = |wait: Duration| wait.as_millis() as i64;
        let Some(reset) = reset_at else {
            // Waits in a row: the previous one fell due not long ago.
            let before = self
                .inner
                .auto_resumes
                .lock()
                .get(session_id)
                .map(|a| a.due);
            let in_a_row = before.is_some_and(|due| now - due.at_ms < 5 * millis(timing.min_delay));
            let unknown = before.filter(|_| in_a_row).map_or(1, |due| due.unknown + 1);
            let at_ms = now + millis(timing.unknown_delay.max(timing.min_delay));
            return (unknown <= timing.unknown_tries).then_some(Due {
                at_ms,
                unknown,
                guessed: true,
            });
        };
        let at_ms = (reset + millis(timing.margin)).max(now + millis(timing.min_delay));
        Some(Due {
            at_ms,
            unknown: 0,
            guessed: false,
        })
    }

    /// Arms the one timer of `session_id`, replacing an earlier one.
    pub(crate) fn arm_auto_resume(&self, session_id: &str, due: Due) {
        let now = self.inner.config.clock.now_ms();
        let wait = Duration::from_millis((due.at_ms - now).max(0) as u64);
        // Weak: a timer never keeps a stopped manager alive.
        let inner = Arc::downgrade(&self.inner);
        let id = session_id.to_owned();
        let task = tokio::spawn(async move {
            tokio::time::sleep(wait).await;
            if let Some(inner) = inner.upgrade() {
                SessionManager { inner }.fire_auto_resume(&id).await;
            }
        });
        let replaced = self
            .inner
            .auto_resumes
            .lock()
            .insert(session_id.to_owned(), Armed { due, task });
        if let Some(replaced) = replaced {
            replaced.task.abort();
        }
    }

    /// Forgets the session's timer: the user acted, or turned it off.
    pub(crate) fn disarm_auto_resume(&self, session_id: &str) {
        self.inner.auto_resumes.drop_timer(session_id);
    }

    /// The timer fired: resumes the session when it still waits on the
    /// limit with the setting on, and does nothing otherwise.
    async fn fire_auto_resume(&self, session_id: &str) {
        let session = match self.get(session_id).await {
            Ok(detail) => detail.session,
            Err(err) => {
                tracing::warn!(session = %session_id, %err, "automatic resume could not read the session");
                return;
            }
        };
        if !waits_on_limit(&session) || !is_on(&session) {
            // The user (or a fallback) moved it first: nothing is left to do.
            self.inner.auto_resumes.lock().remove(session_id);
            return;
        }
        match self.resume_with(session_id, true).await {
            Ok(()) => {}
            // Moved between the check and the command: the same as above.
            Err(Error::Conflict(_)) => {
                self.inner.auto_resumes.lock().remove(session_id);
            }
            Err(err) => {
                tracing::warn!(session = %session_id, %err, "automatic resume failed");
            }
        }
    }

    /// `PUT /sessions/{id}/auto-resume`: turns automatic resume on or off
    /// for this session; a `auto_resume_changed` event unless unchanged.
    pub async fn set_auto_resume(&self, session_id: &str, enabled: bool) -> Result<()> {
        // An unknown id is a 404, not a driver that cannot load it.
        self.get(session_id).await?;
        self.command(session_id, |reply| super::Command::SetAutoResume {
            enabled,
            reply,
        })
        .await
    }

    /// After a restart: the sessions that wait on a limit with the setting
    /// on get their timer again (integrations spec, section 1).
    pub(super) async fn rearm_after_restart(&self, session: &Session) -> Result<()> {
        if !waits_on_limit(session) || !is_on(session) {
            return Ok(());
        }
        let reset = self.reset_of(session).await?;
        if let Some(due) = self.due_for(&session.id, reset) {
            self.arm_auto_resume(&session.id, due);
        }
        Ok(())
    }

    /// When the limit the session waits on resets: the board's, else the
    /// session's own log's (which may be past: then it resumes at once).
    pub(crate) async fn reset_of(&self, session: &Session) -> Result<Option<i64>> {
        match self.known_reset(&session.runner) {
            Some(reset) => Ok(Some(reset)),
            None => self.logged_reset(&session.id).await,
        }
    }

    /// When the runner's refused windows reset, from the board.
    pub(crate) fn known_reset(&self, runner: &str) -> Option<i64> {
        let now = self.inner.config.clock.now_ms();
        self.inner.limits.refusing(runner, now)?.resets_at
    }

    /// The newest reset time of a refused window in the session's log.
    async fn logged_reset(&self, session_id: &str) -> Result<Option<i64>> {
        let backlog = self.inner.store.subscribe(session_id, 0).await?.backlog;
        let newest = backlog
            .into_iter()
            .rev()
            .find_map(|event| match event.body {
                EventBody::Limits { windows } => Some(windows),
                _ => None,
            });
        Ok(newest.and_then(|windows| {
            windows
                .iter()
                .filter(|window| window.refused)
                .filter_map(|window| window.resets_at)
                .max()
        }))
    }

    /// "at 18:02", "on 2026-12-09 at 09:30" in the server's time zone, or
    /// "in about 30 minutes" when the reset time was only guessed.
    pub(crate) fn when_words(&self, due: Due) -> String {
        let config = &self.inner.config;
        let now = config.clock.now_ms();
        if due.guessed {
            let minutes = ((due.at_ms - now) / 60_000).max(1);
            return format!("in about {minutes} minutes");
        }
        let at =
            jiff::Timestamp::from_millisecond(due.at_ms).unwrap_or(jiff::Timestamp::UNIX_EPOCH);
        let at = config.time_zone.to_datetime(at);
        let today = crate::clock::local_date(&config.time_zone, now);
        let time = at.strftime("%H:%M");
        if at.date() == today {
            format!("at {time}")
        } else {
            format!("on {} at {time}", at.strftime("%Y-%m-%d"))
        }
    }
}
