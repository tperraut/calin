//! Codex's subagents: each is a thread of its own on the same connection.
//!
//! Recorded from codex-cli 0.179.0, which has two ways to start one: a
//! `collabAgentToolCall` that names the threads it addressed, or a
//! `subAgentActivity`, depending on the model. In both, a task given to a
//! subagent is one turn of its thread.

use std::collections::HashMap;

use serde_json::Value;

use crate::runner::{DEFAULT_SUBAGENT_ROLE, RunnerOutput, SubagentStart, one_line};

/// What a thread was last asked to do.
#[derive(Clone, Debug)]
struct Task {
    /// The key of the subagent that asked; `None` when the lead did.
    caller: Option<String>,
    description: String,
    item_id: String,
}

/// A turn of a subagent's thread. Its key is the turn's id, so a thread
/// that gets another task runs again as another subagent.
#[derive(Debug)]
struct Run {
    key: String,
    thread: String,
}

#[derive(Debug, Default)]
pub(super) struct Subagents {
    tasks: HashMap<String, Task>,
    /// Turns that started before the call that asked for them was seen, by thread.
    early: HashMap<String, String>,
    /// Oldest first.
    running: Vec<Run>,
}

impl Subagents {
    /// The key of the subagent that runs on `thread` now.
    pub(super) fn key_of(&self, thread: &str) -> Option<&str> {
        self.running
            .iter()
            .find(|run| run.thread == thread)
            .map(|run| run.key.as_str())
    }

    /// Notes the threads that `item`, a call of `caller`, gave a task to.
    pub(super) fn assigned(
        &mut self,
        item: &Value,
        caller: Option<&str>,
        item_id: &str,
        out: &mut Vec<RunnerOutput>,
    ) {
        for thread in assignees(item) {
            let task = Task {
                caller: caller.map(str::to_owned),
                description: description(item),
                item_id: item_id.to_owned(),
            };
            self.tasks.insert(thread.to_owned(), task);
            if let Some(turn) = self.early.remove(thread) {
                self.turn_started(thread, &turn, out);
            }
        }
    }

    pub(super) fn turn_started(&mut self, thread: &str, turn: &str, out: &mut Vec<RunnerOutput>) {
        let Some(task) = self.tasks.get(thread).cloned() else {
            self.early.insert(thread.to_owned(), turn.to_owned());
            return;
        };
        self.running.push(Run {
            key: turn.to_owned(),
            thread: thread.to_owned(),
        });
        out.push(RunnerOutput::SubagentStarted(SubagentStart {
            key: turn.to_owned(),
            parent: task.caller,
            role: DEFAULT_SUBAGENT_ROLE.to_owned(),
            description: task.description,
            item_id: Some(task.item_id),
        }));
    }

    /// The turn of `thread` is over: the key of the subagent that ran it.
    pub(super) fn turn_over(&mut self, thread: &str) -> Option<String> {
        self.early.remove(thread);
        let position = self.running.iter().position(|run| run.thread == thread)?;
        Some(self.running.remove(position).key)
    }

    /// The threads that run a subagent now, newest first.
    pub(super) fn threads(&self) -> Vec<String> {
        self.running
            .iter()
            .rev()
            .map(|run| run.thread.clone())
            .collect()
    }

    /// Forgets every running subagent: their keys, newest first.
    pub(super) fn all_over(&mut self) -> Vec<String> {
        self.early.clear();
        self.running.drain(..).rev().map(|run| run.key).collect()
    }
}

/// True for an item whose call gives another thread something to do.
pub(super) fn gives_task(item: &Value) -> bool {
    match item["type"].as_str() {
        Some("collabAgentToolCall") => matches!(
            item["tool"].as_str(),
            Some("spawnAgent" | "sendInput" | "resumeAgent" | "sendMessage" | "followupTask")
        ),
        Some("subAgentActivity") => {
            matches!(item["kind"].as_str(), Some("started" | "interacted"))
        }
        _ => false,
    }
}

fn assignees(item: &Value) -> Vec<&str> {
    if !gives_task(item) {
        return Vec::new();
    }
    match item["agentThreadId"].as_str() {
        Some(thread) => vec![thread],
        None => item["receiverThreadIds"]
            .as_array()
            .map(|threads| threads.iter().filter_map(Value::as_str).collect())
            .unwrap_or_default(),
    }
}

/// The prompt's first line. A `subAgentActivity` carries no prompt, only
/// the name the model gave the subagent, as the end of a path.
pub(super) fn description(item: &Value) -> String {
    let said = match item["agentPath"].as_str() {
        Some(path) => path.rsplit('/').next().unwrap_or_default().to_owned(),
        None => one_line(item["prompt"].as_str().unwrap_or_default()),
    };
    if said.is_empty() {
        DEFAULT_SUBAGENT_ROLE.to_owned()
    } else {
        said
    }
}
