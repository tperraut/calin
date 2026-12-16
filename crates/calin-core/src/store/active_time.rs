use std::collections::{HashMap, HashSet};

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
            let spans = intervals.by_session.entry(row.get(0)?).or_default();
            let status: SessionStatus = from_wire_name(row, 2)?;
            record(spans, row.get(1)?, status.is_active());
        }
        Ok(intervals)
    }

    pub(super) fn own(&self, id: &str) -> ActiveTime {
        total(self.by_session.get(id).into_iter().flatten())
    }

    pub(super) fn tree(
        &self,
        db: &Connection,
        root: &str,
        children: &[Session],
    ) -> Result<ActiveTime> {
        if children.is_empty() {
            return Ok(self.own(root));
        }
        let mut spans = Vec::new();
        let ids = std::iter::once(root).chain(children.iter().map(|child| child.id.as_str()));
        for own in ids.filter_map(|id| self.by_session.get(id)) {
            if own.windows(2).any(|pair| pair[0].end > Some(pair[1].start)) {
                return tree_in_event_order(db, root);
            }
            spans.extend_from_slice(own);
        }
        spans.sort_unstable_by_key(|span| span.start);
        spans.dedup_by(|next, current| {
            if current.end.is_some_and(|end| end < next.start) {
                return false;
            }
            current.end = current.end.zip(next.end).map(|(a, b)| a.max(b));
            true
        });
        Ok(total(&spans))
    }
}

fn record(spans: &mut Vec<Interval>, ts: i64, active: bool) {
    match (spans.last_mut().filter(|span| span.end.is_none()), active) {
        (Some(span), false) => span.end = Some(ts.max(span.start)),
        (None, true) => spans.push(Interval {
            start: ts,
            end: None,
        }),
        _ => {}
    }
}

fn tree_in_event_order(db: &Connection, root: &str) -> Result<ActiveTime> {
    let mut statement = db.prepare_cached(
        "SELECT s.session_id, s.ts, s.status FROM session_states s \
         JOIN events e USING (session_id, seq) \
         WHERE s.session_id IN (SELECT id FROM sessions WHERE root_session_id = ?1) \
         ORDER BY e.id",
    )?;
    let mut rows = statement.query([root])?;
    let mut active = HashSet::new();
    let mut spans = Vec::new();
    while let Some(row) = rows.next()? {
        let id: String = row.get(0)?;
        let status: SessionStatus = from_wire_name(row, 2)?;
        if status.is_active() {
            active.insert(id);
        } else {
            active.remove(&id);
        }
        record(&mut spans, row.get(1)?, !active.is_empty());
    }
    Ok(total(&spans))
}

fn total<'a>(spans: impl IntoIterator<Item = &'a Interval>) -> ActiveTime {
    let mut time = ActiveTime::default();
    for span in spans {
        time.stopped_at = span.end;
        match span.end {
            Some(end) => time.spent_ms += end - span.start,
            None => time.running_since = Some(span.start),
        }
    }
    time
}
