//! The routes of `docs/specs/2026-11-29-github-work.md`, with each status the
//! contract documents. Items come from the dry run's samples; GitHub itself
//! is never asked.

use calin_proto::{
    LinkOrigin, PullRequestDetail, Settings, WorkIssues, WorkLink, WorkPullRequests, WorkRuns,
};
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

#[tokio::test]
async fn the_work_lists_and_a_pull_request_answer_with_the_documented_statuses() {
    let dir = TempDir::new().unwrap();
    let clones = TempDir::new().unwrap();
    let app = router(state(&dir, true).await);
    let repo = register(&app, &git_repo(clones.path(), "api")).await;

    let reply = get(&app, "/api/v1/work/pull-requests?state=all").await;
    assert_eq!(reply.status, StatusCode::OK, "{}", reply.text());
    let pulls: WorkPullRequests = reply.json();
    assert_eq!(pulls.items.len(), 3);
    let open: WorkPullRequests = get(
        &app,
        &format!("/api/v1/work/pull-requests?repo={}", repo.id),
    )
    .await
    .json();
    assert_eq!(open.items.len(), 2);
    let issues: WorkIssues = get(&app, "/api/v1/work/issues?state=closed").await.json();
    assert_eq!(issues.items.len(), 1);
    let runs: WorkRuns = get(&app, "/api/v1/work/runs").await.json();
    assert!(!runs.items.is_empty());
    for bad in [
        "/api/v1/work/pull-requests?state=closed",
        "/api/v1/work/issues?state=all",
    ] {
        get(&app, bad).await.assert_error(StatusCode::BAD_REQUEST);
    }
    get(&app, "/api/v1/work/runs?repo=nope")
        .await
        .assert_error(StatusCode::NOT_FOUND);

    let base = format!("/api/v1/repos/{}/pull-requests", repo.id);
    let reply = get(&app, &format!("{base}/5")).await;
    assert_eq!(reply.status, StatusCode::OK, "{}", reply.text());
    let detail: PullRequestDetail = reply.json();
    assert_eq!(detail.pull_request.number, 5);
    get(&app, &format!("{base}/99"))
        .await
        .assert_error(StatusCode::NOT_FOUND);
    for bad in ["0", "abc", "-1"] {
        get(&app, &format!("{base}/{bad}"))
            .await
            .assert_error(StatusCode::BAD_REQUEST);
    }
}

#[tokio::test]
async fn actions_answer_with_the_documented_statuses_and_a_merge_needs_its_confirmation() {
    let dir = TempDir::new().unwrap();
    let clones = TempDir::new().unwrap();
    let app = router(state(&dir, true).await);
    let repo = register(&app, &git_repo(clones.path(), "api")).await;
    let base = format!("/api/v1/repos/{}", repo.id);

    let reply = post(
        &app,
        &format!("{base}/pull-requests/5/comments"),
        json!({"body": "Hi"}),
    )
    .await;
    assert_eq!(reply.status, StatusCode::CREATED, "{}", reply.text());
    post(
        &app,
        &format!("{base}/issues/4/comments"),
        json!({"body": " "}),
    )
    .await
    .assert_error(StatusCode::BAD_REQUEST);
    post(
        &app,
        &format!("{base}/issues/99/comments"),
        json!({"body": "x"}),
    )
    .await
    .assert_error(StatusCode::NOT_FOUND);
    let closed = post(
        &app,
        &format!("{base}/issues/4/state"),
        json!({"state": "closed"}),
    )
    .await;
    assert_eq!(closed.status, StatusCode::NO_CONTENT, "{}", closed.text());
    let asked = post(
        &app,
        &format!("{base}/pull-requests/5/reviewers"),
        json!({"reviewer": "octocat"}),
    )
    .await;
    assert_eq!(asked.status, StatusCode::NO_CONTENT, "{}", asked.text());
    post(
        &app,
        &format!("{base}/pull-requests/5/reviewers"),
        json!({"reviewer": "--admin"}),
    )
    .await
    .assert_error(StatusCode::BAD_REQUEST);

    let merge = format!("{base}/pull-requests/6/merge");
    // Without the browser's Origin, whoever asks, nothing is merged.
    post(&app, &merge, json!({"method": "squash", "confirm": 6}))
        .await
        .assert_error(StatusCode::FORBIDDEN);
    from_app(&app, &merge, json!({"method": "squash", "confirm": 6}))
        .await
        .assert_error(StatusCode::CONFLICT);
    let ready = post_empty(&app, &format!("{base}/pull-requests/6/ready")).await;
    assert_eq!(ready.status, StatusCode::NO_CONTENT, "{}", ready.text());
    from_app(&app, &merge, json!({"method": "squash", "confirm": 5}))
        .await
        .assert_error(StatusCode::BAD_REQUEST);
    from_app(&app, &merge, json!({"method": "squash"}))
        .await
        .assert_error(StatusCode::BAD_REQUEST);
    from_app(
        &app,
        &merge,
        json!({"method": "fast_forward", "confirm": 6}),
    )
    .await
    .assert_error(StatusCode::BAD_REQUEST);
    let merged = from_app(&app, &merge, json!({"method": "squash", "confirm": 6})).await;
    assert_eq!(merged.status, StatusCode::NO_CONTENT, "{}", merged.text());

    let sent = post(&app, &format!("{base}/pull-requests/5/send-ci"), json!({})).await;
    assert_eq!(sent.status, StatusCode::OK, "{}", sent.text());
    let rerun = post_empty(&app, &format!("{base}/runs/9005/rerun")).await;
    assert_eq!(rerun.status, StatusCode::ACCEPTED, "{}", rerun.text());
    post_empty(&app, &format!("{base}/runs/abc/rerun"))
        .await
        .assert_error(StatusCode::BAD_REQUEST);

    let started = post(
        &app,
        &format!("{base}/pull-requests/5/sessions"),
        json!({"preset": "review", "permission_mode": "autonomous"}),
    )
    .await;
    assert_eq!(started.status, StatusCode::CREATED, "{}", started.text());
    post(
        &app,
        &format!("{base}/pull-requests/7/sessions"),
        json!({"preset": "fix"}),
    )
    .await
    .assert_error(StatusCode::CONFLICT);
}

/// A POST as the web app sends it: with its own origin.
async fn from_app(app: &Router, path: &str, body: serde_json::Value) -> Reply {
    let request = json_post(path)
        .header(ORIGIN, format!("http://{LOCAL}"))
        .body(Body::from(body.to_string()))
        .unwrap();
    call(app, request).await
}

#[tokio::test]
async fn lists_can_be_read_fresh_and_the_refresh_setting_is_bounded() {
    let dir = TempDir::new().unwrap();
    let app = router(state(&dir, true).await);
    let fresh = get(&app, "/api/v1/work/runs?fresh=true").await;
    assert_eq!(fresh.status, StatusCode::OK, "{}", fresh.text());
    get(&app, "/api/v1/work/pull-requests?fresh=maybe")
        .await
        .assert_error(StatusCode::BAD_REQUEST);
    let defaults: Settings = get(&app, "/api/v1/settings").await.json();
    assert_eq!(defaults.github_refresh_minutes, Some(5));
    let off = send_json(
        &app,
        Method::PUT,
        "/api/v1/settings",
        json!({"scan_roots": [], "github_refresh_minutes": 0}),
    )
    .await;
    assert_eq!(off.status, StatusCode::OK, "{}", off.text());
    assert_eq!(off.json::<Settings>().github_refresh_minutes, Some(0));
    send_json(
        &app,
        Method::PUT,
        "/api/v1/settings",
        json!({"scan_roots": [], "github_refresh_minutes": 121}),
    )
    .await
    .assert_error(StatusCode::BAD_REQUEST);
}

#[tokio::test]
async fn the_project_routes_answer_with_the_documented_statuses() {
    use calin_proto::ProjectView;
    let dir = TempDir::new().unwrap();
    let clones = TempDir::new().unwrap();
    let app = router(state(&dir, true).await);
    let repo = register(&app, &git_repo(clones.path(), "api")).await;
    let none: ProjectView = get(&app, "/api/v1/project").await.json();
    assert!(!none.configured);
    post(
        &app,
        "/api/v1/project/items/x/status",
        json!({"status_id": "y"}),
    )
    .await
    .assert_error(StatusCode::CONFLICT);
    send_json(
        &app,
        Method::PUT,
        "/api/v1/settings",
        json!({"scan_roots": [], "github_project": "acme/1"}),
    )
    .await;
    let view: ProjectView = get(&app, "/api/v1/project").await.json();
    let board = view.board.unwrap();
    let item = &board.items[0].id;
    let status = &board.statuses[2].id;
    let moved = post(
        &app,
        &format!("/api/v1/project/items/{item}/status"),
        json!({"status_id": status}),
    )
    .await;
    assert_eq!(moved.status, StatusCode::NO_CONTENT, "{}", moved.text());
    post(
        &app,
        "/api/v1/project/items/nope/status",
        json!({"status_id": status}),
    )
    .await
    .assert_error(StatusCode::NOT_FOUND);
    let added = post(
        &app,
        "/api/v1/project/items",
        json!({"repo_id": repo.id, "kind": "issue", "number": 3}),
    )
    .await;
    assert_eq!(added.status, StatusCode::NO_CONTENT, "{}", added.text());
}

#[tokio::test]
async fn an_impact_report_starts_and_is_read_with_the_documented_statuses() {
    use calin_proto::ImpactReport;
    let dir = TempDir::new().unwrap();
    let clones = TempDir::new().unwrap();
    let app = router(state(&dir, true).await);
    let repo = register(&app, &git_repo(clones.path(), "api")).await;
    let started = post(
        &app,
        &format!("/api/v1/repos/{}/pull-requests/5/impact", repo.id),
        json!({}),
    )
    .await;
    assert_eq!(started.status, StatusCode::CREATED, "{}", started.text());
    let id = started.json::<SessionDetail>().session.id;
    wait_for(&app, &id, SessionStatus::Review).await;
    let report: ImpactReport = get(&app, &format!("/api/v1/sessions/{id}/report"))
        .await
        .json();
    assert!(report.markdown.is_some());
    post(
        &app,
        &format!("/api/v1/repos/{}/pull-requests/99/impact", repo.id),
        json!({}),
    )
    .await
    .assert_error(StatusCode::NOT_FOUND);
    let plain = create(&app, "x").await;
    get(
        &app,
        &format!("/api/v1/sessions/{}/report", plain.session.id),
    )
    .await
    .assert_error(StatusCode::NOT_FOUND);
}
