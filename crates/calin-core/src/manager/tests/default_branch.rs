//! A repo's default branch: where a new task starts from it, and reading or
//! choosing it from Settings (workspace spec, sections 2 and 6).

use super::*;
use crate::testing::cloned_repo;

/// `api`, cloned from a remote and registered, checked out on `feature` with
/// a commit of its own.
struct OnFeature {
    fixture: Fixture,
    clones: TempDir,
    clone: PathBuf,
    api: Repo,
}

async fn register(manager: &SessionManager, clone: &Path) -> Repo {
    let request = RegisterRepoRequest {
        path: clone.to_str().unwrap().to_owned(),
        name: None,
    };
    manager.register_repo(request).await.unwrap()
}

fn commit(clone: &Path, file: &str) -> String {
    write_file(clone, file, "text\n");
    git(clone, &["add", "-A"]);
    git(clone, &["commit", "-q", "-m", file]);
    git(clone, &["rev-parse", "HEAD"])
}

async fn on_feature() -> OnFeature {
    let fixture = fixture().await;
    let clones = TempDir::new().unwrap();
    let (_, clone) = cloned_repo(clones.path(), "api");
    git(&clone, &["checkout", "-q", "-b", "feature"]);
    commit(&clone, "feature.txt");
    let api = register(&fixture.manager, &clone).await;
    OnFeature {
        fixture,
        clones,
        clone,
        api,
    }
}

/// Starts a task on `repo` and returns it as it was attached.
async fn attached(fixture: &mut Fixture, repo: &Repo, mode: Option<RepoMode>) -> SessionRepo {
    let mut wanted = request("start", Some("puppet"));
    wanted.repos = vec![attach(repo, mode)];
    let id = fixture
        .manager
        .create_session(wanted)
        .await
        .unwrap()
        .session
        .id;
    let _agent = within(fixture.starts.recv()).await.unwrap();
    fixture.manager.get(&id).await.unwrap().repos.remove(0)
}

fn head(dir: &str) -> String {
    git(Path::new(dir), &["rev-parse", "HEAD"])
}

#[tokio::test]
async fn a_task_starts_from_the_default_branch_whatever_the_clone_has_checked_out() {
    let mut on = on_feature().await;
    let main = git(&on.clone, &["rev-parse", "origin/main"]);
    let task = attached(&mut on.fixture, &on.api, None).await;
    assert_eq!(head(&task.path), main);
    assert_eq!(task.base_ref, Some(main));

    // Edited in place, the clone stays what it is.
    let feature = git(&on.clone, &["rev-parse", "feature"]);
    let live = attached(&mut on.fixture, &on.api, Some(RepoMode::Live)).await;
    assert_eq!(live.base_ref, Some(feature));
}

#[tokio::test]
async fn a_task_keeps_the_unpushed_commits_of_the_local_default_branch() {
    let mut on = on_feature().await;
    git(&on.clone, &["checkout", "-q", "main"]);
    let unpushed = commit(&on.clone, "unpushed.txt");
    git(&on.clone, &["checkout", "-q", "feature"]);
    let task = attached(&mut on.fixture, &on.api, None).await;
    assert_eq!(head(&task.path), unpushed);
}

#[tokio::test]
async fn a_task_in_a_repo_with_no_remote_starts_from_what_is_checked_out() {
    let mut on = on_feature().await;
    let local = git_repo(on.clones.path(), "local");
    git(&local, &["checkout", "-q", "-b", "feature"]);
    let tip = commit(&local, "feature.txt");
    let repo = register(&on.fixture.manager, &local).await;
    let task = attached(&mut on.fixture, &repo, None).await;
    assert_eq!(head(&task.path), tip);

    // Not on a branch: nothing says which one is the default.
    git(&local, &["checkout", "-q", "--detach"]);
    let tip = commit(&local, "detached.txt");
    let task = attached(&mut on.fixture, &repo, None).await;
    assert_eq!(head(&task.path), tip);
}

#[tokio::test]
async fn a_diverged_checkout_keeps_its_commits_when_the_clone_records_no_default_branch() {
    let mut on = on_feature().await;
    git(&on.clone, &["push", "-q", "origin", "feature"]);
    git(&on.clone, &["reset", "-q", "--hard", "HEAD~1"]);
    let local = commit(&on.clone, "local.txt");
    git(&on.clone, &["remote", "set-head", "origin", "--delete"]);
    let task = attached(&mut on.fixture, &on.api, None).await;
    assert_eq!(head(&task.path), local);
}

async fn retried_on_another_base(with_worktree: bool) {
    let mut on = on_feature().await;
    let manager = on.fixture.manager.clone();
    git(&on.clone, &["push", "-q", "origin", "main:old"]);
    git(&on.clone, &["checkout", "-q", "main"]);
    let started = commit(&on.clone, "newer.txt");
    git(&on.clone, &["push", "-q", "origin", "main"]);

    let in_the_way = on.clone.join(".worktrees");
    std::fs::write(&in_the_way, "").unwrap();
    let mut wanted = request("start", Some("puppet"));
    wanted.repos = vec![attach(&on.api, None)];
    let session = manager.create_session(wanted).await.unwrap().session;
    events_until(&manager, &session.id, 0, is_status(SessionStatus::Failed)).await;
    assert!(manager.get(&session.id).await.unwrap().repos.is_empty());
    std::fs::remove_file(&in_the_way).unwrap();
    let branch = calin_git::session_branch_name(&session.title, &session.id);
    if with_worktree {
        let path = worktree_in(&on.api, &session.title, &session.id);
        calin_git::create_worktree(&on.clone, &path, &branch, Some(&started)).unwrap();
    } else {
        git(&on.clone, &["branch", &branch, &started]);
    }
    manager
        .set_default_branch(&on.api.id, "old".to_owned())
        .await
        .unwrap();

    let retry = ResumeRequest {
        runner: Some("puppet".to_owned()),
        model: None,
    };
    manager.resume_on(&session.id, retry).await.unwrap();
    let _agent = within(on.fixture.starts.recv()).await.unwrap();
    let task = manager.get(&session.id).await.unwrap().repos.remove(0);
    assert_eq!(head(&task.path), started);
    assert_eq!(task.base_ref, Some(started));
}

#[tokio::test]
async fn a_retry_keeps_the_start_of_the_worktree_it_finds() {
    retried_on_another_base(true).await;
}

#[tokio::test]
async fn a_retry_keeps_the_start_of_the_branch_it_finds() {
    retried_on_another_base(false).await;
}

fn base_of(repos: &[Repo], id: &str) -> Option<String> {
    let repo = repos.iter().find(|repo| repo.id == id).unwrap();
    repo.default_branch.clone()
}

#[tokio::test]
async fn a_refresh_follows_the_remote_for_the_list_and_for_new_tasks() {
    let mut on = on_feature().await;
    let manager = on.fixture.manager.clone();
    // `next` becomes the default on the remote; this clone never fetched it.
    let remote = on.clones.path().join("api.git");
    let other = on.clones.path().join("other");
    git(
        on.clones.path(),
        &["clone", "-q", remote.to_str().unwrap(), "other"],
    );
    git(&other, &["checkout", "-q", "-b", "next"]);
    git(&other, &["config", "user.name", "Calin Test"]);
    git(&other, &["config", "user.email", "test@calin.invalid"]);
    let tip = commit(&other, "next.txt");
    git(&other, &["push", "-q", "origin", "next"]);
    git(&remote, &["symbolic-ref", "HEAD", "refs/heads/next"]);
    assert_eq!(manager.repo_branches(&on.api.id).await.unwrap(), ["main"]);

    let repos = manager.refresh_default_branch(&on.api.id).await.unwrap();
    assert_eq!(base_of(&repos, &on.api.id).as_deref(), Some("next"));
    assert_eq!(repos, manager.list_repos().await);
    let task = attached(&mut on.fixture, &on.api, None).await;
    assert_eq!(head(&task.path), tip);

    // A choice lasts until the next refresh, over a restart too.
    let repos = manager
        .set_default_branch(&on.api.id, "main".to_owned())
        .await
        .unwrap();
    assert_eq!(base_of(&repos, &on.api.id).as_deref(), Some("main"));
    manager.shutdown().await;
    drop(manager);
    let Fixture {
        manager,
        starts: _starts,
        dir,
    } = on.fixture;
    drop(manager);
    let (restarted, _starts) = manager_in(&dir, false).await;
    let listed = restarted.list_repos().await;
    assert_eq!(base_of(&listed, &on.api.id).as_deref(), Some("main"));
    let repos = restarted.refresh_default_branch(&on.api.id).await.unwrap();
    assert_eq!(base_of(&repos, &on.api.id).as_deref(), Some("next"));
}

#[tokio::test]
async fn what_cannot_be_a_default_branch_is_refused_and_a_dry_run_asks_no_remote() {
    let on = on_feature().await;
    let manager = &on.fixture.manager;
    let local = git_repo(on.clones.path(), "local");
    let local = register(manager, &local).await;
    let unknown = manager.set_default_branch(&on.api.id, "feature".to_owned());
    let unknown = unknown.await.unwrap_err();
    assert!(
        matches!(&unknown, Error::Missing(why) if why.contains("\"feature\" on origin")),
        "{unknown:?}"
    );
    for refused in [
        manager.refresh_default_branch(&local.id).await,
        manager
            .set_default_branch(&local.id, "main".to_owned())
            .await,
    ] {
        assert!(
            matches!(&refused, Err(Error::Conflict(why)) if why.contains("no remote")),
            "{refused:?}"
        );
    }
    let nowhere = manager.refresh_default_branch("nope").await;
    assert!(matches!(nowhere, Err(Error::Missing(_))), "{nowhere:?}");

    let dir = TempDir::new().unwrap();
    let (dry, _starts) = manager_in(&dir, true).await;
    let api = register(&dry, &on.clone).await;
    std::fs::remove_dir_all(on.clones.path().join("api.git")).unwrap();
    let repos = dry.refresh_default_branch(&api.id).await.unwrap();
    assert_eq!(base_of(&repos, &api.id).as_deref(), Some("main"));
}
