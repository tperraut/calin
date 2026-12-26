use std::collections::{HashMap, HashSet};
use std::fs::File;
use std::io::{BufRead, BufReader};
use std::path::Path;

use calin_proto::{ConversationSnapshot, Event, EventBody, ItemContent, MessageKind, ToolKind};
use rusqlite::Connection;

use super::{index, log};
use crate::error::Result;

const RECENT_ROWS: usize = 60;
const PAGE_BLOCKS: usize = 30;

pub(super) fn item_kind(event: &Event) -> Option<&'static str> {
    let (EventBody::ItemStarted { item } | EventBody::ItemCompleted { item }) = &event.body else {
        return None;
    };
    Some(match &item.content {
        ItemContent::Tool { locations, .. } if !locations.is_empty() => "located_tool",
        ItemContent::Tool { .. } => "tool",
        ItemContent::Text { text } if !text.trim().is_empty() => "text",
        ItemContent::Text { .. } | ItemContent::Reasoning { .. } => "hidden",
    })
}

pub(super) fn keys(event: &Event) -> (Option<String>, Option<&str>) {
    use EventBody::*;
    let key = match &event.body {
        UserMessage { .. } => format!("user:{}", event.id),
        InputQueued { input_id, .. } | InputHanded { input_id } | InputWithdrawn { input_id } => {
            format!("user:{input_id}")
        }
        ItemStarted { item } | ItemCompleted { item } => {
            let task = matches!(
                item.content,
                ItemContent::Tool {
                    tool_kind: ToolKind::Task,
                    ..
                }
            );
            return (Some(format!("item:{}", item.id)), task.then_some(&item.id));
        }
        ItemDelta { item_id, .. } => format!("item:{item_id}"),
        QuestionAsked { question } => format!("question:{}", question.id),
        QuestionAnswered { question_id, .. } => format!("question:{question_id}"),
        PermissionRequested { request } => {
            return (
                Some(format!("permission:{}", request.id)),
                request.item_id.as_deref(),
            );
        }
        PermissionResolved { request_id, .. } => format!("permission:{request_id}"),
        MessageSent { message } | MessageReceived { message } => {
            if message.kind == MessageKind::Dispatch {
                format!("dispatch:{}", message.id)
            } else {
                format!("message:{}", message.id)
            }
        }
        Error { .. } | RepoCommandsProposed { .. } | BuildFoldersFreed { .. } => event.id.clone(),
        _ => return (None, None),
    };
    (Some(key), None)
}

#[derive(Clone, Copy)]
struct Position {
    seq: u64,
    offset: u64,
}

#[derive(Default)]
struct Row {
    events: Vec<Position>,
    pending: bool,
    context: bool,
    agent: Option<String>,
    task: bool,
    is_call: bool,
    hidden: bool,
    tool: Option<String>,
}

impl Row {
    fn record(&mut self, kind: &str, pos: Position, event: &rusqlite::Row<'_>) -> Result<()> {
        if self.events.is_empty() {
            self.agent = event.get(5)?;
        }
        match kind {
            "item_started" | "item_completed" => {
                self.pending = kind == "item_started";
                if !self.pending {
                    self.events.truncate(1);
                }
                self.task |= event.get::<_, Option<String>>(4)?.is_some();
                let item: String = event.get(6)?;
                self.is_call = matches!(item.as_str(), "tool" | "located_tool");
                self.hidden = item == "hidden";
                self.context = self.task || item == "located_tool";
            }
            "permission_requested" => {
                self.tool = event.get(4)?;
                self.pending = true;
            }
            "error" => self.context = true,
            "input_queued" | "question_asked" => self.pending = true,
            "input_handed" | "permission_resolved" | "question_answered" => self.pending = false,
            _ => {}
        }
        self.events.push(pos);
        Ok(())
    }
}

pub(super) struct Selection {
    snapshot: ConversationSnapshot,
    positions: Vec<Position>,
}

fn count_traffic(snapshot: &mut ConversationSnapshot, kind: &str) {
    match kind {
        "user_message" => snapshot.prompts += 1,
        "question_asked" => snapshot.questions += 1,
        _ => {}
    }
}

pub(super) fn full(head_seq: u64, events: Vec<Event>) -> ConversationSnapshot {
    let mut snapshot = ConversationSnapshot {
        head_seq,
        recent_from: 1,
        ..Default::default()
    };
    for event in &events {
        count_traffic(&mut snapshot, index::kind(&event.body));
    }
    snapshot.events = events;
    snapshot
}

pub(super) fn select(db: &Connection, session_id: &str, head_seq: u64) -> Result<Selection> {
    let resets = index::query_all(
        db,
        "SELECT seq FROM usage WHERE session_id = ?1 AND counter_reset ORDER BY seq",
        [session_id],
        |row| index::uint(row, 0),
    )?;
    let mut statement = db.prepare_cached(
        "SELECT seq, log_offset, kind, conversation_key, tool_item_id, agent_id, item_kind
         FROM events WHERE session_id = ?1
           AND kind NOT IN ('limits', 'tool_output_measured', 'ignored', 'compaction', 'idle_return')
         ORDER BY seq",
    )?;
    let mut events = statement.query([session_id])?;
    let mut snapshot = ConversationSnapshot {
        head_seq,
        ..Default::default()
    };
    let mut positions = Vec::new();
    let mut rows: HashMap<String, Row> = HashMap::new();
    let mut latest = HashMap::new();
    while let Some(event) = events.next()? {
        let pos = Position {
            seq: index::uint(event, 0)?,
            offset: index::uint(event, 1)?,
        };
        let kind: String = event.get(2)?;
        count_traffic(&mut snapshot, &kind);
        if let Some(key) = event.get::<_, Option<String>>(3)? {
            record_row(&mut rows, key, &kind, pos, event)?;
            continue;
        }
        match kind.as_str() {
            "context_usage" | "agent_status" | "usage" => {
                let agent: Option<String> = event.get(5)?;
                let reset =
                    kind == "usage" && (agent.is_none() || resets.binary_search(&pos.seq).is_ok());
                let key = (kind, agent);
                if reset {
                    positions.extend(latest.remove(&key));
                    positions.push(pos);
                } else {
                    latest.insert(key, pos);
                }
            }
            "plan_updated" => {
                latest.insert((kind, None), pos);
            }
            _ => positions.push(pos),
        }
    }
    positions.extend(latest.into_values());
    let groups = subagent_starts(db, session_id, &rows)?;
    snapshot.recent_from = recent_rows(rows, groups, &mut positions);
    snapshot.has_older = snapshot.recent_from > 1;
    positions.sort_unstable_by_key(|pos| pos.seq);
    Ok(Selection {
        snapshot,
        positions,
    })
}

fn record_row(
    rows: &mut HashMap<String, Row>,
    key: String,
    kind: &str,
    pos: Position,
    event: &rusqlite::Row<'_>,
) -> Result<()> {
    match kind {
        "input_withdrawn" => {
            rows.remove(&key);
        }
        "input_queued" | "input_handed" | "item_delta" if !rows.contains_key(&key) => {}
        _ => rows.entry(key).or_default().record(kind, pos, event)?,
    }
    Ok(())
}

fn subagent_starts(
    db: &Connection,
    session_id: &str,
    rows: &HashMap<String, Row>,
) -> Result<HashMap<String, u64>> {
    let agents = index::query_all(
        db,
        "SELECT a.id, a.parent_agent_id, a.spawned_seq, cause.conversation_key
         FROM agents a
         JOIN events spawn ON spawn.session_id = a.session_id AND spawn.seq = a.spawned_seq
         LEFT JOIN events cause ON cause.session_id = a.session_id AND cause.id = spawn.parent_id
         WHERE a.session_id = ?1 AND a.kind = 'subagent' ORDER BY a.spawned_seq",
        [session_id],
        |r| {
            Ok((
                r.get::<_, String>(0)?,
                r.get::<_, Option<String>>(1)?,
                index::uint(r, 2)?,
                r.get::<_, Option<String>>(3)?,
            ))
        },
    )?;
    let mut groups = HashMap::new();
    if agents.is_empty() {
        return Ok(groups);
    }
    let tasks: Vec<_> = rows.values().filter(|row| row.task).collect();
    let mut taken = HashSet::new();
    for (id, parent, spawn, cause) in agents {
        let named = cause
            .as_ref()
            .and_then(|key| rows.get(key))
            .filter(|row| row.task);
        let call = named.or_else(|| {
            tasks
                .iter()
                .copied()
                .filter(|row| {
                    let start = row.events[0].seq;
                    row.agent == parent
                        && start < spawn
                        && !taken.contains(&start)
                        && (row.pending || row.events.last().is_some_and(|end| end.seq > spawn))
                })
                .max_by_key(|row| row.events[0].seq)
        });
        let start = call.map_or(u64::MAX, |row| row.events[0].seq);
        taken.insert(start);
        groups.insert(id, start);
    }
    for row in rows.values() {
        if let Some(start) = row.agent.as_ref().and_then(|id| groups.get_mut(id)) {
            *start = (*start).min(row.events[0].seq);
        }
    }
    Ok(groups)
}

fn recent_rows(
    mut rows: HashMap<String, Row>,
    groups: HashMap<String, u64>,
    positions: &mut Vec<Position>,
) -> u64 {
    let linked: Vec<_> = rows.extract_if(|_, row| row.tool.is_some()).collect();
    for (key, row) in linked {
        let tool = row
            .tool
            .as_ref()
            .and_then(|id| rows.get_mut(&format!("item:{id}")));
        if let Some(call) = tool {
            call.events.extend(row.events);
            call.pending |= row.pending;
        } else {
            rows.insert(key, row);
        }
    }
    let mut rows: Vec<_> = rows.into_iter().collect();
    rows.sort_unstable_by_key(|(_, row)| std::cmp::Reverse(row.events[0].seq));
    let mut group_start = u64::MAX;
    let mut blocks = 0;
    let mut tool_run = false;
    let mut recent_from = 1;
    for (i, (key, row)) in rows.into_iter().enumerate() {
        let group = row.agent.as_ref().and_then(|id| groups.get(id));
        let visible = !row.hidden && group.is_none();
        let keep = i < RECENT_ROWS
            || blocks < PAGE_BLOCKS
            || (tool_run && (!visible || row.is_call))
            || row.events[0].seq >= group_start;
        if keep {
            if let Some(start) = group {
                group_start = group_start.min(*start);
            }
            if visible {
                if !tool_run || !row.is_call {
                    blocks += 1;
                }
                tool_run = row.is_call;
            }
        } else if recent_from == 1 {
            recent_from = row.events[0].seq + 1;
            tool_run = false;
        }
        if keep || row.pending || row.context || key.starts_with("dispatch:") {
            positions.extend(row.events);
        }
    }
    recent_from
}

impl Selection {
    pub fn read(self, path: &Path, session_id: &str) -> Result<ConversationSnapshot> {
        let mut events = Vec::with_capacity(self.positions.len());
        if !self.positions.is_empty() {
            let mut reader = BufReader::new(File::open(path)?);
            let mut offset = 0;
            let mut line = Vec::new();
            for pos in self.positions {
                reader.seek_relative(pos.offset as i64 - offset as i64)?;
                line.clear();
                offset = pos.offset + reader.read_until(b'\n', &mut line)? as u64;
                events.push(log::parse_line(&line, session_id, pos.seq)?);
            }
        }
        Ok(ConversationSnapshot {
            events,
            ..self.snapshot
        })
    }
}
