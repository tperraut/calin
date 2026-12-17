use std::sync::PoisonError;

use calin_agents::Retry;
use calin_proto::{ItemDelta, RunnerInfo};

use super::*;
use crate::manager::check_model;

const COOLDOWN_MS: i64 = 10 * 60 * 1000;
const CONTINUE: &str = "Continue the interrupted turn on this thread. Check the current state \
    before acting and do not repeat completed work.";

fn runner_label(id: &str) -> String {
    let mut label = id.to_owned();
    if let Some(first) = label.get_mut(..1) {
        first.make_ascii_uppercase();
    }
    label
}

fn none_free(id: &str) -> String {
    format!("No other {} model is available.", runner_label(id))
}

#[derive(Default)]
pub(super) struct Overload {
    previous: Option<String>,
    made_progress: bool,
    tried: HashSet<String>,
    pub pending: Option<Recovery>,
}

pub(super) enum Recovery {
    Interrupted,
    Failed,
}

pub(super) enum ResumeModel {
    Selected,
    Alternative(String),
}

impl Overload {
    pub(super) fn record_progress(&mut self) {
        self.previous = None;
        self.made_progress = true;
    }
}

pub(super) fn progress(body: &EventBody) -> bool {
    match body {
        EventBody::ItemDelta {
            delta:
                ItemDelta::Text { text } | ItemDelta::Reasoning { text } | ItemDelta::Output { text },
            ..
        } => !text.trim().is_empty(),
        EventBody::ItemStarted { item } | EventBody::ItemCompleted { item } => {
            match &item.content {
                ItemContent::Tool { .. } => true,
                ItemContent::Text { text } | ItemContent::Reasoning { text } => {
                    !text.trim().is_empty()
                }
            }
        }
        EventBody::PlanUpdated { entries } => !entries.is_empty(),
        _ => false,
    }
}

impl Inner {
    fn excluded(&self, runner: &str) -> HashSet<String> {
        let now = self.config.clock.now_ms();
        let mut until = self
            .model_overloads
            .lock()
            .unwrap_or_else(PoisonError::into_inner);
        until.retain(|_, expiry| *expiry > now);
        until
            .keys()
            .filter(|(id, _)| id == runner)
            .map(|(_, model)| model.clone())
            .collect()
    }

    async fn runner_info(&self, runner: &str) -> Option<RunnerInfo> {
        self.registry
            .catalog()
            .await
            .into_iter()
            .find(|r| r.id == runner)
    }

    async fn alternative(&self, info: &RunnerInfo, tried: &HashSet<String>) -> Option<String> {
        if info.signed_in == Some(false) {
            return None;
        }
        let order = self.settings.get().await.fallback.order;
        let models = &info.models;
        let default = models.iter().find(|m| m.default);
        let excluded = self.excluded(&info.id);
        let preferred = order
            .iter()
            .filter(|pair| pair.runner == info.id)
            .filter_map(|pair| match &pair.model {
                Some(id) => models.iter().find(|m| &m.id == id),
                None => default,
            });
        preferred
            .chain(default)
            .chain(models)
            .find(|m| {
                !excluded.contains(&m.id) && !tried.contains(&m.id) && check_model(&m.id).is_ok()
            })
            .map(|m| m.id.clone())
    }
}

impl Driver {
    pub(super) async fn dispatch_model(
        &mut self,
        runner: &dyn Runner,
        model: Option<String>,
    ) -> Result<Option<String>> {
        let excluded = self.inner.excluded(runner.id());
        let named = model.clone().or_else(|| runner.model());
        if excluded.is_empty() || named.as_ref().is_some_and(|id| !excluded.contains(id)) {
            return Ok(model);
        }
        let unavailable = || Error::Conflict(none_free(runner.id()));
        let info = self
            .inner
            .runner_info(runner.id())
            .await
            .ok_or_else(unavailable)?;
        let requested =
            named.or_else(|| info.models.iter().find(|m| m.default).map(|m| m.id.clone()));
        if requested.as_ref().is_some_and(|id| !excluded.contains(id)) {
            return Ok(model);
        }
        let next = self
            .inner
            .alternative(&info, &excluded)
            .await
            .ok_or_else(unavailable)?;
        let from = requested.as_deref().unwrap_or("default");
        let label = runner_label(runner.id());
        self.say(format!(
            "Skipping {label} model `{from}` after overload. Dispatching on `{next}`."
        ))
        .await?;
        Ok(Some(next))
    }

    pub(super) async fn retry(&mut self, retry: Retry) -> Result<()> {
        if !self.in_turn || self.interrupted || self.compaction.running() {
            return Ok(());
        }
        if matches!(retry, Retry::Other | Retry::Finished) {
            self.overload.previous = None;
            if retry == Retry::Other {
                self.say(format!(
                    "{} is retrying the request.",
                    runner_label(&self.runner_id)
                ))
                .await?;
            } else {
                self.overload.pending = None;
            }
            return Ok(());
        }
        self.overloaded(retry == Retry::Overloaded).await
    }

    async fn overloaded(&mut self, retrying: bool) -> Result<()> {
        let label = runner_label(&self.runner_id);
        let actual = self.lead.as_ref().and_then(|lead| lead.model.clone());
        let Some(model) = actual.or_else(|| self.running_model.clone()) else {
            return self
                .say(format!(
                    "{label} reported overload without identifying the model."
                ))
                .await;
        };
        if retrying {
            self.say(format!(
                "{label} model `{model}` is overloaded. {label} is retrying."
            ))
            .await?;
            if self.overload.previous.replace(model.clone()).as_ref() != Some(&model) {
                return Ok(());
            }
        }
        if self.overload.tried.insert(model.clone()) {
            self.exclude_model(&model, &label).await?;
        } else if retrying || self.overload.pending.is_some() {
            return Ok(());
        }
        self.prepare_recovery(retrying).await
    }

    async fn exclude_model(&mut self, model: &str, label: &str) -> Result<()> {
        self.overload.tried.extend(self.running_model.clone());
        let until = self.inner.config.clock.now_ms().saturating_add(COOLDOWN_MS);
        let names = std::iter::once(model.to_owned()).chain(self.running_model.clone());
        self.inner
            .model_overloads
            .lock()
            .unwrap_or_else(PoisonError::into_inner)
            .extend(names.map(|id| ((self.runner_id.clone(), id), until)));
        self.say(format!(
            "Skipping `{model}` for new {label} dispatches for 10 minutes after overload."
        ))
        .await
    }

    async fn prepare_recovery(&mut self, retrying: bool) -> Result<()> {
        if !self.can_recover() || (retrying && self.model_change_pending()) {
            return Ok(());
        }
        if self
            .lead
            .as_ref()
            .and_then(|lead| lead.native_session_id.as_ref())
            .is_none()
        {
            return self
                .say(format!(
                    "{} has no conversation to resume safely.",
                    runner_label(&self.runner_id)
                ))
                .await;
        }
        if retrying {
            if self.replacement().await?.is_none() {
                return Ok(());
            }
            self.overload.pending = Some(Recovery::Interrupted);
            self.request_interrupt().await?;
        } else {
            self.overload.pending = Some(Recovery::Failed);
        }
        Ok(())
    }

    fn can_recover(&self) -> bool {
        !self.interrupted
            && !self.waits_on_user()
            && self.report.is_none()
            && self.limit_hit.is_none()
    }

    async fn replacement(&mut self) -> Result<Option<String>> {
        if let Some(info) = self.inner.runner_info(&self.runner_id).await
            && let Some(next) = self.inner.alternative(&info, &self.overload.tried).await
        {
            return Ok(Some(next));
        }
        self.say(none_free(&self.runner_id)).await?;
        Ok(None)
    }

    pub(super) async fn overload_boundary(&mut self) -> Result<Option<ResumeModel>> {
        self.overload.previous = None;
        if let Some(recovery) = self.overload.pending.take()
            && self.can_recover()
        {
            if self.model_change_pending() {
                return Ok(Some(ResumeModel::Selected));
            }
            if let Some(next) = self.replacement().await? {
                return Ok(Some(ResumeModel::Alternative(next)));
            }
            if matches!(recovery, Recovery::Interrupted) {
                return Ok(Some(ResumeModel::Selected));
            }
        }
        self.overload = Overload::default();
        Ok(None)
    }

    pub(super) async fn continue_on(&mut self, model: ResumeModel) -> Result<()> {
        self.in_turn = false;
        self.clear_turn_activity();
        self.end_lead_turn().await?;
        if self.handle.is_none() {
            self.drop_agent().await?;
        }
        if let ResumeModel::Alternative(next) = model {
            self.set_model(Some(next)).await?;
        }
        let model = self.setup.model.as_deref().unwrap_or("default");
        self.say(format!(
            "Continuing on {} model `{model}` after overload.",
            runner_label(&self.runner_id)
        ))
        .await?;
        let text = self
            .turn_text
            .take()
            .filter(|_| !self.overload.made_progress)
            .unwrap_or_else(|| CONTINUE.into());
        self.begin_turn(text, self.cause.clone().unwrap_or_default())
            .await
    }
}
