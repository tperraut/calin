use std::collections::{HashMap, HashSet};

use calin_proto::{TaskMetrics, TaskUsage};
use rusqlite::Connection;

use super::{MAX_SESSION_ROWS, Spent, Sum, by_cost, group_by, optional_uint, query_all, sum_of};
use crate::error::Result;

#[derive(Default)]
struct Activity {
    contexts: Vec<u64>,
    failed: bool,
    resumes: u64,
    counts: HashMap<String, u64>,
    saved: Option<(u64, u64)>,
    retrievals: Option<u64>,
}

impl Activity {
    fn record(&mut self, row: &rusqlite::Row<'_>) -> rusqlite::Result<()> {
        let kind: String = row.get(2)?;
        match kind.as_str() {
            "context" => self.contexts.extend(optional_uint(row, 3)?),
            "tool_output" | "tool_readback" => self.tool_output(
                optional_uint(row, 3)?,
                optional_uint(row, 4)?,
                kind == "tool_readback",
            ),
            _ => *self.counts.entry(kind).or_default() += 1,
        }
        Ok(())
    }

    fn tool_output(&mut self, before: Option<u64>, after: Option<u64>, retrieved: bool) {
        *self.retrievals.get_or_insert(0) += u64::from(retrieved);
        if let Some((original, delivered)) = before.zip(after) {
            let pair = self.saved.get_or_insert((0, 0));
            pair.0 += original;
            pair.1 += delivered;
        }
    }
}

fn activity(
    db: &Connection,
    rows: &[Spent],
    from: i64,
    to: i64,
) -> Result<HashMap<String, Activity>> {
    let agents: HashSet<_> = rows
        .iter()
        .map(|r| (r.session_id.as_str(), r.agent_id.as_str()))
        .collect();
    let mut sessions: HashMap<_, _> = rows
        .iter()
        .map(|r| (r.session_id.clone(), Activity::default()))
        .collect();
    let mut samples = db.prepare_cached(
        "SELECT o.session_id, COALESCE(a.parent_agent_id, o.agent_id), o.kind, o.value, o.secondary \
         FROM usage_observations o LEFT JOIN agents a ON a.id = o.agent_id AND a.session_id = o.session_id \
         WHERE o.ts >= ?1 AND o.ts < ?2 \
         UNION ALL SELECT session_id, agent_id, 'counter_reset', NULL, NULL FROM usage \
         WHERE ts >= ?1 AND ts < ?2 AND counter_reset = 1",
    )?;
    let mut samples = samples.query([from, to])?;
    while let Some(row) = samples.next()? {
        let session: String = row.get(0)?;
        let Some(stats) = sessions.get_mut(&session) else {
            continue;
        };
        let agent: Option<String> = row.get(1)?;
        if agent
            .as_deref()
            .is_some_and(|id| !agents.contains(&(session.as_str(), id)))
        {
            continue;
        }
        stats.record(row)?;
    }
    outcomes(db, &mut sessions, from, to)?;
    Ok(sessions)
}

fn outcomes(
    db: &Connection,
    sessions: &mut HashMap<String, Activity>,
    from: i64,
    to: i64,
) -> Result<()> {
    let mut changes = db.prepare_cached(
        "SELECT s.session_id, s.status, \
         (SELECT p.status FROM session_states p WHERE p.session_id = s.session_id \
          AND p.seq < s.seq ORDER BY p.seq DESC LIMIT 1) \
         FROM session_states s WHERE s.ts >= ?1 AND s.ts < ?2 \
         AND s.status IN ('failed', 'running', 'queued', 'preparing')",
    )?;
    let mut changes = changes.query([from, to])?;
    while let Some(row) = changes.next()? {
        let Some(stats) = sessions.get_mut(&row.get::<_, String>(0)?) else {
            continue;
        };
        let status: String = row.get(1)?;
        let previous: Option<String> = row.get(2)?;
        if status == "failed" {
            stats.failed = true;
        } else if matches!(
            previous.as_deref(),
            Some("review" | "failed" | "done" | "cancelled")
        ) {
            stats.resumes += 1;
        }
    }
    Ok(())
}

fn median(mut values: Vec<f64>) -> Option<f64> {
    values.sort_unstable_by(f64::total_cmp);
    let middle = values.len() / 2;
    let upper = *values.get(middle)?;
    Some(if values.len().is_multiple_of(2) {
        values[middle - 1].midpoint(upper)
    } else {
        upper
    })
}

fn metrics(rows: &[&Spent], activity: &HashMap<String, Activity>, sum: &Sum) -> TaskMetrics {
    let sessions: HashSet<_> = rows.iter().map(|r| r.session_id.as_str()).collect();
    let sessions_data = || sessions.iter().filter_map(|id| activity.get(*id));
    let contexts = || sessions_data().flat_map(|s| s.contexts.iter().copied());
    let samples = contexts().count();
    let component = |field: fn(&Spent) -> Option<u64>| {
        if sum.tokens_in == 0 {
            return None;
        }
        rows.iter()
            .filter(|r| r.tokens_in > 0)
            .map(|row| field(row))
            .sum::<Option<u64>>()
    };
    let cache_read = component(|row| row.cache_read);
    let cache_write = component(|row| row.cache_write);
    let uncached_input = cache_read
        .zip(cache_write)
        .and_then(|(read, write)| sum.tokens_in.checked_sub(read)?.checked_sub(write));
    let count = |kind: &str| {
        sessions_data()
            .filter_map(|s| s.counts.get(kind))
            .sum::<u64>()
    };
    let counter_resets = count("counter_reset");
    let known = counter_resets == 0 && !rows.is_empty() && rows.iter().all(|r| r.cost_usd > 0.0);
    let saved = sessions_data()
        .filter_map(|s| s.saved)
        .reduce(|(a, b), (c, d)| (a + c, b + d));
    TaskMetrics {
        tasks: sum.roots.len() as u64,
        sessions: sessions.len() as u64,
        tokens_in: sum.tokens_in,
        tokens_out: sum.tokens_out,
        cache_read,
        cache_write,
        uncached_input,
        cost_usd: known.then_some(sum.cost_usd),
        counter_resets,
        failed_sessions: sessions_data().filter(|s| s.failed).count() as u64,
        resumes: sessions_data().map(|s| s.resumes).sum(),
        suggestions: count("suggested"),
        accepted: count("requested"),
        declined: count("declined"),
        deferred: count("deferred"),
        completed: count("completed"),
        failed_compactions: count("failed"),
        observed: count("observed"),
        tool_bytes_before: saved.map(|pair| pair.0),
        tool_bytes_after: saved.map(|pair| pair.1),
        retrievals: sessions_data()
            .filter_map(|s| s.retrievals)
            .reduce(|a, b| a + b),
        context_mean: (samples > 0).then(|| contexts().sum::<u64>() as f64 / samples as f64),
        context_peak: contexts().max(),
        ..Default::default()
    }
}

struct Root {
    title: String,
    duration: Option<f64>,
}

fn roots(db: &Connection, to: i64) -> Result<HashMap<String, Root>> {
    Ok(query_all(db,
        "SELECT s.id, s.title, (SELECT CASE WHEN last.status IN ('review','done','failed','cancelled') \
         AND last.ts >= s.created_at THEN last.ts - s.created_at END \
         FROM session_states last WHERE last.session_id = s.id AND last.ts < ?1 \
         ORDER BY last.seq DESC LIMIT 1) FROM sessions s WHERE s.id = s.root_session_id",
        [to], |row| Ok((row.get(0)?, Root { title: row.get(1)?, duration: row.get(2)? })))?
        .into_iter().collect())
}

pub(super) fn period(
    db: &Connection,
    rows: &[Spent],
    from: i64,
    to: i64,
) -> Result<(TaskMetrics, Vec<TaskUsage>)> {
    if rows.is_empty() {
        return Ok((TaskMetrics::default(), vec![]));
    }
    let activity = activity(db, rows, from, to)?;
    let mut roots = roots(db, to)?;
    let mut summary = metrics(&rows.iter().collect::<Vec<_>>(), &activity, &sum_of(rows));
    let mut tasks = Vec::new();
    for (id, entries) in group_by(rows, |r| r.root.clone()) {
        let sum = sum_of(entries.iter().copied());
        let mut task = metrics(&entries, &activity, &sum);
        task.median_tokens = Some((task.tokens_in + task.tokens_out) as f64);
        task.median_cost_usd = task.cost_usd;
        let root = roots.remove(&id);
        task.median_duration_ms = root.as_ref().and_then(|r| r.duration);
        let title = root.map_or_else(|| id.clone(), |r| r.title);
        tasks.push((
            sum.totals(),
            TaskUsage {
                id,
                title,
                metrics: task,
            },
        ));
    }
    let middle = |field: fn(&TaskMetrics) -> Option<f64>| {
        median(
            tasks
                .iter()
                .filter_map(|(_, task)| field(&task.metrics))
                .collect(),
        )
    };
    summary.median_tokens = middle(|m| m.median_tokens);
    summary.median_duration_ms = middle(|m| m.median_duration_ms);
    summary.median_cost_usd = summary.cost_usd.and_then(|_| middle(|m| m.cost_usd));
    tasks.sort_by(|(a, left), (b, right)| by_cost(a, b).then(left.id.cmp(&right.id)));
    let tasks = tasks
        .into_iter()
        .take(MAX_SESSION_ROWS)
        .map(|(_, task)| task)
        .collect();
    Ok((summary, tasks))
}
