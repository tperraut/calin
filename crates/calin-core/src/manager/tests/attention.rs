//! `Session::attention` through the manager on the mock runner: what a
//! session's row says it waits on, in the list and in its detail.

use calin_proto::Attention;

use super::*;

async fn attention_now(manager: &SessionManager, id: &str) -> (Attention, Attention) {
    let detail = manager.get(id).await.unwrap().session.attention.unwrap();
    let listed = manager.list().await.unwrap();
    let row = listed.iter().find(|session| session.id == id).unwrap();
    (detail, row.attention.unwrap())
}

#[tokio::test]
async fn a_permission_request_then_review_show_on_the_row() {
    let dir = TempDir::new().unwrap();
    let (manager, _starts) = manager_in(&dir, true).await;
    let created = manager
        .create_session(request_in(PermissionMode::Ask, "ask me", None))
        .await
        .unwrap();
    assert_eq!(created.session.attention, Some(Attention::Working));
    let id = created.session.id;
    let (_, _, request) = waiting_request(&manager, &id, 0).await;
    let both = attention_now(&manager, &id).await;
    assert_eq!(both, (Attention::Permission, Attention::Permission));

    manager
        .resolve_permission(&id, &request.id, PermissionDecision::Deny, None)
        .await
        .unwrap();
    // The mock asks once more (an edit); deny that too and let it end.
    let seen = manager.get(&id).await.unwrap().session.head_seq;
    let (_, _, again) = waiting_request(&manager, &id, seen).await;
    manager
        .resolve_permission(&id, &again.id, PermissionDecision::Deny, None)
        .await
        .unwrap();
    events_until(&manager, &id, seen, is_status(SessionStatus::Review)).await;
    let both = attention_now(&manager, &id).await;
    assert_eq!(both, (Attention::Review, Attention::Review));
}

#[tokio::test]
async fn a_lead_out_of_its_plan_shows_limit_and_a_stop_shows_stopped() {
    let dir = TempDir::new().unwrap();
    let (manager, _starts) = manager_in(&dir, true).await;
    let id = manager
        .create_session(request("work demo: limit", None))
        .await
        .unwrap()
        .session
        .id;
    events_until(&manager, &id, 0, is_status(SessionStatus::Waiting)).await;
    let both = attention_now(&manager, &id).await;
    assert_eq!(both, (Attention::Limit, Attention::Limit));
    manager.stop(&id).await.unwrap();
    events_until(&manager, &id, 0, is_status(SessionStatus::Cancelled)).await;
    let both = attention_now(&manager, &id).await;
    assert_eq!(both, (Attention::Stopped, Attention::Stopped));
}

#[tokio::test]
async fn a_failed_session_shows_error() {
    let Fixture {
        manager, dir: _dir, ..
    } = fixture().await;
    let id = manager
        .create_session(request("work", Some("broken")))
        .await
        .unwrap()
        .session
        .id;
    events_until(&manager, &id, 0, is_status(SessionStatus::Failed)).await;
    let both = attention_now(&manager, &id).await;
    assert_eq!(both, (Attention::Error, Attention::Error));
}
