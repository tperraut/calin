//! Moving a session's lead onto another runner or model between turns: a
//! workflow step that names one (workflows spec, section 3).

use super::*;

/// Why the lead moves, said in the transcript after "Handed over to …:".
pub(super) struct Move<'a> {
    pub runner: Option<&'a str>,
    pub model: Option<&'a str>,
    pub why: &'a str,
    /// The transcript's line in place of "Handed over to …", when the move
    /// says it in its own words.
    pub said: Option<String>,
}

impl Move<'_> {
    fn line(&self, runner: &str) -> String {
        self.said
            .clone()
            .unwrap_or_else(|| handed_over(runner, self.model, self.why))
    }
}

impl Driver {
    /// The runner name the lead runs under: the one a move named, else the
    /// session's runner.
    pub(super) fn lead_runner_name(&self) -> &str {
        self.lead_runner.as_deref().unwrap_or(&self.runner_id)
    }

    /// Puts the lead on the runner and model `wanted` names before the turn
    /// that starts with `text`, and returns what that turn starts with.
    /// The same runner with another model keeps the conversation; another
    /// runner starts a new lead in the same worktrees, handed a summary.
    pub(super) async fn hand_over(&mut self, wanted: Move<'_>, text: String) -> Result<String> {
        if let Some(model) = wanted.model
            && let Err(Error::Invalid(reason)) = crate::manager::check_model(model)
        {
            return Err(Error::Conflict(reason));
        }
        let named = wanted.runner.unwrap_or(self.lead_runner_name()).to_owned();
        if named != self.lead_runner_name() {
            let Some(runner) = self.inner.registry.resolve(Some(&named)) else {
                return Err(Error::Conflict(format!("runner {named} is not available")));
            };
            return self.change_runner(runner, named, wanted, text).await;
        }
        if let Some(model) = wanted
            .model
            .filter(|m| Some(*m) != self.setup.model.as_deref())
        {
            self.set_model(Some(model.to_owned())).await?;
            self.say(wanted.line(&named)).await?;
        }
        Ok(text)
    }

    async fn change_runner(
        &mut self,
        runner: Arc<dyn Runner>,
        named: String,
        wanted: Move<'_>,
        text: String,
    ) -> Result<String> {
        let before = format!(
            "{}{}",
            self.lead_runner_name(),
            self.setup
                .model
                .as_deref()
                .map(|m| format!(" · {m}"))
                .unwrap_or_default()
        );
        let first = self.lead.is_none();
        self.new_lead(None).await?;
        self.runner_id = runner.id().to_owned();
        self.runner = Some(runner);
        self.lead_runner = Some(named.clone());
        self.set_model(wanted.model.map(str::to_owned)).await?;
        if first {
            return Ok(text);
        }
        self.say(wanted.line(&named)).await?;
        Ok(handoff(
            &self.task(),
            &before,
            self.last_text.as_deref(),
            &text,
        ))
    }

    pub(super) async fn new_lead(&mut self, checkpoint_seq: Option<u64>) -> Result<bool> {
        self.stop_agent().await?;
        self.drop_agent().await?;
        if let Some(seq) = checkpoint_seq
            && !self.current_checkpoint(seq).await
        {
            return Ok(false);
        }
        self.set_agent_status(AgentStatus::Done).await?;
        self.previous_lead = self.lead.take().filter(|_| checkpoint_seq.is_some());
        self.reserved_lead = None;
        Ok(true)
    }

    /// A line of the orchestrator's own in the transcript.
    pub(super) async fn say(&mut self, text: String) -> Result<()> {
        let item = Item {
            id: format!("calin-{}", Ulid::generate()),
            status: ItemStatus::Completed,
            content: ItemContent::Text { text },
        };
        self.append(EventDraft::new(EventBody::ItemCompleted { item }))
            .await
            .map(|_| ())
    }
}

/// "Handed over to `codex` · `gpt-6-luna`: why."
pub(super) fn handed_over(runner: &str, model: Option<&str>, why: &str) -> String {
    let model = model.map(|m| format!(" · `{m}`")).unwrap_or_default();
    format!("Handed over to `{runner}`{model}: {why}.")
}

/// What a new lead is told first: what the session is about and where the
/// work stands, then what to do now.
pub(super) fn handoff(task: &str, before: &str, last: Option<&str>, text: &str) -> String {
    let last = last
        .map(|said| format!("\n\nIts last message:\n\n{said}"))
        .unwrap_or_default();
    format!(
        "You take over this session from another agent ({before}). The work so far is in \
         your working directory, on the session branch: read `git status` and `git log` \
         before you change anything.\n\nThe session's task:\n\n{task}{last}\n\nNow:\n\n{text}"
    )
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_handoff_says_the_task_where_the_work_is_and_what_to_do() {
        let text = handoff(
            "Fix the login",
            "claude · opus",
            Some("Done, tests pass."),
            "Review it.",
        );
        assert!(text.starts_with("You take over this session from another agent (claude · opus)."));
        assert!(text.contains("The session's task:\n\nFix the login"));
        assert!(text.contains("Its last message:\n\nDone, tests pass."));
        assert!(text.ends_with("Now:\n\nReview it."));
        assert!(!handoff("t", "mock", None, "go").contains("last message"));
        assert_eq!(
            handed_over("codex", Some("gpt-6-luna"), "workflow step `review`"),
            "Handed over to `codex` · `gpt-6-luna`: workflow step `review`."
        );
        assert_eq!(handed_over("mock", None, "x"), "Handed over to `mock`: x.");
    }
}
