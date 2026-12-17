//! The mock's demo directives: words in a prompt (`demo: orchestrate`,
//! `demo: child`, `demo: note`, `demo: question`, `demo: ask`, `demo: steps`, and `demo: busy`,
//! which keeps a long command open until the turn is interrupted, `demo: ponder`, which writes
//! with no tool call until the turn is interrupted, so a message sent meanwhile waits in Calin
//! and can be taken back, `demo: background`, which
//! leaves a command running in the background when the turn ends, and `demo: gh <address>`,
//! which runs `gh pr create` or `gh issue create` and prints the address) that make it use
//! Calin's tool
//! endpoint the way a real agent would, so a dry run can show child
//! sessions, notes, reports and questions; and `demo: limit`, which runs
//! out of the plan's allowance. Without a directive the mock plays its
//! fixed turn.

use std::ops::Range;

use calin_proto::{
    Item, ItemContent, ItemDelta, ItemStatus, PermissionDecision, PermissionMode, ToolKind,
};
use serde_json::{Value, json};

use super::tools;
use super::{Cut, MockAgent, quote};
use crate::prose::Prose;
use crate::runner::{Retry, RunnerOutput, ToolAccess};

/// What Calin hands an agent, as `calin-core`'s briefing writes it.
const BRIEF: &str = "[Calin] Brief from the session that dispatched you";
const REPORT: &str = "[Calin] Report from child session \"";
const CHILD_NOTE: &str = "[Calin] Note from child session \"";
const QUESTION: &str = "[Calin] Question from \"";
const ANSWER: &str = "[Calin] The user answered: ";
/// An option as long as a real agent writes one: the pages must wrap it, not cut it.
const LONG_OPTION: &str = "The careful way: read every module the change touches first, write the \
     tests that describe what must stay true, then make the change in small steps";
/// How `calin-core` opens a handoff to a new lead: one that took over from
/// an agent that ran out does not run out again, so a dry run shows one
/// fallback.
const HANDOFF: &str = "You take over this session from another agent";

/// The prefix the real CLI gives the tools of the server named `calin`.
const TOOL_PREFIX: &str = "mcp__calin__";

/// How many words of the request name the children.
const TITLE_WORDS: usize = 4;

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(super) enum Directive {
    Orchestrate,
    Child,
    Note,
    Question,
    Ask,
    Steps,
    Checklist,
    Impact,
    Limit,
    Overload,
    Busy,
    Ponder,
    Background,
    Gh,
}

/// What a child does besides its edit and its report.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(super) enum Extra {
    None,
    /// A note to the parent.
    Note,
    /// A question to the parent.
    Question,
}

impl Directive {
    fn from_word(word: &str) -> Option<Self> {
        match word {
            "orchestrate" => Some(Self::Orchestrate),
            "child" => Some(Self::Child),
            "note" => Some(Self::Note),
            "question" => Some(Self::Question),
            "steps" => Some(Self::Steps),
            "checklist" => Some(Self::Checklist),
            "ask" => Some(Self::Ask),
            "impact" => Some(Self::Impact),
            "limit" => Some(Self::Limit),
            "overload" => Some(Self::Overload),
            "busy" => Some(Self::Busy),
            "ponder" => Some(Self::Ponder),
            "background" => Some(Self::Background),
            "gh" => Some(Self::Gh),
            _ => None,
        }
    }
}

/// What a turn plays instead of the fixed script.
#[derive(Clone, Debug, PartialEq, Eq)]
pub(super) enum Script {
    /// Dispatch two children and tell the user. With an extra, the second
    /// child is asked to send a note or a question before it reports. With
    /// `steps`, the lead also declares the task's steps and its to-do list.
    Orchestrate {
        subject: String,
        extra: Extra,
        steps: bool,
    },
    /// Edit the notes file, optionally send a note or a question to the
    /// parent, report.
    Child {
        subject: String,
        extra: Extra,
    },
    Ask {
        subject: String,
    },
    /// Declare three steps, then move through the first two.
    Steps {
        subject: String,
    },
    Checklist,
    /// Write a sample impact report of the pull request named in the request.
    Impact {
        subject: String,
    },
    /// Run out of the plan's allowance mid-turn.
    Limit,
    Overload,
    /// Start a long command and keep it open until the turn is interrupted.
    Busy,
    /// Write with no tool call until the turn is interrupted.
    Ponder,
    /// Start a command in the background and end the turn; the command ends by itself.
    Background,
    /// Run `gh pr create` or `gh issue create` the way an agent does, with
    /// the GitHub address named in the request as what `gh` prints.
    Gh {
        url: Option<String>,
    },
    /// A child's report arrived.
    Report {
        title: String,
    },
    /// A child's note arrived.
    ChildNote {
        title: String,
    },
    /// Another agent's question arrived.
    Question {
        title: String,
    },
    /// The user answered the question.
    Answer {
        answer: String,
    },
}

/// One directive found in a text, and where.
struct Found {
    directive: Option<Directive>,
    start: usize,
    end: usize,
}

/// Every `demo:<word>` in `text`, matched case-insensitively and with any
/// spaces around the colon; `directive` is `None` for a word the mock does
/// not know.
fn scan(text: &str) -> Vec<Found> {
    // ASCII lowercasing keeps every byte where it was.
    let lower = text.to_ascii_lowercase();
    let mut found = Vec::new();
    let mut from = 0;
    while let Some(at) = lower[from..].find("demo") {
        let start = from + at;
        from = start + "demo".len();
        if let Some(word) = directive_word(lower.as_bytes(), start, from) {
            from = word.end;
            found.push(Found {
                directive: Directive::from_word(&lower[word.clone()]),
                start,
                end: word.end,
            });
        }
    }
    found
}

/// Where the word of a directive is, when the `demo` at `start..end` begins
/// one: `demo` starts a word, then a colon with any spaces around, then a
/// word.
fn directive_word(bytes: &[u8], start: usize, end: usize) -> Option<Range<usize>> {
    if start > 0 && bytes[start - 1].is_ascii_alphanumeric() {
        return None;
    }
    let colon = skip_while(bytes, end, u8::is_ascii_whitespace);
    if bytes.get(colon) != Some(&b':') {
        return None;
    }
    let word_start = skip_while(bytes, colon + 1, u8::is_ascii_whitespace);
    let word_end = skip_while(bytes, word_start, |b| {
        b.is_ascii_alphanumeric() || *b == b'_' || *b == b'-'
    });
    (word_end > word_start).then_some(word_start..word_end)
}

/// The first index from `from` whose byte is not `skipped`.
fn skip_while(bytes: &[u8], from: usize, skipped: impl Fn(&u8) -> bool) -> usize {
    let mut cursor = from;
    while bytes.get(cursor).is_some_and(&skipped) {
        cursor += 1;
    }
    cursor
}

/// The directives in `text`, in order; unknown words are left out.
pub(super) fn directives(text: &str) -> Vec<Directive> {
    scan(text).into_iter().filter_map(|f| f.directive).collect()
}

/// `text` without its known directives, on one line.
fn without_directives(text: &str) -> String {
    let mut kept = String::new();
    let mut from = 0;
    for found in scan(text) {
        if found.directive.is_some() {
            kept.push_str(&text[from..found.start]);
            kept.push(' ');
            from = found.end;
        }
    }
    kept.push_str(&text[from..]);
    kept.split_whitespace().collect::<Vec<_>>().join(" ")
}

/// The first line of `text` that says something once the directives are
/// out, short enough to quote.
fn subject(text: &str) -> String {
    let line = text
        .lines()
        .map(without_directives)
        .find(|line| !line.is_empty())
        .unwrap_or_default();
    quote(&line)
}

/// What the turn on `text` plays, or `None` for the fixed turn.
///
/// What Calin hands the agent is recognized first: a report, a note or an
/// answer only ever reaches an agent that used the tools, and a brief's
/// header names the parent's title, which may hold directives of its own.
pub(super) fn script(text: &str) -> Option<Script> {
    let handoff = text.starts_with(HANDOFF);
    delivered(text)
        .or_else(|| requested(request_in(text)))
        .filter(|script| !(handoff && *script == Script::Limit))
}

/// A report, a note or an answer that Calin delivered.
fn delivered(text: &str) -> Option<Script> {
    if let Some(title) = quoted_after(text, REPORT) {
        return Some(Script::Report { title });
    }
    if let Some(title) = quoted_after(text, CHILD_NOTE) {
        return Some(Script::ChildNote { title });
    }
    if let Some(title) = quoted_after(text, QUESTION) {
        return Some(Script::Question { title });
    }
    let at = text.find(ANSWER)?;
    let answer = text[at + ANSWER.len()..].trim().to_owned();
    Some(Script::Answer { answer })
}

/// What was asked: the brief when Calin handed one, else the whole text.
fn request_in(text: &str) -> &str {
    match text.find(BRIEF) {
        // The brief itself follows the header's paragraph.
        Some(at) => text[at..].split_once("\n\n").map_or("", |(_, brief)| brief),
        None => text,
    }
}

/// The script the directives in `request` ask for.
fn requested(request: &str) -> Option<Script> {
    let found = directives(request);
    let subject = subject(request);
    let extra = if found.contains(&Directive::Question) {
        Extra::Question
    } else if found.contains(&Directive::Note) {
        Extra::Note
    } else {
        Extra::None
    };
    if found.contains(&Directive::Orchestrate) {
        let steps = found.contains(&Directive::Steps);
        return Some(Script::Orchestrate {
            subject,
            extra,
            steps,
        });
    }
    found.first().map(|directive| match directive {
        Directive::Child | Directive::Orchestrate | Directive::Note | Directive::Question => {
            Script::Child { subject, extra }
        }
        Directive::Ask => Script::Ask { subject },
        Directive::Steps => Script::Steps { subject },
        Directive::Checklist => Script::Checklist,
        Directive::Impact => Script::Impact { subject },
        Directive::Limit => Script::Limit,
        Directive::Overload => Script::Overload,
        Directive::Busy => Script::Busy,
        Directive::Ponder => Script::Ponder,
        Directive::Background => Script::Background,
        Directive::Gh => Script::Gh {
            url: github_address(request),
        },
    })
}

/// The first `https://github.com/<owner>/<repo>/pull/<n>` or `…/issues/<n>` in `text`.
fn github_address(text: &str) -> Option<String> {
    text.split_whitespace()
        .find(|word| {
            word.strip_prefix("https://github.com/")
                .is_some_and(|path| {
                    matches!(
                        path.split('/').collect::<Vec<_>>()[..],
                        [_, _, "pull" | "issues", _]
                    )
                })
        })
        .map(str::to_owned)
}

/// The text between the double quotes that follow `marker`.
fn quoted_after(text: &str, marker: &str) -> Option<String> {
    let at = text.find(marker)?;
    let rest = &text[at + marker.len()..];
    let end = rest.find("\" (").or_else(|| rest.find('"'))?;
    Some(rest[..end].to_owned())
}

/// The first few words of the request, to name the children by.
fn title_words(subject: &str) -> String {
    let words: Vec<&str> = subject.split_whitespace().take(TITLE_WORDS).collect();
    let words = words.join(" ");
    let words = words.trim_end_matches(|c: char| !c.is_alphanumeric());
    match words.is_empty() {
        true => "Demo".to_owned(),
        false => words.to_owned(),
    }
}

impl MockAgent {
    /// Plays a demo script. Each needs the tool endpoint, except to
    /// acknowledge what Calin delivered.
    pub(super) async fn demo(&mut self, script: Script) -> Result<(), Cut> {
        let needs_tools = matches!(
            script,
            Script::Orchestrate { .. }
                | Script::Child { .. }
                | Script::Ask { .. }
                | Script::Steps { .. }
                | Script::Checklist
        );
        if needs_tools && let Err(reason) = &self.tools {
            let text = format!(
                "Calin's tool endpoint is unavailable ({reason}), so this demo cannot run."
            );
            return self.streamed(Prose::Text, &[&text]).await;
        }
        match script {
            Script::Orchestrate {
                subject,
                extra,
                steps,
            } => self.orchestrate(&subject, extra, steps).await,
            Script::Child { subject, extra } => self.child(&subject, extra).await,
            Script::Ask { subject } => self.ask_user(&subject).await,
            Script::Steps { subject } => self.steps(&subject).await,
            Script::Checklist => self.checklist().await,
            Script::Impact { subject } => self.impact_report(&subject).await,
            Script::Limit => self.run_out().await,
            Script::Overload if self.model == super::MOCK_MODEL => {
                self.send(RunnerOutput::Retry(Retry::Overloaded)).await?;
                self.pause().await?;
                self.send(RunnerOutput::Retry(Retry::Overloaded)).await?;
                self.hold(super::BUSY_FOR).await
            }
            Script::Overload => {
                self.streamed(Prose::Text, &["The model resumed the work."])
                    .await
            }
            Script::Busy => self.busy().await,
            Script::Ponder => self.ponder().await,
            Script::Background => self.background_command().await,
            Script::Gh { url } => self.gh_create(url.as_deref()).await,
            Script::Report { title } => self.reported(title).await,
            Script::ChildNote { title } => {
                let text = format!("Noted the update from \"{title}\".");
                self.streamed(Prose::Text, &[&text]).await
            }
            Script::Question { title } => {
                let text = format!(
                    "Got the question from \"{title}\". A real agent would answer it with \
                     send_message."
                );
                self.streamed(Prose::Text, &[&text]).await
            }
            Script::Answer { answer } => {
                self.streamed(
                    Prose::Text,
                    &["You answered: ", &answer, ". ", "I'll go on with that."],
                )
                .await
            }
        }
    }

    async fn orchestrate(&mut self, subject: &str, extra: Extra, steps: bool) -> Result<(), Cut> {
        if steps {
            self.declare_steps(["running", "pending", "pending"])
                .await?;
            self.plan(1).await?;
        }
        self.streamed(
            Prose::Text,
            &[
                "I'll split \"",
                subject,
                "\" in two ",
                "and hand each part to a child session.",
            ],
        )
        .await?;
        let words = title_words(subject);
        let parts = [
            ("A", "demo: child"),
            (
                "B",
                match extra {
                    Extra::None => "demo: child",
                    Extra::Note => "demo: note",
                    Extra::Question => "demo: question",
                },
            ),
        ];
        let mut titles = Vec::new();
        for (part, directive) in parts {
            let title = format!("{words}: part {part}");
            let brief = format!(
                "Part {part} of \"{subject}\": add a line to the notes file, then report \
                 back.\n\n{directive}"
            );
            // Part B runs on the runner's other model: a child on a model of its own.
            let arguments = match part {
                "B" => json!({ "title": title, "brief": brief, "model": "mock-2" }),
                _ => json!({ "title": title, "brief": brief }),
            };
            let shown = format!("Dispatch {title}");
            if self
                .calin_tool("dispatch", shown, arguments)
                .await?
                .is_some()
            {
                titles.push(title);
            }
        }
        self.dispatched = titles.clone();
        self.reported.clear();
        let text = format!(
            "Both parts are under way: \"{}: part A\" and \"{}: part B\". Their reports will \
             come back here.",
            words, words
        );
        let arguments = json!({ "to": "user", "text": text });
        self.calin_tool("send_message", "Note to the user".to_owned(), arguments)
            .await?;
        if steps {
            self.declare_steps(["done", "running", "pending"]).await?;
        }
        Ok(())
    }

    async fn child(&mut self, subject: &str, extra: Extra) -> Result<(), Cut> {
        self.edit_notes(subject).await?;
        match extra {
            Extra::None => {}
            Extra::Note => {
                let text = "Half way: the notes file has its new line. The report follows.";
                let arguments = json!({ "to": "parent", "text": text });
                self.calin_tool("send_message", "Note to the parent".to_owned(), arguments)
                    .await?;
            }
            Extra::Question => {
                let text = "Should the new line go at the top of the notes file or the bottom?";
                let arguments = json!({ "to": "parent", "text": text, "question": true });
                let shown = "Question to the parent".to_owned();
                self.calin_tool("send_message", shown, arguments).await?;
            }
        }
        let summary = format!(
            "Added a line to calin-mock-notes.md; nothing is committed. The brief was: {subject}"
        );
        let arguments = json!({ "summary": summary });
        self.calin_tool("report", "Report to the parent".to_owned(), arguments)
            .await?;
        Ok(())
    }

    /// One `set_steps` call with the three steps in these states.
    async fn declare_steps(&mut self, states: [&str; 3]) -> Result<(), Cut> {
        let steps: Vec<Value> = ["Plan", "Implement", "Test"]
            .iter()
            .zip(states)
            .map(|(title, state)| json!({ "title": title, "state": state }))
            .collect();
        let shown = "Steps of the task".to_owned();
        self.calin_tool("set_steps", shown, json!({ "steps": steps }))
            .await?;
        Ok(())
    }

    /// Declares a plan of three steps and works through the first two, the
    /// way a planner lead keeps the user up to date.
    async fn steps(&mut self, subject: &str) -> Result<(), Cut> {
        self.declare_steps(["running", "pending", "pending"])
            .await?;
        self.streamed(Prose::Text, &["Planned \"", subject, "\" in three steps."])
            .await?;
        self.declare_steps(["done", "running", "pending"]).await?;
        self.declare_steps(["done", "done", "running"]).await?;
        self.streamed(Prose::Text, &["Implemented; the tests are next."])
            .await
    }

    async fn checklist(&mut self) -> Result<(), Cut> {
        let steps = json!([{
            "title": "Verify export", "state": "needs_user",
            "todos": [
                {"id": "build", "kind": "agent", "text": "Build preview", "done": true},
                {"id": "open", "kind": "manual", "text": "Open preview", "blocking": true},
                {"id": "rows", "kind": "manual", "text": "Check exported rows", "blocking": true}
            ]
        }]);
        self.calin_tool(
            "set_steps",
            "Verify export".to_owned(),
            json!({ "steps": steps }),
        )
        .await?;
        self.streamed(Prose::Text, &["Please check the export in To do."])
            .await
    }

    /// A sample impact report: the sections Calin asks for, made up.
    /// `demo: gh <address>`: a shell call that creates what the address names,
    /// printing it as `gh` does. Calin links the session to it from the call.
    async fn gh_create(&mut self, url: Option<&str>) -> Result<(), Cut> {
        let Some(url) = url else {
            return self
                .streamed(
                    Prose::Text,
                    &["Name a GitHub pull request or issue address after `demo: gh`."],
                )
                .await;
        };
        let pull = url.contains("/pull/");
        let command = if pull {
            "gh pr create --draft --title \"Created by the agent\" --fill"
        } else {
            "gh issue create --title \"Created by the agent\" --body \"Found while working\""
        };
        let printed = format!("{url}\n");
        let lines: Vec<&str> = if pull {
            vec!["\nCreating draft pull request into main\n\n", &printed]
        } else {
            vec![&printed]
        };
        self.tool(
            "Bash",
            ToolKind::Execute,
            command,
            json!({ "command": command }),
            Vec::new(),
            &lines,
            None,
        )
        .await?;
        self.streamed(Prose::Text, &["Created it."]).await?;
        self.report_usage().await
    }

    async fn impact_report(&mut self, subject: &str) -> Result<(), Cut> {
        let report = format!(
            "## Impact report\n\n(A sample report: Calin runs in dry run.) {subject}\n\n\
             **In one paragraph.** Users see a dark theme that follows their system setting. No \
             public interface changes.\n\n\
             **What changed.** The style sheet gains a dark palette; the settings page gains a \
             theme choice.\n\n\
             **Who is affected.** Every user of the web app; nobody who calls the API.\n\n\
             **Risks.** Low: a color without a dark value would show unreadable text.\n\n\
             **What to test.** Switch the system theme; open every page in both themes.\n\n\
             **Evidence.** `Cargo.lock` (+12 −9), inferred for the rest.\n\n\
             **Recommendation:** merge with conditions: both themes checked on a phone."
        );
        self.streamed(Prose::Text, &[&report]).await
    }

    async fn ask_user(&mut self, subject: &str) -> Result<(), Cut> {
        self.streamed(
            Prose::Text,
            &["Before I go on, ", "I need a decision from you."],
        )
        .await?;
        let question = format!("Which way should I go for \"{subject}\"?");
        let arguments = json!({
            "question": question,
            "options": ["The simple way", "The thorough way", LONG_OPTION],
        });
        self.calin_tool("ask_user", "Ask the user".to_owned(), arguments)
            .await?;
        Ok(())
    }

    /// Acknowledges a report; the last one expected also gets a summary.
    async fn reported(&mut self, title: String) -> Result<(), Cut> {
        let text = format!("Got the report from \"{title}\".");
        self.streamed(Prose::Text, &[&text]).await?;
        self.reported.push(title);
        // After a restart the mock no longer knows what it dispatched; the
        // orchestrate script dispatches two.
        let expected = match self.dispatched.len() {
            0 => 2,
            count => count,
        };
        if self.reported.len() != expected {
            return Ok(());
        }
        let titles: Vec<String> = self
            .reported
            .iter()
            .map(|title| format!("\"{title}\""))
            .collect();
        let summary = format!(
            "All {} parts are done: {}. Each child's change is in its own session.",
            titles.len(),
            titles.join(" and ")
        );
        self.streamed(Prose::Text, &["Summary: ", &summary]).await
    }

    /// One call to a tool of Calin's, shown as a tool item the way the real
    /// CLI names it. `Some` with the result text when it succeeded; a call
    /// that failed or was declined completes as such and the script goes on.
    async fn calin_tool(
        &mut self,
        tool: &str,
        title: String,
        arguments: Value,
    ) -> Result<Option<String>, Cut> {
        let name = format!("{TOOL_PREFIX}{tool}");
        let id = self.next_item_id();
        self.start_item(Item {
            id: id.clone(),
            status: ItemStatus::Running,
            content: ItemContent::Tool {
                name: name.clone(),
                tool_kind: ToolKind::Other,
                title: title.clone(),
                input: arguments.clone(),
                output: None,
                locations: Vec::new(),
            },
        })
        .await?;
        // Like the CLI, it asks unless it may do anything; Calin's policy
        // allows its own tools at once.
        if self.permission_mode != PermissionMode::Autonomous
            && let (PermissionDecision::Deny, message) = self
                .ask_about(
                    id,
                    &name,
                    ToolKind::Other,
                    &title,
                    arguments.clone(),
                    ToolAccess::Orchestrator,
                )
                .await?
        {
            self.set_tool_output(message);
            self.complete_item(ItemStatus::Declined).await?;
            return Ok(None);
        }
        let outcome = self.request(tool, arguments).await?;
        self.complete_call(outcome).await
    }

    /// Completes the open call with the tool's answer: its text when it
    /// succeeded, `None` when it failed.
    async fn complete_call(
        &mut self,
        outcome: Result<String, String>,
    ) -> Result<Option<String>, Cut> {
        match outcome {
            Ok(text) => {
                self.delta(ItemDelta::Output { text: text.clone() }).await?;
                self.complete_item(ItemStatus::Completed).await?;
                Ok(Some(text))
            }
            Err(text) => {
                self.set_tool_output(Some(text));
                self.complete_item(ItemStatus::Failed).await?;
                Ok(None)
            }
        }
    }

    /// The HTTP call, given up at once on an interrupt or a stop. Without
    /// an endpoint it fails with the reason there is none.
    async fn request(
        &mut self,
        tool: &str,
        arguments: Value,
    ) -> Result<Result<String, String>, Cut> {
        let endpoint = match self.tools.clone() {
            Ok(endpoint) => endpoint,
            Err(reason) => return Ok(Err(reason)),
        };
        self.rpc_ids += 1;
        let call = tools::call_tool(endpoint, self.rpc_ids, tool, arguments);
        tokio::pin!(call);
        loop {
            tokio::select! {
                outcome = &mut call => return Ok(outcome),
                input = self.io.inputs.recv() => match input {
                    Some(input) => self.cut_by(input)?,
                    None => return Err(Cut::Detached),
                },
            }
        }
    }
}
