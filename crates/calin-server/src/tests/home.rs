//! The home repo and its repos from the web app (workspace spec, section 6).

use calin_proto::{
    AddedRepos, FolderListing, FolderScan, HomeCommit, HomeSetup, HomeSetupPlan, HomeStatus,
    Settings,
};

use super::*;

/// A clone with one commit and, when given, an `origin` remote.
fn clone_with(parent: &Path, name: &str, origin: Option<&str>) -> PathBuf {
    let path = git_repo(parent, name);
    if let Some(url) = origin {
        git(&path, &["remote", "add", "origin", url]);
    }
    path
}

#[tokio::test]
async fn folders_are_listed_by_name_from_an_absolute_path_only() {
    let dir = TempDir::new().unwrap();
    let work = TempDir::new().unwrap();
    let app = router(state(&dir, true).await);
    let root = std::fs::canonicalize(work.path()).unwrap();
    clone_with(&root, "api", None);
    std::fs::create_dir(root.join("plain")).unwrap();
    std::fs::write(root.join("notes.txt"), "never listed").unwrap();
    let path = format!("/api/v1/folders?path={}", root.display());
    let listing: FolderListing = get(&app, &path).await.json();
    let names: Vec<(&str, bool)> = listing
        .folders
        .iter()
        .map(|entry| (entry.name.as_str(), entry.git))
        .collect();
    assert_eq!(names, [("api", true), ("plain", false)]);
    get(&app, "/api/v1/folders?path=relative/x")
        .await
        .assert_error(StatusCode::BAD_REQUEST);
    get(
        &app,
        &format!("/api/v1/folders?path={}/none", root.display()),
    )
    .await
    .assert_error(StatusCode::NOT_FOUND);
}

#[tokio::test]
async fn a_home_repo_is_set_up_its_repos_added_and_committed_only_when_confirmed() {
    let dir = TempDir::new().unwrap();
    let work = TempDir::new().unwrap();
    let app = router(state(&dir, true).await);
    let root = std::fs::canonicalize(work.path()).unwrap();
    let home = root.join("home");

    // Adding repos needs a home repo.
    let code = root.join("code");
    std::fs::create_dir(&code).unwrap();
    post(
        &app,
        "/api/v1/home/repos",
        json!({ "folder": code, "paths": [] }),
    )
    .await
    .assert_error(StatusCode::CONFLICT);

    let plan: HomeSetupPlan = post(&app, "/api/v1/home/preview", json!({ "path": home }))
        .await
        .json();
    assert!(!plan.exists && plan.git_init);
    assert!(plan.create.contains(&".calin/repos.yaml".to_owned()));
    assert!(!home.exists(), "a preview writes nothing");

    let set_up: HomeSetup = post(&app, "/api/v1/home/init", json!({ "path": home }))
        .await
        .json();
    assert_eq!(set_up.created, plan.create);
    assert_eq!(set_up.settings.home_repo.as_deref(), home.to_str());
    git(&home, &["config", "user.name", "Calin Test"]);
    git(&home, &["config", "user.email", "test@calin.invalid"]);

    let api = clone_with(&code, "api", Some("git@example.com:me/api.git"));
    let web = clone_with(&code, "web", None);
    // A session's worktrees are hidden: never a repo of their own.
    std::fs::create_dir_all(code.join(".worktrees/api-x/.git")).unwrap();
    let scan: FolderScan = post(&app, "/api/v1/home/scan", json!({ "path": code }))
        .await
        .json();
    let found: Vec<(&str, bool)> = scan
        .repos
        .iter()
        .map(|repo| (repo.name.as_str(), repo.declared))
        .collect();
    assert_eq!(found, [("api", false), ("web", false)]);

    // Only what the scan found can be added.
    post(
        &app,
        "/api/v1/home/repos",
        json!({ "folder": code, "paths": [root.join("elsewhere")] }),
    )
    .await
    .assert_error(StatusCode::BAD_REQUEST);
    let added: AddedRepos = post(
        &app,
        "/api/v1/home/repos",
        json!({ "folder": code, "paths": [api, web] }),
    )
    .await
    .json();
    assert_eq!(added.added, ["api", "web"]);
    assert!(added.status.repos_file_uncommitted);
    let settings: Settings = get(&app, "/api/v1/settings").await.json();
    assert_eq!(settings.scan_roots, [code.to_str().unwrap()]);
    let repos: Vec<Repo> = get(&app, "/api/v1/repos").await.json();
    for name in ["api", "web"] {
        assert!(
            repos
                .iter()
                .any(|repo| repo.name == name && repo.declared && repo.available),
            "{name}: {repos:?}"
        );
    }
    let again: FolderScan = post(&app, "/api/v1/home/scan", json!({ "path": code }))
        .await
        .json();
    assert!(again.repos.iter().all(|repo| repo.declared));

    // Committing is a confirmed action, and commits that file alone.
    post(&app, "/api/v1/home/commit", json!({}))
        .await
        .assert_error(StatusCode::FORBIDDEN);
    let page = Page::pair(&app).await;
    let committed: HomeCommit = page
        .confirmed(
            Method::POST,
            "/api/v1/home/commit",
            json!({ "action": "commit_home_repos" }),
            None,
        )
        .await
        .json();
    assert!(committed.commit.is_some());
    assert!(!committed.status.repos_file_uncommitted);
    let shown = git(&home, &["show", "--name-only", "--format=%s", "HEAD"]);
    assert_eq!(shown.trim(), "chore(home): add repos\n\n.calin/repos.yaml");
    let status: HomeStatus = get(&app, "/api/v1/home/status").await.json();
    assert_eq!(status.home_repo.as_deref(), home.to_str());
    assert!(!status.repos_file_uncommitted);
}
