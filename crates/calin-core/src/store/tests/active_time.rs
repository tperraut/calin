use serde_json::{Value, json};

use super::*;
use SessionStatus::*;

fn time(spent_ms: i64, running_since: Option<i64>) -> Value {
    json!({ "spent_ms": spent_ms, "running_since": running_since })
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
        (&root.id, time(45, None)),
        (&child.id, time(40, None)),
        (&sibling.id, time(12, None)),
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
    for expected in [time(0, Some(start)), time(stop - start, None)] {
        let child_update = recv(&mut updates).await;
        assert_eq!(child_update.id, child.id);
        assert_eq!(json!(child_update)["active_time"], expected);
        let root_update = recv(&mut updates).await;
        assert_eq!(root_update.id, root.id);
        assert_eq!(root_update.attention, Some(Attention::Question));
        assert_eq!(json!(root_update)["active_time"], expected);
    }
}
