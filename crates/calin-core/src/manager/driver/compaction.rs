use calin_proto::{CompactionAction as Action, CompactionContext};

use super::{AgentRef, AgentStatus, Driver, Error, EventBody, Result, SessionStatus, briefing};
use crate::manager::{CompactionDecision, CompactionSuggestion};

#[derive(Default)]
pub(super) struct Compaction {
    available: bool,
    phase: Phase,
}

#[derive(Default, PartialEq)]
enum Phase {
    #[default]
    Ready,
    Suggested,
    Closed,
    Requested,
    Running {
        progress: Progress,
        was_idle: bool,
    },
}

#[derive(PartialEq)]
enum Progress {
    Pending,
    Confirmed,
    BelowThreshold,
}

impl Compaction {
    pub(super) fn pending(&self) -> bool {
        matches!(self.phase, Phase::Requested | Phase::Running { .. })
    }

    pub(super) fn running(&self) -> bool {
        matches!(self.phase, Phase::Running { .. })
    }
}

impl Driver {
    pub(super) fn with_notes(&mut self, text: String) -> String {
        if self.session_id == self.root_session_id
            && let Some(lead) = &self.lead
        {
            let agent = AgentRef {
                session_id: self.session_id.clone(),
                agent_id: lead.id.clone(),
            };
            self.notes
                .extend(self.manager().take_compaction_suggestions(&agent));
        }
        briefing::with_notes(std::mem::take(&mut self.notes), text)
    }

    pub(super) fn clear_suggestion(&self) {
        if let Some(root) = self.inner.drivers().get_mut(&self.root_session_id) {
            root.compaction_suggestions.remove(&self.session_id);
        }
    }

    pub(super) async fn compaction_available(&mut self, available: bool) -> Result<()> {
        self.compaction.available = available;
        if !available {
            self.expire_compaction().await?;
        }
        Ok(())
    }

    pub(super) async fn end_compaction(&mut self) -> Result<()> {
        self.clear_suggestion();
        if matches!(
            std::mem::take(&mut self.compaction).phase,
            Phase::Requested
                | Phase::Running {
                    progress: Progress::Pending,
                    ..
                }
        ) {
            self.record_compaction(Action::Failed).await?;
        }
        Ok(())
    }

    pub(super) async fn expire_compaction(&mut self) -> Result<()> {
        if matches!(self.compaction.phase, Phase::Suggested | Phase::Requested) {
            self.clear_suggestion();
            if self.compaction.phase == Phase::Requested {
                self.record_compaction(Action::Failed).await?;
            }
            self.compaction.phase = Phase::Ready;
        }
        Ok(())
    }

    fn refresh_suggestion(&self, context: CompactionContext) -> bool {
        let mut drivers = self.inner.drivers();
        let Some(suggestion) = drivers
            .get_mut(&self.root_session_id)
            .and_then(|root| root.compaction_suggestions.get_mut(&self.session_id))
        else {
            return false;
        };
        if context.max_tokens != suggestion.context.max_tokens {
            return false;
        }
        suggestion.context = context;
        true
    }

    pub(super) async fn check_context(&mut self, cause: &str, used: u64, max: u64) -> Result<()> {
        if !self.compaction.available || self.model_change_pending() {
            return Ok(());
        }
        if max == 0 || used == 0 {
            if self.compaction.phase == Phase::Requested {
                self.expire_compaction().await?;
            } else if let Some(suggestion) = self
                .inner
                .drivers()
                .get_mut(&self.root_session_id)
                .and_then(|root| root.compaction_suggestions.get_mut(&self.session_id))
            {
                suggestion.context.used_tokens = 0;
            }
            return Ok(());
        }
        let percent = self.inner.settings.compaction_threshold().await;
        let context = CompactionContext {
            threshold_percent: percent,
            used_tokens: used,
            max_tokens: max,
        };
        let mut suggestion = CompactionSuggestion {
            context,
            pending: true,
        };
        if !suggestion.qualifies(percent) {
            if let Phase::Running { progress, .. } = &mut self.compaction.phase {
                if *progress == Progress::Confirmed {
                    *progress = Progress::BelowThreshold;
                }
                return Ok(());
            }
            self.expire_compaction().await?;
            self.compaction.phase = Phase::Ready;
            return Ok(());
        }
        if matches!(self.compaction.phase, Phase::Suggested | Phase::Requested) {
            if self.refresh_suggestion(context) {
                return Ok(());
            }
            self.expire_compaction().await?;
        }
        if self.compaction.phase == Phase::Ready
            && self
                .inner
                .drivers()
                .get(&self.root_session_id)
                .is_some_and(|driver| driver.planner_id.is_some())
        {
            let draft = self
                .by_agent(EventBody::Compaction {
                    action: Action::Suggested,
                    context: Some(context),
                })
                .parent(Some(cause.to_owned()));
            self.append(draft).await?;
            let current = self.inner.settings.compaction_threshold().await;
            if suggestion.qualifies(current)
                && let Some(root) = self.inner.drivers().get_mut(&self.root_session_id)
                && root.planner_id.is_some()
            {
                suggestion.context.threshold_percent = current;
                root.compaction_suggestions
                    .insert(self.session_id.clone(), suggestion);
                self.compaction.phase = Phase::Suggested;
            }
        }
        Ok(())
    }

    async fn record_compaction(&mut self, action: Action) -> Result<()> {
        let event = self
            .by_agent(EventBody::Compaction {
                action,
                context: None,
            })
            .parent(self.cause.clone());
        self.append(event).await?;
        Ok(())
    }

    async fn live_suggestion(&self, planner_id: Option<&str>) -> bool {
        let percent = self.inner.settings.compaction_threshold().await;
        self.compaction.available
            && self.handle.is_some()
            && self
                .inner
                .drivers()
                .get(&self.root_session_id)
                .filter(|root| {
                    root.planner_id.is_some()
                        && planner_id.is_none_or(|id| root.planner_id.as_deref() == Some(id))
                })
                .and_then(|root| root.compaction_suggestions.get(&self.session_id))
                .is_some_and(|suggestion| suggestion.qualifies(percent))
    }

    pub(super) async fn decide_compaction(
        &mut self,
        planner_id: &str,
        decision: CompactionDecision,
    ) -> Result<()> {
        if self.compaction.phase != Phase::Suggested
            || !self.live_suggestion(Some(planner_id)).await
        {
            return Err(Error::Conflict(
                "No open compaction suggestion for that session.".into(),
            ));
        }
        let (action, phase) = match decision {
            CompactionDecision::Defer => (Action::Deferred, Phase::Suggested),
            CompactionDecision::Decline => (Action::Declined, Phase::Closed),
            CompactionDecision::Compact if self.can_compact() => {
                (Action::Requested, Phase::Requested)
            }
            CompactionDecision::Compact => {
                return Err(Error::Conflict(
                    "This session cannot compact safely now. Try again when it is free.".into(),
                ));
            }
        };
        if phase == Phase::Closed {
            self.clear_suggestion();
        } else if let Some(suggestion) = self
            .inner
            .drivers()
            .get_mut(&self.root_session_id)
            .and_then(|root| root.compaction_suggestions.get_mut(&self.session_id))
        {
            suggestion.pending = false;
        }
        self.record_compaction(action).await?;
        self.compaction.phase = phase;
        if !self.in_turn && self.compaction.phase == Phase::Requested {
            self.start_compaction().await?;
        }
        Ok(())
    }

    fn can_compact(&self) -> bool {
        let ready = if self.in_turn {
            self.status == SessionStatus::Running
        } else {
            self.status == SessionStatus::Review && self.setup.dispatch.is_some()
        };
        ready
            && self.compaction.available
            && !self.interrupted
            && self.limit_hit.is_none()
            && !self.waits_on_user()
            && self.sent.is_empty()
            && self.held.is_empty()
            && self.subagents.is_empty()
            && self.attaching.is_none()
    }

    async fn start_compaction(&mut self) -> Result<bool> {
        if !self.live_suggestion(None).await {
            self.expire_compaction().await?;
            return Ok(false);
        }
        self.clear_suggestion();
        if !self.can_compact()
            || (!self.in_turn && !self.take_slot())
            || !self.handle.as_ref().is_some_and(|h| h.compact().is_ok())
        {
            self.compaction.phase = Phase::Closed;
            self.record_compaction(Action::Failed).await?;
            return Ok(false);
        }
        self.compaction.phase = Phase::Running {
            progress: Progress::Pending,
            was_idle: !self.in_turn,
        };
        if !self.in_turn {
            self.in_turn = true;
            self.set_agent_status(AgentStatus::Running).await?;
        }
        Ok(true)
    }

    pub(super) async fn compaction_observed(&mut self) -> Result<()> {
        if let Phase::Running { progress, .. } = &mut self.compaction.phase {
            if *progress == Progress::Pending {
                *progress = Progress::Confirmed;
                self.record_compaction(Action::Completed).await?;
            }
            return Ok(());
        }
        self.expire_compaction().await?;
        self.compaction.phase = Phase::Closed;
        self.record_compaction(Action::Observed).await
    }

    pub(super) async fn compaction_boundary(&mut self) -> Result<bool> {
        match self.compaction.phase {
            Phase::Requested => return self.start_compaction().await,
            Phase::Running {
                ref progress,
                was_idle,
            } => {
                let failed = *progress == Progress::Pending;
                self.compaction.phase = if *progress == Progress::BelowThreshold {
                    Phase::Ready
                } else {
                    Phase::Closed
                };
                if failed {
                    self.record_compaction(Action::Failed).await?;
                }
                if self.interrupted {
                    self.limit_hit = None;
                } else if self.limit_hit.is_some() {
                    if let Some(next) = self.pending.pop_front() {
                        self.turn_text = Some(next.text);
                        self.cause = Some(next.event_id);
                        return Ok(false);
                    } else if let Some(hit) = self.limit_hit.take() {
                        self.record_limit(&hit).await?;
                    }
                }
                if was_idle && self.pending.is_empty() {
                    self.forget_turn();
                    self.set_agent_status(AgentStatus::Idle).await?;
                    return Ok(true);
                }
            }
            _ => {}
        }
        Ok(false)
    }
}
