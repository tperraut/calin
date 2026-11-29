//! A session's budget (integrations spec, section 1): a notice at 80 %, and
//! at 100 % the next turn of the lead waits for the user.

use calin_proto::{Budget, SessionUsage};

use super::allowance::{Hold, Paused};
use super::*;
use crate::budget::{NOTICE_AT, said, share};

/// The reason of `waiting` while the budget is spent.
pub(super) const WAITING_FOR_BUDGET: &str = "budget";

impl Driver {
    /// The tree's budget, which is the root's, and what the tree used.
    async fn budget_and_use(&self) -> Result<(Option<Budget>, SessionUsage)> {
        let root = self.inner.store.session(&self.root_session_id).await?;
        let used = self.inner.store.tree_usage(&self.session_id).await?;
        Ok((root.session.budget, used))
    }

    /// The budget and the use, when the use has reached the budget.
    pub(super) async fn budget_spent(&self) -> Result<Option<(Budget, SessionUsage)>> {
        let (budget, used) = self.budget_and_use().await?;
        Ok(budget
            .filter(|budget| share(Some(budget), used) >= 1.0)
            .map(|budget| (budget, used)))
    }

    /// The spent budget and the use, unless the user allowed one turn
    /// more, which this takes.
    pub(super) async fn spent_now(&mut self) -> Result<Option<(Budget, SessionUsage)>> {
        if std::mem::take(&mut self.once) {
            return Ok(None);
        }
        self.budget_spent().await
    }

    /// Holds the turn on `text` for the user's word.
    pub(super) async fn hold_for_budget(
        &mut self,
        text: String,
        cause: String,
        (budget, used): (Budget, SessionUsage),
    ) -> Result<()> {
        let paused = Paused {
            text,
            cause: Some(cause),
            hold: Hold::Budget,
        };
        let line = format!(
            "This session reached its budget ({}). Raise it, continue once, or stop.",
            said(&budget, used)
        );
        self.hold(paused, line, WAITING_FOR_BUDGET).await
    }

    /// After a usage report: says once that 80 % of the budget is used.
    /// The root says it, for the whole tree.
    pub(super) async fn notice_budget(&mut self) -> Result<()> {
        if self.budget_noticed || self.setup.dispatch.is_some() {
            return Ok(());
        }
        let (Some(budget), used) = self.budget_and_use().await? else {
            return Ok(());
        };
        if share(Some(&budget), used) < NOTICE_AT {
            return Ok(());
        }
        self.budget_noticed = true;
        self.say(format!(
            "This session has used 80% of its budget ({}).",
            said(&budget, used)
        ))
        .await
    }

    /// Records the root's new budget, then lets a held turn run if it may.
    pub(super) async fn set_budget(&mut self, budget: Option<Budget>) -> Result<()> {
        let body = EventBody::BudgetSet {
            budget: budget.unwrap_or_default(),
        };
        self.append(EventDraft::new(body)).await?;
        self.budget_noticed = false;
        self.budget_changed().await
    }

    /// A turn held for the budget runs once the budget allows it.
    pub(super) async fn budget_changed(&mut self) -> Result<()> {
        let held = self
            .paused
            .as_ref()
            .is_some_and(|paused| paused.hold == Hold::Budget);
        if !held || self.budget_spent().await?.is_some() {
            return Ok(());
        }
        self.run_held().await
    }
}
