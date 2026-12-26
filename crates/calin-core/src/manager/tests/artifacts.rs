//! The session's artifacts folder (workspace spec, section 7): made before
//! every start, open to the agent, named to it, and listed.

use super::attach::{decision, exit, file_ask};
use super::orchestration::tree;
use super::*;

/// What every start owes the agent about its artifacts folder.
fn assert_told_and_open(params: &StartParams, folder: &Path) {
    assert!(folder.is_dir(), "{} was not made", folder.display());
    assert_eq!(
        params.env,
        [("CALIN_ARTIFACTS_DIR".into(), folder.as_os_str().to_owned())]
    );
    assert_eq!(params.add_dirs.last().map(PathBuf::as_path), Some(folder));
    let prompt = params.system_prompt.as_deref().unwrap();
    assert!(prompt.contains(folder.to_str().unwrap()), "{prompt}");
}

/// Writes a report where the agent was told to, then finds and opens it.
async fn assert_listed_and_opened(manager: &SessionManager, id: &str, folder: &Path) {
    std::fs::write(folder.join("report.md"), "# Findings").unwrap();
    let listed = manager.artifacts(id).await.unwrap();
    assert_eq!(listed.len(), 1, "{listed:?}");
    assert_eq!(listed[0].path, "artifacts/report.md");
    assert_eq!(listed[0].session_repo_id, None);
    let (_, bytes) = manager
        .artifact_file(&listed[0].session_id, None, &listed[0].path)
        .await
        .unwrap();
    assert_eq!(bytes, b"# Findings");
}

async fn started(repo_mode: Option<RepoMode>, mode: PermissionMode) -> (Fixture, TempDir, Started) {
    let mut fixture = fixture().await;
    let clones = TempDir::new().unwrap();
    let mut wanted = request_in(mode, "write a report", Some("puppet"));
    if repo_mode.is_some() {
        let api = registered(&fixture.manager, clones.path(), "api").await;
        wanted.repos = vec![attach(&api, repo_mode)];
    }
    let id = fixture
        .manager
        .create_session(wanted)
        .await
        .unwrap()
        .session
        .id;
    let (params, io) = within(fixture.starts.recv()).await.unwrap();
    let folder = Home::new(fixture.dir.path()).artifacts_dir(&id);
    let started = Started {
        id,
        params,
        io,
        folder,
    };
    (fixture, clones, started)
}

struct Started {
    id: String,
    params: StartParams,
    io: AgentIo,
    folder: PathBuf,
}

impl Started {
    fn report(&self) -> String {
        self.folder.join("report.md").to_str().unwrap().to_owned()
    }
}

#[tokio::test]
async fn a_session_with_or_without_a_repo_has_its_folder_at_every_start() {
    for repo in [None, Some(RepoMode::Write)] {
        let (mut f, _clones, session) = started(repo, PermissionMode::AcceptEdits).await;
        let Started {
            id,
            params,
            io,
            folder,
        } = session;
        assert_told_and_open(&params, &folder);
        assert_listed_and_opened(&f.manager, &id, &folder).await;

        emit(&io, RunnerOutput::TurnEnded).await;
        events_until(&f.manager, &id, 0, is_status(SessionStatus::Review)).await;
        exit(&f.manager, &id, &io).await;
        std::fs::remove_dir_all(&folder).unwrap();
        f.manager.send_message(&id, "again").await.unwrap();
        let (params, _io) = within(f.starts.recv()).await.unwrap();
        assert_told_and_open(&params, &folder);
    }
}

#[tokio::test]
async fn a_child_session_has_a_folder_of_its_own() {
    let mut tree = tree().await;
    let (_, child) = tree.dispatch_with("Report", "Write it.", None).await;
    let home = tree.manager.store().home().clone();
    let folder = home.artifacts_dir(&child.id);
    assert_ne!(folder, home.artifacts_dir(&tree.root.id));
    assert_told_and_open(&tree.root.params, &home.artifacts_dir(&tree.root.id));
    assert_told_and_open(&child.params, &folder);
    assert_listed_and_opened(&tree.manager, &tree.root.id, &folder).await;
}

#[tokio::test]
async fn an_agent_in_a_read_only_repo_writes_there_unasked_when_the_session_accepts_edits() {
    let (_f, _clones, mut session) =
        started(Some(RepoMode::Read), PermissionMode::AcceptEdits).await;
    assert_eq!(session.params.permission_mode, PermissionMode::Ask);
    emit(&session.io, file_ask("w1", true, &[session.report()])).await;
    assert_eq!(
        within(session.io.inputs.recv()).await,
        Some(decision("w1", PermissionDecision::Allow, Vec::new()))
    );
}

#[tokio::test]
async fn a_session_that_asks_about_edits_asks_about_these_too() {
    let (f, _clones, session) = started(None, PermissionMode::Ask).await;
    emit(&session.io, file_ask("w1", true, &[session.report()])).await;
    events_until(
        &f.manager,
        &session.id,
        0,
        is_status(SessionStatus::Waiting),
    )
    .await;
}

#[cfg(unix)]
#[tokio::test]
async fn a_link_in_place_of_the_folder_or_the_work_folder_is_not_opened_to_the_agent() {
    for up in [0, 1] {
        let (mut f, _clones, session) =
            started(Some(RepoMode::Write), PermissionMode::AcceptEdits).await;
        emit(&session.io, RunnerOutput::TurnEnded).await;
        events_until(&f.manager, &session.id, 0, is_status(SessionStatus::Review)).await;
        exit(&f.manager, &session.id, &session.io).await;
        let elsewhere = TempDir::new().unwrap();
        let replaced = session.folder.ancestors().nth(up).unwrap();
        std::fs::remove_dir_all(replaced).unwrap();
        std::os::unix::fs::symlink(elsewhere.path(), replaced).unwrap();

        f.manager.send_message(&session.id, "again").await.unwrap();
        events_until(&f.manager, &session.id, 0, is_status(SessionStatus::Failed)).await;
        assert!(f.starts.try_recv().is_err());
        assert_eq!(std::fs::read_dir(elsewhere.path()).unwrap().count(), 0);
    }
}
