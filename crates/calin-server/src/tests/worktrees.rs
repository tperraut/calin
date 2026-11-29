//! The worktree routes (workspace spec, section 2), end to end through the
//! router: list, remove with what each refusal says, recreate.

use calin_proto::{RemoveWorktreesResult, SessionRepo, WorktreeInfo};

use super::*;

#[tokio::test]
async fn worktrees_are_listed_removed_and_recreated_through_the_api() {
    let dir = TempDir::new().unwrap();
    let app = router(state(&dir, true).await);
    let clone = git_repo(dir.path(), "api");
    let repo = register(&app, &clone).await;
    let detail = create_with(
        &app,
        json!({
            "prompt": "work",
            "permission_mode": "autonomous",
            "repos": [{ "repo_id": repo.id, "mode": "write" }],
        }),
    )
    .await;
    let id = detail.session.id;
    let settled = wait_for(&app, &id, SessionStatus::Review).await;
    let session_repo = settled.repos[0].id.clone();

    let listed: Vec<WorktreeInfo> = get(&app, "/api/v1/worktrees").await.json();
    assert_eq!(listed.len(), 1);
    assert_eq!(listed[0].session_repo_id, session_repo);

    let body = json!({
        "worktrees": [
            { "session_id": id, "session_repo_id": session_repo },
            { "session_id": UNKNOWN_SESSION, "session_repo_id": "x" },
        ],
        "discard_unsaved": true,
    });
    // Not without the web app's confirmation, nor with one for other worktrees.
    post(&app, "/api/v1/worktrees/remove", body.clone())
        .await
        .assert_error(StatusCode::FORBIDDEN);
    let page = Page::pair(&app).await;
    let mut action = body.clone();
    action["action"] = json!("remove_worktrees");
    action["delete_attachments"] = json!(false);
    let mut other = action.clone();
    other["discard_unsaved"] = json!(false);
    let token = page.token(other).await;
    page.send_with(
        Method::POST,
        "/api/v1/worktrees/remove",
        &token,
        Some(body.clone()),
    )
    .await
    .assert_error(StatusCode::FORBIDDEN);
    let reply = page
        .confirmed(Method::POST, "/api/v1/worktrees/remove", action, Some(body))
        .await;
    assert_eq!(reply.status, StatusCode::OK, "{}", reply.text());
    let result: RemoveWorktreesResult = reply.json();
    assert_eq!(result.removed.len(), 1);
    assert_eq!(result.refused.len(), 1);
    assert!(result.refused[0].reason.contains("unknown session"));
    let left: Vec<WorktreeInfo> = get(&app, "/api/v1/worktrees").await.json();
    assert!(left.is_empty());

    let path = format!("/api/v1/sessions/{id}/repos/{session_repo}/worktree");
    let back = post_empty(&app, &path).await;
    assert_eq!(back.status, StatusCode::CREATED, "{}", back.text());
    let _: SessionRepo = back.json();
    post_empty(&app, &path)
        .await
        .assert_error(StatusCode::CONFLICT);
    post_empty(&app, &format!("/api/v1/sessions/{id}/repos/nope/worktree"))
        .await
        .assert_error(StatusCode::NOT_FOUND);
}
