use std::collections::HashMap;

use calin_proto::{ConversationSnapshot, Event, EventBody, ItemContent, MessageKind, ToolKind};

use super::index;

const RECENT_ROWS: usize = 60;

#[derive(Eq, Hash, PartialEq)]
enum Key<'a> {
    User(&'a str),
    Item(&'a str),
    Question(&'a str),
    Permission(&'a str),
    Message(&'a str),
    Notice(&'a str),
}

#[derive(Default)]
struct Row<'a> {
    positions: Vec<usize>,
    pending: bool,
    context: bool,
    tool: Option<&'a str>,
}

#[derive(Default)]
struct Rows<'a>(HashMap<Key<'a>, Row<'a>>);

impl<'a> Rows<'a> {
    fn record(&mut self, pos: usize, event: &'a Event) -> bool {
        use EventBody::*;
        let row = match &event.body {
            UserMessage { .. } => self.0.entry(Key::User(&event.id)).or_default(),
            InputWithdrawn { input_id } => {
                self.0.remove(&Key::User(input_id));
                return true;
            }
            InputQueued { input_id, .. } | InputHanded { input_id } => {
                let Some(row) = self.0.get_mut(&Key::User(input_id)) else {
                    return true;
                };
                row.pending = matches!(event.body, InputQueued { .. });
                row
            }
            ItemStarted { item } | ItemCompleted { item } => {
                let row = self.0.entry(Key::Item(&item.id)).or_default();
                row.pending = matches!(event.body, ItemStarted { .. });
                if !row.pending {
                    row.positions.truncate(1);
                }
                row.context |= matches!(
                    item.content,
                    ItemContent::Tool {
                        tool_kind: ToolKind::Task,
                        ..
                    }
                );
                row
            }
            ItemDelta { item_id, .. } => {
                let Some(row) = self.0.get_mut(&Key::Item(item_id)) else {
                    return true;
                };
                row
            }
            QuestionAsked { question } => {
                let row = self.0.entry(Key::Question(&question.id)).or_default();
                row.pending = true;
                row
            }
            QuestionAnswered { question_id, .. } => {
                let row = self.0.entry(Key::Question(question_id)).or_default();
                row.pending = false;
                row
            }
            PermissionRequested { request } => {
                let row = self.0.entry(Key::Permission(&request.id)).or_default();
                row.tool = request.item_id.as_deref();
                row.pending = true;
                row
            }
            PermissionResolved { request_id, .. } => {
                let row = self.0.entry(Key::Permission(request_id)).or_default();
                row.pending = false;
                row
            }
            MessageSent { message } | MessageReceived { message } => {
                let row = self.0.entry(Key::Message(&message.id)).or_default();
                row.context |= message.kind == MessageKind::Dispatch;
                row
            }
            Error { .. } | RepoCommandsProposed { .. } | BuildFoldersFreed { .. } => {
                self.0.entry(Key::Notice(&event.id)).or_default()
            }
            _ => return false,
        };
        row.positions.push(pos);
        true
    }

    fn select(mut self, keep: &mut [bool]) -> u64 {
        let linked: Vec<_> = self.0.extract_if(|_, row| row.tool.is_some()).collect();
        for (key, row) in linked {
            if let Some(call) = row.tool.and_then(|id| self.0.get_mut(&Key::Item(id))) {
                call.positions.extend(row.positions);
                call.pending |= row.pending;
            } else {
                self.0.insert(key, row);
            }
        }
        let mut rows: Vec<_> = self.0.into_values().collect();
        rows.sort_unstable_by_key(|row| std::cmp::Reverse(row.positions[0]));
        let mut recent_from = 1;
        for (i, row) in rows.into_iter().enumerate() {
            if i < RECENT_ROWS || row.pending || row.context {
                for pos in row.positions {
                    keep[pos] = true;
                }
            } else if recent_from == 1 {
                recent_from = row.positions[0] as u64 + 2;
            }
        }
        recent_from
    }
}

pub(super) fn snapshot(head_seq: u64, events: Vec<Event>, full: bool) -> ConversationSnapshot {
    let mut result = ConversationSnapshot {
        head_seq,
        recent_from: 1,
        ..Default::default()
    };
    for event in &events {
        match event.body {
            EventBody::UserMessage { .. } => result.prompts += 1,
            EventBody::QuestionAsked { .. } => result.questions += 1,
            _ => {}
        }
    }
    result.events = if full {
        events
    } else {
        let mut keep = vec![false; events.len()];
        result.recent_from = select(&events, &mut keep);
        result.has_older = result.recent_from > 1;
        events
            .into_iter()
            .zip(keep)
            .filter_map(|(event, keep)| keep.then_some(event))
            .collect()
    };
    result
}

fn select(events: &[Event], keep: &mut [bool]) -> u64 {
    use EventBody::*;
    let mut rows = Rows::default();
    let mut latest = HashMap::new();
    let mut usage = HashMap::new();
    for (pos, event) in events.iter().enumerate() {
        let agent = event.agent_id.as_deref();
        match &event.body {
            Limits { .. }
            | ToolOutputMeasured { .. }
            | Ignored
            | Compaction { .. }
            | IdleReturn { .. } => {}
            PlanUpdated { .. } | ContextUsage { .. } | AgentStatus { .. } => {
                let owner = if matches!(event.body, PlanUpdated { .. }) {
                    None
                } else {
                    agent
                };
                latest.insert((std::mem::discriminant(&event.body), owner), pos);
            }
            Usage {
                cost_usd,
                tokens_in,
                tokens_out,
                ..
            } if agent.is_some() => {
                let now = (*cost_usd, *tokens_in, *tokens_out);
                if let Some((previous, before)) = usage.insert(agent, (pos, now))
                    && index::counter_reset(before, now)
                {
                    keep[previous] = true;
                    keep[pos] = true;
                }
            }
            _ => keep[pos] = !rows.record(pos, event),
        }
    }
    for pos in latest.into_values() {
        keep[pos] = true;
    }
    for (pos, _) in usage.into_values() {
        keep[pos] = true;
    }
    rows.select(keep)
}
