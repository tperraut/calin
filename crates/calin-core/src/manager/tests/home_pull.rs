//! Pulling the home repo (workspace spec, section 8): the timer on an
//! injected clock, the one-at-a-time rule, what is reloaded, what is kept.

use calin_proto::HomePullKind;

use super::*;
use crate::clock::{ManualClock, SharedClock};
use crate::testing::write_executable;

const T0: i64 = 1_796_021_970_000;
const MINUTE: i64 = 60_000;

/// A bare remote, the home repo cloned from it and a second clone that plays
/// another machine; the data directory and a manager on it.
struct Pull {
    dir: TempDir,
    work: TempDir,
    clock: Arc<ManualClock>,
    manager: SessionManager,
    home: PathBuf,
    other: PathBuf,
}

async fn pull_on(dry_run: bool, settings: Settings) -> Pull {
    let dir = TempDir::new().unwrap();
    let work = TempDir::new().unwrap();
    let seed = git_repo(work.path(), "seed");
    let remote = work.path().join("remote.git");
    std::fs::create_dir(&remote).unwrap();
    git(&remote, &["init", "-q", "--bare", "-b", "main"]);
    git(
        &seed,
        &["remote", "add", "origin", remote.to_str().unwrap()],
    );
    git(&seed, &["push", "-q", "origin", "main"]);
    for name in ["home", "other"] {
        git(
            work.path(),
            &["clone", "-q", remote.to_str().unwrap(), name],
        );
    }
    let home = std::fs::canonicalize(work.path().join("home")).unwrap();
    let other = work.path().join("other");
    let clock = Arc::new(ManualClock::new(T0));
    let config = ManagerConfig {
        clock: SharedClock::new(Arc::clone(&clock)),
        ..config()
    };
    let (manager, _starts) = manager_with(&dir, dry_run, config).await;
    let settings = Settings {
        home_repo: Some(home.to_str().unwrap().to_owned()),
        ..settings
    };
    manager.update_settings(settings).await.unwrap();
    Pull {
        dir,
        work,
        clock,
        manager,
        home,
        other,
    }
}

async fn pull() -> Pull {
    pull_on(false, Settings::default()).await
}

impl Pull {
    /// A commit of the other machine, pushed.
    fn publish(&self, file: &str, content: &str) {
        write_file(&self.other, file, content);
        git(&self.other, &["add", "-A"]);
        git(&self.other, &["commit", "-q", "-m", file]);
        git(&self.other, &["push", "-q", "origin", "main"]);
    }

    fn short(&self) -> String {
        git(&self.home, &["rev-parse", "--short", "HEAD"])
    }

    /// The manager stopped and started again on the same data directory.
    async fn restarted(mut self) -> SessionManager {
        let (stopped, _starts) = manager_in(&TempDir::new().unwrap(), true).await;
        drop(std::mem::replace(&mut self.manager, stopped));
        let store = Store::open(Home::new(self.dir.path())).await.unwrap();
        let (registry, _starts) = registry(false);
        let config = ManagerConfig {
            clock: SharedClock::new(Arc::clone(&self.clock)),
            ..config()
        };
        SessionManager::start_with(store, registry, config)
            .await
            .unwrap()
    }
}

#[tokio::test]
async fn the_timer_pulls_at_once_and_then_every_five_minutes() {
    let p = pull().await;
    let first = p.manager.home_pull_status().await;
    assert!(first.enabled);
    assert_eq!(first.last_attempt_at, None);

    p.manager.home_pull_tick().await;
    let status = p.manager.home_pull_status().await;
    assert_eq!(status.last_attempt_at, Some(T0));
    assert_eq!(status.last_pulled_at, Some(T0));
    assert_eq!(status.outcome.unwrap().kind, HomePullKind::UpToDate);
    assert_eq!(status.head.as_deref(), Some(p.short().as_str()));
    assert_eq!(status.next_at, Some(T0 + 5 * MINUTE));

    // Not due yet: the new commit waits.
    p.publish("new.txt", "new\n");
    p.clock.set(T0 + 4 * MINUTE);
    p.manager.home_pull_tick().await;
    assert!(!p.home.join("new.txt").exists());
    assert_eq!(p.manager.home_pull_status().await.last_attempt_at, Some(T0));

    p.clock.set(T0 + 5 * MINUTE);
    p.manager.home_pull_tick().await;
    assert!(p.home.join("new.txt").exists());
    let status = p.manager.home_pull_status().await;
    assert_eq!(status.outcome.unwrap().kind, HomePullKind::Pulled);
    assert_eq!(status.last_pulled_at, Some(T0 + 5 * MINUTE));
    assert_eq!(status.head.as_deref(), Some(p.short().as_str()));
    assert_eq!(status.next_at, Some(T0 + 10 * MINUTE));
}

#[tokio::test]
async fn switched_off_the_timer_never_pulls_but_pull_now_still_does() {
    let p = pull_on(
        false,
        Settings {
            home_pull: Some(false),
            ..Settings::default()
        },
    )
    .await;
    p.publish("new.txt", "new\n");
    p.manager.home_pull_tick().await;
    p.clock.set(T0 + 30 * MINUTE);
    p.manager.home_pull_tick().await;
    let status = p.manager.home_pull_status().await;
    assert!(!status.enabled);
    assert_eq!(status.last_attempt_at, None);
    assert_eq!(status.next_at, None);
    assert!(!p.home.join("new.txt").exists());

    let after = p.manager.pull_home_now().await.unwrap();
    assert_eq!(after.outcome.unwrap().kind, HomePullKind::Pulled);
    assert!(p.home.join("new.txt").exists());
}

#[tokio::test]
async fn without_a_home_repo_there_is_nothing_to_pull() {
    let dir = TempDir::new().unwrap();
    let (manager, _starts) = manager_in(&dir, false).await;
    manager.home_pull_tick().await;
    let status = manager.home_pull_status().await;
    assert!(!status.enabled);
    assert_eq!(status.last_attempt_at, None);
    let err = manager.pull_home_now().await.unwrap_err();
    assert!(matches!(err, Error::Conflict(_)), "{err:?}");
}

#[tokio::test]
async fn dry_run_shows_a_made_up_status_and_runs_no_git() {
    let p = pull_on(true, Settings::default()).await;
    let before = p.short();
    p.publish("new.txt", "new\n");
    // A remote that would fail if anything asked it.
    git(
        &p.home,
        &["remote", "set-url", "origin", "/nonexistent/calin/remote"],
    );
    p.manager.home_pull_tick().await;
    let status = p.manager.pull_home_now().await.unwrap();
    assert!(status.enabled);
    assert!(!status.running);
    assert_eq!(status.outcome.unwrap().kind, HomePullKind::UpToDate);
    assert_eq!(status.last_pulled_at, Some(T0));
    assert_eq!(status.next_at, Some(T0 + 5 * MINUTE));
    assert_eq!(p.short(), before);
    assert!(!p.home.join("new.txt").exists());
    assert!(!Home::new(p.dir.path()).home_pull_path().exists());
}

#[tokio::test]
async fn one_pull_runs_at_a_time_and_a_second_caller_gets_its_result() {
    let p = pull().await;
    // The remote side counts its visits and takes a moment.
    let log = p.work.path().join("visits.log");
    let slow = p.work.path().join("slow-upload-pack");
    let script = format!(
        "#!/bin/sh\necho visit >> '{}'\nsleep 0.5\nexec git upload-pack \"$@\"\n",
        log.display()
    );
    write_executable(&slow, &script);
    git(
        &p.home,
        &["config", "remote.origin.uploadpack", slow.to_str().unwrap()],
    );
    p.publish("new.txt", "new\n");

    let first = tokio::spawn({
        let manager = p.manager.clone();
        async move { manager.pull_home_now().await }
    });
    // Wait for it to be running, then ask again.
    within(async {
        while !p.manager.home_pull_status().await.running {
            tokio::time::sleep(Duration::from_millis(10)).await;
        }
    })
    .await;
    let second = within(p.manager.pull_home_now()).await.unwrap();
    let first = within(first).await.unwrap().unwrap();

    assert_eq!(std::fs::read_to_string(&log).unwrap().lines().count(), 1);
    assert_eq!(second.outcome.unwrap().kind, HomePullKind::Pulled);
    assert_eq!(first.outcome.unwrap().kind, HomePullKind::Pulled);
    assert!(!second.running);
}

#[tokio::test]
async fn a_pull_that_moved_head_reads_the_repo_list_again() {
    let p = pull().await;
    p.publish(".calin/repos.yaml", "repos:\n  api: {}\n");
    p.manager.pull_home_now().await.unwrap();
    // The registry now lists a repo only the pulled file declares.
    let names: Vec<String> = p
        .manager
        .list_repos()
        .await
        .into_iter()
        .map(|repo| repo.name)
        .collect();
    assert!(names.contains(&"api".to_owned()), "{names:?}");

    p.publish(".calin/repos.yaml", "repos:\n  api: {}\n  web: {}\n");
    p.manager.pull_home_now().await.unwrap();
    let names: Vec<String> = p
        .manager
        .list_repos()
        .await
        .into_iter()
        .map(|repo| repo.name)
        .collect();
    assert!(names.contains(&"web".to_owned()), "{names:?}");
}

#[tokio::test]
async fn the_last_good_pull_survives_a_restart_and_a_failure_does_not_replace_it() {
    let p = pull().await;
    p.manager.pull_home_now().await.unwrap();
    let hash = p.short();

    // A failed pull says so and keeps the earlier good one.
    git(
        &p.home,
        &["remote", "set-url", "origin", "/nonexistent/calin/remote"],
    );
    p.clock.set(T0 + 7 * MINUTE);
    let failed = p.manager.pull_home_now().await.unwrap();
    let outcome = failed.outcome.unwrap();
    assert_eq!(outcome.kind, HomePullKind::Failed);
    assert!(outcome.message.is_some_and(|message| !message.is_empty()));
    assert_eq!(failed.last_attempt_at, Some(T0 + 7 * MINUTE));
    assert_eq!(failed.last_pulled_at, Some(T0));

    let again = p.restarted().await.home_pull_status().await;
    assert_eq!(again.last_pulled_at, Some(T0));
    assert_eq!(again.head.as_deref(), Some(hash.as_str()));
    assert_eq!(again.outcome, None);
    assert_eq!(again.last_attempt_at, None);
}
