//! The steps the lead declares for its task (`steps_set` events), with
//! when each one ran: a projection of the session's own log, so a reindex
//! gives the same rows.

use std::collections::{HashMap, HashSet};

use calin_proto::{Event, SetTodoRequest, Step, StepState, StepTodo, TaskStep, TaskTodo};
use rusqlite::{Connection, Row, params};

use super::index::{from_json, from_wire_name, query_all, wire_name};
use crate::error::Result;

/// Replaces the session's steps with `steps`. A step is known by its title:
/// it keeps the time it started at while it stays, starts when it first
/// runs, and finishes when it turns done or failed.
pub(super) fn index_steps_set(db: &Connection, event: &Event, declared: &[Step]) -> Result<()> {
    let previous = steps(db, &event.session_id)?;
    let before: HashMap<_, _> = previous.iter().map(|step| (&step.title, step)).collect();
    db.prepare_cached("DELETE FROM steps WHERE session_id = ?1")?
        .execute([&event.session_id])?;
    for (position, step) in declared.iter().enumerate() {
        let was = before.get(&step.title).copied();
        let (started_at, finished_at) = times(was, step.state, event.ts);
        let todos = project_todos(&step.todos, was);
        db.prepare_cached(
            "INSERT OR REPLACE INTO steps (session_id, position, title, state, detail, \
             started_at, finished_at, todos) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8)",
        )?
        .execute(params![
            event.session_id,
            position as i64,
            step.title,
            wire_name(&step.state)?,
            step.detail,
            started_at,
            finished_at,
            serde_json::to_string(&todos)?,
        ])?;
    }
    Ok(())
}

/// When a step in `state` at `ts` started and finished, given what it was.
fn times(was: Option<&TaskStep>, state: StepState, ts: i64) -> (Option<i64>, Option<i64>) {
    let started = was.and_then(|was| was.started_at);
    let finished = was.and_then(|was| was.finished_at);
    let ended = |state: StepState| matches!(state, StepState::Done | StepState::Failed);
    match state {
        StepState::Pending => (None, None),
        StepState::Running | StepState::NeedsUser => (started.or(Some(ts)), None),
        // Finished just now, or long ago and unchanged since.
        _ if was.is_some_and(|was| ended(was.state)) => (started, finished),
        _ => (started.or(Some(ts)), Some(ts)),
    }
}

fn project_todos(declared: &[StepTodo], was: Option<&TaskStep>) -> Vec<TaskTodo> {
    let checked: HashSet<_> = was
        .into_iter()
        .flat_map(|step| &step.todos)
        .filter_map(|todo| match todo {
            TaskTodo::Manual { id, done: true, .. } => Some(id),
            _ => None,
        })
        .collect();
    declared
        .iter()
        .map(|todo| match todo {
            StepTodo::Agent { id, text, done } => TaskTodo::Agent {
                id: id.clone(),
                text: text.clone(),
                done: *done,
            },
            StepTodo::Manual { id, text, blocking } => TaskTodo::Manual {
                id: id.clone(),
                text: text.clone(),
                blocking: *blocking,
                done: checked.contains(id),
            },
        })
        .collect()
}

pub(super) fn index_todo_changed(
    db: &Connection,
    event: &Event,
    todo: &SetTodoRequest,
    resumed: bool,
) -> Result<()> {
    let mut todos: Vec<TaskTodo> = db
        .prepare_cached("SELECT todos FROM steps WHERE session_id = ?1 AND title = ?2")?
        .query_row([&event.session_id, &todo.step], |row| from_json(row, 0))?
        .unwrap_or_default();
    for item in &mut todos {
        if let TaskTodo::Manual { id, done, .. } = item
            && *id == todo.id
        {
            *done = todo.done;
        }
    }
    db.prepare_cached(
        "UPDATE steps SET todos = ?3, state = CASE WHEN ?4 THEN 'running' ELSE state END \
         WHERE session_id = ?1 AND title = ?2",
    )?
    .execute(params![
        event.session_id,
        todo.step,
        serde_json::to_string(&todos)?,
        resumed
    ])?;
    Ok(())
}

/// The session's steps, in the lead's order.
pub(super) fn steps(db: &Connection, session_id: &str) -> Result<Vec<TaskStep>> {
    query_all(
        db,
        "SELECT title, state, detail, started_at, finished_at, todos FROM steps \
         WHERE session_id = ?1 ORDER BY position",
        [session_id],
        step_from_row,
    )
}

fn step_from_row(row: &Row<'_>) -> rusqlite::Result<TaskStep> {
    let started_at: Option<i64> = row.get(3)?;
    let finished_at: Option<i64> = row.get(4)?;
    Ok(TaskStep {
        title: row.get(0)?,
        state: from_wire_name(row, 1)?,
        detail: row.get(2)?,
        todos: from_json(row, 5)?.unwrap_or_default(),
        started_at,
        finished_at,
        spent_ms: started_at
            .zip(finished_at)
            .map(|(start, end)| (end - start).max(0)),
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    fn was(state: StepState, started: Option<i64>, finished: Option<i64>) -> TaskStep {
        TaskStep {
            title: String::new(),
            detail: None,
            todos: Vec::new(),
            spent_ms: None,
            state,
            started_at: started,
            finished_at: finished,
        }
    }

    #[test]
    fn a_step_starts_when_it_first_runs_and_finishes_once() {
        use StepState as S;
        assert_eq!(times(None, S::Pending, 5), (None, None));
        assert_eq!(times(None, S::Running, 5), (Some(5), None));
        let running = was(S::Running, Some(5), None);
        assert_eq!(times(Some(&running), S::NeedsUser, 9), (Some(5), None));
        assert_eq!(times(Some(&running), S::Done, 12), (Some(5), Some(12)));
        // Done again later keeps the first finish.
        let done = was(S::Done, Some(5), Some(12));
        assert_eq!(times(Some(&done), S::Done, 20), (Some(5), Some(12)));
        // Declared done without ever running: no time spent.
        assert_eq!(times(None, S::Failed, 7), (Some(7), Some(7)));
        // Running again after it failed: a new finish when it ends.
        let failed = was(S::Failed, Some(5), Some(12));
        assert_eq!(times(Some(&failed), S::Running, 30), (Some(5), None));
    }
}
