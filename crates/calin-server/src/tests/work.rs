//! The routes of `docs/specs/2026-11-29-github-work.md`, with each status the
//! contract documents. Items come from the dry run's samples; GitHub itself
//! is never asked.

use calin_proto::{LinkOrigin, WorkLink};
use serde_json::json;

use super::*;

#[tokio::test]
async fn links_are_made_listed_and_removed_with_the_documented_statuses() {
    let dir = TempDir::new().unwrap();
    let clones = TempDir::new().unwrap();
    let state = state(&dir, true).await;
    let app = router(state.clone());
    let repo = register(&app, &git_repo(clones.path(), "api")).await;
    let detail = create_with(
        &app,
        json!({"prompt": "Fix it", "permission_mode": "autonomous",
               "issue": {"repo_id": repo.id, "number": 4}, "repos": []}),
    )
    .await;
    let id = detail.session.id;
    let links = format!("/api/v1/sessions/{id}/links");

    let reply = post(
        &app,
        &links,
        json!({"repo_id": repo.id, "kind": "pull_request", "number": 5}),
    )
    .await;
    assert_eq!(reply.status, StatusCode::CREATED, "{}", reply.text());
    let made: WorkLink = reply.json();
    assert_eq!((made.number, made.origin), (5, LinkOrigin::User));
    post(
        &app,
        &links,
        json!({"repo_id": repo.id, "kind": "pull_request", "number": 5}),
    )
    .await
    .assert_error(StatusCode::CONFLICT);
    for wrong in [
        json!({"repo_id": repo.id, "kind": "issue", "number": 99}),
        json!({"repo_id": "nope", "kind": "issue", "number": 1}),
        json!({"repo_id": repo.id, "kind": "commit", "number": 1}),
    ] {
        post(&app, &links, wrong)
            .await
            .assert_error(StatusCode::BAD_REQUEST);
    }
    post(
        &app,
        "/api/v1/sessions/nope/links",
        json!({"repo_id": repo.id, "kind": "issue", "number": 3}),
    )
    .await
    .assert_error(StatusCode::NOT_FOUND);

    let all: Vec<WorkLink> = get(&app, &format!("/api/v1/links?session={id}"))
        .await
        .json();
    let origins: Vec<LinkOrigin> = all.iter().map(|link| link.origin).collect();
    assert_eq!(origins, [LinkOrigin::StartedFrom, LinkOrigin::User]);
    let by_item: Vec<WorkLink> = get(
        &app,
        &format!("/api/v1/links?repo={}&kind=issue&number=4", repo.id),
    )
    .await
    .json();
    assert_eq!(by_item.len(), 1);
    get(&app, "/api/v1/links?kind=commit")
        .await
        .assert_error(StatusCode::BAD_REQUEST);
    let got: SessionDetail = get(&app, &format!("/api/v1/sessions/{id}")).await.json();
    assert_eq!(got.links, all);

    let one = |kind: &str, number: u32| {
        format!("{links}?repo_id={}&kind={kind}&number={number}", repo.id)
    };
    delete(&app, &one("issue", 4))
        .await
        .assert_error(StatusCode::CONFLICT);
    let removed = delete(&app, &one("pull_request", 5)).await;
    assert_eq!(removed.status, StatusCode::NO_CONTENT, "{}", removed.text());
    delete(&app, &one("pull_request", 5))
        .await
        .assert_error(StatusCode::NOT_FOUND);
    delete(&app, &format!("{links}?repo_id=x"))
        .await
        .assert_error(StatusCode::BAD_REQUEST);
}
