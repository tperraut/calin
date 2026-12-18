//! When the lead's plan allowance runs out mid-turn: the session goes on
//! with the next runner and model of the fallback order, or waits for the
//! user (integrations spec, section 1).

use calin_agents::LimitReached;
use calin_proto::{RunnerInfo, RunnerModel};

use super::*;

use crate::manager::auto_resume;
use crate::store::attention::WAITING_FOR_RESET;
/// What a lead is told when it resumes a turn after a restart lost it.
const GO_ON: &str = "Continue where you stopped.";

/// A turn that did not run because the lead's plan ran out and no fallback
/// could take over, held for the user's word.
pub(super) struct Paused {
    /// What the lead is handed when it runs.
    pub text: String,
    pub cause: Option<String>,
}

impl Driver {
    pub(super) async fn record_limit(&mut self, hit: &LimitReached) -> Result<()> {
        let now = self.inner.config.clock.now_ms();
        let windows = self.inner.limits.refuse(
            self.lead_runner_name(),
            hit.window.as_deref(),
            hit.resets_at,
            now,
        );
        let logged = self.by_agent(EventBody::Limits { windows });
        self.append(logged.parent(self.cause.clone())).await?;
        Ok(())
    }

    pub(super) async fn ran_out(&mut self, hit: LimitReached) -> Result<()> {
        self.record_limit(&hit).await?;
        let spent = self.lead_runner_name().to_owned();
        let text = self.turn_text.take().unwrap_or_else(|| GO_ON.to_owned());
        let cause = self.cause.clone();
        let reached = format!(
            "`{spent}` reached its {}",
            window_words(hit.window.as_deref())
        );
        let Some(pair) = self.fallback_pair(&spent).await else {
            return self.pause_for_reset(&reached, text, cause).await;
        };
        let model = pair
            .model
            .as_deref()
            .map(|m| format!(" · `{m}`"))
            .unwrap_or_default();
        let wanted = handover::Move {
            runner: Some(&pair.runner),
            model: pair.model.as_deref(),
            why: "",
            said: Some(format!("{reached}; continued on `{}`{model}.", pair.runner)),
        };
        // The lead it leaves is idle, and the changes of its turn on record.
        self.in_turn = false;
        self.end_lead_turn().await?;
        let handed = match self.hand_over(wanted, text.clone()).await {
            Ok(handed) => handed,
            Err(Error::Conflict(_)) => return self.pause_for_reset(&reached, text, cause).await,
            Err(err) => return Err(err),
        };
        self.begin_turn(handed, cause.unwrap_or_default()).await?;
        // A second run-out hands over the turn, not the handoff around it.
        self.turn_text = Some(text);
        Ok(())
    }

    /// Nothing to go on with: the lead rests and the session waits.
    async fn pause_for_reset(
        &mut self,
        reached: &str,
        text: String,
        cause: Option<String>,
    ) -> Result<()> {
        self.in_turn = false;
        self.end_lead_turn().await?;
        let paused = Paused { text, cause };
        let manager = self.manager();
        let reset = manager.known_reset(self.lead_runner_name());
        let due = manager.auto_resume_due(&self.session_id, reset).await?;
        let line = match due {
            Some(due) => format!(
                "{reached}. No fallback is free: Calin will continue this task {}.",
                manager.when_words(due)
            ),
            None => format!(
                "{reached}. No fallback is free, so the session waits: resume it once the limit \
                 has reset."
            ),
        };
        // Armed before the status says it waits, so that whoever sees it
        // waiting finds it armed; the timer re-checks before it acts.
        if let Some(due) = due {
            manager.arm_auto_resume(&self.session_id, due);
        }
        self.hold(paused, line, WAITING_FOR_RESET).await?;
        match due {
            // After the status: the app reads it as that status's.
            Some(due) if self.status == SessionStatus::Waiting => self
                .append(EventDraft::new(EventBody::AutoResumeArmed {
                    at: due.at_ms,
                }))
                .await
                .map(|_| ()),
            _ => Ok(()),
        }
    }

    /// `PUT /sessions/{id}/auto-resume`: records the change; a session that
    /// waits on a limit is armed or disarmed to match.
    pub(super) async fn set_auto_resume(&mut self, enabled: bool) -> Result<()> {
        let manager = self.manager();
        let session = self.inner.store.session(&self.session_id).await?.session;
        if auto_resume::is_on(&session) == enabled {
            return Ok(());
        }
        self.append(EventDraft::new(EventBody::AutoResumeChanged { enabled }))
            .await?;
        if !enabled {
            manager.disarm_auto_resume(&self.session_id);
            return Ok(());
        }
        let session = self.inner.store.session(&self.session_id).await?.session;
        if !auto_resume::waits_on_limit(&session) {
            return Ok(());
        }
        let reset = manager.reset_of(&session).await?;
        if let Some(due) = manager.auto_resume_due(&self.session_id, reset).await? {
            self.say(format!(
                "Calin will continue this task {}.",
                manager.when_words(due)
            ))
            .await?;
            manager.arm_auto_resume(&self.session_id, due);
            let armed = EventBody::AutoResumeArmed { at: due.at_ms };
            self.append(EventDraft::new(armed)).await?;
        }
        Ok(())
    }

    /// The session waits with `paused` for the user, saying why. A turn
    /// held while another one is waits behind it.
    pub(super) async fn hold(&mut self, paused: Paused, line: String, reason: &str) -> Result<()> {
        if self.paused.is_some() {
            self.pending.push_back(Queued {
                text: paused.text,
                event_id: paused.cause.unwrap_or_default(),
            });
            return Ok(());
        }
        self.paused = Some(paused);
        self.say(line).await?;
        self.set_status(SessionStatus::Waiting, Some(reason.to_owned()))
            .await
    }

    /// The first pair of the fallback order that may take over from
    /// `spent`, or `None` when fallback is off or no pair may.
    async fn fallback_pair(&self, spent: &str) -> Option<RunnerModel> {
        let fallback = self.inner.settings.get().await.fallback;
        if !fallback.enabled || fallback.order.is_empty() {
            return None;
        }
        let catalog = self.inner.registry.catalog().await;
        let now = self.inner.config.clock.now_ms();
        first_usable(
            fallback.order,
            spent,
            &catalog,
            |runner| self.inner.registry.resolve(Some(runner)).is_some(),
            |runner| self.inner.limits.refusing(runner, now).is_some(),
        )
    }

    async fn continue_after_limit(&mut self) -> Result<()> {
        self.message(GO_ON.to_owned(), Vec::new(), None)
            .await
            .map(|_| ())
    }

    /// The user's word to go on: the turn that was held runs now. After a
    /// restart nothing is held, and the lead is asked to go on.
    pub(super) async fn resume(&mut self, automatic: bool) -> Result<()> {
        if self.status != SessionStatus::Waiting || self.waits_on_user() || self.in_turn {
            return Err(Error::Conflict(
                "the session does not wait on a usage limit".to_owned(),
            ));
        }
        if automatic {
            self.say("Usage is back: continued automatically.".to_owned())
                .await?;
        }
        if self.paused.is_none() {
            // A restart lost what was held: the lead is asked to go on.
            return self.continue_after_limit().await;
        }
        self.inner.limits.lift(self.lead_runner_name());
        self.run_held().await
    }

    pub(super) async fn resume_on(&mut self, runner: String, model: Option<String>) -> Result<()> {
        let held = self.status == SessionStatus::Waiting && !self.waits_on_user() && !self.in_turn;
        let stopped = matches!(
            self.status,
            SessionStatus::Failed | SessionStatus::Cancelled
        );
        if !held && !stopped {
            return Err(Error::Conflict(
                "the session neither waits on a usage limit nor is over".to_owned(),
            ));
        }
        let failed = self.status == SessionStatus::Failed;
        let has_conversation = self
            .lead
            .as_ref()
            .is_some_and(|lead| lead.native_session_id.is_some());
        if failed && has_conversation && runner == self.lead_runner_name() && model.is_none() {
            return self.continue_after_limit().await;
        }
        let wanted = handover::Move {
            runner: Some(&runner),
            model: model.as_deref(),
            why: "resumed by the user",
            said: None,
        };
        if stopped {
            self.restore_missing().await?;
        }
        if failed && !has_conversation {
            return self.retry_first_start(wanted).await;
        }
        let (text, cause) = match self.paused.take() {
            Some(paused) => (paused.text, paused.cause),
            None => (GO_ON.to_owned(), None),
        };
        let cause = self.resume_cause(cause).await?;
        let handed = self.hand_over(wanted, text).await?;
        self.begin_turn(handed, cause).await
    }

    async fn retry_first_start(&mut self, wanted: handover::Move<'_>) -> Result<()> {
        let events = self
            .inner
            .store
            .subscribe(&self.session_id, 0)
            .await?
            .backlog;
        let cause = events.into_iter().find_map(|event| match event.body {
            EventBody::UserMessage { .. } => Some(event.id),
            EventBody::MessageReceived { message } if message.kind == MessageKind::Dispatch => {
                Some(event.id)
            }
            _ => None,
        });
        let prompt = self.initial_prompt().await;
        let handed = self.hand_over(wanted, prompt).await?;
        let cause = self.resume_cause(cause).await?;
        self.launch(handed, cause, None).await
    }

    /// Runs the held turn now.
    pub(super) async fn run_held(&mut self) -> Result<()> {
        let Some(paused) = self.paused.take() else {
            return Ok(());
        };
        let cause = self.resume_cause(paused.cause).await?;
        self.begin_turn(paused.text, cause).await
    }

    async fn resume_cause(&mut self, cause: Option<String>) -> Result<String> {
        if let Some(cause) = cause {
            return Ok(cause);
        }
        let draft = EventDraft::new(EventBody::UserMessage {
            text: GO_ON.to_owned(),
            attachments: Vec::new(),
        });
        Ok(self.append(draft).await?.id.clone())
    }
}

/// "5-hour limit", "weekly limit", or the CLI's own name for the window.
fn window_words(window: Option<&str>) -> String {
    match window {
        Some("five_hour") => "5-hour limit".to_owned(),
        Some(name) if name.starts_with("seven_day") => "weekly limit".to_owned(),
        Some(name) => format!("{} limit", name.replace('_', " ")),
        None => "usage limit".to_owned(),
    }
}

/// The first pair, in the user's order, that is not on the spent runner,
/// whose runner is installed, not known to be signed out, and not refusing.
fn first_usable(
    order: Vec<RunnerModel>,
    spent: &str,
    catalog: &[RunnerInfo],
    installed: impl Fn(&str) -> bool,
    refusing: impl Fn(&str) -> bool,
) -> Option<RunnerModel> {
    let signed_out = |runner: &str| {
        catalog
            .iter()
            .any(|info| info.id == runner && info.signed_in == Some(false))
    };
    order.into_iter().find(|pair| {
        let runner = pair.runner.as_str();
        runner != spent && installed(runner) && !signed_out(runner) && !refusing(runner)
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    fn pair(runner: &str, model: Option<&str>) -> RunnerModel {
        RunnerModel {
            runner: runner.into(),
            model: model.map(str::to_owned),
        }
    }

    fn info(id: &str, signed_in: Option<bool>) -> RunnerInfo {
        RunnerInfo {
            id: id.into(),
            default: false,
            signed_in,
            models: Vec::new(),
            checked_at: None,
            problem: None,
        }
    }

    #[test]
    fn the_first_pair_that_can_take_over_does() {
        let order = vec![
            pair("claude", Some("sonnet")),
            pair("gemini", None),
            pair("codex", Some("gpt-6")),
            pair("opencode", None),
            pair("codex", Some("gpt-6-mini")),
        ];
        let catalog = [info("codex", Some(true)), info("opencode", Some(false))];
        let installed = |runner: &str| runner != "gemini";
        let first = |refusing: &dyn Fn(&str) -> bool| {
            first_usable(order.clone(), "claude", &catalog, installed, refusing)
        };
        // The spent runner, whatever the model; one not installed.
        assert_eq!(first(&|_| false), Some(pair("codex", Some("gpt-6"))));
        // A refusing runner is skipped with all its models; a signed-out one too.
        assert_eq!(first(&|runner| runner == "codex"), None);
        // A runner the catalog does not list (dry run) is not known to be signed out.
        let none: [RunnerInfo; 0] = [];
        let order = vec![pair("codex", None)];
        assert_eq!(
            first_usable(order.clone(), "mock", &none, |_| true, |_| false),
            Some(pair("codex", None))
        );
        assert_eq!(
            first_usable(Vec::new(), "mock", &none, |_| true, |_| false),
            None
        );
    }

    #[test]
    fn windows_are_named_as_a_person_would() {
        assert_eq!(window_words(Some("five_hour")), "5-hour limit");
        assert_eq!(window_words(Some("seven_day")), "weekly limit");
        assert_eq!(window_words(Some("seven_day_opus")), "weekly limit");
        assert_eq!(window_words(Some("60_minutes")), "60 minutes limit");
        assert_eq!(window_words(None), "usage limit");
    }
}
