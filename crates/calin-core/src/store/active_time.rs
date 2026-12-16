use std::collections::HashMap;

use calin_proto::{ActiveTime, Session, SessionStatus};
use rusqlite::{Connection, params_from_iter};

use super::index::from_wire_name;
use crate::error::Result;

pub(super) enum Scope<'a> {
    All,
    Tree(&'a str),
    One(&'a str),
}

impl<'a> Scope<'a> {
    fn filter(self) -> (&'static str, Option<&'a str>) {
        match self {
            Self::All => ("", None),
            Self::Tree(root) => (
                "WHERE session_id IN (SELECT id FROM sessions WHERE root_session_id = ?1)",
                Some(root),
            ),
            Self::One(id) => ("WHERE session_id = ?1", Some(id)),
        }
    }
}

#[derive(Clone, Copy)]
struct Interval {
    start: i64,
    end: Option<i64>,
}

#[derive(Default)]
pub(super) struct Intervals {
    by_session: HashMap<String, Vec<Interval>>,
}

impl Intervals {
    pub(super) fn read(db: &Connection, scope: Scope<'_>) -> Result<Self> {
        let (filter, id) = scope.filter();
        let mut statement = db.prepare_cached(&format!(
            "SELECT session_id, ts, status FROM session_states {filter} ORDER BY session_id, seq"
        ))?;
        let mut rows = statement.query(params_from_iter(id))?;
        let mut intervals = Self::default();
        while let Some(row) = rows.next()? {
            intervals.record(row.get(0)?, row.get(1)?, from_wire_name(row, 2)?);
        }
        for spans in intervals.by_session.values_mut() {
            spans.sort_unstable_by_key(|span| span.start);
        }
        Ok(intervals)
    }

    fn record(&mut self, id: String, ts: i64, status: SessionStatus) {
        let spans = self.by_session.entry(id).or_default();
        let open = spans.last_mut().filter(|span| span.end.is_none());
        match (open, status.is_active()) {
            (Some(span), false) => span.end = Some(ts.max(span.start)),
            (None, true) => spans.push(Interval {
                start: ts,
                end: None,
            }),
            _ => {}
        }
    }

    pub(super) fn own(&self, id: &str) -> ActiveTime {
        total(self.by_session.get(id).into_iter().flatten().copied())
    }

    pub(super) fn tree(&self, root: &str, children: &[Session]) -> ActiveTime {
        if children.is_empty() {
            return self.own(root);
        }
        let mut spans = self.by_session.get(root).cloned().unwrap_or_default();
        for child in children {
            if let Some(own) = self.by_session.get(&child.id) {
                spans.extend_from_slice(own);
            }
        }
        spans.sort_unstable_by_key(|span| span.start);
        total(spans.into_iter())
    }
}

fn total(mut spans: impl Iterator<Item = Interval>) -> ActiveTime {
    let Some(mut current) = spans.next() else {
        return ActiveTime::default();
    };
    let mut time = ActiveTime::default();
    for next in spans {
        let Some(end) = current.end else { break };
        if next.start <= end {
            current.end = next.end.map(|stop| stop.max(end));
        } else {
            time.spent_ms += end - current.start;
            current = next;
        }
    }
    match current.end {
        Some(end) => time.spent_ms += end - current.start,
        None => time.running_since = Some(current.start),
    }
    time
}
