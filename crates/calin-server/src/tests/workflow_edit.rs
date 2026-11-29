//! Editing workflows through the API (workspace spec, section 4).

use calin_proto::{SavedWorkflow, WorkflowCheck, WorkflowSource};

use super::*;

const VALID: &str = "version: 1\nname: Try\nnodes:\n  - { id: start, type: start }\n  - { id: work, type: agent, prompt: \"{{task}}\" }\n  - { id: ok, type: end }\nedges:\n  - { from: start, to: work }\n  - { from: work.done, to: ok }\n";

/// `PUT /workflows/{id}` as the web app sends it: confirmed for that
/// workflow and that choice of committing.
async fn save(page: &Page, id: &str, commit: bool, yaml: &str) -> Reply {
    let action = json!({ "action": "save_workflow", "workflow_id": id, "commit": commit });
    let body = json!({ "yaml": yaml, "commit": commit });
    page.confirmed(
        Method::PUT,
        &format!("/api/v1/workflows/{id}"),
        action,
        Some(body),
    )
    .await
}

#[tokio::test]
async fn a_workflow_is_saved_only_with_the_web_apps_confirmation_for_it() {
    let dir = TempDir::new().unwrap();
    let app = router(state(&dir, true).await);
    let body = json!({ "yaml": VALID, "commit": true });
    send_json(&app, Method::PUT, "/api/v1/workflows/try", body.clone())
        .await
        .assert_error(StatusCode::FORBIDDEN);
    // A confirmation to save without committing does not commit.
    let page = Page::pair(&app).await;
    let token = page
        .token(json!({ "action": "save_workflow", "workflow_id": "try", "commit": false }))
        .await;
    page.send_with(Method::PUT, "/api/v1/workflows/try", &token, Some(body))
        .await
        .assert_error(StatusCode::FORBIDDEN);
}

#[tokio::test]
async fn a_workflow_is_checked_saved_into_the_home_repo_and_committed_alone() {
    let dir = TempDir::new().unwrap();
    let app = router(state(&dir, true).await);

    let checked: WorkflowCheck = post(&app, "/api/v1/workflows/check", json!({ "yaml": VALID }))
        .await
        .json();
    assert!(checked.problems.is_empty(), "{:?}", checked.problems);
    let draft = checked.draft.unwrap();
    let rendered: WorkflowCheck = post(&app, "/api/v1/workflows/check", json!({ "draft": draft }))
        .await
        .json();
    assert!(rendered.problems.is_empty());

    // No home repo: nowhere to save.
    let page = Page::pair(&app).await;
    save(&page, "try", false, VALID)
        .await
        .assert_error(StatusCode::CONFLICT);

    let home = git_repo(dir.path(), "home");
    std::fs::write(home.join("other.txt"), "staged\n").unwrap();
    git(&home, &["add", "other.txt"]);
    let settings = send_json(
        &app,
        Method::PUT,
        "/api/v1/settings",
        json!({ "home_repo": home }),
    )
    .await;
    assert_eq!(settings.status, StatusCode::OK, "{}", settings.text());

    save(&page, "quick", false, VALID)
        .await
        .assert_error(StatusCode::BAD_REQUEST);
    save(&page, "try", false, "version: 1\n")
        .await
        .assert_error(StatusCode::BAD_REQUEST);
    get(&app, "/api/v1/workflows/try/source")
        .await
        .assert_error(StatusCode::NOT_FOUND);

    let reply = save(&page, "try", true, VALID).await;
    assert_eq!(reply.status, StatusCode::OK, "{}", reply.text());
    let saved: SavedWorkflow = reply.json();
    assert!(saved.created && saved.commit.is_some());
    assert_eq!(saved.path, ".calin/workflows/try.yaml");
    let committed = git(&home, &["show", "--name-only", "--format=%s", "HEAD"]);
    assert_eq!(
        committed,
        "feat(workflows): add try\n\n.calin/workflows/try.yaml"
    );
    assert_eq!(
        git(&home, &["diff", "--cached", "--name-only"]),
        "other.txt"
    );

    let source: WorkflowSource = get(&app, "/api/v1/workflows/try/source").await.json();
    assert_eq!(source.yaml, VALID);
    let listed = get(&app, "/api/v1/workflows").await.text();
    assert!(listed.contains("\"id\":\"try\""), "{listed}");

    // Saved again without a commit: written, not committed.
    let changed = VALID.replace("name: Try", "name: Tried");
    let again: SavedWorkflow = save(&page, "try", false, &changed).await.json();
    assert!(!again.created && again.commit.is_none());
    assert_eq!(
        git(&home, &["status", "--porcelain", "--", ".calin"]),
        "M .calin/workflows/try.yaml"
    );

    // A link planted where a workflow file goes is neither read nor written through.
    let outside = dir.path().join("outside.txt");
    std::fs::write(&outside, "secret\n").unwrap();
    std::os::unix::fs::symlink(&outside, home.join(".calin/workflows/linked.yaml")).unwrap();
    assert!(
        get(&app, "/api/v1/workflows/linked/source")
            .await
            .status
            .is_client_error()
    );
    save(&page, "linked", false, VALID)
        .await
        .assert_error(StatusCode::BAD_REQUEST);
    assert_eq!(std::fs::read_to_string(&outside).unwrap(), "secret\n");
}
