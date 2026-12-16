//! The worktree routes (workspace spec, section 2), end to end through the
//! router: list, remove with what each refusal says, recreate.

use calin_proto::{
    CleanupMerged, CleanupPlan, CleanupResult, RemoveWorktreesResult, RepoChanges, SessionRepo,
    WorktreeInfo,
};

use super::*;

async fn worktree_session(app: &Router, repo: &Repo) -> SessionDetail {
    let detail = create_with(
        app,
        json!({
            "prompt": "work",
            "permission_mode": "autonomous",
            "repos": [{ "repo_id": repo.id, "mode": "write" }],
        }),
    )
    .await;
    wait_for(app, &detail.session.id, SessionStatus::Review).await
}

#[tokio::test]
#[ignore = "release benchmark for Settings → Worktrees"]
async fn measure_worktree_requests() {
    let dir = TempDir::new().unwrap();
    let app = router(state(&dir, true).await);
    let repo = register(&app, &git_repo(dir.path(), "api")).await;
    let mut ids = Vec::new();
    for index in 0..12 {
        let session = worktree_session(&app, &repo).await;
        let id = session.session.id;
        if index < 8 {
            let reply = post_empty(&app, &format!("/api/v1/sessions/{id}/archive")).await;
            assert_eq!(reply.status, StatusCode::NO_CONTENT, "{}", reply.text());
        }
        ids.push(id);
    }

    let start = std::time::Instant::now();
    let list = get(&app, "/api/v1/worktrees").await;
    let listed = start.elapsed();
    assert_eq!(list.status, StatusCode::OK);
    let rows: Vec<WorktreeInfo> = list.json();
    assert_eq!(rows.len(), ids.len());
    for (row, id) in rows.iter().zip(ids.iter().rev()) {
        assert_eq!(&row.session_id, id);
        assert!(row.uncommitted > 0);
    }

    let start = std::time::Instant::now();
    let preview = get(&app, "/api/v1/worktrees/cleanup").await;
    let planned = start.elapsed();
    assert_eq!(preview.status, StatusCode::OK);
    let plan: CleanupPlan = preview.json();
    assert_eq!(plan.items.len(), 8);
    assert_eq!(plan.skipped.len(), 4);
    for (item, id) in plan.items.iter().zip(&ids) {
        assert_eq!(&item.session_id, id);
        assert!(item.worktree && item.uncommitted > 0);
    }
    for (skip, id) in plan.skipped.iter().zip(&ids[8..]) {
        assert_eq!(&skip.session_id, id);
        assert!(skip.reason.contains("not archived"));
    }
    println!("list={listed:?} preview={planned:?}");
}

#[tokio::test]
async fn a_clean_up_runs_only_the_plan_its_confirmation_names_and_only_once() {
    let dir = TempDir::new().unwrap();
    let app = router(state(&dir, true).await);
    let clone = git_repo(dir.path(), "api");
    let repo = register(&app, &clone).await;
    let settled = worktree_session(&app, &repo).await;
    let id = settled.session.id;
    let branch = settled.repos[0].branch.clone().unwrap();
    // The mock agent leaves a file behind: without it nothing was done at all.
    let worktree = Path::new(&settled.repos[0].path);
    let unsaved: CleanupPlan = get(&app, &format!("/api/v1/worktrees/cleanup?task={id}"))
        .await
        .json();
    assert!(
        !unsaved.all_merged && unsaved.items[0].uncommitted > 0,
        "{unsaved:?}"
    );
    git(worktree, &["checkout", "-q", "--", "."]);
    git(worktree, &["clean", "-fdq"]);

    let plan: CleanupPlan = get(&app, &format!("/api/v1/worktrees/cleanup?task={id}"))
        .await
        .json();
    assert!(plan.all_merged, "{plan:?}");
    assert_eq!(plan.items[0].merged, Some(CleanupMerged::Empty));
    get(&app, "/api/v1/worktrees/cleanup?task=nope")
        .await
        .assert_error(StatusCode::NOT_FOUND);
    let page = Page::pair(&app).await;
    let archived = call(
        &app,
        page.request(Method::POST, &format!("/api/v1/sessions/{id}/archive"))
            .body(Body::empty())
            .unwrap(),
    )
    .await;
    assert_eq!(
        archived.status,
        StatusCode::NO_CONTENT,
        "{}",
        archived.text()
    );

    let item = &plan.items[0];
    let target = json!({
        "session_id": item.session_id,
        "session_repo_id": item.session_repo_id,
        "branch": item.branch,
        "worktree": item.worktree,
        "local_tip": item.local_tip,
    });
    let scope = json!({ "scope": "task", "session_id": id });
    let body = json!({ "scope": scope, "items": [target], "discard_unsaved": false });
    let mut action = body.clone();
    action["action"] = json!("clean_up");
    const CLEANUP: &str = "/api/v1/worktrees/cleanup";

    // Unconfirmed: refused before the handler.
    post(&app, CLEANUP, body.clone())
        .await
        .assert_error(StatusCode::FORBIDDEN);
    // A token for another plan (another tip, or discarding unsaved work) runs nothing.
    for (field, value) in [
        ("local_tip", json!("0".repeat(40))),
        ("worktree", json!(false)),
    ] {
        let mut other = action.clone();
        other["items"][0][field] = value;
        let token = page.token(other).await;
        page.send_with(Method::POST, CLEANUP, &token, Some(body.clone()))
            .await
            .assert_error(StatusCode::FORBIDDEN);
    }
    let mut other = action.clone();
    other["discard_unsaved"] = json!(true);
    let token = page.token(other).await;
    page.send_with(Method::POST, CLEANUP, &token, Some(body.clone()))
        .await
        .assert_error(StatusCode::FORBIDDEN);
    assert!(Path::new(&settled.repos[0].path).exists());

    // Its own token runs it, once.
    let token = page.token(action).await;
    let reply = page
        .send_with(Method::POST, CLEANUP, &token, Some(body.clone()))
        .await;
    assert_eq!(reply.status, StatusCode::OK, "{}", reply.text());
    let result: CleanupResult = reply.json();
    let done = &result.items[0];
    assert!(done.worktree_removed && done.local_deleted, "{result:?}");
    page.send_with(Method::POST, CLEANUP, &token, Some(body))
        .await
        .assert_error(StatusCode::FORBIDDEN);
    assert!(!Path::new(&settled.repos[0].path).exists());
    let full = format!("refs/heads/{branch}");
    let exists = std::process::Command::new("git")
        .args(["rev-parse", "--verify", "--quiet", &full])
        .current_dir(&clone)
        .status()
        .unwrap()
        .success();
    assert!(!exists, "{branch} should be gone");

    // The task stays readable.
    let changes: Vec<RepoChanges> = get(&app, &format!("/api/v1/sessions/{id}/changes"))
        .await
        .json();
    assert!(changes[0].branch_deleted && changes[0].files.is_empty());
}

#[tokio::test]
async fn worktrees_are_listed_removed_and_recreated_through_the_api() {
    let dir = TempDir::new().unwrap();
    let app = router(state(&dir, true).await);
    let clone = git_repo(dir.path(), "api");
    let repo = register(&app, &clone).await;
    let settled = worktree_session(&app, &repo).await;
    let id = settled.session.id;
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
