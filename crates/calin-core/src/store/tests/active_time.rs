use serde_json::{Value, json};

use super::*;
use SessionStatus::*;

fn time(spent_ms: i64, running_since: Option<i64>) -> Value {
    json!({ "spent_ms": spent_ms, "running_since": running_since })
}

fn stopped(spent_ms: i64, at: i64) -> Value {
    json!({ "spent_ms": spent_ms, "running_since": null, "stopped_at": at })
}

#[tokio::test]
async fn replay_counts_overlapping_work_once_per_task_and_separately_per_member() {
    let dir = TempDir::new().unwrap();
    let store = open(&dir).await;
    let root = store.create_session(new_session("task")).await.unwrap();
    let child = store.create_session(new_child(&root)).await.unwrap();
    let sibling = store.create_session(new_child(&root)).await.unwrap();
    let nested = store.create_session(new_child(&child)).await.unwrap();
    let other = store.create_session(new_session("other")).await.unwrap();
    store.close().await;
    let record = |id: &str, changes: &[(i64, SessionStatus)]| {
        write_log(
            store.home(),
            id,
            changes
                .iter()
                .map(|&(ts, state)| (ts, None, status(state).body))
                .collect(),
        );
    };
    record(
        &root.id,
        &[
            (1, Queued),
            (10, Preparing),
            (15, Running),
            (20, Running),
            (30, Waiting),
            (50, Running),
            (60, Cancelled),
            (100, Running),
            (115, Review),
        ],
    );
    record(
        &child.id,
        &[(20, Running), (40, Failed), (90, Running), (110, Done)],
    );
    record(
        &sibling.id,
        &[(23, Running), (25, Shipping), (80, Running), (90, Done)],
    );
    record(
        &nested.id,
        &[(35, Running), (48, Waiting), (105, Preparing)],
    );
    record(&other.id, &[(5, Running)]);

    let store = open(&dir).await;
    let list = store.sessions().await.unwrap();
    let team = store.team(&nested.id).await.unwrap();
    for (id, own) in [
        (&root.id, stopped(45, 115)),
        (&child.id, stopped(40, 110)),
        (&sibling.id, stopped(12, 90)),
        (&nested.id, time(13, Some(105))),
    ] {
        let member = team.iter().find(|m| m.session_id == *id).unwrap();
        assert_eq!(json!(member)["active_time"], own);
        let expected = if id == &root.id {
            time(48, Some(80))
        } else {
            own
        };
        let session = store.session(id).await.unwrap().session;
        assert_eq!(json!(session)["active_time"], expected);
        assert_eq!(list.iter().find(|s| s.id == *id), Some(&session));
    }
}

#[tokio::test]
async fn active_time_updates_live_while_the_root_still_waits_for_an_answer() {
    let dir = TempDir::new().unwrap();
    let store = open(&dir).await;
    let root = store.create_session(new_session("task")).await.unwrap();
    assert_eq!(json!(root)["active_time"], time(0, None));
    store.append(&root.id, status(Waiting)).await.unwrap();
    let child = store.create_session(new_child(&root)).await.unwrap();
    let (_, mut updates) = store.subscribe_sessions().await.unwrap();
    let start = store.append(&child.id, status(Running)).await.unwrap().ts;
    let stop = store.append(&child.id, status(Cancelled)).await.unwrap().ts;
    for expected in [time(0, Some(start)), stopped(stop - start, stop)] {
        let child_update = updates.recv_session().await.unwrap();
        assert_eq!(child_update.id, child.id);
        assert_eq!(json!(child_update)["active_time"], expected);
        let root_update = updates.recv_session().await.unwrap();
        assert_eq!(root_update.id, root.id);
        assert_eq!(root_update.attention, Some(Attention::Question));
        assert_eq!(json!(root_update)["active_time"], expected);
    }
}

#[tokio::test]
async fn a_sibling_starting_after_a_clock_reset_preserves_the_earlier_work() {
    let dir = TempDir::new().unwrap();
    let store = open(&dir).await;
    let task = store.create_session(new_session("task")).await.unwrap();
    let first = store.create_session(new_child(&task)).await.unwrap();
    let next = store.create_session(new_child(&task)).await.unwrap();
    store.close().await;
    write_log(
        store.home(),
        &first.id,
        vec![
            (0, None, status(Running).body),
            (300, None, status(Review).body),
            (60, None, status(Running).body),
            (100, None, status(Review).body),
        ],
    );
    write_log(
        store.home(),
        &next.id,
        vec![(110, None, status(Running).body)],
    );
    let store = open(&dir).await;
    let active = store.session(&task.id).await.unwrap().session;
    assert_eq!(json!(active)["active_time"], time(340, Some(110)));
    let stop = store.append(&next.id, status(Review)).await.unwrap().ts;
    let list = store.sessions().await.unwrap();
    let task = list.iter().find(|row| row.id == task.id).unwrap();
    assert_eq!(json!(task)["active_time"], stopped(340 + stop - 110, stop));
}

#[tokio::test]
async fn resuming_after_a_clock_change_keeps_completed_work_and_pinning_preserves_the_stop() {
    let dir = TempDir::new().unwrap();
    let store = open(&dir).await;
    let task = store.create_session(new_session("task")).await.unwrap();
    let child = store.create_session(new_child(&task)).await.unwrap();
    store.close().await;
    write_log(
        store.home(),
        &child.id,
        vec![
            (0, None, status(Running).body),
            (300, None, status(Review).body),
            (180, None, status(Running).body),
        ],
    );
    let store = open(&dir).await;
    let active = store.session(&task.id).await.unwrap().session;
    assert_eq!(json!(active)["active_time"], time(300, Some(180)));
    let stop = store.append(&child.id, status(Review)).await.unwrap().ts;
    store
        .append(
            &task.id,
            EventDraft::new(EventBody::SessionPinned { pinned: true }),
        )
        .await
        .unwrap();
    let pinned = store.session(&task.id).await.unwrap().session;
    assert_eq!(
        json!(pinned)["active_time"],
        stopped(300 + stop - 180, stop)
    );
}
