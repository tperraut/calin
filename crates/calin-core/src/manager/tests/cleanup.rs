//! Cleaning up merged work (workspace spec, section 2, "Cleaning up merged
//! work"): the plan says what would go and why not, and the confirmed
//! action reads everything again before it removes a worktree or deletes a
//! merged branch, here and on `origin`.

use calin_proto::{
    CheckState, CleanupMerged, CleanupPlan, CleanupRequest, CleanupScope, CleanupTarget,
    PullRequest, PullRequestState, ReviewState,
};

use super::orchestration::{commit, end_turn, head, input, repo_path, tree, until_label};
use super::*;
use crate::store::EventDraft;

/// A settled session on the puppet runner, its `api` clone pushed to a bare
/// `origin` whose `HEAD` is `main`.
struct Task {
    manager: SessionManager,
    _dir: TempDir,
    clones: TempDir,
    id: String,
    repo: SessionRepo,
    clone: PathBuf,
    origin: PathBuf,
}

async fn task() -> Task {
    let Fixture {
        manager,
        mut starts,
        dir,
    } = fixture().await;
    let clones = TempDir::new().unwrap();
    let api = registered(&manager, clones.path(), "api").await;
    let clone = PathBuf::from(&api.path);
    let origin = clones.path().join("api.git");
    git(clones.path(), &["init", "-q", "--bare", "api.git"]);
    git(
        &clone,
        &["remote", "add", "origin", origin.to_str().unwrap()],
    );
    git(&clone, &["push", "-q", "origin", "main"]);
    git(&clone, &["remote", "set-head", "origin", "main"]);
    let mut wanted = request("start", Some("puppet"));
    wanted.repos = vec![attach(&api, Some(RepoMode::Write))];
    let id = manager.create_session(wanted).await.unwrap().session.id;
    let (_params, io) = within(starts.recv()).await.unwrap();
    emit(&io, RunnerOutput::TurnEnded).await;
    events_until(&manager, &id, 0, is_status(SessionStatus::Review)).await;
    let repo = manager.get(&id).await.unwrap().repos.remove(0);
    Task {
        manager,
        _dir: dir,
        clones,
        id,
        repo,
        clone,
        origin,
    }
}

impl Task {
    fn worktree(&self) -> PathBuf {
        PathBuf::from(&self.repo.path)
    }

    fn branch(&self) -> String {
        self.repo.branch.clone().unwrap()
    }

    fn exists(&self, dir: &Path) -> bool {
        let full = format!("refs/heads/{}", self.branch());
        std::process::Command::new("git")
            .args(["rev-parse", "--verify", "--quiet", &full])
            .current_dir(dir)
            .output()
            .unwrap()
            .status
            .success()
    }

    /// Merges the branch into `main` with a merge commit, here and on `origin`.
    fn merge_into_main(&self) {
        git(
            &self.clone,
            &["merge", "-q", "--no-ff", "-m", "merge", &self.branch()],
        );
        git(&self.clone, &["push", "-q", "origin", "main"]);
    }

    /// The session recorded its pull request, as a ship does, in `state`.
    async fn record_pull(&self, state: PullRequestState) {
        let pull_request = PullRequest {
            session_repo_id: self.repo.id.clone(),
            number: 7,
            url: "https://github.com/o/api/pull/7".to_owned(),
            title: "the fix".to_owned(),
            state,
            checks: CheckState::None,
            review: ReviewState::None,
            updated_at: 0,
        };
        let body = EventBody::PullRequestOpened { pull_request };
        self.manager
            .store()
            .append(&self.id, EventDraft::new(body))
            .await
            .unwrap();
    }

    async fn plan(&self) -> CleanupPlan {
        self.manager.cleanup_plan(Some(&self.id)).await.unwrap()
    }

    async fn clean(
        &self,
        plan: &CleanupPlan,
        discard_unsaved: bool,
    ) -> Vec<calin_proto::CleanupOutcome> {
        let request = CleanupRequest {
            scope: CleanupScope::Task {
                session_id: self.id.clone(),
            },
            items: targets(plan),
            discard_unsaved,
        };
        self.manager.clean_up(request).await.unwrap().items
    }
}

/// What the dialog sends for a plan: every item as shown.
fn targets(plan: &CleanupPlan) -> Vec<CleanupTarget> {
    plan.items
        .iter()
        .map(|item| CleanupTarget {
            session_id: item.session_id.clone(),
            session_repo_id: item.session_repo_id.clone(),
            branch: item.branch.clone(),
            worktree: item.worktree,
            local_tip: item.local_tip.clone(),
            remote_tip: item.remote_tip.clone(),
        })
        .collect()
}

#[tokio::test]
async fn a_task_merged_into_its_target_is_offered_and_cleaned_only_once_archived() {
    let task = task().await;
    commit(&task.worktree(), "fix.txt", "the fix");
    task.merge_into_main();

    let plan = task.plan().await;
    assert!(plan.all_merged, "{plan:?}");
    assert!(plan.skipped.is_empty(), "{plan:?}");
    let item = &plan.items[0];
    assert!(item.worktree);
    assert_eq!(
        item.merged,
        Some(CleanupMerged::Target {
            target: "main".to_owned()
        })
    );
    assert_eq!(
        item.local_tip.as_deref(),
        Some(git(&task.clone, &["rev-parse", &task.branch()]).as_str())
    );
    // Never pushed: nothing to delete on `origin`, and its commits are in `main`.
    assert_eq!(
        (item.remote_tip.as_deref(), item.unsaved_commits),
        (None, 0)
    );

    // The plan changed nothing, and an active task is not cleaned.
    let refused = task.clean(&plan, false).await;
    assert_eq!(
        refused[0].refused.as_deref(),
        Some("its task is not archived")
    );
    assert!(task.worktree().exists() && task.exists(&task.clone));

    task.manager.set_archived(&task.id, true).await.unwrap();
    let before = task.manager.get(&task.id).await.unwrap().session.head_seq;
    let done = task.clean(&plan, false).await;
    assert_eq!(done[0].refused, None, "{done:?}");
    assert!(done[0].worktree_removed && done[0].local_deleted && !done[0].remote_deleted);
    assert!(!task.worktree().exists());
    assert!(!task.exists(&task.clone));
    let events = events_until(&task.manager, &task.id, before, |event| {
        matches!(event.body, EventBody::BranchDeleted { .. })
    })
    .await;
    let labels = labels(&events);
    assert!(
        labels.contains(&"worktree_removed".to_owned()),
        "{labels:?}"
    );
    assert_eq!(
        labels.last().unwrap(),
        &format!("branch_deleted:{}", task.branch())
    );

    // Still readable: no files and the branch said deleted, never an error.
    let changes = task.manager.changes(&task.id).await.unwrap();
    assert!(changes[0].branch_deleted && changes[0].files.is_empty());
    // The worktree cannot come back without its branch.
    assert!(
        task.manager
            .restore_worktree(&task.id, &task.repo.id)
            .await
            .is_err()
    );
    // Nothing left to clean.
    let again = task.plan().await;
    assert!(again.items.is_empty() && !again.all_merged, "{again:?}");
}

#[tokio::test]
async fn a_squash_merged_pull_request_deletes_the_branch_here_and_on_origin_at_the_confirmed_commits()
 {
    let task = task().await;
    commit(&task.worktree(), "fix.txt", "the fix");
    git(&task.worktree(), &["push", "-q", "origin", &task.branch()]);
    task.record_pull(PullRequestState::Merged).await;
    task.manager.set_archived(&task.id, true).await.unwrap();

    let plan = task.plan().await;
    let item = &plan.items[0];
    assert_eq!(item.merged, Some(CleanupMerged::PullRequest { number: 7 }));
    assert_eq!(item.remote_tip, item.local_tip);
    assert_eq!(item.unsaved_commits, 0);

    // A commit lands after the dialog read the plan: nothing is touched.
    commit(&task.worktree(), "late.txt", "late");
    let refused = task.clean(&plan, true).await;
    assert!(
        refused[0].refused.as_deref().unwrap().contains("changed"),
        "{refused:?}"
    );
    assert!(task.worktree().exists() && task.exists(&task.clone) && task.exists(&task.origin));

    // Read again, the late commit is not on `origin`: it is unsaved work.
    let plan = task.plan().await;
    assert_eq!(plan.items[0].unsaved_commits, 1);
    let refused = task.clean(&plan, false).await;
    assert!(
        refused[0]
            .refused
            .as_deref()
            .unwrap()
            .contains("1 unpushed commits"),
        "{refused:?}"
    );
    let done = task.clean(&plan, true).await;
    assert_eq!(done[0].refused, None, "{done:?}");
    assert!(done[0].local_deleted && done[0].remote_deleted);
    assert!(!task.exists(&task.clone) && !task.exists(&task.origin));
}

#[tokio::test]
async fn an_open_or_closed_pull_request_keeps_the_branch_and_settings_still_reclaim_the_worktree() {
    let task = task().await;
    commit(&task.worktree(), "fix.txt", "the fix");
    git(&task.worktree(), &["push", "-q", "origin", &task.branch()]);
    task.record_pull(PullRequestState::Closed).await;

    // Not merged: archiving offers nothing.
    let plan = task.plan().await;
    assert!(!plan.all_merged);
    assert_eq!(
        plan.items[0].branch_kept.as_deref(),
        Some("not merged: pull request #7 was closed without merging")
    );
    // Settings: an active task is skipped with its reason.
    let unused = task.manager.cleanup_plan(None).await.unwrap();
    assert!(unused.items.is_empty());
    assert_eq!(unused.skipped[0].reason, "in use: its task is not archived");

    task.manager.set_archived(&task.id, true).await.unwrap();
    let unused = task.manager.cleanup_plan(None).await.unwrap();
    let item = &unused.items[0];
    assert!(item.worktree && item.merged.is_none() && item.local_tip.is_none());
    let request = CleanupRequest {
        scope: CleanupScope::Unused,
        items: targets(&unused),
        discard_unsaved: false,
    };
    let done = task.manager.clean_up(request).await.unwrap().items;
    assert!(
        done[0].worktree_removed && !done[0].local_deleted,
        "{done:?}"
    );
    assert!(!task.worktree().exists());
    assert!(task.exists(&task.clone) && task.exists(&task.origin));
    // What is left is said, folded in the dialog.
    let left = task.manager.cleanup_plan(None).await.unwrap();
    assert!(left.items.is_empty());
    assert!(
        left.skipped[0]
            .reason
            .starts_with("worktree already gone; branch kept"),
        "{left:?}"
    );
}

#[tokio::test]
async fn uncommitted_work_needs_the_second_confirmation_and_an_empty_branch_goes_without_it() {
    let task = task().await;
    task.manager.set_archived(&task.id, true).await.unwrap();
    // Nothing done at all: an empty branch, said so.
    let plan = task.plan().await;
    assert_eq!(plan.items[0].merged, Some(CleanupMerged::Empty));
    assert!(plan.all_merged);

    write_file(&task.worktree(), "notes.md", "draft\n");
    let plan = task.plan().await;
    // Empty, but holding uncommitted work: kept, and the worktree's work is unsaved.
    assert_eq!(plan.items[0].merged, None);
    assert_eq!(plan.items[0].uncommitted, 1);
    let refused = task.clean(&plan, false).await;
    assert!(
        refused[0]
            .refused
            .as_deref()
            .unwrap()
            .contains("1 uncommitted paths"),
        "{refused:?}"
    );
    assert!(task.worktree().exists());
    let done = task.clean(&plan, true).await;
    assert!(
        done[0].worktree_removed && !done[0].local_deleted,
        "{done:?}"
    );
    assert!(task.exists(&task.clone));
}

#[tokio::test]
async fn a_branch_another_active_task_uses_is_kept() {
    let task = task().await;
    commit(&task.worktree(), "fix.txt", "the fix");
    task.merge_into_main();
    task.manager.set_archived(&task.id, true).await.unwrap();
    // Another task, not archived, works on the same branch.
    let other = task
        .manager
        .create_session(request("other", Some("mock")))
        .await
        .unwrap()
        .session
        .id;
    let borrowed = SessionRepo {
        id: "borrowed".to_owned(),
        session_id: other.clone(),
        repo_id: task.repo.repo_id.clone(),
        name: "api".to_owned(),
        mode: RepoMode::Write,
        path: task
            .clones
            .path()
            .join("elsewhere")
            .to_str()
            .unwrap()
            .to_owned(),
        branch: Some(task.branch()),
        base_ref: None,
        primary: false,
    };
    let attached = EventBody::RepoAttached { repo: borrowed };
    task.manager
        .store()
        .append(&other, EventDraft::new(attached))
        .await
        .unwrap();

    let plan = task.plan().await;
    assert_eq!(
        plan.items[0].branch_kept.as_deref(),
        Some("a task that is not archived uses it")
    );
    assert!(!plan.all_merged);
    // A request that still asks for the branch, at the tip it had, is refused.
    let mut asked = targets(&plan);
    asked[0].local_tip = Some(git(&task.clone, &["rev-parse", &task.branch()]));
    let request = CleanupRequest {
        scope: CleanupScope::Task {
            session_id: task.id.clone(),
        },
        items: asked,
        discard_unsaved: false,
    };
    let refused = task.manager.clean_up(request).await.unwrap().items;
    assert_eq!(
        refused[0].refused.as_deref(),
        Some("the branch stays: a task that is not archived uses it")
    );
    assert!(task.worktree().exists() && task.exists(&task.clone));
}

#[tokio::test]
async fn a_child_sessions_branch_merged_by_its_parent_goes_with_the_task() {
    let mut tree = tree().await;
    let manager = tree.manager.clone();
    let root = tree.root.id.clone();
    let work = repo_path(&manager, &root, "api").await;
    commit(&work, "root.txt", "root work");
    let (_, child) = tree
        .dispatch_with("Write the docs", "Document it.", None)
        .await;
    let child_work = repo_path(&manager, &child.id, "api").await;
    commit(&child_work, "docs.txt", "docs");
    let root_before = head(&manager, &root).await;
    end_turn(&manager, &child).await;
    events_until(&manager, &child.id, 0, is_status(SessionStatus::Review)).await;
    // The child's report waits for the parent's turn, then is a turn of its own.
    until_label(&manager, &root, root_before, "message_received:report").await;
    let child_branch = manager.get(&child.id).await.unwrap().repos[0]
        .branch
        .clone()
        .unwrap();
    // The parent's agent merges the child's work into its own branch.
    git(&work, &["merge", "-q", "--no-edit", &child_branch]);
    let mut lead = tree.root;
    emit(&lead.io, RunnerOutput::TurnEnded).await;
    input(&mut lead).await;
    let before = head(&manager, &root).await;
    emit(&lead.io, RunnerOutput::TurnEnded).await;
    events_until(&manager, &root, before, is_status(SessionStatus::Review)).await;
    // The root's pull request is merged on GitHub.
    let root_repo = manager.get(&root).await.unwrap().repos.remove(0);
    let pull_request = PullRequest {
        session_repo_id: root_repo.id.clone(),
        number: 9,
        url: "https://github.com/o/api/pull/9".to_owned(),
        title: "root".to_owned(),
        state: PullRequestState::Merged,
        checks: CheckState::None,
        review: ReviewState::None,
        updated_at: 0,
    };
    manager
        .store()
        .append(
            &root,
            EventDraft::new(EventBody::PullRequestOpened { pull_request }),
        )
        .await
        .unwrap();

    // Asked for the child, the plan covers the whole tree.
    let plan = manager.cleanup_plan(Some(&child.id)).await.unwrap();
    let merged: Vec<_> = plan.items.iter().map(|item| item.merged.clone()).collect();
    assert_eq!(
        merged,
        [
            Some(CleanupMerged::PullRequest { number: 9 }),
            Some(CleanupMerged::Parent)
        ]
    );
    assert!(plan.all_merged);
    // The child's commits are in its parent's branch: nothing of it is lost.
    assert_eq!(plan.items[1].unsaved_commits, 0);

    manager.set_archived(&root, true).await.unwrap();
    let request = CleanupRequest {
        scope: CleanupScope::Task {
            session_id: root.clone(),
        },
        items: targets(&plan),
        // The root's commits were never pushed: no remote has them.
        discard_unsaved: true,
    };
    let done = manager.clean_up(request).await.unwrap().items;
    assert!(
        done.iter()
            .all(|one| one.refused.is_none() && one.worktree_removed && one.local_deleted),
        "{done:?}"
    );
    assert!(!work.exists() && !child_work.exists());
}
