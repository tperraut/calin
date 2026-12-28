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
