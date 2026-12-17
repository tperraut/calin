//! A pull request's new state reaches its session: after an action of Calin's, and for a session
//! that is over (GitHub work spec, section 4, "Keeping the state current").

use calin_proto::{MergeMethod, MergeRequest, PullRequestState, ShipRequest};

use super::*;
use crate::PullRequestStates;

async fn shipping() -> (SessionManager, TempDir, TempDir, Repo, String) {
    let dir = TempDir::new().unwrap();
    let clones = TempDir::new().unwrap();
    let (manager, _starts) = manager_in(&dir, true).await;
    let api = registered(&manager, clones.path(), "api").await;
    let id = ship_task(&manager, &api, "Fix it").await;
    (manager, dir, clones, api, id)
}

async fn ship_task(manager: &SessionManager, api: &Repo, title: &str) -> String {
    let mut wanted = request(title, None);
    wanted.repos = vec![attach(api, None)];
    let id = manager.create_session(wanted).await.unwrap().session.id;
    events_until(manager, &id, 0, is_status(SessionStatus::Review)).await;
    let head = manager.get(&id).await.unwrap().session.head_seq;
    manager.ship(&id, ShipRequest::default()).await.unwrap();
    events_until(manager, &id, head, is_status(SessionStatus::Shipping)).await;
    id
}

async fn shipped() -> (SessionManager, TempDir, TempDir, Repo, String) {
    let (manager, dir, clones, api, id) = shipping().await;
    // The user goes on with it: back in review, outside the shipping watch.
    let head = manager.get(&id).await.unwrap().session.head_seq;
    manager.send_message(&id, "one more thing").await.unwrap();
    events_until(&manager, &id, head, is_status(SessionStatus::Review)).await;
    (manager, dir, clones, api, id)
}

fn is_pull_update(event: &Event) -> bool {
    matches!(event.body, EventBody::PullRequestUpdated { .. })
}

#[tokio::test]
async fn an_action_from_calin_is_recorded_on_the_session_without_waiting_for_the_watcher() {
    let (manager, _dir, _clones, api, id) = shipped().await;
    ready_and_merge(&manager, &api, &id, 1).await;
    assert_eq!(
        manager.get(&id).await.unwrap().session.status,
        SessionStatus::Review
    );
}

#[tokio::test]
async fn a_dry_run_preview_merge_updates_only_its_shipping_task_and_survives_archive() {
    let (manager, _dir, _clones, api, first) = shipping().await;
    let id = ship_task(&manager, &api, "Review from the preview").await;
    ready_and_merge(&manager, &api, &id, 2).await;
    events_until(&manager, &id, 0, is_status(SessionStatus::Done)).await;
    manager.set_archived(&id, true).await.unwrap();
    let archived = manager.get(&id).await.unwrap();
    assert!(archived.session.archived);
    assert_eq!(archived.pull_requests[0].number, 2);
    assert_eq!(archived.pull_requests[0].state, PullRequestState::Merged);
    assert_eq!(
        archived.session.pull_requests[0].state,
        PullRequestState::Merged
    );
    let info = manager.session_pull_requests(&id).await.unwrap();
    assert_eq!(info[0].state, PullRequestState::Merged);
    assert_eq!(info[0].unread, None);
    let other = manager.get(&first).await.unwrap();
    assert_eq!(other.session.status, SessionStatus::Shipping);
    assert_eq!(other.pull_requests[0].state, PullRequestState::Draft);
}

async fn ready_and_merge(manager: &SessionManager, api: &Repo, id: &str, number: u32) {
    let head = manager.get(id).await.unwrap().session.head_seq;
    manager.mark_ready(&api.id, number).await.unwrap();
    let events = events_until(manager, id, head, is_pull_update).await;
    assert_eq!(
        manager.get(id).await.unwrap().pull_requests[0].state,
        PullRequestState::Open
    );
    let head = events.last().unwrap().seq;
    let sha = manager
        .pull_request_detail(&api.id, number)
        .await
        .unwrap()
        .head_sha;
    let request = MergeRequest {
        method: MergeMethod::Squash,
        confirm: number,
        head_sha: sha,
    };
    manager.merge(&api.id, number, request).await.unwrap();
    events_until(manager, id, head, is_pull_update).await;
    let recorded = manager.get(id).await.unwrap();
    assert_eq!(recorded.pull_requests[0].state, PullRequestState::Merged);
    let rows = manager.list().await.unwrap();
    let row = rows.iter().find(|row| row.id == id).unwrap();
    assert_eq!(row.pull_requests[0].state, PullRequestState::Merged);
}

#[tokio::test]
async fn an_ended_session_keeps_watching_a_pull_request_missing_from_a_list() {
    let (manager, _dir, _clones, api, id) = shipped().await;
    manager.stop(&id).await.unwrap();
    assert!(manager.linked_repos().await.unwrap().contains(&api.id));

    let all = PullRequestStates::All;
    manager.inner.board.store_pulls(&api.id, all, Vec::new());
    assert!(manager.linked_repos().await.unwrap().contains(&api.id));
}

#[tokio::test]
async fn an_ended_session_is_watched_until_its_pull_request_is_over_and_records_the_merge() {
    let (manager, _dir, _clones, api, id) = shipped().await;
    manager.stop(&id).await.unwrap();
    assert_eq!(
        manager.get(&id).await.unwrap().session.status,
        SessionStatus::Cancelled
    );
    assert!(manager.linked_repos().await.unwrap().contains(&api.id));

    manager.set_archived(&id, true).await.unwrap();
    assert!(manager.linked_repos().await.unwrap().contains(&api.id));
    let mut seen = manager
        .work_pull_requests(Some(&api.id), PullRequestStates::All, false)
        .await
        .unwrap()
        .items
        .into_iter()
        .find(|pull| pull.number == 1)
        .unwrap();
    seen.state = PullRequestState::Merged;
    let head = manager.get(&id).await.unwrap().session.head_seq;
    manager.observe(&api.id, &[seen]).await.unwrap();
    events_until(&manager, &id, head, is_pull_update).await;

    let detail = manager.get(&id).await.unwrap();
    assert!(detail.session.archived);
    assert_eq!(detail.pull_requests[0].state, PullRequestState::Merged);
    let session = detail.session;
    assert_eq!(session.status, SessionStatus::Cancelled);
    assert_eq!(session.pull_requests[0].state, PullRequestState::Merged);
    assert!(!manager.linked_repos().await.unwrap().contains(&api.id));
    manager.set_archived(&id, false).await.unwrap();
    assert!(!manager.linked_repos().await.unwrap().contains(&api.id));
}
