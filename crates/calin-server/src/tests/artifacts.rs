//! The Artifacts routes (design spec, "Artifacts"): what a session produced is
//! listed wherever and however it was written, and served so that nothing in
//! it can run on the app's origin.

use axum::http::header::{CONTENT_SECURITY_POLICY, X_CONTENT_TYPE_OPTIONS, X_FRAME_OPTIONS};
use calin_proto::{Artifact, ArtifactKind};

use super::*;

fn list_url(ws: &Workspace) -> String {
    format!("/api/v1/sessions/{}/artifacts", ws.session_id)
}

fn file_url(ws: &Workspace, repo: &str, path: &str) -> String {
    format!(
        "/api/v1/sessions/{}/artifacts/file?repo={repo}&path={path}",
        ws.session_id
    )
}

async fn listed(ws: &Workspace) -> Vec<Artifact> {
    let reply = get(&ws.app, &list_url(ws)).await;
    assert_eq!(reply.status, StatusCode::OK, "{}", reply.text());
    reply.json()
}

/// The bug of issue 8: archify writes `.archify/<type>-<slug>-<time>/<slug>.html`
/// from a shell command, in a folder the repo ignores. No file-write tool call
/// and no `git status` line mention it, yet it is the session's output.
#[tokio::test]
async fn a_graph_a_shell_wrote_in_an_ignored_folder_is_an_artifact() {
    let ws = workspace().await;
    std::fs::write(ws.worktree.join(".gitignore"), ".archify/\nnode_modules/\n").unwrap();
    let graph = ".archify/architecture-calin-20261206/calin.html";
    for (path, content) in [
        (graph, "<html><script>1</script></html>"),
        (".archify/architecture-calin-20261206/calin.svg", "<svg/>"),
        ("docs/shot.PNG", "png"),
        // Dependencies, other file types and untouched tracked files are not artifacts.
        ("node_modules/pkg/index.html", "<html/>"),
        ("notes.txt", "text"),
    ] {
        let path = ws.worktree.join(path);
        std::fs::create_dir_all(path.parent().unwrap()).unwrap();
        std::fs::write(path, content).unwrap();
    }

    let found = listed(&ws).await;
    let mut paths: Vec<(&str, ArtifactKind)> = found
        .iter()
        .map(|artifact| (artifact.path.as_str(), artifact.kind))
        .collect();
    paths.sort_by_key(|(path, _)| *path);
    assert_eq!(
        paths,
        [
            (graph, ArtifactKind::Html),
            (
                ".archify/architecture-calin-20261206/calin.svg",
                ArtifactKind::Svg
            ),
            // The mock agent's own notes: untracked, not ignored.
            ("calin-mock-notes.md", ArtifactKind::Markdown),
            ("docs/shot.PNG", ArtifactKind::Image),
        ]
    );
    let html = found.iter().find(|a| a.path == graph).unwrap();
    assert!(html.for_user);
    assert_eq!(html.session_id, ws.session_id);
    assert_eq!(html.repo.as_deref(), Some("api"));
    assert!(
        ws.api_url
            .ends_with(html.session_repo_id.as_deref().unwrap())
    );
    assert_eq!(html.size, 31);
    assert!(html.modified > 0);
}

#[tokio::test]
async fn an_artifact_is_served_inert_and_only_from_inside_the_worktree() {
    let ws = workspace().await;
    let app = &ws.app;
    std::fs::write(
        ws.worktree.join("page.html"),
        "<script>fetch('/api/v1/sessions')</script>",
    )
    .unwrap();
    std::fs::write(ws.worktree.join("note.md"), "# note\n").unwrap();
    let repo = ws.api_url.rsplit('/').next().unwrap().to_owned();

    let page = get(app, &file_url(&ws, &repo, "page.html")).await;
    assert_eq!(page.status, StatusCode::OK, "{}", page.text());
    assert_eq!(page.content_type(), "text/html; charset=utf-8");
    assert_eq!(page.body, b"<script>fetch('/api/v1/sessions')</script>");
    // Opaque origin (no `allow-same-origin`): no cookie, no storage, no app
    // API. Nothing may load or connect from the page either.
    let policy = page.headers[CONTENT_SECURITY_POLICY].to_str().unwrap();
    assert!(policy.contains("sandbox allow-scripts"), "{policy}");
    assert!(!policy.contains("allow-same-origin"), "{policy}");
    assert!(policy.starts_with("default-src 'none'"), "{policy}");
    assert!(!policy.contains("connect-src"), "{policy}");
    assert_eq!(page.headers[X_CONTENT_TYPE_OPTIONS], "nosniff");
    // The app frames it, and nobody else may.
    assert_eq!(page.headers[X_FRAME_OPTIONS], "SAMEORIGIN");
    assert!(policy.contains("frame-ancestors 'self'"), "{policy}");

    let note = get(app, &file_url(&ws, &repo, "note.md")).await;
    assert_eq!(note.content_type(), "text/plain; charset=utf-8");
    assert_eq!(note.body, b"# note\n");

    // Never a file that is not of an artifact type, whatever its path.
    let secret = ws.clones.path().join("secret.html");
    std::fs::write(&secret, "secret\n").unwrap();
    std::os::unix::fs::symlink(&secret, ws.worktree.join("link.html")).unwrap();
    // A link inside the worktree to a file that is no artifact: its name passes, its target does not.
    std::fs::write(ws.worktree.join(".env"), "secret\n").unwrap();
    std::os::unix::fs::symlink(".env", ws.worktree.join("inroot.html")).unwrap();
    std::os::unix::fs::symlink(ws.clones.path(), ws.worktree.join("outside")).unwrap();
    std::os::unix::fs::symlink(ws.worktree.join(".git"), ws.worktree.join("dotgit")).unwrap();
    for escape in [
        "src/lib.rs",
        "..%2Fsecret.html",
        "../secret.html",
        "/etc/passwd.html",
        "link.html",
        "inroot.html",
        "outside/secret.html",
        "dotgit/config.html",
        ".git/x.html",
        "",
    ] {
        let reply = get(app, &file_url(&ws, &repo, escape)).await;
        reply.assert_error(StatusCode::BAD_REQUEST);
        assert!(!reply.text().contains("secret\n"), "{escape}");
    }
    get(app, &file_url(&ws, &repo, "absent.html"))
        .await
        .assert_error(StatusCode::NOT_FOUND);
    get(app, &file_url(&ws, "nope", "page.html"))
        .await
        .assert_error(StatusCode::NOT_FOUND);
    get(
        app,
        &format!("/api/v1/sessions/{UNKNOWN_SESSION}/artifacts"),
    )
    .await
    .assert_error(StatusCode::NOT_FOUND);
    // A symlink in the listing is never followed.
    let found = listed(&ws).await;
    assert!(found.iter().all(|a| a.path != "link.html"));
}

/// A session with no repo works in its own folder, which is no repo at all.
#[tokio::test]
async fn a_session_without_a_repo_has_its_work_folder_listed() {
    let home = TempDir::new().unwrap();
    let app = router(state(&home, true).await);
    let created = create(&app, "No repo").await;
    let id = created.session.id;
    wait_for(&app, &id, SessionStatus::Review).await;
    let work = home.path().join("sessions").join(&id).join("work");
    std::fs::create_dir_all(work.join(".archify/a")).unwrap();
    std::fs::write(work.join(".archify/a/a.html"), "<html/>").unwrap();

    let found: Vec<Artifact> = get(&app, &format!("/api/v1/sessions/{id}/artifacts"))
        .await
        .json();
    let html = found.iter().find(|a| a.path.ends_with("a.html")).unwrap();
    assert_eq!(html.path, ".archify/a/a.html");
    assert_eq!(
        (html.session_repo_id.as_deref(), html.repo.as_deref()),
        (None, None)
    );

    let page = get(
        &app,
        &format!("/api/v1/sessions/{id}/artifacts/file?path=.archify/a/a.html"),
    )
    .await;
    assert_eq!(page.status, StatusCode::OK, "{}", page.text());
    assert_eq!(page.body, b"<html/>");
}

/// A page opened on its own in a tab would run at Calin's address and could show a fake
/// sign-in form. Only the app's frame may load it.
#[tokio::test]
async fn a_page_opens_in_the_apps_frame_and_not_as_a_document_of_its_own() {
    let ws = workspace().await;
    let app = &ws.app;
    std::fs::write(ws.worktree.join("page.html"), "<form>sign in</form>").unwrap();
    std::fs::write(ws.worktree.join("shot.svg"), "<svg/>").unwrap();
    let repo = ws.api_url.rsplit('/').next().unwrap().to_owned();
    let fetched = |path: String, dest: Option<&'static str>| async move {
        let mut request = request(Method::GET, &path);
        if let Some(dest) = dest {
            request = request.header("Sec-Fetch-Dest", dest);
        }
        call(app, request.body(Body::empty()).unwrap()).await
    };

    let tab = fetched(file_url(&ws, &repo, "page.html"), Some("document")).await;
    assert_eq!(tab.status, StatusCode::FORBIDDEN);
    assert!(!tab.text().contains("sign in"));
    for dest in [Some("iframe"), None] {
        let framed = fetched(file_url(&ws, &repo, "page.html"), dest).await;
        assert_eq!(framed.status, StatusCode::OK, "{dest:?}");
        assert_eq!(framed.body, b"<form>sign in</form>");
    }
    // A diagram runs no script under its policy, so it may open on its own.
    let svg = fetched(file_url(&ws, &repo, "shot.svg"), Some("document")).await;
    assert_eq!(svg.status, StatusCode::OK);
}

/// The list skips a repo attached `read`; the file route must not serve from one either.
#[tokio::test]
async fn a_repo_attached_read_only_has_no_artifacts_to_fetch() {
    let ws = workspace().await;
    std::fs::write(ws.docs.join("draft.html"), "<html/>").unwrap();
    let docs = ws.docs_url.rsplit('/').next().unwrap().to_owned();
    assert!(listed(&ws).await.iter().all(|a| a.path != "draft.html"));
    get(&ws.app, &file_url(&ws, &docs, "draft.html"))
        .await
        .assert_error(StatusCode::CONFLICT);
}
