//! `GET /usage` and `GET /usage/sessions/{id}`, read from the `usage`
//! projection (integrations spec, section 1): totals, a breakdown and a
//! series over `[from, to)`, narrowed by filters.

use std::cmp::Ordering;
use std::collections::{BTreeMap, BTreeSet, HashMap, HashSet};

use calin_proto::{
    Usage, UsageAgent, UsageBucket, UsageBy, UsageGroup, UsageOption, UsageOptions, UsagePoint,
    UsageRole, UsageRow, UsageSeries, UsageSeriesKey, UsageSession, UsageTotals,
};
use jiff::ToSpan;
use jiff::civil::Date;
use rusqlite::{Connection, Row};

use super::index::{optional_uint, query_all, query_optional};
mod analytics;
use crate::clock::{TimeZone, local_date};
use crate::error::{Error, Result};

const DAY_MS: i64 = 24 * 60 * 60 * 1000;
/// The range when the request names none.
const DEFAULT_RANGE_MS: i64 = 30 * DAY_MS;
/// The longest range there is, unless it starts at 0 ("all"); a longer one
/// is cut at its start.
const MAX_RANGE_MS: i64 = 366 * DAY_MS;
/// `by=session` lists the most expensive root sessions, no more.
pub(crate) const MAX_SESSION_ROWS: usize = 200;
/// The chart names this many groups; the rest is one "Other".
const TOP_GROUPS: usize = 6;
/// Up to this many days a point of the series is a day, up to
/// [`MAX_WEEKLY_MS`] a week, beyond a month: a chart stays readable.
const MAX_DAILY_MS: i64 = 92 * DAY_MS;
const MAX_WEEKLY_MS: i64 = 400 * DAY_MS;

const NO_REPO: &str = "No repo";
const NO_ROLE: &str = "No role";
const UNKNOWN_MODEL: &str = "Unknown model";
/// A filter value for "none": no repo, no role, no model.
const NONE: &str = "~";
const OTHER_KEY: &str = "~other";
/// The one group of a series by day.
const ALL_KEY: &str = "all";

/// Which `usage` rows to keep. Values of one list are alternatives, the
/// lists are all required. An empty list keeps everything.
#[derive(Clone, Debug, Default)]
pub struct UsageFilter {
    pub repos: Vec<String>,
    pub runners: Vec<String>,
    pub models: Vec<String>,
    pub roles: Vec<String>,
}

impl UsageFilter {
    /// The values of a comma-separated query parameter.
    pub fn values(text: Option<&str>) -> Vec<String> {
        text.unwrap_or_default()
            .split(',')
            .map(str::trim)
            .filter(|value| !value.is_empty())
            .map(str::to_owned)
            .collect()
    }

    fn keeps(&self, row: &Spent) -> bool {
        let one = |wanted: &[String], value: &str| {
            wanted.is_empty()
                || wanted
                    .iter()
                    .any(|want| want == value || (want == NONE && value.is_empty()))
        };
        one(&self.repos, &row.repo)
            && one(&self.runners, &row.runner)
            && one(&self.models, row.model.as_deref().unwrap_or_default())
            && one(&self.roles, &row.role)
    }
}

/// What to add up.
#[derive(Clone, Debug)]
pub(crate) struct UsageQuery {
    /// Unix milliseconds, `from` included and `to` not. 0 means since the
    /// first record.
    pub from: i64,
    pub to: i64,
    pub by: UsageBy,
    /// Where days begin and end.
    pub zone: TimeZone,
    pub filter: UsageFilter,
}

/// The range a request asks for, after the defaults (the last 30 days up to
/// `now`) and the clamping (at most 366 days, cut at the start; `from=0`
/// is "all" and is not cut). `Invalid` when it ends before it starts or
/// starts before 1970.
pub(crate) fn resolve_range(from: Option<i64>, to: Option<i64>, now: i64) -> Result<(i64, i64)> {
    // The end is exclusive: by default it is just after now, so what was
    // reported this very millisecond is in "the last 30 days".
    let to = to.unwrap_or(now.saturating_add(1));
    let from = from.unwrap_or(to.saturating_sub(DEFAULT_RANGE_MS));
    if from < 0 || to < 0 {
        return Err(Error::Invalid(
            "from and to are Unix milliseconds and cannot be negative".to_owned(),
        ));
    }
    if from == 0 && to > 0 {
        return Ok((0, to));
    }
    if from >= to {
        return Err(Error::Invalid("from must be before to".to_owned()));
    }
    Ok((from.max(to - MAX_RANGE_MS), to))
}

#[derive(Default)]
struct Sum {
    cost_usd: f64,
    tokens_in: u64,
    tokens_out: u64,
    roots: HashSet<String>,
}

impl Sum {
    fn add(&mut self, row: &Spent) {
        self.cost_usd += row.cost_usd;
        self.tokens_in += row.tokens_in;
        self.tokens_out += row.tokens_out;
        self.roots.insert(row.root.clone());
    }

    fn totals(&self) -> UsageTotals {
        UsageTotals {
            cost_usd: self.cost_usd,
            tokens_in: self.tokens_in,
            tokens_out: self.tokens_out,
            sessions: self.roots.len() as u32,
        }
    }
}

fn sum_of<'a>(rows: impl IntoIterator<Item = &'a Spent>) -> Sum {
    let mut sum = Sum::default();
    for row in rows {
        sum.add(row);
    }
    sum
}

/// One `usage` row of the range.
struct Spent {
    ts: i64,
    session_id: String,
    agent_id: String,
    root: String,
    runner: String,
    model: Option<String>,
    /// The lead's role, empty for none.
    role: String,
    /// The session's primary repo id, empty for none.
    repo: String,
    cost_usd: f64,
    tokens_in: u64,
    tokens_out: u64,
    cache_read: Option<u64>,
    cache_write: Option<u64>,
}

impl Spent {
    fn added_something(&self) -> bool {
        self.cost_usd > 0.0 || self.tokens_in > 0 || self.tokens_out > 0
    }

    /// What a breakdown `by` groups this row under.
    fn key(&self, by: UsageBy) -> String {
        match by {
            UsageBy::Day => ALL_KEY.to_owned(),
            UsageBy::Session => self.root.clone(),
            UsageBy::Repo => self.repo.clone(),
            UsageBy::Runner => self.runner.clone(),
            UsageBy::Model => self.model.clone().unwrap_or_default(),
            UsageBy::Role => self.role.clone(),
        }
    }
}

/// The names the labels need: primary repos by session, repo names by id.
struct Names {
    primaries: HashMap<String, (String, String)>,
    repos: HashMap<String, String>,
}

impl Names {
    fn load(db: &Connection) -> Result<Self> {
        let primaries = primary_repos(db)?;
        let repos = primaries.values().cloned().collect();
        Ok(Self { primaries, repos })
    }

    fn repo(&self, key: &str) -> String {
        match self.repos.get(key) {
            Some(name) => name.clone(),
            None if key.is_empty() => NO_REPO.to_owned(),
            None => key.to_owned(),
        }
    }

    /// The text for a group of a breakdown `by`.
    fn label(&self, db: &Connection, by: UsageBy, key: &str) -> Result<String> {
        Ok(match by {
            UsageBy::Session => title(db, key)?.unwrap_or_else(|| key.to_owned()),
            UsageBy::Repo => self.repo(key),
            UsageBy::Model if key.is_empty() => UNKNOWN_MODEL.to_owned(),
            UsageBy::Role if key.is_empty() => NO_ROLE.to_owned(),
            _ => key.to_owned(),
        })
    }
}

pub(crate) fn usage(db: &Connection, query: &UsageQuery) -> Result<Usage> {
    let names = Names::load(db)?;
    let (from, to) = applied_range(db, query)?;
    let mut spent = spent(db, &names, from, to)?;
    let options = options(&spent, &names);
    spent.retain(|row| query.filter.keeps(row));
    let by = query.by;

    let bucket = bucket_for(from, to);
    let groups = grouped(&spent, |row| row.key(by));
    let rows = if by == UsageBy::Day {
        by_bucket(&spent, query, from, to, bucket)
    } else {
        labelled(db, &names, by, &groups, MAX_SESSION_ROWS)?
    };
    // "All" has no period before it to compare with.
    let (previous, previous_metrics) = if query.from == 0 {
        (None, None)
    } else {
        let before = from.saturating_sub(to - from).max(0);
        let mut earlier = self::spent(db, &names, before, from)?;
        earlier.retain(|row| query.filter.keeps(row));
        (
            Some(sum_of(&earlier).totals()),
            Some(analytics::period(db, &earlier, before, from)?.0),
        )
    };
    let (current, tasks) = analytics::period(db, &spent, from, to)?;
    Ok(Usage {
        analytics: Some(calin_proto::UsageAnalytics {
            current,
            previous: previous_metrics,
            tasks,
        }),
        from,
        to,
        by,
        totals: sum_of(&spent).totals(),
        rows,
        previous,
        series: Some(series(
            db,
            &names,
            query,
            (from, to),
            bucket,
            &spent,
            &groups,
        )?),
        options: Some(options),
    })
}

/// One task's use in the range, by role and agent.
pub(crate) fn session_usage(
    db: &Connection,
    query: &UsageQuery,
    root_id: &str,
) -> Result<UsageSession> {
    let found = query_all(
        db,
        "SELECT title, root_session_id FROM sessions WHERE id = ?1",
        [root_id],
        |row| Ok((row.get::<_, String>(0)?, row.get::<_, String>(1)?)),
    )?
    .into_iter()
    .next();
    let title = match found {
        Some((title, root)) if root == root_id => title,
        _ => return Err(Error::NotFound(root_id.to_owned())),
    };
    let names = Names::load(db)?;
    let (from, to) = applied_range(db, query)?;
    let mut spent = spent(db, &names, from, to)?;
    spent.retain(|row| row.root == root_id && query.filter.keeps(row));

    let agent_roles: HashMap<String, String> = query_all(
        db,
        "SELECT id, role FROM agents WHERE session_id IN \
         (SELECT id FROM sessions WHERE root_session_id = ?1)",
        [root_id],
        |row| Ok((row.get(0)?, row.get(1)?)),
    )?
    .into_iter()
    .collect();
    let mut roles = Vec::new();
    for (role, in_role) in group_by(&spent, |row| row.role.clone()) {
        let mut agents = Vec::new();
        for (_, mine) in group_by(in_role.iter().copied(), |row| row.agent_id.clone()) {
            // Rows are in time order: what the agent was running last.
            let last = mine[mine.len() - 1];
            agents.push(UsageAgent {
                agent_id: last.agent_id.clone(),
                session_id: last.session_id.clone(),
                session_title: self::title(db, &last.session_id)?.unwrap_or_default(),
                agent_role: agent_roles.get(&last.agent_id).cloned().unwrap_or_default(),
                runner: last.runner.clone(),
                model: last.model.clone(),
                totals: sum_of(mine.iter().copied()).totals(),
            });
        }
        agents.sort_by(|a, b| by_cost(&a.totals, &b.totals).then(a.agent_id.cmp(&b.agent_id)));
        roles.push(UsageRole {
            role,
            totals: sum_of(in_role.iter().copied()).totals(),
            agents,
        });
    }
    roles.sort_by(|a, b| by_cost(&a.totals, &b.totals).then(a.role.cmp(&b.role)));
    Ok(UsageSession {
        id: root_id.to_owned(),
        title,
        totals: sum_of(&spent).totals(),
        roles,
    })
}

/// `[from, to)` with "since the first record" (`from == 0`) made concrete.
fn applied_range(db: &Connection, query: &UsageQuery) -> Result<(i64, i64)> {
    if query.from != 0 {
        return Ok((query.from, query.to));
    }
    let first: Option<i64> = query_optional(db, "SELECT MIN(ts) FROM usage", [])?.flatten();
    let fallback = query.to.saturating_sub(DAY_MS).max(0);
    Ok((first.map_or(fallback, |ts| ts.min(query.to - 1)), query.to))
}

/// The `usage` rows of the range that added something.
fn spent(db: &Connection, names: &Names, from: i64, to: i64) -> Result<Vec<Spent>> {
    let all = query_all(
        db,
        "SELECT u.ts, u.session_id, u.agent_id, s.root_session_id, u.runner, u.model, \
         COALESCE(s.role, ''), COALESCE(u.display_cost, 0.0), u.tokens_in, u.tokens_out, u.cache_read, u.cache_write \
         FROM display_usage u JOIN sessions s ON s.id = u.session_id \
         WHERE u.ts >= ?1 AND u.ts < ?2 ORDER BY u.ts, u.session_id, u.seq",
        [from, to],
        spent_from_row,
    )?;
    // A report that added nothing is no use, and no session "used" anything by it.
    let mut spent: Vec<Spent> = all.into_iter().filter(Spent::added_something).collect();
    for row in &mut spent {
        if let Some((id, _)) = names.primaries.get(&row.session_id) {
            row.repo.clone_from(id);
        }
    }
    Ok(spent)
}

fn spent_from_row(row: &Row<'_>) -> rusqlite::Result<Spent> {
    Ok(Spent {
        ts: row.get(0)?,
        session_id: row.get(1)?,
        agent_id: row.get(2)?,
        root: row.get(3)?,
        runner: row.get(4)?,
        model: row.get(5)?,
        role: row.get(6)?,
        repo: String::new(),
        cost_usd: row.get(7)?,
        tokens_in: row.get::<_, i64>(8)?.max(0) as u64,
        tokens_out: row.get::<_, i64>(9)?.max(0) as u64,
        cache_read: optional_uint(row, 10)?,
        cache_write: optional_uint(row, 11)?,
    })
}

/// The rows split by `key`, in the order the keys first appear.
fn group_by<'a>(
    spent: impl IntoIterator<Item = &'a Spent>,
    key: impl Fn(&Spent) -> String,
) -> Vec<(String, Vec<&'a Spent>)> {
    let mut groups: Vec<(String, Vec<&Spent>)> = Vec::new();
    let mut at: HashMap<String, usize> = HashMap::new();
    for row in spent {
        let key = key(row);
        let index = *at.entry(key.clone()).or_insert_with(|| {
            groups.push((key, Vec::new()));
            groups.len() - 1
        });
        groups[index].1.push(row);
    }
    groups
}

/// The values each filter can take in the range, whatever the filters.
fn options(spent: &[Spent], names: &Names) -> UsageOptions {
    let list = |by: UsageBy, label: &dyn Fn(&str) -> String| {
        let keys: BTreeSet<String> = spent.iter().map(|row| row.key(by)).collect();
        let mut options: Vec<UsageOption> = keys
            .into_iter()
            .map(|key| UsageOption {
                label: label(&key),
                value: if key.is_empty() { NONE.to_owned() } else { key },
            })
            .collect();
        // "None" last, the rest by name.
        options.sort_by(|a, b| {
            (a.value == NONE)
                .cmp(&(b.value == NONE))
                .then_with(|| a.label.to_lowercase().cmp(&b.label.to_lowercase()))
        });
        options
    };
    UsageOptions {
        repos: list(UsageBy::Repo, &|key| names.repo(key)),
        runners: list(UsageBy::Runner, &|key| key.to_owned()),
        models: list(UsageBy::Model, &|key| {
            if key.is_empty() { UNKNOWN_MODEL } else { key }.to_owned()
        }),
        roles: list(UsageBy::Role, &|key| {
            if key.is_empty() { NO_ROLE } else { key }.to_owned()
        }),
    }
}

/// The most expensive first, then the most tokens.
fn by_cost(a: &UsageTotals, b: &UsageTotals) -> Ordering {
    let tokens = |t: &UsageTotals| t.tokens_in + t.tokens_out;
    b.cost_usd
        .total_cmp(&a.cost_usd)
        .then(tokens(b).cmp(&tokens(a)))
}

/// One row per key, the most expensive first, labelled with the key.
fn grouped(spent: &[Spent], key: impl Fn(&Spent) -> String) -> Vec<UsageRow> {
    let mut rows: Vec<UsageRow> = group_by(spent, key)
        .into_iter()
        .map(|(key, rows)| UsageRow {
            label: key.clone(),
            key,
            totals: sum_of(rows).totals(),
        })
        .collect();
    rows.sort_by(|a, b| by_cost(&a.totals, &b.totals).then(a.key.cmp(&b.key)));
    rows
}

/// The groups of a breakdown with their labels, at most `limit`.
fn labelled(
    db: &Connection,
    names: &Names,
    by: UsageBy,
    groups: &[UsageRow],
    limit: usize,
) -> Result<Vec<UsageRow>> {
    let mut rows = Vec::new();
    for group in groups.iter().take(limit) {
        rows.push(UsageRow {
            label: names.label(db, by, &group.key)?,
            ..group.clone()
        });
    }
    Ok(rows)
}

fn title(db: &Connection, session_id: &str) -> Result<Option<String>> {
    query_optional(db, "SELECT title FROM sessions WHERE id = ?1", [session_id])
}

/// How long one point of the day breakdown and of the series is.
fn bucket_for(from: i64, to: i64) -> UsageBucket {
    match to - from {
        span if span <= MAX_DAILY_MS => UsageBucket::Day,
        span if span <= MAX_WEEKLY_MS => UsageBucket::Week,
        _ => UsageBucket::Month,
    }
}

/// The first day of the bucket the day is in.
fn bucket_start(day: Date, bucket: UsageBucket) -> Date {
    match bucket {
        UsageBucket::Day => day,
        UsageBucket::Week => day
            .checked_sub(i64::from(day.weekday().to_monday_zero_offset()).days())
            .unwrap_or(day),
        UsageBucket::Month => day.first_of_month(),
    }
}

/// The first day of every bucket of the range in order, the empty ones included.
fn bucket_days(zone: &TimeZone, from: i64, to: i64, bucket: UsageBucket) -> Vec<Date> {
    let last = local_date(zone, to - 1);
    let mut day = bucket_start(local_date(zone, from), bucket);
    let mut days = Vec::new();
    while day <= last {
        days.push(day);
        let next = match bucket {
            UsageBucket::Day => day.checked_add(1.day()),
            UsageBucket::Week => day.checked_add(7.days()),
            UsageBucket::Month => day.checked_add(1.month()),
        };
        match next {
            Ok(next) => day = next,
            Err(_) => break,
        }
    }
    days
}

/// Every bucket of the range, the empty ones included.
fn by_bucket(
    spent: &[Spent],
    query: &UsageQuery,
    from: i64,
    to: i64,
    bucket: UsageBucket,
) -> Vec<UsageRow> {
    let mut sums: BTreeMap<Date, Sum> = bucket_days(&query.zone, from, to, bucket)
        .into_iter()
        .map(|day| (day, Sum::default()))
        .collect();
    for row in spent {
        let day = bucket_start(local_date(&query.zone, row.ts), bucket);
        sums.entry(day).or_default().add(row);
    }
    sums.into_iter()
        .map(|(day, sum)| UsageRow {
            key: day.to_string(),
            label: day.to_string(),
            totals: sum.totals(),
        })
        .collect()
}

/// The range over time split by the grouping: the biggest groups and the
/// rest as "Other". By day there is one group.
fn series(
    db: &Connection,
    names: &Names,
    query: &UsageQuery,
    (from, to): (i64, i64),
    bucket: UsageBucket,
    spent: &[Spent],
    groups: &[UsageRow],
) -> Result<UsageSeries> {
    let by = query.by;
    let mut keys = Vec::new();
    if by == UsageBy::Day {
        keys.push(UsageSeriesKey {
            key: ALL_KEY.to_owned(),
            label: "All".to_owned(),
            other: false,
        });
    } else {
        for group in groups.iter().take(TOP_GROUPS) {
            keys.push(UsageSeriesKey {
                key: group.key.clone(),
                label: names.label(db, by, &group.key)?,
                other: false,
            });
        }
        if groups.len() > TOP_GROUPS {
            keys.push(UsageSeriesKey {
                key: OTHER_KEY.to_owned(),
                label: "Other".to_owned(),
                other: true,
            });
        }
    }
    let named: HashSet<&str> = keys.iter().map(|key| key.key.as_str()).collect();
    let mut sums: BTreeMap<Date, HashMap<String, Sum>> = bucket_days(&query.zone, from, to, bucket)
        .into_iter()
        .map(|day| (day, HashMap::new()))
        .collect();
    for row in spent {
        let key = row.key(by);
        let key = if named.contains(key.as_str()) {
            key
        } else {
            OTHER_KEY.to_owned()
        };
        let day = bucket_start(local_date(&query.zone, row.ts), bucket);
        sums.entry(day)
            .or_default()
            .entry(key)
            .or_default()
            .add(row);
    }
    let points = sums
        .into_iter()
        .map(|(day, mut by_key)| UsagePoint {
            date: day.to_string(),
            groups: keys
                .iter()
                .filter_map(|key| {
                    let totals = by_key.remove(&key.key)?.totals();
                    Some(UsageGroup {
                        key: key.key.clone(),
                        cost_usd: totals.cost_usd,
                        tokens_in: totals.tokens_in,
                        tokens_out: totals.tokens_out,
                    })
                })
                .collect(),
        })
        .collect();
    Ok(UsageSeries {
        bucket,
        keys,
        points,
    })
}

/// By session: its primary repo's id and name.
fn primary_repos(db: &Connection) -> Result<HashMap<String, (String, String)>> {
    let mut statement = db.prepare_cached(
        "SELECT session_id, repo_id, name FROM session_repos WHERE is_primary = 1 \
         ORDER BY attached_seq DESC",
    )?;
    let mut primaries = HashMap::new();
    let rows = statement.query_map([], |row| {
        Ok((
            row.get::<_, String>(0)?,
            row.get::<_, String>(1)?,
            row.get::<_, String>(2)?,
        ))
    })?;
    // Oldest last, so the first primary a session had is the one kept.
    for row in rows {
        let (session_id, repo_id, name) = row?;
        primaries.insert(session_id, (repo_id, name));
    }
    Ok(primaries)
}
