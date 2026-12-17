//! Automatic resume (integrations spec, section 1): the timer of a session
//! that waits on a usage limit, with the clock and the waits injected.

use calin_agents::LimitReached;

use super::orchestration::{Played, all_events, input, nothing_for, play, say, tree};
use super::*;
use crate::{AutoResumeTiming, ManualClock, SharedClock};

const NOW: i64 = 1_800_000_000_000;
const MARGIN: i64 = 50;
const MIN_DELAY: i64 = 10;
const UNKNOWN_DELAY: i64 = 100;
const HOUR: i64 = 3_600_000;
/// Longer than every wait below: what a timer that must not fire would take.
const LONG_ENOUGH: Duration = Duration::from_millis(400);

fn timing(min_delay: i64) -> AutoResumeTiming {
    AutoResumeTiming {
        margin: Duration::from_millis(MARGIN as u64),
        unknown_delay: Duration::from_millis(UNKNOWN_DELAY as u64),
        unknown_tries: 2,
        min_delay: Duration::from_millis(min_delay as u64),
    }
}

fn timed(min_delay: i64) -> ManagerConfig {
    ManagerConfig {
        clock: SharedClock::new(ManualClock::new(NOW)),
        auto_resume: timing(min_delay),
        ..config()
    }
}

async fn machine(config: ManagerConfig) -> (TempDir, SessionManager, Starts) {
    let dir = TempDir::new().unwrap();
    let (manager, starts) = manager_with(&dir, false, config).await;
    (dir, manager, starts)
}

fn hit(resets_at: Option<i64>) -> RunnerOutput {
    RunnerOutput::LimitReached(LimitReached {
        window: Some("five_hour".into()),
        resets_at,
    })
}

/// The lead runs out of its allowance mid-turn; returns when the session waits.
async fn runs_out(
    manager: &SessionManager,
    played: &Played,
    after: u64,
    resets_at: Option<i64>,
) -> Vec<Event> {
    emit(&played.io, hit(resets_at)).await;
    emit(&played.io, RunnerOutput::TurnEnded).await;
    events_until(
        manager,
        &played.id,
        after,
        is_status(SessionStatus::Waiting),
    )
    .await
}

/// A session of the puppet that waits on a limit that resets at `resets_at`.
async fn waiting(
    manager: &SessionManager,
    starts: &mut Starts,
    auto_resume: Option<bool>,
    resets_at: Option<i64>,
) -> (Played, Vec<Event>) {
    let mut wanted = request("go", Some("puppet"));
    wanted.auto_resume = auto_resume;
    manager.create_session(wanted).await.unwrap();
    let played = play(starts).await;
    let events = runs_out(manager, &played, 0, resets_at).await;
    (played, events)
}

fn due(manager: &SessionManager, id: &str) -> Option<i64> {
    manager.inner.auto_resumes.due(id)
}

pub(super) fn said(events: &[Event]) -> Vec<String> {
    events
        .iter()
        .filter_map(|event| match &event.body {
            EventBody::ItemCompleted { item } if event.agent_id.is_none() => match &item.content {
                ItemContent::Text { text } => Some(text.clone()),
                _ => None,
            },
            _ => None,
        })
        .collect()
}

#[tokio::test]
async fn a_waiting_session_is_armed_at_the_reset_plus_a_margin_and_says_when() {
    let (_dir, manager, mut starts) = machine(timed(MIN_DELAY)).await;
    let (played, events) = waiting(&manager, &mut starts, None, Some(NOW + 3 * HOUR)).await;
    assert_eq!(due(&manager, &played.id), Some(NOW + 3 * HOUR + MARGIN));
    let lines = said(&events);
    assert_eq!(lines.len(), 1, "{lines:?}");
    assert!(
        lines[0].starts_with("`puppet` reached its 5-hour limit. No fallback is free: Calin will continue this task at "),
        "{}",
        lines[0]
    );
}

#[tokio::test]
async fn at_the_due_time_the_session_continues_by_itself_and_says_so() {
    let (_dir, manager, mut starts) = machine(timed(MIN_DELAY)).await;
    let (mut played, waited) = waiting(&manager, &mut starts, None, Some(NOW + 100)).await;
    // The held turn runs again on the same lead.
    assert_eq!(input(&mut played).await, "go");
    let after = waited.last().unwrap().seq;
    let events = events_until(
        &manager,
        &played.id,
        after,
        is_status(SessionStatus::Running),
    )
    .await;
    assert_eq!(said(&events), ["Usage is back: continued automatically."]);
    say(&played, "done", "Done.").await;
    emit(&played.io, RunnerOutput::TurnEnded).await;
    events_until(
        &manager,
        &played.id,
        after,
        is_status(SessionStatus::Review),
    )
    .await;
    // Fired and done: a later check finds nothing to do.
    assert_eq!(
        manager.get(&played.id).await.unwrap().session.status,
        SessionStatus::Review
    );
}

#[tokio::test]
async fn a_session_with_the_setting_off_is_never_armed() {
    let (_dir, manager, mut starts) = machine(timed(MIN_DELAY)).await;
    let (mut played, events) = waiting(&manager, &mut starts, Some(false), Some(NOW + 100)).await;
    assert_eq!(due(&manager, &played.id), None);
    assert_eq!(
        said(&events),
        [
            "`puppet` reached its 5-hour limit. No fallback is free, so the session waits: resume it once the limit has reset."
        ]
    );
    tokio::time::sleep(LONG_ENOUGH).await;
    nothing_for(&mut played);
    assert_eq!(
        manager.get(&played.id).await.unwrap().session.status,
        SessionStatus::Waiting
    );
}

#[tokio::test]
async fn the_user_resuming_first_drops_the_timer_and_no_second_turn_runs() {
    let (_dir, manager, mut starts) = machine(timed(MIN_DELAY)).await;
    let (mut played, _) = waiting(&manager, &mut starts, None, Some(NOW + 100)).await;
    manager.resume(&played.id).await.unwrap();
    assert_eq!(due(&manager, &played.id), None);
    assert_eq!(input(&mut played).await, "go");
    tokio::time::sleep(LONG_ENOUGH).await;
    nothing_for(&mut played);
}

#[tokio::test]
async fn a_message_meanwhile_drops_the_timer() {
    let (_dir, manager, mut starts) = machine(timed(MIN_DELAY)).await;
    let (mut played, _) = waiting(&manager, &mut starts, None, Some(NOW + 100)).await;
    manager
        .send_message(&played.id, "look at this")
        .await
        .unwrap();
    assert_eq!(due(&manager, &played.id), None);
    assert_eq!(input(&mut played).await, "look at this");
    tokio::time::sleep(LONG_ENOUGH).await;
    nothing_for(&mut played);
}

#[tokio::test]
async fn turning_it_off_while_armed_drops_the_timer_and_on_arms_it_again() {
    let (_dir, manager, mut starts) = machine(timed(MIN_DELAY)).await;
    let (mut played, waited) = waiting(&manager, &mut starts, None, Some(NOW + 100)).await;
    let id = played.id.clone();
    manager.set_auto_resume(&id, false).await.unwrap();
    assert_eq!(due(&manager, &id), None);
    let session = manager.get(&id).await.unwrap().session;
    assert_eq!(session.auto_resume, Some(false));
    // The same again records nothing.
    manager.set_auto_resume(&id, false).await.unwrap();
    tokio::time::sleep(LONG_ENOUGH).await;
    nothing_for(&mut played);

    manager.set_auto_resume(&id, true).await.unwrap();
    assert!(due(&manager, &id).is_some());
    assert_eq!(input(&mut played).await, "go");
    let log = all_events(&manager, &id).await;
    let changes: Vec<String> = labels(&log)
        .into_iter()
        .filter(|label| label.starts_with("auto_resume_changed"))
        .collect();
    assert_eq!(
        changes,
        ["auto_resume_changed:false", "auto_resume_changed:true"]
    );
    assert!(
        said(&log[waited.len()..])
            .iter()
            .any(|line| line.starts_with("Calin will continue this task"))
    );
}

#[tokio::test]
async fn turning_it_on_after_the_reset_continues_after_the_shortest_wait() {
    let clock = Arc::new(ManualClock::new(NOW));
    let config = ManagerConfig {
        clock: SharedClock::new(clock.clone()),
        auto_resume: timing(MIN_DELAY),
        ..config()
    };
    let (_dir, manager, mut starts) = machine(config).await;
    let (mut played, _) = waiting(&manager, &mut starts, Some(false), Some(NOW + 100)).await;
    // The window has reset meanwhile, and nobody was told.
    clock.advance(5_000);
    manager.set_auto_resume(&played.id, true).await.unwrap();
    assert_eq!(due(&manager, &played.id), Some(NOW + 5_000 + MIN_DELAY));
    assert_eq!(input(&mut played).await, "go");
}

#[tokio::test]
async fn the_log_says_when_the_session_will_continue() {
    let (_dir, manager, mut starts) = machine(timed(MIN_DELAY)).await;
    let (played, _) = waiting(&manager, &mut starts, None, Some(NOW + 3 * HOUR)).await;
    // It follows the `waiting` status it is for.
    let log = events_until(&manager, &played.id, 0, |event| {
        matches!(event.body, EventBody::AutoResumeArmed { .. })
    })
    .await;
    let at = NOW + 3 * HOUR + MARGIN;
    let labels = labels(&log);
    assert_eq!(labels.last().unwrap(), &format!("auto_resume_armed:{at}"));
    assert_eq!(labels[labels.len() - 2], "session_status:waiting");
    manager.set_auto_resume(&played.id, false).await.unwrap();
    // Turned off: the armed time no longer holds, and nothing is armed again.
    assert_eq!(due(&manager, &played.id), None);
}

#[tokio::test]
async fn a_turn_that_hits_the_limit_again_waits_again_and_is_armed_from_the_new_reset() {
    let (_dir, manager, mut starts) = machine(timed(80)).await;
    let (mut played, waited) = waiting(&manager, &mut starts, None, Some(NOW + 100)).await;
    assert_eq!(input(&mut played).await, "go");
    // The new reset is sooner than the minimum wait: the minimum rules.
    let after = waited.last().unwrap().seq;
    let again = runs_out(&manager, &played, after, Some(NOW + 1)).await;
    assert_eq!(due(&manager, &played.id), Some(NOW + 80));
    assert!(
        said(&again)
            .iter()
            .any(|line| line.contains("Calin will continue this task"))
    );
    assert_eq!(input(&mut played).await, "go");
}

#[tokio::test]
async fn an_unknown_reset_retries_after_a_fixed_wait_a_bounded_number_of_times() {
    let (_dir, manager, mut starts) = machine(timed(MIN_DELAY)).await;
    let (mut played, waited) = waiting(&manager, &mut starts, None, None).await;
    let id = played.id.clone();
    assert_eq!(due(&manager, &id), Some(NOW + UNKNOWN_DELAY));
    assert!(said(&waited)[0].contains("Calin will continue this task in about"));
    // Two tries, each cut short by the limit again; the third hit stays waiting.
    let mut after = waited.last().unwrap().seq;
    for _ in 0..2 {
        assert_eq!(input(&mut played).await, "go");
        after = runs_out(&manager, &played, after, None)
            .await
            .last()
            .unwrap()
            .seq;
    }
    assert_eq!(due(&manager, &id), None);
    let lines = said(&all_events(&manager, &id).await);
    let last = lines.last().unwrap();
    assert!(
        last.contains("resume it once the limit has reset"),
        "{last}"
    );
    tokio::time::sleep(LONG_ENOUGH).await;
    nothing_for(&mut played);
    assert_eq!(
        manager.get(&id).await.unwrap().session.status,
        SessionStatus::Waiting
    );
}

#[tokio::test]
async fn a_restart_keeps_the_waiting_session_and_arms_it_again_from_the_log() {
    let dir = TempDir::new().unwrap();
    let (manager, mut starts) = manager_with(&dir, false, timed(MIN_DELAY)).await;
    let (played, _) = waiting(&manager, &mut starts, None, Some(NOW + 3 * HOUR)).await;
    let id = played.id.clone();
    // The process dies here.
    manager.store().close().await;
    drop((manager, played, starts));

    let (manager, _starts) = manager_with(&dir, false, timed(MIN_DELAY)).await;
    let session = manager.get(&id).await.unwrap().session;
    assert_eq!(session.status, SessionStatus::Waiting);
    assert_eq!(due(&manager, &id), Some(NOW + 3 * HOUR + MARGIN));
}

#[tokio::test]
async fn a_restart_arms_a_session_whose_log_has_no_reset_after_the_fixed_wait_and_it_continues() {
    let dir = TempDir::new().unwrap();
    let (manager, mut starts) = manager_with(&dir, false, timed(MIN_DELAY)).await;
    let (played, _) = waiting(&manager, &mut starts, None, None).await;
    let id = played.id.clone();
    manager.store().close().await;
    drop((manager, played, starts));

    let (manager, mut starts) = manager_with(&dir, false, timed(MIN_DELAY)).await;
    assert_eq!(due(&manager, &id), Some(NOW + UNKNOWN_DELAY));
    // The agent is gone with the process: the lead starts again and is asked to go on.
    let mut again = play(&mut starts).await;
    assert_eq!(again.params.prompt, "Continue where you stopped.");
    nothing_for(&mut again);
}

#[tokio::test]
async fn a_restart_does_not_arm_a_session_with_the_setting_off() {
    let dir = TempDir::new().unwrap();
    let (manager, mut starts) = manager_with(&dir, false, timed(MIN_DELAY)).await;
    let (played, _) = waiting(&manager, &mut starts, Some(false), Some(NOW + HOUR)).await;
    let id = played.id.clone();
    manager.store().close().await;
    drop((manager, played, starts));

    let (manager, _starts) = manager_with(&dir, false, timed(MIN_DELAY)).await;
    assert_eq!(due(&manager, &id), None);
    assert_eq!(
        manager.get(&id).await.unwrap().session.status,
        SessionStatus::Waiting
    );
}

#[tokio::test]
async fn children_take_the_roots_setting_at_dispatch() {
    let mut tree = tree().await;
    let root = tree.root.id.clone();
    let (first, _) = tree.dispatch_with("one", "Do one.", None).await;
    assert_eq!(first.session.auto_resume, None);
    tree.manager.set_auto_resume(&root, false).await.unwrap();
    let (second, _) = tree.dispatch_with("two", "Do two.", None).await;
    assert_eq!(second.session.auto_resume, Some(false));
    // Changing the root later does not move children that exist already.
    tree.manager.set_auto_resume(&root, true).await.unwrap();
    let first = tree.manager.get(&first.session.id).await.unwrap().session;
    assert_eq!(first.auto_resume, None);
}

#[tokio::test]
async fn a_session_written_before_the_setting_existed_reads_as_on() {
    let f = fixture().await;
    let created = f
        .manager
        .create_session(request("old", None))
        .await
        .unwrap();
    let json = serde_json::to_value(&created.session).unwrap();
    assert!(json.get("auto_resume").is_none(), "{json}");
    let parsed: Session = serde_json::from_value(json).unwrap();
    assert_eq!(parsed.auto_resume, None);
    assert!(super::super::auto_resume::is_on(&parsed));
}
