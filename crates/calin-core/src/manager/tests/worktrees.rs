//! Worktree clean-up (workspace spec, section 2): listed with what they
//! hold, removed only when nothing would be lost or the user says so, the
//! branch kept, the diffs read from it, and the worktree put back.

use calin_proto::{RemoveWorktreesRequest, RepoChanges, WorktreeRef};

use super::*;

struct Settled {
    manager: SessionManager,
    _dir: TempDir,
    _clones: TempDir,
    id: String,
    repo: SessionRepo,
    io: AgentIo,
}

/// A session on the puppet runner with `api` as its worktree, in review.
async fn settled() -> Settled {
    let Fixture {
        manager,
        mut starts,
        dir,
    } = fixture().await;
    let clones = TempDir::new().unwrap();
    let api = registered(&manager, clones.path(), "api").await;
    let (id, io) = review(&manager, &mut starts, &api).await;
    let repo = manager.get(&id).await.unwrap().repos.remove(0);
    Settled {
        manager,
        _dir: dir,
        _clones: clones,
        id,
        repo,
        io,
    }
}

async fn review(manager: &SessionManager, starts: &mut Starts, api: &Repo) -> (String, AgentIo) {
    let mut wanted = request("start", Some("puppet"));
    wanted.repos = vec![attach(api, Some(RepoMode::Write))];
    let id = manager.create_session(wanted).await.unwrap().session.id;
    let (_, io) = within(starts.recv()).await.unwrap();
    emit(&io, RunnerOutput::TurnEnded).await;
    events_until(manager, &id, 0, is_status(SessionStatus::Review)).await;
    (id, io)
}

impl Settled {
    fn this(&self) -> WorktreeRef {
        WorktreeRef {
            session_id: self.id.clone(),
            session_repo_id: self.repo.id.clone(),
        }
    }

    async fn remove(&self, discard_unsaved: bool, delete_attachments: bool) -> Vec<String> {
        let result = self
            .manager
            .remove_worktrees(RemoveWorktreesRequest {
                worktrees: vec![self.this()],
                discard_unsaved,
                delete_attachments,
            })
            .await
            .unwrap();
        result.refused.into_iter().map(|r| r.reason).collect()
    }
}

#[tokio::test]
async fn worktrees_list_newest_first_and_cleanup_keeps_creation_order() {
    let mut fixture = fixture().await;
    let manager = &fixture.manager;
    let clones = TempDir::new().unwrap();
    let api = registered(manager, clones.path(), "api").await;
    let mut ids = Vec::new();
    for _ in 0..3 {
        let (id, _io) = review(manager, &mut fixture.starts, &api).await;
        manager.set_archived(&id, true).await.unwrap();
        ids.push(id);
    }

    let (list, plan) = tokio::join!(manager.worktrees(), manager.cleanup_plan(None));
    assert!(
        list.unwrap()
            .iter()
            .map(|one| &one.session_id)
            .eq(ids.iter().rev())
    );
    assert!(
        plan.unwrap()
            .items
            .iter()
            .map(|one| &one.session_id)
            .eq(&ids)
    );
}

#[tokio::test]
async fn worktree_reads_overlap_with_a_shared_limit_and_return_in_input_order() {
    use std::sync::atomic::{AtomicUsize, Ordering};

    let fixture = fixture().await;
    let active = Arc::new(AtomicUsize::new(0));
    let peak = Arc::new(AtomicUsize::new(0));
    let reads = || {
        (0..8).map(|index| {
            let (active, peak) = (active.clone(), peak.clone());
            async move {
                peak.fetch_max(active.fetch_add(1, Ordering::SeqCst) + 1, Ordering::SeqCst);
                for _ in index..8 {
                    tokio::task::yield_now().await;
                }
                active.fetch_sub(1, Ordering::SeqCst);
                Ok(index)
            }
        })
    };
    let (a, b) = tokio::join!(
        fixture.manager.read_worktrees(reads()),
        fixture.manager.read_worktrees(reads())
    );
    assert_eq!(a.unwrap(), (0..8).collect::<Vec<_>>());
    assert_eq!(b.unwrap(), (0..8).collect::<Vec<_>>());
    assert_eq!(peak.load(Ordering::SeqCst), WORKTREE_PARALLEL);
}

#[tokio::test]
async fn a_worktree_is_listed_and_removed_only_when_nothing_is_lost_or_the_user_says_so() {
    let session = settled().await;
    let worktree = Path::new(&session.repo.path);
    write_file(worktree, "notes.md", "draft\n");

    let listed = session.manager.worktrees().await.unwrap();
    assert_eq!(listed.len(), 1);
    let one = &listed[0];
    assert_eq!(
        (
            one.session_id.as_str(),
            one.repo_name.as_str(),
            one.uncommitted
        ),
        (session.id.as_str(), "api", 1)
    );
    // The size is measured in the background: unknown at first, then known.
    let mut size = one.size_bytes;
    for _ in 0..100 {
        if size.is_some() {
            break;
        }
        tokio::time::sleep(Duration::from_millis(20)).await;
        size = session.manager.worktrees().await.unwrap()[0].size_bytes;
    }
    assert!(size.is_some_and(|bytes| bytes > 0), "{size:?}");
    assert!(one.unpushed == 0 && one.pull_requests.is_empty());

    // Unsaved work refuses the removal, and says what it would lose.
    let refused = session.remove(false, false).await;
    assert_eq!(refused.len(), 1);
    assert!(refused[0].contains("1 uncommitted paths"), "{refused:?}");
    assert!(worktree.exists());

    // Committed on the branch, then removed: the branch stays, the diff reads from it.
    git(worktree, &["add", "-A"]);
    git(worktree, &["commit", "-q", "-m", "notes"]);
    let refused = session.remove(false, false).await;
    assert!(refused[0].contains("1 unpushed commits"), "{refused:?}");
    let before = session
        .manager
        .get(&session.id)
        .await
        .unwrap()
        .session
        .head_seq;
    assert!(session.remove(true, false).await.is_empty());
    assert!(!worktree.exists());
    let events = events_until(&session.manager, &session.id, before, |event| {
        matches!(event.body, EventBody::WorktreeRemoved { .. })
    })
    .await;
    assert!(!events.is_empty());
    assert!(session.manager.worktrees().await.unwrap().is_empty());
    let changes = session.manager.changes(&session.id).await.unwrap();
    assert_eq!(changes[0].files.len(), 1);
    assert_eq!(changes[0].files[0].path, "notes.md");
    let diff = session
        .manager
        .file_diff(&session.id, &session.repo.id, "notes.md")
        .await
        .unwrap();
    assert_eq!(diff.new.as_deref(), Some("draft\n"));
    // Twice is refused: it is gone already.
    assert!(session.remove(true, false).await[0].contains("already gone"));

    // Recreated on the same branch, with the commit in it.
    let back = session
        .manager
        .restore_worktree(&session.id, &session.repo.id)
        .await
        .unwrap();
    assert_eq!(back.path, session.repo.path);
    assert_eq!(
        std::fs::read_to_string(worktree.join("notes.md")).unwrap(),
        "draft\n"
    );
    assert!(matches!(
        session
            .manager
            .restore_worktree(&session.id, &session.repo.id)
            .await,
        Err(Error::Conflict(_))
    ));
}

#[tokio::test]
async fn a_busy_session_keeps_its_worktree_and_a_message_brings_a_deleted_one_back() {
    let mut session = settled().await;
    let worktree = PathBuf::from(&session.repo.path);
    let staged = session
        .manager
        .stage_attachment("a.txt".to_owned(), b"a".to_vec())
        .await
        .unwrap();
    session
        .manager
        .send_message_with(&session.id, "go", std::slice::from_ref(&staged.id))
        .await
        .unwrap();
    within(session.io.inputs.recv()).await.unwrap();
    // Running: refused.
    let refused = session.remove(true, false).await;
    assert!(refused[0].contains("running"), "{refused:?}");
    emit(&session.io, RunnerOutput::TurnEnded).await;
    let head = session
        .manager
        .get(&session.id)
        .await
        .unwrap()
        .session
        .head_seq;
    events_until(
        &session.manager,
        &session.id,
        head - 1,
        is_status(SessionStatus::Review),
    )
    .await;

    // Removed with the session's attachments.
    assert!(session.remove(true, true).await.is_empty());
    assert!(!worktree.exists());
    assert!(
        session
            .manager
            .attachments(&session.id)
            .await
            .unwrap()
            .is_empty()
    );

    // The next message recreates it before the turn.
    session
        .manager
        .send_message(&session.id, "again")
        .await
        .unwrap();
    assert!(worktree.join(".git").exists());
    let events = events_until(&session.manager, &session.id, 0, |event| {
        matches!(event.body, EventBody::WorktreeRestored { .. })
    })
    .await;
    assert!(
        events
            .iter()
            .any(|event| matches!(event.body, EventBody::AttachmentsDeleted { .. }))
    );
}

#[tokio::test]
async fn a_worktree_lists_the_pull_requests_linked_to_its_session_with_their_last_known_state() {
    let session = settled().await;
    let mut detail = session.manager.get(&session.id).await.unwrap();
    let link = |number: u32, origin: calin_proto::LinkOrigin| calin_proto::WorkLink {
        session_id: session.id.clone(),
        repo_id: session.repo.repo_id.clone(),
        kind: calin_proto::WorkKind::PullRequest,
        number,
        url: format!("https://github.com/o/api/pull/{number}"),
        title: format!("linked {number}"),
        origin,
        branch: session.repo.branch.clone(),
        linked_at: 5,
    };
    detail.links = vec![
        link(7, calin_proto::LinkOrigin::Branch),
        link(8, calin_proto::LinkOrigin::User),
        // Another repo's pull request is not this worktree's.
        calin_proto::WorkLink {
            repo_id: "other".to_owned(),
            ..link(9, calin_proto::LinkOrigin::User)
        },
    ];
    let seen = calin_proto::WorkPullRequest {
        repo_id: session.repo.repo_id.clone(),
        number: 7,
        title: "Merged upstream".to_owned(),
        state: PullRequestState::Merged,
        author: None,
        created_at: None,
        assignees: None,
        labels: None,
        updated_at: 42,
        url: "https://github.com/o/api/pull/7".to_owned(),
        branch: None,
        base: None,
        head_sha: None,
        checks: CheckState::Passing,
        review: ReviewState::Approved,
        sessions: Vec::new(),
        repository: None,
        additions: None,
        deletions: None,
        issues: None,
        unread: None,
    };
    let found = pull_requests_of(&detail, &session.repo, Some(std::slice::from_ref(&seen)));
    let summary: Vec<_> = found
        .iter()
        .map(|pull| {
            (
                pull.number,
                pull.state,
                pull.title.as_str(),
                pull.session_repo_id.as_str(),
            )
        })
        .collect();
    assert_eq!(
        summary,
        [
            (
                7,
                PullRequestState::Merged,
                "Merged upstream",
                session.repo.id.as_str()
            ),
            // Nothing known about it yet: open, so never "safe to delete" on a guess.
            (
                8,
                PullRequestState::Open,
                "linked 8",
                session.repo.id.as_str()
            ),
        ]
    );
    assert_eq!(
        (found[0].checks, found[0].updated_at),
        (CheckState::Passing, 42)
    );
    assert_eq!(
        (found[1].checks, found[1].updated_at),
        (CheckState::None, 5)
    );
}

#[tokio::test]
async fn changes_are_measured_against_the_branch_a_pull_request_would_target() {
    let session = settled().await;
    let worktree = Path::new(&session.repo.path);
    let clone = session
        .manager
        .clone_path(&session.repo.repo_id)
        .await
        .unwrap();
    let paths = |changes: &[RepoChanges]| -> Vec<String> {
        changes[0].files.iter().map(|f| f.path.clone()).collect()
    };

    // No remote: the commit the session started from, and no target to name.
    write_file(worktree, "notes.md", "draft\n");
    git(worktree, &["add", "-A"]);
    git(worktree, &["commit", "-q", "-m", "notes"]);
    let before = session.manager.changes(&session.id).await.unwrap();
    assert_eq!(before[0].target, None);
    assert_eq!(before[0].base_ref, session.repo.base_ref);
    assert_eq!(paths(&before), ["notes.md"]);

    // A remote, and the target branch moves on without the session.
    git(
        &clone,
        &["remote", "add", "origin", "https://example.invalid/api.git"],
    );
    write_file(&clone, "theirs.md", "landed\n");
    git(&clone, &["add", "-A"]);
    git(&clone, &["commit", "-q", "-m", "landed"]);
    git(&clone, &["update-ref", "refs/remotes/origin/main", "main"]);
    git(worktree, &["rebase", "-q", "main"]);
    write_file(worktree, "notes.md", "draft\nmore\n");

    let after = session.manager.changes(&session.id).await.unwrap();
    assert_eq!(after[0].target.as_deref(), Some("main"));
    assert_eq!(after[0].pull_request, None);
    assert_eq!(paths(&after), ["notes.md"]);
    assert_eq!((after[0].added, after[0].removed), (2, 0));
    // The diff of a file is read against the same commit.
    let diff = session
        .manager
        .file_diff(&session.id, &session.repo.id, "notes.md")
        .await
        .unwrap();
    assert_eq!(diff.old, None);
    assert_eq!(diff.new.as_deref(), Some("draft\nmore\n"));
}
