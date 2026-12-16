//! A pull request's new state reaches its session: after an action of Calin's, and for a session
//! that is over (GitHub work spec, section 4, "Keeping the state current").

use calin_proto::{MergeMethod, MergeRequest, PullRequestState, ShipRequest};

use super::*;
use crate::PullRequestStates;

/// A session in review whose ship recorded the made-up pull request #1 of the `api` repo.
async fn shipped() -> (SessionManager, TempDir, TempDir, Repo, String) {
    let dir = TempDir::new().unwrap();
    let clones = TempDir::new().unwrap();
    let (manager, _starts) = manager_in(&dir, true).await;
    let api = registered(&manager, clones.path(), "api").await;
    let mut wanted = request("Fix it", None);
    wanted.repos = vec![attach(&api, None)];
    let id = manager.create_session(wanted).await.unwrap().session.id;
    events_until(&manager, &id, 0, is_status(SessionStatus::Review)).await;
    let head = manager.get(&id).await.unwrap().session.head_seq;
    manager.ship(&id, ShipRequest::default()).await.unwrap();
    events_until(&manager, &id, head, is_status(SessionStatus::Shipping)).await;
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
    let head = manager.get(&id).await.unwrap().session.head_seq;
    manager.mark_ready(&api.id, 1).await.unwrap();
    let events = events_until(&manager, &id, head, is_pull_update).await;
    assert_eq!(
        manager.get(&id).await.unwrap().pull_requests[0].state,
        PullRequestState::Open
    );
    let head = events.last().unwrap().seq;
    let sha = manager
        .pull_request_detail(&api.id, 1)
        .await
        .unwrap()
        .head_sha;
    let request = MergeRequest {
        method: MergeMethod::Squash,
        confirm: 1,
        head_sha: sha,
    };
    manager.merge(&api.id, 1, request).await.unwrap();
    events_until(&manager, &id, head, is_pull_update).await;
    let recorded = manager.get(&id).await.unwrap();
    assert_eq!(recorded.pull_requests[0].state, PullRequestState::Merged);
    assert_eq!(
        manager.list().await.unwrap()[0].pull_requests[0].state,
        PullRequestState::Merged
    );
}

#[tokio::test]
async fn an_ended_session_is_not_watched_for_a_pull_request_a_read_no_longer_lists() {
    let (manager, _dir, _clones, api, id) = shipped().await;
    manager.stop(&id).await.unwrap();
    assert!(manager.linked_repos().await.unwrap().contains(&api.id));

    let all = PullRequestStates::All;
    manager.inner.board.store_pulls(&api.id, all, Vec::new());
    assert!(!manager.linked_repos().await.unwrap().contains(&api.id));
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

    // Archived, nobody looks at it any more.
    manager.set_archived(&id, true).await.unwrap();
    assert!(!manager.linked_repos().await.unwrap().contains(&api.id));
    manager.set_archived(&id, false).await.unwrap();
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

    let session = manager.get(&id).await.unwrap().session;
    assert_eq!(session.status, SessionStatus::Cancelled);
    assert_eq!(session.pull_requests[0].state, PullRequestState::Merged);
    assert!(!manager.linked_repos().await.unwrap().contains(&api.id));
}
