//! The usage projection and `GET /usage` (integrations spec, section 1).
//! Logs are written by hand here, so that every event has the time the
//! test needs, and indexed the way a restart indexes them.

use calin_proto::{IssueRef, UsageBucket, UsageBy, UsageRow, UsageTotals};
use jiff::civil::DateTime;

use super::*;
use crate::clock::TimeZone;
use crate::store::UsageFilter;
use crate::store::index::usage_delta;
use crate::store::usage::MAX_SESSION_ROWS;

/// Five hours behind UTC: a day here starts at 05:00 UTC.
fn zone() -> TimeZone {
    TimeZone::fixed(jiff::tz::offset(-5))
}

/// A local time of [`zone`], in Unix milliseconds.
fn local(text: &str) -> i64 {
    let local: DateTime = text.parse().unwrap();
    zone().to_timestamp(local).unwrap().as_millisecond()
}

fn spawned(agent_id: &str, session_id: &str, runner: &str, model: Option<&str>) -> EventBody {
    EventBody::AgentSpawned {
        agent: Agent {
            runner: runner.to_owned(),
            model: model.map(str::to_owned),
            ..agent(agent_id, session_id)
        },
    }
}

fn attached(session_id: &str, repo_id: &str, primary: bool) -> EventBody {
    EventBody::RepoAttached {
        repo: SessionRepo {
            id: format!("{session_id}-{repo_id}"),
            session_id: session_id.to_owned(),
            repo_id: repo_id.to_owned(),
            name: format!("{repo_id}-name"),
            mode: RepoMode::Write,
            path: format!("/work/{repo_id}"),
            branch: Some("calin/x".to_owned()),
            base_ref: Some("abc".to_owned()),
            primary,
        },
    }
}

fn totals(cost_usd: f64, tokens_in: u64, tokens_out: u64) -> EventBody {
    EventBody::Usage {
        cache_read: None,
        cache_write: None,
        cost_usd,
        tokens_in,
        tokens_out,
    }
}

fn query(from: &str, to: &str, by: UsageBy) -> UsageQuery {
    UsageQuery {
        from: local(from),
        to: local(to),
        by,
        zone: zone(),
        filter: UsageFilter::default(),
    }
}

fn row(key: &str, label: &str, cost_usd: f64, tokens: (u64, u64), sessions: u32) -> UsageRow {
    UsageRow {
        key: key.to_owned(),
        label: label.to_owned(),
        totals: UsageTotals {
            cost_usd,
            tokens_in: tokens.0,
            tokens_out: tokens.1,
            sessions,
        },
    }
}

/// Three root sessions and a child: `a` on repo `api`, its child `b` on
/// `web`, `c` without a repo, and `d`, which spent long before the range.
struct Spent {
    _dir: TempDir,
    store: Store,
    a: String,
    c: String,
}

async fn spent() -> Spent {
    let dir = TempDir::new().unwrap();
    let store = open(&dir).await;
    let planner = NewSession {
        role: Some("planner".to_owned()),
        ..new_session("a")
    };
    let a = store.create_session(planner).await.unwrap().id;
    let child = NewSession {
        role: Some("coder".to_owned()),
        dispatch: Some(Dispatch {
            parent_session_id: a.clone(),
            root_session_id: a.clone(),
            agent_id: "a1".to_owned(),
            lead_agent_id: "b1".to_owned(),
            message_id: "m1".to_owned(),
            start_points: Default::default(),
        }),
        ..new_session("b")
    };
    let b = store.create_session(child).await.unwrap().id;
    let c = store.create_session(new_session("c")).await.unwrap().id;
    let d = store.create_session(new_session("d")).await.unwrap().id;
    store.close().await;

    let home = Home::new(dir.path());
    let start = local("2026-11-10T08:00:00");
    write_log(
        &home,
        &a,
        vec![
            (start, None, spawned("a1", &a, "claude", Some("opus"))),
            (start, None, attached(&a, "api", true)),
            (start, None, attached(&a, "docs", false)),
            // Late on the 10th here, already the 11th in UTC.
            (
                local("2026-11-10T23:30:00"),
                Some("a1"),
                totals(1.0, 100, 10),
            ),
            (
                local("2026-11-11T00:30:00"),
                Some("a1"),
                totals(1.5, 150, 15),
            ),
            // Nothing new: no usage.
            (
                local("2026-11-11T01:00:00"),
                Some("a1"),
                totals(1.5, 150, 15),
            ),
            // The process started over without resuming: from zero again.
            (
                local("2026-11-11T10:00:00"),
                Some("a1"),
                totals(0.25, 20, 2),
            ),
            (
                local("2026-11-11T11:00:00"),
                Some("a1"),
                totals(0.375, 30, 3),
            ),
            // One total went down: a restart too, never negative usage.
            (local("2026-11-12T09:00:00"), Some("a1"), totals(0.5, 25, 4)),
        ],
    );
    write_log(
        &home,
        &b,
        vec![
            (start, None, spawned("b1", &b, "claude", Some("sonnet"))),
            (start, None, attached(&b, "web", true)),
            (
                local("2026-11-12T12:00:00"),
                Some("b1"),
                totals(2.0, 200, 20),
            ),
        ],
    );
    write_log(
        &home,
        &c,
        vec![
            (start, None, spawned("c1", &c, "mock", None)),
            (
                local("2026-11-12T13:00:00"),
                Some("c1"),
                totals(0.25, 40, 4),
            ),
            // At the end of the range, which it does not include.
            (
                local("2026-11-13T00:00:00"),
                Some("c1"),
                totals(0.75, 80, 8),
            ),
        ],
    );
    write_log(
        &home,
        &d,
        vec![
            (
                local("2026-10-01T08:00:00"),
                None,
                spawned("d1", &d, "claude", Some("opus")),
            ),
            (
                local("2026-10-01T09:00:00"),
                Some("d1"),
                totals(9.0, 900, 90),
            ),
        ],
    );
    let store = open(&dir).await;
    Spent {
        _dir: dir,
        store,
        a,
        c,
    }
}

const FROM: &str = "2026-11-10T00:00:00";
const TO: &str = "2026-11-13T00:00:00";

#[test]
fn a_delta_is_what_the_totals_grew_by_and_a_decrease_is_a_restart() {
    assert_eq!(usage_delta((1.0, 100, 10), (1.5, 150, 15)), (0.5, 50, 5));
    assert_eq!(usage_delta((1.0, 100, 10), (1.0, 100, 10)), (0.0, 0, 0));
    // From zero: everything is new.
    assert_eq!(usage_delta((0.0, 0, 0), (0.25, 20, 2)), (0.25, 20, 2));
    // Any total that went down means the process started over.
    assert_eq!(usage_delta((1.5, 150, 15), (0.25, 20, 2)), (0.25, 20, 2));
    assert_eq!(usage_delta((0.375, 30, 3), (0.5, 25, 4)), (0.5, 25, 4));
    assert_eq!(usage_delta((0.375, 30, 3), (0.5, 31, 2)), (0.5, 31, 2));
    assert_eq!(usage_delta((0.375, 30, 3), (0.25, 31, 4)), (0.25, 31, 4));
    // A cost rounded a hair below is not a restart.
    let (cost, tokens_in, _) = usage_delta((0.3, 10, 1), (0.3 - 1e-12, 12, 1));
    assert_eq!((cost, tokens_in), (0.0, 2));
}

#[tokio::test]
async fn session_and_agent_show_the_same_lifetime_spend_as_the_report_after_restarts() {
    let data = spent().await;
    let detail = data.store.session(&data.a).await.unwrap();
    let agent = &detail.agents[0];
    let report = data
        .store
        .session_usage(filtered("role", "planner"), data.a.clone())
        .await
        .unwrap();
    assert_eq!(
        (report.totals.tokens_in, report.totals.tokens_out),
        (205, 22)
    );
    assert_eq!(agent.tokens_in, report.totals.tokens_in);
    assert_eq!(agent.tokens_out, report.totals.tokens_out);
    assert_eq!(agent.cost_usd, report.totals.cost_usd);
    let session = detail.session.usage.unwrap();
    assert_eq!(session.tokens, 227);
    assert_eq!(session.cost_usd, 2.375);
}

#[tokio::test]
async fn analytics_counts_distinct_roots_and_preserves_filter_and_period_boundaries() {
    let data = spent().await;
    let report = data
        .store
        .usage(query(FROM, TO, UsageBy::Day))
        .await
        .unwrap();
    let analytics = report.analytics.unwrap();
    assert_eq!(analytics.current.tasks, 2);
    assert_eq!(analytics.current.sessions, 3);
    assert_eq!(analytics.current.tokens_in, 445);
    assert_eq!(analytics.current.median_tokens, Some(245.5));
    assert_eq!(analytics.current.counter_resets, 2);
    assert_eq!(analytics.current.cost_usd, None);
    assert_eq!(analytics.current.cache_read, None);
    assert_eq!(analytics.current.context_peak, None);
    assert_eq!(analytics.tasks.len(), 2);
    let task = analytics
        .tasks
        .iter()
        .find(|task| task.id == data.a)
        .unwrap();
    assert_eq!(task.metrics.tokens_in, 405);
    assert_eq!(task.metrics.sessions, 2);
    let filtered = data
        .store
        .usage(filtered("role", "coder"))
        .await
        .unwrap()
        .analytics
        .unwrap();
    assert_eq!(filtered.current.sessions, 1);
    assert_eq!(filtered.current.tokens_in, 200);
    assert_eq!(filtered.current.median_cost_usd, Some(2.0));
    assert_eq!(filtered.tasks[0].id, data.a);
    let report = data
        .store
        .usage(query("2026-11-11T00:00:00", TO, UsageBy::Day))
        .await
        .unwrap();
    let previous = report.analytics.unwrap().previous.unwrap();
    assert_eq!(previous.tokens_in, 100);
    assert_eq!(previous.median_tokens, Some(110.0));
}

#[tokio::test]
async fn codex_estimates_follow_model_and_cache_deltas_without_spending_the_budget() {
    let dir = TempDir::new().unwrap();
    let store = open(&dir).await;
    let id = store.create_session(new_session("task")).await.unwrap().id;
    store.close().await;
    let at = local(FROM);
    let usage = |n: u64| EventBody::Usage {
        cost_usd: 0.0,
        tokens_in: 100_000 * n,
        tokens_out: 10_000 * n,
        cache_read: Some(50_000 * n),
        cache_write: Some(10_000 * n),
    };
    write_log(
        &Home::new(dir.path()),
        &id,
        vec![
            (at, None, spawned("a", &id, "codex", Some("first"))),
            (at, Some("a"), usage(1)),
            (
                at + 1,
                Some("a"),
                EventBody::AgentSession {
                    native_session_id: "resume".into(),
                    model: Some("second".into()),
                },
            ),
            (at + 2, Some("a"), usage(1)),
            (at + 3, Some("a"), usage(2)),
        ],
    );
    let store = open(&dir).await;
    let range = query(FROM, TO, UsageBy::Session);
    let unpriced = store
        .usage(range.clone())
        .await
        .unwrap()
        .analytics
        .unwrap()
        .current;
    assert_eq!((unpriced.cost_usd, unpriced.tokens_in), (None, 200_000));
    let partial = br#"{"openai":{"models":{
        "first":{"cost":{"input":2,"cache_read":1,"cache_write":3,"output":9}}
    }}}"#;
    store.set_model_prices(partial.to_vec()).await.unwrap();
    assert_eq!(store.team(&id).await.unwrap()[0].cost_usd, 0.0);
    let catalog = br#"{"openai":{"models":{
        "first":{"cost":{"input":2,"cache_read":1,"cache_write":3,"output":9}},
        "second":{"cost":{"input":4,"cache_read":2,"cache_write":6,"output":18}}
    }}}"#;
    store.set_model_prices(catalog.to_vec()).await.unwrap();
    assert!(store.set_model_prices(b"{}".to_vec()).await.is_err());
    let report = store.usage(range.clone()).await.unwrap();
    assert_eq!(report.analytics.unwrap().current.cost_usd, Some(0.75));
    assert_eq!(
        store
            .session_usage(range, id.clone())
            .await
            .unwrap()
            .totals
            .cost_usd,
        0.75
    );
    assert_eq!(store.team(&id).await.unwrap()[0].cost_usd, 0.75);
    assert_eq!(store.tree_cost(&id).await.unwrap(), 0.0);
}

#[tokio::test]
async fn estimates_require_positive_base_rates_but_allow_free_cache_tokens() {
    let dir = TempDir::new().unwrap();
    let store = open(&dir).await;
    for (input, output, read, write, valid) in [
        (0, 1, 1, 1, false),
        (1, 0, 1, 1, false),
        (1, 1, -1, 1, false),
        (1, 1, 1, -1, false),
        (1, 1, 0, 0, true),
    ] {
        let catalog = serde_json::json!({"openai":{"models":{"base":{"cost":{
            "input":input, "output":output, "cache_read":read, "cache_write":write
        }}}}});
        let result = store
            .set_model_prices(catalog.to_string().into_bytes())
            .await;
        assert_eq!(result.is_ok(), valid, "{catalog}");
    }
}

#[tokio::test]
async fn estimates_need_rates_only_for_tokens_used_and_never_replace_reported_costs() {
    let dir = TempDir::new().unwrap();
    let store = open(&dir).await;
    let id = store.create_session(new_session("task")).await.unwrap().id;
    let catalog = br#"{"openai":{"models":{
        "base":{"cost":{"input":2,"output":8}},
        "invalid":{"cost":{"input":-1,"output":8}}
    }},"anthropic":{"models":{"opus":{"cost":{"input":4,"output":20}}}}}"#;
    store.set_model_prices(catalog.to_vec()).await.unwrap();
    for (agent, runner, model, cached, reported, expected) in [
        ("uncached", "codex", "base", Some(0), 0.0, 1.0),
        ("read", "codex", "base", Some(100), 0.0, 0.0),
        ("missing", "codex", "base", None, 0.0, 0.0),
        ("invalid", "codex", "invalid", Some(0), 0.0, 0.0),
        ("reported", "codex", "base", Some(0), 0.25, 0.25),
        ("other", "mock", "base", Some(0), 0.0, 0.0),
        ("claude", "claude", "opus", Some(0), 0.0, 0.0),
    ] {
        store
            .append(
                &id,
                EventDraft::new(spawned(agent, &id, runner, Some(model))),
            )
            .await
            .unwrap();
        let usage = EventBody::Usage {
            cost_usd: reported,
            tokens_in: 100_000,
            tokens_out: 100_000,
            cache_read: cached,
            cache_write: None,
        };
        store
            .append(&id, EventDraft::new(usage).agent(agent))
            .await
            .unwrap();
        let mut range = query(FROM, TO, UsageBy::Session);
        range.from = 0;
        range.to = i64::MAX;
        let detail = store.session_usage(range, id.clone()).await.unwrap();
        let row = detail
            .roles
            .iter()
            .flat_map(|role| &role.agents)
            .find(|row| row.agent_id == agent)
            .unwrap();
        assert_eq!(row.totals.cost_usd, expected, "{agent}");
    }
}

#[tokio::test]
async fn analytics_counts_cache_deltas_and_context_samples_once() {
    let dir = TempDir::new().unwrap();
    let store = open(&dir).await;
    let id = store.create_session(new_session("task")).await.unwrap().id;
    store.close().await;
    let start = local(FROM);
    let reading = |n: u64| EventBody::Usage {
        cost_usd: n as f64,
        tokens_in: n * 100,
        tokens_out: n * 10,
        cache_read: Some(n * 70),
        cache_write: Some(n * 5),
    };
    let context = |used_tokens| EventBody::ContextUsage {
        used_tokens,
        max_tokens: 1000,
        categories: vec![],
        details: vec![],
        estimated: false,
    };
    write_log(
        &Home::new(dir.path()),
        &id,
        vec![
            (start, None, spawned("a", &id, "claude", None)),
            (start, Some("a"), reading(1)),
            (start + 1, Some("a"), context(400)),
            (start + 2, Some("a"), reading(1)),
            (start + 3, Some("a"), context(600)),
            (start + 4, Some("a"), reading(3)),
            (start + 5, Some("a"), context(u64::MAX)),
        ],
    );
    let store = open(&dir).await;
    let mut range = query(FROM, TO, UsageBy::Session);
    let all = store
        .usage(range.clone())
        .await
        .unwrap()
        .analytics
        .unwrap()
        .current;
    assert_eq!(
        (all.cache_read, all.cache_write, all.uncached_input),
        (Some(210), Some(15), Some(75))
    );
    assert_eq!(
        (all.context_mean, all.context_peak),
        (Some(500.0), Some(600))
    );
    range.from = start + 2;
    let later = store.usage(range).await.unwrap().analytics.unwrap().current;
    assert_eq!(
        (later.cache_read, later.cache_write, later.uncached_input),
        (Some(140), Some(10), Some(50))
    );
    assert_eq!(later.context_mean, Some(600.0));
}

#[tokio::test]
async fn mixed_provider_cost_is_unavailable_without_hiding_tokens_or_known_costs() {
    let dir = TempDir::new().unwrap();
    let store = open(&dir).await;
    let first = store
        .create_session(new_session("priced"))
        .await
        .unwrap()
        .id;
    let second = store
        .create_session(new_session("unpriced"))
        .await
        .unwrap()
        .id;
    store.close().await;
    let home = Home::new(dir.path());
    let start = local(FROM);
    for (id, runner, cost) in [(&first, "claude", 1.0), (&second, "codex", 0.0)] {
        write_log(
            &home,
            id,
            vec![
                (start - 2, None, spawned("a", id, runner, None)),
                (start - 1, Some("a"), totals(cost, 50, 5)),
                (start, Some("a"), totals(cost * 2.0, 110, 15)),
            ],
        );
    }
    let store = open(&dir).await;
    let report = store
        .usage(query(FROM, TO, UsageBy::Session))
        .await
        .unwrap();
    let analytics = report.analytics.unwrap();
    assert_eq!(analytics.current.cost_usd, None);
    assert_eq!(analytics.current.median_cost_usd, None);
    assert_eq!(analytics.current.tokens_in, 120);
    assert_eq!(analytics.current.median_tokens, Some(70.0));
    assert_eq!(analytics.previous.unwrap().tokens_in, 100);
    assert_eq!(analytics.tasks[0].metrics.cost_usd, Some(1.0));
    assert_eq!(analytics.tasks[1].metrics.cost_usd, None);
    let priced = store.usage(filtered("runner", "claude")).await.unwrap();
    assert_eq!(priced.analytics.unwrap().current.cost_usd, Some(1.0));
}

#[tokio::test]
async fn saved_tool_metrics_pair_only_byte_counts_and_include_subagent_reads() {
    use calin_proto::{OutputBound, OutputBoundKind, SizeUnit};
    let dir = TempDir::new().unwrap();
    let store = open(&dir).await;
    let id = store.create_session(new_session("task")).await.unwrap().id;
    store.close().await;
    let at = local(FROM);
    let mut events = vec![
        (at, None, spawned("a", &id, "claude", None)),
        (
            at,
            None,
            EventBody::AgentSpawned {
                agent: Agent {
                    parent_agent_id: Some("a".into()),
                    ..agent("b", &id)
                },
            },
        ),
        (at, Some("a"), totals(0.25, 30, 2)),
    ];
    for (item, tool, unit, kind, delivered) in [
        ("one", "Bash", SizeUnit::Bytes, OutputBoundKind::Saved, 30),
        (
            "two",
            "mcp__test",
            SizeUnit::Chars,
            OutputBoundKind::Saved,
            80,
        ),
        (
            "three",
            "Read",
            SizeUnit::Tokens,
            OutputBoundKind::Refused,
            100,
        ),
    ] {
        events.push((
            at,
            Some("b"),
            EventBody::ToolOutputMeasured {
                item_id: item.into(),
                tool: tool.into(),
                model_bytes: delivered,
                bound: Some(OutputBound {
                    kind,
                    unit,
                    full: 8_000,
                }),
                reads_back: None,
            },
        ));
    }
    events.push((
        at,
        Some("b"),
        EventBody::ToolOutputMeasured {
            item_id: "four".into(),
            tool: "Read".into(),
            model_bytes: 90,
            bound: None,
            reads_back: Some("one".into()),
        },
    ));
    write_log(&Home::new(dir.path()), &id, events);
    let store = open(&dir).await;
    let metrics = store
        .usage(query(FROM, TO, UsageBy::Session))
        .await
        .unwrap()
        .analytics
        .unwrap()
        .current;
    assert_eq!(
        (
            metrics.tool_bytes_before,
            metrics.tool_bytes_after,
            metrics.retrievals
        ),
        (Some(8_000), Some(30), Some(1))
    );
}

#[tokio::test]
async fn compaction_reports_distinguish_decisions_from_confirmed_outcomes() {
    use calin_proto::CompactionAction::*;
    let dir = TempDir::new().unwrap();
    let store = open(&dir).await;
    let id = store.create_session(new_session("task")).await.unwrap().id;
    store.close().await;
    let at = local(FROM);
    let mut events = vec![
        (at, None, spawned("a", &id, "claude", None)),
        (at, Some("a"), totals(0.25, 30, 2)),
    ];
    for action in [
        Suggested, Deferred, Requested, Completed, Suggested, Declined, Suggested, Requested,
        Failed, Observed,
    ] {
        events.push((
            at,
            Some("a"),
            EventBody::Compaction {
                action,
                context: None,
            },
        ));
    }
    write_log(&Home::new(dir.path()), &id, events);
    let store = open(&dir).await;
    let metrics = store
        .usage(query(FROM, TO, UsageBy::Session))
        .await
        .unwrap()
        .analytics
        .unwrap()
        .current;
    assert_eq!(
        (
            metrics.suggestions,
            metrics.accepted,
            metrics.deferred,
            metrics.declined
        ),
        (3, 2, 1, 1)
    );
    assert_eq!(
        (
            metrics.completed,
            metrics.failed_compactions,
            metrics.observed
        ),
        (1, 1, 1)
    );
    assert_eq!(metrics.failed_sessions, 0);
}

#[tokio::test]
async fn zero_reset_and_return_from_failure_are_independent_events() {
    let dir = TempDir::new().unwrap();
    let store = open(&dir).await;
    let task = store.create_session(new_session("task")).await.unwrap();
    store.close().await;
    let start = task.created_at;
    let state = |status| EventBody::SessionStatus {
        status,
        reason: None,
    };
    write_log(
        &Home::new(dir.path()),
        &task.id,
        vec![
            (start, None, spawned("a", &task.id, "claude", None)),
            (start, Some("a"), totals(0.25, 30, 2)),
            (start + 1, None, state(SessionStatus::Failed)),
            (start + 2, None, state(SessionStatus::Queued)),
            (start + 3, None, state(SessionStatus::Running)),
            (start + 4, Some("a"), totals(0.0, 0, 0)),
            (start + 5, Some("a"), totals(0.5, 70, 5)),
            (start + 6, None, state(SessionStatus::Review)),
        ],
    );
    let store = open(&dir).await;
    let mut range = query(FROM, TO, UsageBy::Session);
    range.from = start;
    range.to = start + 7;
    let metrics = store.usage(range).await.unwrap().analytics.unwrap().current;
    assert_eq!(metrics.counter_resets, 1);
    assert_eq!(metrics.failed_sessions, 1);
    assert_eq!(metrics.resumes, 1);
    assert_eq!(metrics.cost_usd, None);
    assert_eq!(metrics.tokens_in, 100);
    assert_eq!(metrics.median_duration_ms, Some(6.0));
}

#[tokio::test]
async fn usage_by_day_has_every_local_day_of_the_range() {
    let spent = spent().await;
    let usage = spent
        .store
        .usage(query(FROM, "2026-11-16T00:00:00", UsageBy::Day))
        .await
        .unwrap();
    assert_eq!(usage.from, local(FROM));
    assert_eq!(usage.by, UsageBy::Day);
    assert_eq!(
        usage.rows,
        [
            row("2026-11-10", "2026-11-10", 1.0, (100, 10), 1),
            row("2026-11-11", "2026-11-11", 0.875, (80, 8), 1),
            // The child's usage counts for its root, `a`.
            row("2026-11-12", "2026-11-12", 2.75, (265, 28), 2),
            // `c`'s report at midnight on the 13th is inside this longer range.
            row("2026-11-13", "2026-11-13", 0.5, (40, 4), 1),
            row("2026-11-14", "2026-11-14", 0.0, (0, 0), 0),
            row("2026-11-15", "2026-11-15", 0.0, (0, 0), 0),
        ]
    );
    // `to` is not part of the range.
    let usage = spent
        .store
        .usage(query(FROM, TO, UsageBy::Day))
        .await
        .unwrap();
    assert_eq!(usage.rows.len(), 3);
    assert_eq!(
        usage.totals,
        UsageTotals {
            cost_usd: 4.625,
            tokens_in: 445,
            tokens_out: 46,
            sessions: 2,
        }
    );
    // In UTC the same events fall on other days.
    let mut utc = query(FROM, TO, UsageBy::Day);
    utc.zone = TimeZone::UTC;
    let rows = spent.store.usage(utc).await.unwrap().rows;
    let days: Vec<(&str, f64)> = rows
        .iter()
        .map(|r| (r.key.as_str(), r.totals.cost_usd))
        .collect();
    assert_eq!(
        days,
        [
            ("2026-11-10", 0.0),
            ("2026-11-11", 1.875),
            ("2026-11-12", 2.75),
            ("2026-11-13", 0.0)
        ]
    );
}

#[tokio::test]
async fn usage_by_session_repo_runner_and_model() {
    let spent = spent().await;
    let by = |by| spent.store.usage(query(FROM, TO, by));
    assert_eq!(
        by(UsageBy::Session).await.unwrap().rows,
        [
            row(&spent.a, "title of a", 4.375, (405, 42), 1),
            row(&spent.c, "title of c", 0.25, (40, 4), 1),
        ]
    );
    assert_eq!(
        by(UsageBy::Repo).await.unwrap().rows,
        [
            row("api", "api-name", 2.375, (205, 22), 1),
            row("web", "web-name", 2.0, (200, 20), 1),
            row("", "No repo", 0.25, (40, 4), 1),
        ]
    );
    assert_eq!(
        by(UsageBy::Runner).await.unwrap().rows,
        [
            row("claude", "claude", 4.375, (405, 42), 1),
            row("mock", "mock", 0.25, (40, 4), 1),
        ]
    );
    assert_eq!(
        by(UsageBy::Model).await.unwrap().rows,
        [
            row("opus", "opus", 2.375, (205, 22), 1),
            row("sonnet", "sonnet", 2.0, (200, 20), 1),
            row("", "Unknown model", 0.25, (40, 4), 1),
        ]
    );
    // Totals do not depend on the breakdown.
    for which in [
        UsageBy::Session,
        UsageBy::Repo,
        UsageBy::Runner,
        UsageBy::Model,
    ] {
        assert_eq!(by(which).await.unwrap().totals.cost_usd, 4.625);
    }
}

#[tokio::test]
async fn conversation_keeps_usage_on_both_sides_of_counter_resets_after_reindexing() {
    let dir = TempDir::new().unwrap();
    let store = open(&dir).await;
    let id = store.create_session(new_session("p")).await.unwrap().id;
    store.close().await;
    let sample = |n| totals(0.0, n, 0);
    write_log(
        &Home::new(dir.path()),
        &id,
        vec![
            (1, Some("a"), sample(20)),
            (2, Some("a"), sample(30)),
            (3, Some("b"), sample(40)),
            (4, Some("a"), sample(1)),
            (5, Some("a"), sample(2)),
            (6, Some("a"), sample(50)),
        ],
    );
    let store = open(&dir).await;
    let snap = store.conversation(&id, false).await.unwrap();
    let seq: Vec<_> = snap.events.iter().map(|event| event.seq).collect();
    assert_eq!(seq, [2, 3, 4, 6]);
    assert!(!snap.has_older);
}

#[tokio::test]
async fn usage_is_the_same_after_a_reindex() {
    let spent = spent().await;
    let all = [
        UsageBy::Day,
        UsageBy::Session,
        UsageBy::Repo,
        UsageBy::Runner,
        UsageBy::Model,
    ];
    let mut before = Vec::new();
    for by in all {
        before.push(spent.store.usage(query(FROM, TO, by)).await.unwrap());
    }
    let home = spent.store.home().clone();
    spent.store.close().await;
    std::fs::remove_file(home.db_path()).unwrap();
    let reopened = Store::open(home).await.unwrap();
    for (by, before) in all.into_iter().zip(before) {
        assert_eq!(
            reopened.usage(query(FROM, TO, by)).await.unwrap(),
            before,
            "{by:?}"
        );
    }
}

#[tokio::test]
async fn by_session_lists_the_200_most_expensive_roots() {
    let dir = TempDir::new().unwrap();
    let store = open(&dir).await;
    let mut ids = Vec::new();
    for n in 0..MAX_SESSION_ROWS + 5 {
        ids.push(
            store
                .create_session(new_session(&format!("s{n}")))
                .await
                .unwrap()
                .id,
        );
    }
    store.close().await;
    let home = Home::new(dir.path());
    let at = local("2026-11-11T12:00:00");
    for (n, id) in ids.iter().enumerate() {
        let lines = vec![
            (at, None, spawned("lead", id, "mock", None)),
            (at, Some("lead"), totals(0.25 * (n + 1) as f64, 1, 1)),
        ];
        write_log(&home, id, lines);
    }
    let store = open(&dir).await;
    let usage = store
        .usage(query(FROM, TO, UsageBy::Session))
        .await
        .unwrap();
    assert_eq!(usage.rows.len(), MAX_SESSION_ROWS);
    let analytics = usage.analytics.as_ref().unwrap();
    assert_eq!(analytics.current.tasks as usize, MAX_SESSION_ROWS + 5);
    assert!(
        analytics
            .tasks
            .iter()
            .map(|task| &task.id)
            .eq(usage.rows.iter().map(|row| &row.key))
    );
    assert_eq!(usage.rows[0].key, ids[ids.len() - 1]);
    let costs: Vec<f64> = usage.rows.iter().map(|row| row.totals.cost_usd).collect();
    assert!(costs.windows(2).all(|pair| pair[0] > pair[1]));
    // The cheapest five are left out of the rows, not of the totals.
    assert_eq!(usage.totals.sessions as usize, MAX_SESSION_ROWS + 5);
    assert!(!usage.rows.iter().any(|row| ids[..5].contains(&row.key)));
}

#[tokio::test]
async fn a_report_that_added_nothing_counts_for_nothing_and_a_cost_tie_goes_to_tokens() {
    let dir = TempDir::new().unwrap();
    let store = open(&dir).await;
    let mut ids = Vec::new();
    for name in ["idle", "in", "out", "paid", "busy"] {
        ids.push(store.create_session(new_session(name)).await.unwrap().id);
    }
    store.close().await;
    let home = Home::new(dir.path());
    let at = local("2026-11-11T12:00:00");
    // The first report of each agent: what it added is what it reports.
    let reports = [
        (0.0, 0, 0),
        (0.0, 1, 0),
        (0.0, 0, 1),
        (0.5, 0, 0),
        (0.0, 2, 0),
    ];
    for (id, (cost_usd, tokens_in, tokens_out)) in ids.iter().zip(reports) {
        let lines = vec![
            (at, None, spawned("lead", id, "mock", None)),
            (at, Some("lead"), totals(cost_usd, tokens_in, tokens_out)),
        ];
        write_log(&home, id, lines);
    }
    let store = open(&dir).await;
    let usage = store
        .usage(query(FROM, TO, UsageBy::Session))
        .await
        .unwrap();
    // `idle` reported, but nothing: it used nothing.
    assert_eq!(
        usage.totals,
        UsageTotals {
            cost_usd: 0.5,
            tokens_in: 3,
            tokens_out: 1,
            sessions: 4,
        }
    );
    assert_eq!(
        usage.rows,
        [
            row(&ids[3], "title of paid", 0.5, (0, 0), 1),
            // The same cost: the most tokens first, then by id.
            row(&ids[4], "title of busy", 0.0, (2, 0), 1),
            row(&ids[1], "title of in", 0.0, (1, 0), 1),
            row(&ids[2], "title of out", 0.0, (0, 1), 1),
        ]
    );
}

#[tokio::test]
async fn usage_of_an_agent_the_log_never_announced_is_all_new_on_the_sessions_runner() {
    let dir = TempDir::new().unwrap();
    let store = open(&dir).await;
    let id = store.create_session(new_session("ghost")).await.unwrap().id;
    store.close().await;
    let home = Home::new(dir.path());
    let at = local("2026-11-11T10:00:00");
    write_log(&home, &id, vec![(at, Some("ghost"), totals(0.5, 50, 5))]);

    let store = Store::open(home).await.unwrap();
    let by = |by| store.usage(query(FROM, TO, by));
    assert_eq!(
        by(UsageBy::Runner).await.unwrap().rows,
        [row("mock", "mock", 0.5, (50, 5), 1)]
    );
    assert_eq!(
        by(UsageBy::Model).await.unwrap().rows,
        [row("", "Unknown model", 0.5, (50, 5), 1)]
    );
}

#[tokio::test]
async fn an_agent_the_log_never_announced_is_counted_by_what_its_totals_grew() {
    let dir = TempDir::new().unwrap();
    let store = open(&dir).await;
    let id = store.create_session(new_session("ghost")).await.unwrap().id;
    store.close().await;
    let home = Home::new(dir.path());
    let at = local("2026-11-11T10:00:00");
    write_log(
        &home,
        &id,
        vec![
            (at, Some("ghost"), totals(0.5, 50, 5)),
            (at + 1_000, Some("ghost"), totals(0.75, 80, 8)),
        ],
    );

    let store = Store::open(home).await.unwrap();
    let usage = store.usage(query(FROM, TO, UsageBy::Runner)).await.unwrap();
    // Totals are cumulative per agent: the second report adds what grew.
    assert_eq!(usage.rows, [row("mock", "mock", 0.75, (80, 8), 1)]);
}

#[tokio::test]
async fn the_default_range_includes_what_was_spent_just_now() {
    let spent = spent().await;
    // The moment `d` reported its usage.
    let now = local("2026-10-01T09:00:00");
    let (from, to) = resolve_range(None, None, now).unwrap();
    let query = UsageQuery {
        from,
        to,
        by: UsageBy::Runner,
        zone: zone(),
        filter: UsageFilter::default(),
    };
    let usage = spent.store.usage(query).await.unwrap();
    assert_eq!(usage.totals.sessions, 1);
    assert_eq!((usage.totals.tokens_in, usage.totals.tokens_out), (900, 90));
}

#[test]
fn the_range_defaults_to_30_days_and_is_cut_to_366() {
    const DAY: i64 = 24 * 60 * 60 * 1000;
    let now = 1_800_000_000_000;
    assert_eq!(
        resolve_range(None, None, now).unwrap(),
        (now + 1 - 30 * DAY, now + 1)
    );
    assert_eq!(
        resolve_range(Some(now - DAY), None, now).unwrap(),
        (now - DAY, now + 1)
    );
    assert_eq!(
        resolve_range(None, Some(now - 10 * DAY), now).unwrap(),
        (now - 40 * DAY, now - 10 * DAY)
    );
    // Longer than 366 days: cut at the start.
    assert_eq!(
        resolve_range(Some(1), Some(now), now).unwrap(),
        (now - 366 * DAY, now)
    );
    // `from=0` is "all": not cut.
    assert_eq!(resolve_range(Some(0), Some(now), now).unwrap(), (0, now));
    assert_eq!(
        resolve_range(Some(now - 366 * DAY), Some(now), now).unwrap(),
        (now - 366 * DAY, now)
    );
    // In the future is fine; backwards, empty or negative is not.
    assert!(resolve_range(Some(now), Some(now + DAY), now).is_ok());
    for (from, to) in [
        (Some(now), Some(now)),
        (Some(now), Some(now - 1)),
        (Some(-1), None),
    ] {
        let err = resolve_range(from, to, now).unwrap_err();
        assert!(matches!(err, Error::Invalid(_)), "{from:?} {to:?}: {err:?}");
    }
}

#[tokio::test]
async fn the_issue_and_the_automation_of_a_session_survive_a_reindex() {
    let dir = TempDir::new().unwrap();
    let store = open(&dir).await;
    let issue = IssueRef {
        repo_id: "api".to_owned(),
        number: 12,
        title: "Login fails".to_owned(),
        url: "https://github.com/acme/api/issues/12".to_owned(),
    };
    let created = store
        .create_session(NewSession {
            issue: Some(issue.clone()),
            context: Some("the issue's text".to_owned()),
            automation_id: Some("auto-1".to_owned()),
            branches: Default::default(),
            ..new_session("from an issue")
        })
        .await
        .unwrap();
    assert_eq!(created.issue.as_ref(), Some(&issue));
    assert_eq!(created.automation_id.as_deref(), Some("auto-1"));
    store.close().await;
    std::fs::remove_file(store.home().db_path()).unwrap();

    let reopened = open(&dir).await;
    let session = reopened.session(&created.id).await.unwrap().session;
    assert_eq!(session.issue, Some(issue));
    assert_eq!(session.automation_id.as_deref(), Some("auto-1"));
    let setup = reopened.setup(&created.id).await.unwrap();
    assert_eq!(setup.context.as_deref(), Some("the issue's text"));
    assert_eq!(reopened.sessions().await.unwrap()[0], session);
}

fn filtered(filter: &str, value: &str) -> UsageQuery {
    let list = vec![value.to_owned()];
    let mut query = query(FROM, TO, UsageBy::Day);
    match filter {
        "repo" => query.filter.repos = list,
        "runner" => query.filter.runners = list,
        "model" => query.filter.models = list,
        _ => query.filter.roles = list,
    }
    query
}

async fn cost(spent: &Spent, query: UsageQuery) -> f64 {
    spent.store.usage(query).await.unwrap().totals.cost_usd
}

#[tokio::test]
async fn each_filter_alone_keeps_what_matches_and_none_is_a_value() {
    let spent = spent().await;
    for (filter, value, expected) in [
        ("runner", "claude", 4.375),
        ("runner", "mock", 0.25),
        ("repo", "web", 2.0),
        ("repo", "~", 0.25),
        ("model", "opus", 2.375),
        ("model", "~", 0.25),
        ("role", "coder", 2.0),
        ("role", "planner", 2.375),
        ("role", "~", 0.25),
        ("role", "nobody", 0.0),
    ] {
        assert_eq!(
            cost(&spent, filtered(filter, value)).await,
            expected,
            "{filter}={value}"
        );
    }
}

#[tokio::test]
async fn values_of_a_filter_are_alternatives_and_filters_are_combined() {
    let spent = spent().await;
    let mut query = query(FROM, TO, UsageBy::Day);
    query.filter.runners = vec!["claude".to_owned(), "mock".to_owned()];
    assert_eq!(cost(&spent, query.clone()).await, 4.625);
    query.filter.roles = vec!["planner".to_owned(), "~".to_owned()];
    assert_eq!(cost(&spent, query.clone()).await, 2.625);
    query.filter.runners = vec!["mock".to_owned()];
    query.filter.roles = vec!["planner".to_owned()];
    let usage = spent.store.usage(query).await.unwrap();
    assert_eq!(usage.totals, UsageTotals::default());
    // What the filters offer does not shrink with them.
    let options = usage.options.unwrap();
    let values = |list: &[calin_proto::UsageOption]| -> Vec<String> {
        list.iter()
            .map(|o| format!("{}:{}", o.value, o.label))
            .collect()
    };
    assert_eq!(
        values(&options.repos),
        ["api:api-name", "web:web-name", "~:No repo"]
    );
    assert_eq!(values(&options.runners), ["claude:claude", "mock:mock"]);
    assert_eq!(
        values(&options.models),
        ["opus:opus", "sonnet:sonnet", "~:Unknown model"]
    );
    assert_eq!(
        values(&options.roles),
        ["coder:coder", "planner:planner", "~:No role"]
    );
}

#[tokio::test]
async fn usage_by_role_and_the_series_of_a_grouping() {
    let spent = spent().await;
    let usage = spent
        .store
        .usage(query(FROM, TO, UsageBy::Role))
        .await
        .unwrap();
    assert_eq!(
        usage.rows,
        [
            row("planner", "planner", 2.375, (205, 22), 1),
            row("coder", "coder", 2.0, (200, 20), 1),
            row("", "No role", 0.25, (40, 4), 1),
        ]
    );
    let series = usage.series.unwrap();
    assert_eq!(series.bucket, UsageBucket::Day);
    let keys: Vec<&str> = series.keys.iter().map(|k| k.key.as_str()).collect();
    assert_eq!(keys, ["planner", "coder", ""]);
    let days: Vec<(&str, Vec<(&str, f64)>)> = series
        .points
        .iter()
        .map(|p| {
            let groups = p
                .groups
                .iter()
                .map(|g| (g.key.as_str(), g.cost_usd))
                .collect();
            (p.date.as_str(), groups)
        })
        .collect();
    assert_eq!(
        days,
        [
            ("2026-11-10", vec![("planner", 1.0)]),
            ("2026-11-11", vec![("planner", 0.875)]),
            (
                "2026-11-12",
                vec![("planner", 0.5), ("coder", 2.0), ("", 0.25)]
            ),
        ]
    );
    // By day: one group, the plain bars.
    let by_day = spent
        .store
        .usage(query(FROM, TO, UsageBy::Day))
        .await
        .unwrap();
    let series = by_day.series.unwrap();
    assert_eq!(series.keys.len(), 1);
    assert_eq!(series.points[2].groups[0].cost_usd, 2.75);
}

#[tokio::test]
async fn the_series_names_the_six_biggest_groups_and_adds_up_the_rest() {
    let dir = TempDir::new().unwrap();
    let store = open(&dir).await;
    let mut ids = Vec::new();
    for n in 0..8 {
        ids.push(
            store
                .create_session(new_session(&format!("s{n}")))
                .await
                .unwrap()
                .id,
        );
    }
    store.close().await;
    let home = Home::new(dir.path());
    let at = local("2026-11-11T12:00:00");
    for (n, id) in ids.iter().enumerate() {
        let lines = vec![
            (at, None, spawned("lead", id, "mock", None)),
            (at, Some("lead"), totals(0.25 * (n + 1) as f64, 10, 1)),
        ];
        write_log(&home, id, lines);
    }
    let store = open(&dir).await;
    let usage = store
        .usage(query(FROM, TO, UsageBy::Session))
        .await
        .unwrap();
    let series = usage.series.unwrap();
    assert_eq!(series.keys.len(), 7);
    assert_eq!(series.keys[0].key, ids[7]);
    assert_eq!(series.keys[0].label, "title of s7");
    let other = &series.keys[6];
    assert!(other.other);
    assert_eq!(other.label, "Other");
    let day = &series.points[1];
    assert_eq!(day.date, "2026-11-11");
    assert_eq!(day.groups.len(), 7);
    let last = day.groups.last().unwrap();
    assert_eq!(
        (last.key.as_str(), last.cost_usd, last.tokens_in),
        (other.key.as_str(), 0.75, 20)
    );
    // Nothing is lost: the groups add up to the total.
    let sum: f64 = day.groups.iter().map(|g| g.cost_usd).sum();
    assert_eq!(sum, usage.totals.cost_usd);
}

#[tokio::test]
async fn the_previous_period_has_the_same_length_and_all_has_none() {
    let spent = spent().await;
    let usage = spent
        .store
        .usage(query("2026-11-11T00:00:00", TO, UsageBy::Day))
        .await
        .unwrap();
    assert_eq!(usage.totals.cost_usd, 3.625);
    // The 9th and 10th: only `a`'s first report.
    assert_eq!(usage.previous, Some(row("", "", 1.0, (100, 10), 1).totals));
    let mut narrowed = query("2026-11-11T00:00:00", TO, UsageBy::Day);
    narrowed.filter.runners = vec!["mock".to_owned()];
    let usage = spent.store.usage(narrowed).await.unwrap();
    assert_eq!(usage.previous.unwrap(), UsageTotals::default());

    let mut all = query(FROM, TO, UsageBy::Day);
    all.from = 0;
    let usage = spent.store.usage(all).await.unwrap();
    assert_eq!(usage.previous, None);
    // From the first record, not from 1970 and not cut to a year.
    assert_eq!(usage.from, local("2026-10-01T09:00:00"));
    assert_eq!(usage.totals.cost_usd, 13.625);
    assert_eq!(usage.rows.len(), 43);
}

#[tokio::test]
async fn a_long_range_is_by_week_and_a_longer_one_by_month() {
    let spent = spent().await;
    let weekly = spent
        .store
        .usage(query("2026-07-01T00:00:00", TO, UsageBy::Day))
        .await
        .unwrap();
    assert_eq!(weekly.series.as_ref().unwrap().bucket, UsageBucket::Week);
    // Weeks start on Monday: the 28th of September and the 9th of November.
    let at = |rows: &[UsageRow], key: &str| {
        rows.iter()
            .find(|r| r.key == key)
            .map(|r| r.totals.cost_usd)
    };
    assert_eq!(at(&weekly.rows, "2026-09-28"), Some(9.0));
    assert_eq!(at(&weekly.rows, "2026-11-09"), Some(4.625));
    assert_eq!(weekly.rows[0].key, "2026-06-29");
    let monthly = spent
        .store
        .usage(query("2025-09-01T00:00:00", TO, UsageBy::Day))
        .await
        .unwrap();
    assert_eq!(monthly.series.as_ref().unwrap().bucket, UsageBucket::Month);
    assert_eq!(at(&monthly.rows, "2026-10-01"), Some(9.0));
    assert_eq!(at(&monthly.rows, "2026-11-01"), Some(4.625));
    assert_eq!(monthly.rows.len(), 15);
}

#[tokio::test]
async fn one_tasks_use_by_role_and_agent_with_the_same_filters() {
    let spent = spent().await;
    let detail = spent
        .store
        .session_usage(query(FROM, TO, UsageBy::Day), spent.a.clone())
        .await
        .unwrap();
    assert_eq!(detail.title, "title of a");
    assert_eq!(detail.totals.cost_usd, 4.375);
    let roles: Vec<(&str, f64)> = detail
        .roles
        .iter()
        .map(|r| (r.role.as_str(), r.totals.cost_usd))
        .collect();
    assert_eq!(roles, [("planner", 2.375), ("coder", 2.0)]);
    let agent = &detail.roles[1].agents[0];
    assert_eq!(
        (
            agent.agent_id.as_str(),
            agent.session_title.as_str(),
            agent.agent_role.as_str()
        ),
        ("b1", "title of b", "lead")
    );
    assert_eq!(
        (agent.runner.as_str(), agent.model.as_deref()),
        ("claude", Some("sonnet"))
    );
    assert_eq!(agent.totals.tokens_in, 200);
    // A filter narrows the detail too.
    let narrowed = spent
        .store
        .session_usage(filtered("role", "coder"), spent.a.clone())
        .await
        .unwrap();
    assert_eq!(narrowed.roles.len(), 1);
    assert_eq!(narrowed.totals.cost_usd, 2.0);
    // A task with no role at all.
    let plain = spent
        .store
        .session_usage(query(FROM, TO, UsageBy::Day), spent.c.clone())
        .await
        .unwrap();
    assert_eq!(plain.roles[0].role, "");
    // Not a root, or not a session.
    for id in ["nobody".to_owned()] {
        let err = spent
            .store
            .session_usage(query(FROM, TO, UsageBy::Day), id)
            .await
            .unwrap_err();
        assert!(matches!(err, Error::NotFound(_)), "{err:?}");
    }
}

#[tokio::test]
async fn a_provider_the_catalog_breaks_keeps_its_last_prices_and_spares_the_other() {
    let dir = TempDir::new().unwrap();
    let store = open(&dir).await;
    let set = async |catalog: &str| store.set_model_prices(catalog.into()).await.is_ok();
    let prices = async || {
        let prices = store.output_prices().await.unwrap();
        let of = |runner: &str| prices.get(&(runner.to_owned(), "m".to_owned())).copied();
        (of("codex"), of("claude"))
    };
    let models =
        |output: u8| format!(r#"{{"models":{{"m":{{"cost":{{"input":1,"output":{output}}}}}}}}}"#);
    for broken in ["{}", "null", "[]", r#"{"models":7}"#] {
        assert!(
            set(&format!(
                r#"{{"openai":{},"anthropic":{broken}}}"#,
                models(8)
            ))
            .await
        );
    }
    assert_eq!(prices().await, (Some(8.0), None));
    assert!(!set(&format!(r#"{{"anthropic":{}}}"#, models(20))).await);
    assert_eq!(prices().await, (Some(8.0), Some(20.0)));
    assert!(set(&format!(r#"{{"openai":{}}}"#, models(9))).await);
    assert_eq!(prices().await, (Some(9.0), Some(20.0)));
}
