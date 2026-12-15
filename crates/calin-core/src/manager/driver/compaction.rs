use calin_proto::{CompactionAction as Action, CompactionContext};

use super::{AgentRef, AgentStatus, Driver, Error, EventBody, Result, SessionStatus, briefing};
use crate::manager::CompactionDecision;

#[derive(Default)]
pub(super) struct Compaction {
    available: bool,
    phase: Phase,
    window: Option<(u64, u64)>,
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
    fn above(&self, percent: u32) -> bool {
        self.window.is_some_and(|(used, max)| {
            u128::from(used) * 100 > u128::from(max) * u128::from(percent)
        })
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

    pub(super) fn compaction_available(&mut self, available: bool) {
        self.compaction.available = available;
        if !available && self.compaction.phase == Phase::Suggested {
            self.clear_suggestion();
            self.compaction.phase = Phase::Ready;
        }
    }

    pub(super) async fn check_context(&mut self, cause: &str, used: u64, max: u64) -> Result<()> {
        self.compaction.window = (max > 0 && used > 0).then_some((used, max));
        if self.compaction.window.is_none() || !self.compaction.available {
            return Ok(());
        }
        let percent = self.inner.settings.compaction_threshold().await;
        if !self.compaction.above(percent) {
            if let Phase::Running { progress, .. } = &mut self.compaction.phase {
                if *progress == Progress::Confirmed {
                    *progress = Progress::BelowThreshold;
                }
                return Ok(());
            }
            if self.compaction.phase == Phase::Requested {
                self.record_compaction(Action::Failed).await?;
            }
            if self.compaction.phase == Phase::Suggested {
                self.clear_suggestion();
            }
            self.compaction.phase = Phase::Ready;
        } else if self.compaction.phase == Phase::Ready
            && self
                .inner
                .drivers()
                .get(&self.root_session_id)
                .is_some_and(|driver| driver.planner_id.is_some())
        {
            let draft = self
                .by_agent(EventBody::Compaction {
                    action: Action::Suggested,
                    context: Some(CompactionContext {
                        threshold_percent: percent,
                        used_tokens: used,
                        max_tokens: max,
                    }),
                })
                .parent(Some(cause.to_owned()));
            self.append(draft).await?;
            self.compaction.phase = Phase::Suggested;
            if let Some(root) = self.inner.drivers().get_mut(&self.root_session_id) {
                root.compaction_suggestions.insert(self.session_id.clone(), format!(
                    "[Calin] Session {} uses {used}/{max} context tokens, above {percent}%. Optional: use decide_compaction to compact at a safe checkpoint, defer or decline.",
                    self.session_id
                ));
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

    pub(super) async fn decide_compaction(&mut self, decision: CompactionDecision) -> Result<()> {
        if self.compaction.phase != Phase::Suggested
            || !self.compaction.available
            || self.handle.is_none()
        {
            return Err(Error::Conflict(
                "No open compaction suggestion for that session.".into(),
            ));
        }
        if !self
            .compaction
            .above(self.inner.settings.compaction_threshold().await)
        {
            self.clear_suggestion();
            self.compaction.phase = Phase::Ready;
            return Err(Error::Conflict(
                "The session no longer exceeds the compaction threshold.".into(),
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
        self.record_compaction(action).await?;
        self.clear_suggestion();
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
        let above = self
            .compaction
            .above(self.inner.settings.compaction_threshold().await);
        if !above
            || !self.can_compact()
            || !self.handle.as_ref().is_some_and(|h| h.compact().is_ok())
        {
            self.compaction.phase = if above { Phase::Closed } else { Phase::Ready };
            self.record_compaction(Action::Failed).await?;
            return Ok(false);
        }
        self.compaction.phase = Phase::Running {
            progress: Progress::Pending,
            was_idle: !self.in_turn,
        };
        if !self.in_turn {
            self.in_turn = true;
            self.set_status(SessionStatus::Running, None).await?;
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
        self.clear_suggestion();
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
                self.limit_hit = None;
                if was_idle && self.pending.is_empty() {
                    self.forget_turn();
                    self.set_agent_status(AgentStatus::Idle).await?;
                    self.set_status(SessionStatus::Review, None).await?;
                    return Ok(true);
                }
            }
            _ => {}
        }
        Ok(false)
    }
}
