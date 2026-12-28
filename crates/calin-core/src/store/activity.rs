//! What each agent of a session tree does right now (`AgentActivity`), read
//! from the open spans, the agents' last output and the sessions' statuses
//! that the index already holds: a few small queries per session, no log.

use std::collections::HashMap;

use calin_proto::{AgentActivity, RunningTool, ToolKind, WaitedOn};
use rusqlite::{Connection, params};

use super::index::{from_optional_wire_name, query_all};
use crate::error::Result;

/// The longest title the activity carries, in characters.
const TITLE_CAP: usize = 120;

/// The statuses of a dispatched session that its dispatcher waits for.
const ACTIVE: &str = "('queued', 'preparing', 'running', 'waiting')";

/// The activity of every agent of the tree of `root`, by agent id.
pub(super) fn of_tree(db: &Connection, root: &str) -> Result<HashMap<String, AgentActivity>> {
    let sessions = query_all(
        db,
        "SELECT id FROM sessions WHERE root_session_id = ?1",
        [root],
        |row| row.get::<_, String>(0),
    )?;
    let mut all: HashMap<String, AgentActivity> = HashMap::new();
    for session in &sessions {
        let agents = query_all(
            db,
            "SELECT id, last_output_ts FROM agents WHERE session_id = ?1",
            [session],
            |row| Ok((row.get::<_, String>(0)?, row.get::<_, Option<i64>>(1)?)),
        )?;
        for (agent, last_output_at) in agents {
            let activity = all.entry(agent).or_default();
            activity.last_output_at = last_output_at;
        }
        let open_tools = query_all(
            db,
            "SELECT agent_id, tool_kind, title, start_ts FROM spans \
             WHERE session_id = ?1 AND kind = 'tool' AND end_ts IS NULL ORDER BY start_ts, seq",
            [session],
            |row| {
                let tool = RunningTool {
                    kind: from_optional_wire_name(row, 1)?.unwrap_or(ToolKind::Other),
                    title: capped(row.get::<_, String>(2)?),
                    started_at: row.get(3)?,
                };
                Ok((row.get::<_, String>(0)?, tool))
            },
        )?;
        for (agent, tool) in open_tools {
            let activity = all.entry(agent).or_default();
            activity.open_tools += 1;
            // Oldest first: the first one stays.
            activity.running.get_or_insert(tool);
        }
        let open_turns = "SELECT agent_id, start_ts FROM spans \
             WHERE session_id = ?1 AND kind = 'turn' AND end_ts IS NULL";
        for (agent, started_at) in moments(db, open_turns, session)? {
            all.entry(agent).or_default().turn_started_at = Some(started_at);
        }
        let ended_turns = "SELECT agent_id, MAX(end_ts) FROM spans \
             WHERE session_id = ?1 AND id >= 'turn:' AND id < 'turn;' AND end_ts IS NOT NULL \
             GROUP BY agent_id";
        for (agent, ended_at) in moments(db, ended_turns, session)? {
            all.entry(agent).or_default().last_turn_ended_at = Some(ended_at);
        }
        let failures = "SELECT agent_id, MAX(ts) FROM agent_states \
             WHERE session_id = ?1 AND status = 'failed' AND agent_id IN \
             (SELECT id FROM agents WHERE session_id = ?1 AND status = 'failed') \
             GROUP BY agent_id";
        for (agent, failed_at) in moments(db, failures, session)? {
            all.entry(agent).or_default().failed_at = Some(failed_at);
        }
    }
    waiting_for(db, root, &mut all)?;
    Ok(all)
}

/// The agents of a session that `sql` selects, each with a moment.
fn moments(db: &Connection, sql: &str, session: &str) -> Result<Vec<(String, i64)>> {
    query_all(db, sql, [session], |row| Ok((row.get(0)?, row.get(1)?)))
}

/// A lead whose turn ended waits for the sessions it dispatched that still
/// work. The dispatching agent is the lead of the parent session.
fn waiting_for(
    db: &Connection,
    root: &str,
    all: &mut HashMap<String, AgentActivity>,
) -> Result<()> {
    let children = query_all(
        db,
        &format!(
            "SELECT p.id, c.id, c.role, c.title, (SELECT a.id FROM agents a \
             WHERE a.session_id = p.id AND a.kind = 'process' \
             ORDER BY a.spawned_seq, a.id LIMIT 1) \
             FROM sessions c JOIN sessions p ON p.id = c.parent_session_id \
             WHERE c.root_session_id = ?1 AND c.status IN {ACTIVE} \
             AND p.status NOT IN ('done', 'failed', 'cancelled') \
             ORDER BY c.created_at, c.id"
        ),
        params![root],
        |row| {
            let child = WaitedOn {
                session_id: row.get(1)?,
                role: row.get(2)?,
                title: capped(row.get::<_, String>(3)?),
            };
            Ok((row.get::<_, Option<String>>(4)?, child))
        },
    )?;
    for (lead, child) in children {
        let Some(activity) = lead.and_then(|lead| all.get_mut(&lead)) else {
            continue;
        };
        // While its turn runs, the lead works: it does not wait.
        if activity.turn_started_at.is_none() {
            activity.waiting_for.push(child);
        }
    }
    Ok(())
}

fn capped(title: String) -> String {
    match title.char_indices().nth(TITLE_CAP) {
        Some((end, _)) => format!("{}…", title[..end].trim_end()),
        None => title,
    }
}
