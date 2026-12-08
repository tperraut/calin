//! Plan limits and usage, as the manager records and serves them
//! (integrations spec, section 1).

use calin_proto::{LimitWindow, RunnerLimits, UsageBy};

use super::orchestration::play;
use super::*;
use crate::clock::{ManualClock, SharedClock};

const T0: i64 = 1_800_000_000_000;

fn window(used: f64, refused: bool) -> LimitWindow {
    LimitWindow {
        name: "five_hour".to_owned(),
        used,
        resets_at: Some(T0 + 3_600_000),
        refused,
    }
}

#[tokio::test]
async fn limits_are_logged_at_most_once_a_minute_unless_they_move() {
    let clock = Arc::new(ManualClock::new(T0));
    let config = ManagerConfig {
        clock: SharedClock::new(Arc::clone(&clock)),
        automations: false,
        ..config()
    };
    let dir = TempDir::new().unwrap();
    let (manager, mut starts) = manager_with(&dir, false, config).await;
    let id = manager
        .create_session(request("work", Some("puppet")))
        .await
        .unwrap()
        .session
        .id;
    let played = play(&mut starts).await;
    // Each report is followed by a marker, and the clock moves only once
    // the driver has passed it: the driver reads the clock when it handles a report.
    let mut seen = 0;
    let mut report = async |used: f64, refused: bool| {
        emit(
            &played.io,
            RunnerOutput::Limits(vec![window(used, refused)]),
        )
        .await;
        let marker = EventBody::PlanUpdated { entries: vec![] };
        emit(&played.io, RunnerOutput::Event(marker)).await;
        let until = |event: &Event| matches!(event.body, EventBody::PlanUpdated { .. });
        seen = events_until(&manager, &id, seen, until)
            .await
            .last()
            .unwrap()
            .seq;
    };
    // Logged: the first.
    report(0.40, false).await;
    clock.advance(1_000);
    // Not logged: half a point, within the minute.
    report(0.405, false).await;
    clock.advance(1_000);
    // Logged: two points.
    report(0.42, false).await;
    clock.advance(1_000);
    // Logged: refusing now.
    report(0.42, true).await;
    clock.advance(30_000);
    // Not logged: nothing moved within the minute.
    report(0.42, true).await;
    clock.advance(30_000);
    // Logged: a minute since the last one.
    report(0.42, true).await;
    emit(&played.io, RunnerOutput::TurnEnded).await;

    let events = events_until(&manager, &id, 0, is_status(SessionStatus::Review)).await;
    let lead = manager.get(&id).await.unwrap().agents[0].id.clone();
    let logged: Vec<(f64, bool)> = events
        .iter()
        .filter_map(|event| match &event.body {
            EventBody::Limits { windows } => {
                // The agent's, caused by the input of its turn.
                assert_eq!(event.agent_id.as_deref(), Some(lead.as_str()));
                assert_eq!(event.parent_id.as_ref(), Some(&events[1].id));
                Some((windows[0].used, windows[0].refused))
            }
            _ => None,
        })
        .collect();
    assert_eq!(
        logged,
        [(0.40, false), (0.42, false), (0.42, true), (0.42, true)]
    );
    // The newest report, logged or not, is what the runner's limits are.
    assert_eq!(
        manager.limits(),
        [RunnerLimits {
            runner: "puppet".to_owned(),
            windows: vec![window(0.42, true)],
            reported_at: T0 + 63_000,
        }]
    );
}

#[tokio::test]
async fn a_dry_run_reports_usage_and_limits() {
    let dir = TempDir::new().unwrap();
    let config = ManagerConfig {
        time_zone: TimeZone::UTC,
        ..config()
    };
    let (manager, _starts) = manager_with(&dir, true, config).await;
    // Known from the start, before any agent ran: the mock answers like a CLI.
    within(async {
        while manager.limits().is_empty() {
            tokio::time::sleep(Duration::from_millis(10)).await;
        }
    })
    .await;
    assert_eq!(manager.limits()[0].runner, "mock");
    for prompt in ["one", "two"] {
        let id = manager
            .create_session(request(prompt, None))
            .await
            .unwrap()
            .session
            .id;
        events_until(&manager, &id, 0, is_status(SessionStatus::Review)).await;
    }
    let usage = manager
        .usage(None, None, UsageBy::Day, Default::default())
        .await
        .unwrap();
    assert_eq!(usage.totals.sessions, 2);
    assert_eq!(
        (usage.totals.tokens_in, usage.totals.tokens_out),
        (2400, 700)
    );
    assert!((usage.totals.cost_usd - 0.025).abs() < 1e-9);
    assert_eq!(usage.to - usage.from, 30 * 24 * 60 * 60 * 1000);
    // Thirty days back from now touch 31 dates, unless now is midnight.
    assert!(
        (30..=31).contains(&usage.rows.len()),
        "{}",
        usage.rows.len()
    );
    let last = usage.rows.last().unwrap();
    assert_eq!(last.totals.sessions, 2);
    let by_runner = manager
        .usage(None, None, UsageBy::Runner, Default::default())
        .await
        .unwrap();
    assert_eq!(by_runner.rows.len(), 1);
    assert_eq!(by_runner.rows[0].key, "mock");

    let limits = manager.limits();
    assert_eq!(limits.len(), 1);
    assert_eq!(limits[0].runner, "mock");
    assert_eq!(limits[0].windows[0].name, "five_hour");

    let backwards = manager
        .usage(Some(10), Some(5), UsageBy::Day, Default::default())
        .await;
    assert!(matches!(backwards, Err(Error::Invalid(_))), "{backwards:?}");
}

/// A runner whose CLI reports limits with no agent: each question takes the
/// next scripted answer (the last one repeats) and waits for the gate, when
/// there is one.
struct Reporter {
    answers: Mutex<Vec<std::result::Result<Vec<LimitWindow>, String>>>,
    asked: Arc<std::sync::atomic::AtomicUsize>,
    gate: Option<Arc<tokio::sync::Notify>>,
}

impl Runner for Reporter {
    fn id(&self) -> &str {
        "reporter"
    }

    fn limits_now(&self) -> Option<calin_agents::LimitsFuture> {
        let answers = self.answers.lock().unwrap().clone();
        let (asked, gate) = (Arc::clone(&self.asked), self.gate.clone());
        // Counted when the question is really put: the future may be made and dropped.
        Some(Box::pin(async move {
            let nth = asked.fetch_add(1, std::sync::atomic::Ordering::SeqCst);
            if let Some(gate) = gate {
                gate.notified().await;
            }
            answers[nth.min(answers.len() - 1)].clone()
        }))
    }

    fn start(&self, _params: StartParams) -> std::result::Result<AgentHandle, RunnerError> {
        Err(RunnerError::Start("reports limits only".to_owned()))
    }
}

struct Asked {
    manager: SessionManager,
    clock: Arc<ManualClock>,
    asked: Arc<std::sync::atomic::AtomicUsize>,
    _dir: TempDir,
}

impl Asked {
    /// A manager whose one real runner answers as scripted, started at `T0`.
    async fn start(
        answers: Vec<std::result::Result<Vec<LimitWindow>, String>>,
        gate: Option<Arc<tokio::sync::Notify>>,
    ) -> Self {
        let dir = TempDir::new().unwrap();
        let clock = Arc::new(ManualClock::new(T0));
        let config = ManagerConfig {
            clock: SharedClock::new(Arc::clone(&clock)),
            automations: false,
            ..config()
        };
        let mut registry = RunnerRegistry::new(RegistryConfig::default());
        let asked = Arc::default();
        registry.register(Arc::new(Reporter {
            answers: Mutex::new(answers),
            asked: Arc::clone(&asked),
            gate,
        }));
        let store = Store::open(Home::new(dir.path())).await.unwrap();
        let manager = SessionManager::start_with(store, registry, config)
            .await
            .unwrap();
        Self {
            manager,
            clock,
            asked,
            _dir: dir,
        }
    }

    fn questions(&self) -> usize {
        self.asked.load(std::sync::atomic::Ordering::SeqCst)
    }

    /// The questions put once a question that was started has had time to be put.
    async fn questions_after_a_moment(&self) -> usize {
        tokio::time::sleep(Duration::from_millis(50)).await;
        self.questions()
    }

    /// Waits until the board's windows of the reporter satisfy `done`, asking
    /// for them the way the route does.
    async fn until(&self, done: impl Fn(&[LimitWindow]) -> bool) -> Vec<LimitWindow> {
        within(async {
            loop {
                let board = self.manager.limits();
                if let Some(report) = board.iter().find(|r| r.runner == "reporter")
                    && done(&report.windows)
                {
                    return report.windows.clone();
                }
                tokio::time::sleep(Duration::from_millis(5)).await;
            }
        })
        .await
    }
}

const FIVE_MIN: i64 = 5 * 60 * 1000;

#[tokio::test]
async fn the_board_is_filled_at_start_with_what_the_cli_says_and_no_session_is_involved() {
    let asked = Asked::start(vec![Ok(vec![window(0.3, false)])], None).await;
    let windows = asked.until(|windows| !windows.is_empty()).await;
    assert_eq!(windows, [window(0.3, false)]);
    assert_eq!(asked.manager.limits()[0].reported_at, T0);
    assert_eq!(asked.questions(), 1);
    assert!(asked.manager.list().await.unwrap().is_empty());
}

#[tokio::test]
async fn a_report_older_than_five_minutes_is_refreshed_in_the_background() {
    let asked = Asked::start(
        vec![Ok(vec![window(0.3, false)]), Ok(vec![window(0.5, false)])],
        None,
    )
    .await;
    asked.until(|windows| !windows.is_empty()).await;
    asked.clock.advance(FIVE_MIN - 1);
    asked.manager.limits();
    asked.manager.limits();
    assert_eq!(asked.questions_after_a_moment().await, 1, "not yet stale");
    asked.clock.advance(1);
    // The request that finds it stale is answered with what is known.
    assert_eq!(asked.manager.limits()[0].windows, [window(0.3, false)]);
    let fresh = asked.until(|windows| windows[0].used > 0.4).await;
    assert_eq!(fresh, [window(0.5, false)]);
    assert_eq!(asked.questions(), 2);
    assert_eq!(asked.manager.limits()[0].reported_at, T0 + FIVE_MIN);
}

#[tokio::test]
async fn one_question_runs_at_a_time_and_a_slow_answer_never_blocks_the_request() {
    let gate = Arc::new(tokio::sync::Notify::new());
    let asked = Asked::start(vec![Ok(vec![window(0.3, false)])], Some(gate.clone())).await;
    within(async {
        while asked.questions() == 0 {
            tokio::time::sleep(Duration::from_millis(5)).await;
        }
    })
    .await;
    // Waiting for its answer for ten minutes: nothing else is asked, the request returns.
    asked.clock.advance(2 * FIVE_MIN);
    assert_eq!(asked.manager.limits(), []);
    assert_eq!(asked.manager.limits(), []);
    assert_eq!(asked.questions_after_a_moment().await, 1);
    gate.notify_one();
    asked.until(|windows| !windows.is_empty()).await;
    assert_eq!(asked.questions_after_a_moment().await, 1);
}

#[tokio::test]
async fn a_failed_question_changes_nothing_and_is_asked_again_after_five_minutes() {
    let asked = Asked::start(
        vec![Ok(vec![window(0.3, false)]), Err("signed out".to_owned())],
        None,
    )
    .await;
    asked.until(|windows| !windows.is_empty()).await;
    asked.clock.advance(FIVE_MIN);
    asked.manager.limits();
    within(async {
        while asked.questions() < 2 {
            tokio::time::sleep(Duration::from_millis(5)).await;
        }
    })
    .await;
    // Give the failed answer time to be handled, then look at the board.
    tokio::time::sleep(Duration::from_millis(50)).await;
    assert_eq!(asked.manager.limits()[0].windows, [window(0.3, false)]);
    assert_eq!(asked.manager.limits()[0].reported_at, T0);
    asked.clock.advance(FIVE_MIN - 1);
    asked.manager.limits();
    assert_eq!(asked.questions_after_a_moment().await, 2);
    asked.clock.advance(1);
    asked.manager.limits();
    assert_eq!(asked.questions_after_a_moment().await, 3);
}

#[tokio::test]
async fn a_fresh_answer_clears_a_stale_refusal_and_a_locked_one_refuses() {
    let asked = Asked::start(
        vec![
            Ok(vec![window(0.3, false)]),
            Ok(vec![window(0.3, false)]),
            Ok(vec![window(1.0, true)]),
        ],
        None,
    )
    .await;
    asked.until(|windows| !windows.is_empty()).await;
    let board = &asked.manager.inner.limits;
    // An agent was refused a minute ago; the CLI, asked later, says the window is open.
    asked.clock.advance(60_000);
    board.refuse(
        "reporter",
        Some("five_hour"),
        Some(T0 + 3_600_000),
        T0 + 60_000,
    );
    assert!(board.refusing("reporter", T0 + 60_000).is_some());
    asked.clock.advance(FIVE_MIN);
    asked.manager.limits();
    asked
        .until(|windows| !windows[0].refused && windows[0].used < 0.5)
        .await;
    assert_eq!(asked.questions(), 2);
    assert_eq!(board.refusing("reporter", T0 + FIVE_MIN + 60_000), None);
    // Locked now: refusing, with the reset the CLI gave.
    asked.clock.advance(FIVE_MIN);
    asked.manager.limits();
    asked.until(|windows| windows[0].refused).await;
    let refusing = board
        .refusing("reporter", T0 + 2 * FIVE_MIN + 60_000)
        .unwrap();
    assert_eq!(refusing.resets_at, Some(T0 + 3_600_000));
}

#[tokio::test]
async fn only_real_runners_that_can_report_are_asked_and_the_mock_only_in_dry_run() {
    // Outside dry run the registry holds the mock too: it has no plan to show.
    let dir = TempDir::new().unwrap();
    let (manager, _starts) = manager_in(&dir, false).await;
    for _ in 0..5 {
        tokio::task::yield_now().await;
    }
    assert_eq!(manager.limits(), []);
}

#[tokio::test]
async fn a_forced_read_asks_though_the_report_is_recent_and_returns_the_new_board() {
    let asked = Asked::start(
        vec![Ok(vec![window(0.3, false)]), Ok(vec![window(0.5, false)])],
        None,
    )
    .await;
    asked.until(|windows| !windows.is_empty()).await;
    // Fresh for the background rule: a plain read asks nothing.
    asked.clock.advance(1_000);
    asked.manager.limits();
    assert_eq!(asked.questions_after_a_moment().await, 1);
    let board = within(asked.manager.limits_fresh()).await;
    assert_eq!(board[0].windows, [window(0.5, false)]);
    assert_eq!(board[0].reported_at, T0 + 1_000);
    assert_eq!(asked.questions(), 2);
}

#[tokio::test]
async fn a_forced_read_waits_for_a_running_question_and_never_runs_two_at_once() {
    let gate = Arc::new(tokio::sync::Notify::new());
    let asked = Asked::start(vec![Ok(vec![window(0.3, false)])], Some(gate.clone())).await;
    within(async {
        while asked.questions() == 0 {
            tokio::time::sleep(Duration::from_millis(5)).await;
        }
    })
    .await;
    // The start's question is waiting for its gate; the forced read waits for it.
    let forced = tokio::spawn({
        let manager = asked.manager.clone();
        async move { manager.limits_fresh().await }
    });
    assert_eq!(asked.questions_after_a_moment().await, 1);
    assert!(!forced.is_finished());
    gate.notify_one();
    let board = within(forced).await.unwrap();
    assert_eq!(board[0].windows, [window(0.3, false)]);
    assert_eq!(asked.questions(), 1, "the one question served both");
}

#[tokio::test]
async fn a_forced_read_is_refused_within_ten_seconds_of_the_last_forced_one() {
    let asked = Asked::start(vec![Ok(vec![window(0.3, false)])], None).await;
    asked.until(|windows| !windows.is_empty()).await;
    within(asked.manager.limits_fresh()).await;
    assert_eq!(asked.questions(), 2);
    // Held button: the board as it is, no question.
    asked.clock.advance(9_999);
    within(asked.manager.limits_fresh()).await;
    assert_eq!(asked.questions(), 2);
    asked.clock.advance(1);
    within(asked.manager.limits_fresh()).await;
    assert_eq!(asked.questions(), 3);
}

#[tokio::test]
async fn a_failed_forced_question_keeps_the_old_numbers() {
    let asked = Asked::start(
        vec![Ok(vec![window(0.3, false)]), Err("signed out".to_owned())],
        None,
    )
    .await;
    asked.until(|windows| !windows.is_empty()).await;
    let board = within(asked.manager.limits_fresh()).await;
    assert_eq!(board[0].windows, [window(0.3, false)]);
    assert_eq!(asked.questions(), 2);
}

#[tokio::test]
async fn a_forced_read_in_a_dry_run_is_answered_by_the_mock_at_once() {
    let dir = TempDir::new().unwrap();
    let (manager, _starts) = manager_in(&dir, true).await;
    let board = within(manager.limits_fresh()).await;
    assert_eq!(board[0].runner, "mock");
    assert_eq!(board[0].windows[0].name, "five_hour");
}
