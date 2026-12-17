//! The routes of `docs/specs/2026-11-29-github-work.md`, with each status the
//! contract documents. Items come from the dry run's samples; GitHub itself
//! is never asked.

use calin_proto::{
    COPILOT_REVIEWER, ChangeStatus, LinkOrigin, PullRequestDetail, PullRequestDiff, Settings,
    WorkIssues, WorkLink, WorkPullRequests, WorkRuns,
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
async fn review_links_leave_the_task_card_when_removed_through_the_api() {
    let dir = TempDir::new().unwrap();
    let clones = TempDir::new().unwrap();
    let state = state(&dir, true).await;
    state
        .manager()
        .set_tool_endpoint(format!("http://{LOCAL}/api/v1/mcp"));
    let app = router(state.clone());
    let repo = register(&app, &git_repo(clones.path(), "web")).await;
    let task = create_with(
        &app,
        json!({"prompt": "Review web #5", "permission_mode": "autonomous"}),
    )
    .await;
    let id = task.session.id;
    let detail = wait_for(&app, &id, SessionStatus::Review).await;
    let agent = calin_core::AgentRef {
        session_id: id.clone(),
        agent_id: detail.agents[0].id.clone(),
    };
    let target = calin_core::ReviewTarget::Url {
        url: "https://github.com/sample-org/web/pull/5".into(),
    };
    state
        .manager()
        .agent_link_pull_request(&agent, target)
        .await
        .unwrap();

    let session = format!("/api/v1/sessions/{id}");
    let pulls = format!("{session}/pull-requests");
    let before: Vec<calin_proto::WorkPullRequest> = get(&app, &pulls).await.json();
    assert_eq!(before.len(), 1);
    assert_eq!(before[0].number, 5);
    assert_eq!(before[0].repo_id, repo.id);
    let link = format!(
        "{session}/links?repo_id={}&kind=pull_request&number=5",
        repo.id
    );
    assert_eq!(delete(&app, &link).await.status, StatusCode::NO_CONTENT);
    let after: Vec<calin_proto::WorkPullRequest> = get(&app, &pulls).await.json();
    assert!(after.is_empty());
    let detail: SessionDetail = get(&app, &session).await.json();
    assert!(detail.session.linked_pull_requests.is_empty());
    assert!(detail.links.is_empty());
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
    assert_eq!(issues.items.len(), 2);
    // Only the issues assigned to the signed-in user (the sample user in dry run).
    let all: WorkIssues = get(&app, "/api/v1/work/issues").await.json();
    let mine: WorkIssues = get(&app, "/api/v1/work/issues?assignee=me").await.json();
    assert!(!mine.items.is_empty() && mine.items.len() < all.items.len());
    let runs: WorkRuns = get(&app, "/api/v1/work/runs").await.json();
    assert!(!runs.items.is_empty());
    for bad in [
        "/api/v1/work/pull-requests?state=closed",
        "/api/v1/work/issues?state=all",
        "/api/v1/work/issues?assignee=you",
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

    // The diff: three made-up files in dry run, read only, same errors as the page.
    let reply = get(&app, &format!("{base}/5/diff")).await;
    assert_eq!(reply.status, StatusCode::OK, "{}", reply.text());
    let diff: PullRequestDiff = reply.json();
    let files: Vec<_> = diff
        .files
        .iter()
        .map(|file| (file.path.as_str(), file.status))
        .collect();
    assert_eq!(
        files,
        [
            ("src/greeting.rs", ChangeStatus::Modified),
            ("docs/notes.md", ChangeStatus::Added),
            ("src/legacy.rs", ChangeStatus::Deleted),
        ]
    );
    assert!(!diff.truncated);
    get(&app, &format!("{base}/99/diff"))
        .await
        .assert_error(StatusCode::NOT_FOUND);
    get(&app, &format!("{base}/abc/diff"))
        .await
        .assert_error(StatusCode::BAD_REQUEST);
    get(&app, "/api/v1/repos/nope/pull-requests/5/diff")
        .await
        .assert_error(StatusCode::NOT_FOUND);
}

#[tokio::test]
async fn actions_answer_with_the_documented_statuses_and_each_needs_its_confirmation() {
    let dir = TempDir::new().unwrap();
    let clones = TempDir::new().unwrap();
    let app = router(state(&dir, true).await);
    let repo = register(&app, &git_repo(clones.path(), "api")).await;
    let id = repo.id.clone();
    let base = format!("/api/v1/repos/{id}");
    let page = Page::pair(&app).await;
    let comment = |kind: &str, number: u32| json!({"action": "comment", "repo_id": id, "kind": kind, "number": number});

    let reply = page
        .confirmed(
            Method::POST,
            &format!("{base}/pull-requests/5/comments"),
            comment("pull_request", 5),
            Some(json!({"body": "Hi"})),
        )
        .await;
    assert_eq!(reply.status, StatusCode::CREATED, "{}", reply.text());
    page.confirmed(
        Method::POST,
        &format!("{base}/issues/4/comments"),
        comment("issue", 4),
        Some(json!({"body": " "})),
    )
    .await
    .assert_error(StatusCode::BAD_REQUEST);
    page.confirmed(
        Method::POST,
        &format!("{base}/issues/99/comments"),
        comment("issue", 99),
        Some(json!({"body": "x"})),
    )
    .await
    .assert_error(StatusCode::NOT_FOUND);
    let closed = page
        .confirmed(
            Method::POST,
            &format!("{base}/issues/4/state"),
            json!({"action": "issue_state", "repo_id": id, "number": 4, "state": "closed"}),
            Some(json!({"state": "closed"})),
        )
        .await;
    assert_eq!(closed.status, StatusCode::NO_CONTENT, "{}", closed.text());
    let review = |reviewer: &str| json!({"action": "request_review", "repo_id": id, "number": 5, "reviewer": reviewer});
    let asked = page
        .confirmed(
            Method::POST,
            &format!("{base}/pull-requests/5/reviewers"),
            review("octocat"),
            Some(json!({"reviewer": "octocat"})),
        )
        .await;
    assert_eq!(asked.status, StatusCode::NO_CONTENT, "{}", asked.text());
    page.confirmed(
        Method::POST,
        &format!("{base}/pull-requests/5/reviewers"),
        review("--admin"),
        Some(json!({"reviewer": "--admin"})),
    )
    .await
    .assert_error(StatusCode::BAD_REQUEST);
    // Copilot is asked as `@copilot`, with its own confirmation; a word after it is no reviewer.
    let reviewers = format!("{base}/pull-requests/5/reviewers");
    post(&app, &reviewers, json!({"reviewer": COPILOT_REVIEWER}))
        .await
        .assert_error(StatusCode::FORBIDDEN);
    page.confirmed(
        Method::POST,
        &reviewers,
        review("@copilot please"),
        Some(json!({"reviewer": "@copilot please"})),
    )
    .await
    .assert_error(StatusCode::BAD_REQUEST);
    let copilot = page
        .confirmed(
            Method::POST,
            &reviewers,
            review(COPILOT_REVIEWER),
            Some(json!({"reviewer": COPILOT_REVIEWER})),
        )
        .await;
    assert_eq!(copilot.status, StatusCode::NO_CONTENT, "{}", copilot.text());
    let five = get(&app, &format!("{base}/pull-requests/5"))
        .await
        .json::<PullRequestDetail>();
    assert!(five.review_requests.contains(&COPILOT_REVIEWER.to_owned()));
    // Dry run's Copilot review, with its two threads.
    assert_eq!(five.review_threads.len(), 2);
    assert_eq!(five.review_threads_problem, None);
    let review_id = five.reviews.iter().find_map(|r| r.id.clone());
    assert!(review_id.is_some() && five.review_threads.iter().all(|t| t.review_id == review_id));

    let merge = format!("{base}/pull-requests/6/merge");
    let head = get(&app, &format!("{base}/pull-requests/6"))
        .await
        .json::<PullRequestDetail>()
        .head_sha
        .unwrap();
    let merging = |method: &str, head: &str| json!({"action": "merge", "repo_id": id, "number": 6, "method": method, "head_sha": head});
    let body = json!({"method": "squash", "confirm": 6, "head_sha": head});
    // Without the web app's confirmation, whoever asks, nothing is merged:
    // not even with its origin.
    post(&app, &merge, body.clone())
        .await
        .assert_error(StatusCode::FORBIDDEN);
    from_app(&app, &merge, body.clone())
        .await
        .assert_error(StatusCode::FORBIDDEN);
    // A draft is not merged.
    page.confirmed(
        Method::POST,
        &merge,
        merging("squash", &head),
        Some(body.clone()),
    )
    .await
    .assert_error(StatusCode::CONFLICT);
    let ready = page
        .confirmed(
            Method::POST,
            &format!("{base}/pull-requests/6/ready"),
            json!({"action": "mark_ready", "repo_id": id, "number": 6}),
            None,
        )
        .await;
    assert_eq!(ready.status, StatusCode::NO_CONTENT, "{}", ready.text());
    // A confirmation for another method, or another head, does not merge.
    for (method, sha) in [("merge", head.as_str()), ("squash", &"f".repeat(40))] {
        page.confirmed(
            Method::POST,
            &merge,
            merging(method, sha),
            Some(body.clone()),
        )
        .await
        .assert_error(StatusCode::FORBIDDEN);
    }
    // The head the dialog showed is no longer the pull request's.
    let moved = "f".repeat(40);
    page.confirmed(
        Method::POST,
        &merge,
        merging("squash", &moved),
        Some(json!({"method": "squash", "confirm": 6, "head_sha": moved})),
    )
    .await
    .assert_error(StatusCode::CONFLICT);
    // The number in the path, and a head commit, are required.
    page.confirmed(
        Method::POST,
        &merge,
        merging("squash", &head),
        Some(json!({"method": "squash", "confirm": 5, "head_sha": head})),
    )
    .await
    .assert_error(StatusCode::BAD_REQUEST);
    for bad in [
        json!({"method": "squash", "confirm": 6}),
        json!({"method": "squash"}),
        json!({"method": "fast_forward", "confirm": 6, "head_sha": head}),
    ] {
        page.confirmed(Method::POST, &merge, merging("squash", &head), Some(bad))
            .await
            .assert_error(StatusCode::BAD_REQUEST);
    }
    // A head that is not a commit id never reaches `gh`.
    page.confirmed(
        Method::POST,
        &merge,
        merging("squash", "HEAD"),
        Some(json!({"method": "squash", "confirm": 6, "head_sha": "HEAD"})),
    )
    .await
    .assert_error(StatusCode::BAD_REQUEST);
    let merged = page
        .confirmed(Method::POST, &merge, merging("squash", &head), Some(body))
        .await;
    assert_eq!(merged.status, StatusCode::NO_CONTENT, "{}", merged.text());

    let sent = post(&app, &format!("{base}/pull-requests/5/send-ci"), json!({})).await;
    assert_eq!(sent.status, StatusCode::OK, "{}", sent.text());
    let rerun = format!("{base}/runs/9005/rerun");
    post_empty(&app, &rerun)
        .await
        .assert_error(StatusCode::FORBIDDEN);
    let again = json!({"action": "rerun", "repo_id": id, "run_id": 9005});
    let reran = page.confirmed(Method::POST, &rerun, again, None).await;
    assert_eq!(reran.status, StatusCode::ACCEPTED, "{}", reran.text());
    let token = page
        .token(json!({"action": "rerun", "repo_id": id, "run_id": 1}))
        .await;
    page.send_with(
        Method::POST,
        &format!("{base}/runs/abc/rerun"),
        &token,
        None,
    )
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
    let page = Page::pair(&app).await;
    let moving = |item: &str, status: &str| json!({"action": "project_move", "item_id": item, "status_id": status});
    let move_to = |item: String, status: String| {
        let page = &page;
        async move {
            page.confirmed(
                Method::POST,
                &format!("/api/v1/project/items/{item}/status"),
                moving(&item, &status),
                Some(json!({"status_id": status})),
            )
            .await
        }
    };
    let none: ProjectView = get(&app, "/api/v1/project").await.json();
    assert!(!none.configured);
    move_to("x".to_owned(), "y".to_owned())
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
    // Not without a confirmation for that item and that status.
    let path = format!("/api/v1/project/items/{item}/status");
    post(&app, &path, json!({"status_id": status}))
        .await
        .assert_error(StatusCode::FORBIDDEN);
    let token = page.token(moving(item, "other")).await;
    page.send_with(
        Method::POST,
        &path,
        &token,
        Some(json!({"status_id": status})),
    )
    .await
    .assert_error(StatusCode::FORBIDDEN);
    let moved = move_to(item.clone(), status.clone()).await;
    assert_eq!(moved.status, StatusCode::NO_CONTENT, "{}", moved.text());
    move_to("nope".to_owned(), status.clone())
        .await
        .assert_error(StatusCode::NOT_FOUND);
    let item = json!({"repo_id": repo.id, "kind": "issue", "number": 3});
    post(&app, "/api/v1/project/items", item.clone())
        .await
        .assert_error(StatusCode::FORBIDDEN);
    let mut adding = item.clone();
    adding["action"] = json!("project_add");
    let added = page
        .confirmed(Method::POST, "/api/v1/project/items", adding, Some(item))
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
