//! Cleaning up merged work (workspace spec, section 2, "Cleaning up merged
//! work"): the plan says what would go and why not, and the confirmed
//! action reads everything again before it removes a worktree or deletes a
//! merged branch, here and on `origin`.

use calin_proto::{
    CheckState, CleanupMerged, CleanupPlan, CleanupRequest, CleanupScope, CleanupTarget,
    PullRequest, PullRequestState, ReviewState, WorkPullRequest,
};

use super::orchestration::{
    commit, end_turn, head, input, repo_path, text_item, tree, until_label,
};
use super::*;
use crate::store::EventDraft;

struct Task {
    manager: SessionManager,
    io: AgentIo,
    dir: TempDir,
    clones: TempDir,
    id: String,
    repo: SessionRepo,
    clone: PathBuf,
    origin: PathBuf,
}

async fn task() -> Task {
    task_with_result(None).await
}

async fn task_with_result(result: Option<&str>) -> Task {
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
    if let Some(result) = result {
        emit(
            &io,
            RunnerOutput::Event(EventBody::ItemCompleted {
                item: text_item("handoff", result),
            }),
        )
        .await;
    }
    emit(&io, RunnerOutput::TurnEnded).await;
    events_until(&manager, &id, 0, is_status(SessionStatus::Review)).await;
    let repo = manager.get(&id).await.unwrap().repos.remove(0);
    Task {
        manager,
        io,
        dir,
        clones,
        id,
        repo,
        clone,
        origin,
    }
}

impl Task {
    async fn follow_up(&self) {
        self.manager.set_archived(&self.id, false).await.unwrap();
        self.manager
            .send_message(&self.id, "continue")
            .await
            .unwrap();
    }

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

    /// The work watcher's last list of the repo's pull requests is `pulls`.
    fn list_pulls(&self, pulls: Vec<WorkPullRequest>) {
        list_pulls(&self.manager, &self.repo.repo_id, pulls);
    }

    fn tip(&self) -> String {
        git(&self.clone, &["rev-parse", &self.branch()])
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

/// The watcher read `pulls` for the registry repo `repo_id`.
fn list_pulls(manager: &SessionManager, repo_id: &str, pulls: Vec<WorkPullRequest>) {
    let pulls = pulls
        .into_iter()
        .map(|pull| WorkPullRequest {
            repo_id: repo_id.to_owned(),
            ..pull
        })
        .collect();
    manager
        .inner
        .board
        .store_pulls(repo_id, calin_git::PullRequestStates::All, pulls);
}

/// A pull request as GitHub lists it: on `branch`, into `base`, its head at `head`.
fn listed(
    number: u32,
    state: PullRequestState,
    branch: &str,
    base: &str,
    head: Option<String>,
) -> WorkPullRequest {
    WorkPullRequest {
        repo_id: String::new(),
        number,
        title: format!("#{number}"),
        state,
        author: None,
        created_at: None,
        assignees: None,
        labels: None,
        updated_at: 0,
        url: format!("https://github.com/o/api/pull/{number}"),
        branch: Some(branch.to_owned()),
        base: Some(base.to_owned()),
        head_sha: head,
        checks: CheckState::None,
        review: ReviewState::None,
        sessions: Vec::new(),
        repository: None,
        additions: None,
        deletions: None,
        issues: None,
        unread: None,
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
            uncommitted: item.uncommitted,
            unsaved_commits: item.unsaved_commits,
        })
        .collect()
}

#[tokio::test]
async fn continuing_after_cleanup_without_a_runner_conversation_recovers_the_handoff() {
    for clean in [true, false] {
        let prompt = restart_archived(Some("Next, check the importer."), clean).await;
        assert!(prompt.contains("Calin checkpoint"), "{prompt}");
        assert!(prompt.contains("Next, check the importer."), "{prompt}");
    }
}

#[tokio::test]
async fn continuing_after_cleanup_without_a_result_asks_for_analysis() {
    let prompt = restart_archived(None, true).await;
    assert!(!prompt.contains("Calin checkpoint"), "{prompt}");
    assert!(
        prompt.contains("Review the current code and git history"),
        "{prompt}"
    );
}

async fn restart_archived(result: Option<&str>, clean: bool) -> String {
    let mut task = task_with_result(result).await;
    task.manager.set_archived(&task.id, true).await.unwrap();
    if clean {
        let done = task.clean(&task.plan().await, false).await;
        assert!(done[0].local_deleted);
    }
    task.manager.store().close().await;
    drop(task.manager);

    let (manager, mut starts) = manager_in(&task.dir, false).await;
    task.manager = manager;
    task.follow_up().await;
    let (params, _io) = within(starts.recv()).await.unwrap();
    assert!(params.resume.is_none());
    assert!(params.prompt.contains("\"start\""), "{}", params.prompt);
    assert!(params.prompt.ends_with("continue"));
    assert!(params.prompt.len() <= 8192 + "continue".len());
    params.prompt
}

#[tokio::test]
async fn recovery_keeps_the_branch_notice_inside_the_checkpoint_budget() {
    restart_archived(Some(&"Notes from the test. ".repeat(365)), true).await;
}

#[tokio::test]
async fn continuing_after_cleanup_starts_from_the_default_branch_and_delivers_the_message() {
    let mut task = task().await;
    commit(&task.worktree(), "fix.txt", "the fix");
    task.merge_into_main();
    task.manager.set_archived(&task.id, true).await.unwrap();
    let done = task.clean(&task.plan().await, false).await;
    assert!(done[0].worktree_removed && done[0].local_deleted);

    let merged = git(&task.clone, &["rev-parse", "origin/main"]);
    git(&task.clone, &["switch", "-qc", "unrelated"]);
    commit(&task.clone, "other.txt", "unrelated work");
    task.follow_up().await;

    assert_eq!(
        git(&task.worktree(), &["branch", "--show-current"]),
        task.branch()
    );
    assert_eq!(task.tip(), merged);
    assert!(task.worktree().join("fix.txt").exists());
    assert!(matches!(
        within(task.io.inputs.recv()).await,
        Some(RunnerInput::UserMessage(text)) if text.contains("handoff") && text.ends_with("continue")
    ));
}

#[tokio::test]
async fn a_task_merged_into_its_target_is_offered_and_cleaned_only_once_archived() {
    let task = task().await;
    git(&task.clone, &["branch", "review-base"]);
    commit(&task.worktree(), "fix.txt", "the fix");
    task.merge_into_main();

    let compare = || {
        task.manager.changes_against(
            &task.id,
            [(task.repo.id.clone(), "review-base".to_owned())].into(),
        )
    };
    let comparison = compare().await.unwrap();
    assert_eq!(comparison[0].target.as_deref(), Some("review-base"));
    assert_eq!(comparison[0].files[0].path, "fix.txt");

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
    assert!(compare().await.unwrap()[0].branch_deleted);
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
    // GitHub merged exactly the branch's tip, into `main`.
    let head = task.tip();
    task.list_pulls(vec![listed(
        7,
        PullRequestState::Merged,
        &task.branch(),
        "main",
        Some(head),
    )]);
    task.manager.set_archived(&task.id, true).await.unwrap();

    let plan = task.plan().await;
    let item = &plan.items[0];
    assert_eq!(item.merged, Some(CleanupMerged::PullRequest { number: 7 }));
    assert_eq!(item.remote_tip, item.local_tip);
    assert_eq!(
        (item.unsaved_commits, item.remote_kept.as_deref()),
        (0, None)
    );
    let done = task.clean(&plan, false).await;
    assert_eq!(done[0].refused, None, "{done:?}");
    assert!(done[0].local_deleted && done[0].remote_deleted);
    assert!(!task.exists(&task.clone) && !task.exists(&task.origin));
}

/// H1: a pull request merged on GitHub does not make the commits made on
/// its branch after the merge merged.
#[tokio::test]
async fn commits_after_the_merge_keep_the_branch_here_and_on_origin() {
    let task = task().await;
    commit(&task.worktree(), "fix.txt", "the fix");
    git(&task.worktree(), &["push", "-q", "origin", &task.branch()]);
    task.record_pull(PullRequestState::Merged).await;
    let head = task.tip();
    task.list_pulls(vec![listed(
        7,
        PullRequestState::Merged,
        &task.branch(),
        "main",
        Some(head),
    )]);
    task.manager.set_archived(&task.id, true).await.unwrap();
    let before = task.plan().await;

    // The agent goes on after the merge, and pushes without a new pull request.
    commit(&task.worktree(), "late.txt", "late");
    git(&task.worktree(), &["push", "-q", "origin", &task.branch()]);
    let plan = task.plan().await;
    let item = &plan.items[0];
    assert_eq!(
        item.branch_kept.as_deref(),
        Some("not merged: 1 commit after pull request #7 was merged")
    );
    assert!(item.merged.is_none() && item.local_tip.is_none() && item.remote_tip.is_none());
    assert!(!plan.all_merged);
    // The plan read before the late commit no longer runs: nothing is touched.
    let refused = task.clean(&before, true).await;
    assert!(
        refused[0].refused.as_deref().unwrap().contains("changed")
            || refused[0]
                .refused
                .as_deref()
                .unwrap()
                .contains("branch stays"),
        "{refused:?}"
    );
    assert!(task.worktree().exists() && task.exists(&task.clone) && task.exists(&task.origin));
    // Read again, only the worktree may go; the branch stays here and on origin.
    let done = task.clean(&plan, false).await;
    assert!(
        done[0].worktree_removed && !done[0].local_deleted,
        "{done:?}"
    );
    assert!(task.exists(&task.clone) && task.exists(&task.origin));
}

/// H1 variants: a pull request stacked on a branch that is not merged, one
/// open beside a merged one, and a merged one whose last commit is not known.
#[tokio::test]
async fn a_merged_pull_request_counts_only_with_its_head_into_a_merged_base_and_none_open() {
    let task = task().await;
    commit(&task.worktree(), "fix.txt", "the fix");
    git(&task.worktree(), &["push", "-q", "origin", &task.branch()]);
    let head = task.tip();
    // A base branch on origin that is not in `main`.
    git(&task.clone, &["branch", "feature", &head]);
    commit(&task.clone, "other.txt", "on main only");
    git(&task.clone, &["push", "-q", "origin", "main", "feature"]);
    task.manager.set_archived(&task.id, true).await.unwrap();
    let kept = |plan: &CleanupPlan| plan.items[0].branch_kept.clone().unwrap_or_default();

    // Stacked: merged into `feature`, which is not merged into `main`.
    let branch = task.branch();
    task.list_pulls(vec![listed(
        7,
        PullRequestState::Merged,
        &branch,
        "feature",
        Some(head.clone()),
    )]);
    assert_eq!(
        kept(&task.plan().await),
        "not merged: pull request #7 was merged into feature, which is not merged"
    );
    // An open pull request on the same branch beside the merged one.
    task.list_pulls(vec![
        listed(
            7,
            PullRequestState::Merged,
            &branch,
            "main",
            Some(head.clone()),
        ),
        listed(
            8,
            PullRequestState::Open,
            &branch,
            "main",
            Some(head.clone()),
        ),
    ]);
    assert_eq!(
        kept(&task.plan().await),
        "not merged: pull request #8 is still open"
    );
    // Merged, but GitHub's list did not say its last commit.
    task.list_pulls(vec![listed(
        7,
        PullRequestState::Merged,
        &branch,
        "main",
        None,
    )]);
    assert_eq!(
        kept(&task.plan().await),
        "not merged: pull request #7 is merged, but its last commit is not known here"
    );
    // Recorded as merged by the session, never listed since the server started:
    // the branch here may go by ancestry only, and origin is never touched.
    let fresh = self::task().await;
    commit(&fresh.worktree(), "fix.txt", "the fix");
    git(
        &fresh.worktree(),
        &["push", "-q", "origin", &fresh.branch()],
    );
    fresh.record_pull(PullRequestState::Merged).await;
    fresh.manager.set_archived(&fresh.id, true).await.unwrap();
    assert_eq!(
        kept(&fresh.plan().await),
        "not merged: pull request #7 is merged, but its last commit is not known here"
    );
    fresh.merge_into_main();
    let plan = fresh.plan().await;
    let item = &plan.items[0];
    assert_eq!(
        item.merged,
        Some(CleanupMerged::Target {
            target: "main".to_owned()
        })
    );
    assert_eq!(
        (item.remote_tip.as_deref(), item.remote_kept.as_deref()),
        (None, Some(crate::cleanup::PULLS_UNKNOWN))
    );
}

/// M1: origin has commits this machine does not: the branch goes here only.
#[tokio::test]
async fn origin_ahead_of_this_machine_keeps_its_branch() {
    let task = task().await;
    git(&task.worktree(), &["push", "-q", "origin", &task.branch()]);
    task.list_pulls(Vec::new());
    // Someone pushes to the branch from elsewhere; this clone fetched it.
    let elsewhere = task.clones.path().join("elsewhere");
    git(
        task.clones.path(),
        &["clone", "-q", task.origin.to_str().unwrap(), "elsewhere"],
    );
    git(&elsewhere, &["switch", "-q", &task.branch()]);
    let theirs = commit(&elsewhere, "theirs.txt", "theirs");
    git(&elsewhere, &["push", "-q", "origin", &task.branch()]);
    git(&task.clone, &["fetch", "-q", "origin"]);
    task.manager.set_archived(&task.id, true).await.unwrap();

    let plan = task.plan().await;
    let item = &plan.items[0];
    // Nothing committed here: empty, but origin's commit stays there.
    assert_eq!(item.merged, Some(CleanupMerged::Empty));
    assert_eq!(item.remote_tip, None);
    assert_eq!(
        item.remote_kept.as_deref(),
        Some("origin has commits this machine does not")
    );
    let done = task.clean(&plan, false).await;
    assert!(done[0].local_deleted && !done[0].remote_deleted, "{done:?}");
    let on_origin = git(
        &task.origin,
        &["rev-parse", &format!("refs/heads/{}", task.branch())],
    );
    assert_eq!(on_origin, theirs);
}

#[tokio::test]
async fn work_that_came_after_the_dialog_is_never_discarded() {
    let task = task().await;
    commit(&task.worktree(), "fix.txt", "the fix");
    task.merge_into_main();
    task.manager.set_archived(&task.id, true).await.unwrap();
    let plan = task.plan().await;
    assert_eq!(
        (plan.items[0].uncommitted, plan.items[0].unsaved_commits),
        (0, 0)
    );
    // While the dialog is open, a file is written in the worktree.
    write_file(&task.worktree(), "new.md", "new\n");
    let refused = task.clean(&plan, true).await;
    assert_eq!(
        refused[0].refused.as_deref(),
        Some("it holds unsaved work the dialog did not show: look at it again")
    );
    assert!(task.worktree().join("new.md").exists());
    // Shown with its file, confirmed, it goes.
    let plan = task.plan().await;
    assert_eq!(plan.items[0].uncommitted, 1);
    let done = task.clean(&plan, true).await;
    assert!(done[0].worktree_removed, "{done:?}");
}

/// The agent made and pushed its own branch in the worktree: never Calin's
/// to delete, said so in the plan, and not "all merged" while it is not.
#[tokio::test]
async fn an_agents_own_branch_is_said_and_kept() {
    let task = task().await;
    git(&task.worktree(), &["switch", "-q", "-c", "tp-own-work"]);
    commit(&task.worktree(), "own.txt", "own work");
    git(&task.worktree(), &["push", "-q", "origin", "tp-own-work"]);
    task.list_pulls(Vec::new());
    task.manager.set_archived(&task.id, true).await.unwrap();

    let plan = task.plan().await;
    let item = &plan.items[0];
    // The session's own branch never moved: empty, and it goes.
    assert_eq!(item.merged, Some(CleanupMerged::Empty));
    let other = item.other_branch.as_ref().unwrap();
    assert_eq!(other.branch, "tp-own-work");
    assert!(!other.merged);
    assert_eq!(
        other.state,
        "not merged: its commits are not in main; on origin"
    );
    assert!(!plan.all_merged);
    // Merged into main on origin: said merged, and the task is all merged.
    git(&task.clone, &["fetch", "-q", "origin"]);
    git(
        &task.clone,
        &[
            "merge",
            "-q",
            "--no-ff",
            "-m",
            "merge",
            "origin/tp-own-work",
        ],
    );
    git(&task.clone, &["push", "-q", "origin", "main"]);
    let plan = task.plan().await;
    let other = plan.items[0].other_branch.as_ref().unwrap();
    assert_eq!(other.state, "merged into main; on origin");
    assert!(plan.all_merged);
    let done = task.clean(&plan, false).await;
    assert!(
        done[0].worktree_removed && done[0].local_deleted,
        "{done:?}"
    );
    let own = std::process::Command::new("git")
        .args(["rev-parse", "--verify", "--quiet", "refs/heads/tp-own-work"])
        .current_dir(&task.clone)
        .status()
        .unwrap();
    assert!(own.success(), "the agent's branch stays");
}

#[tokio::test]
async fn settings_skips_active_tasks_before_git_but_the_archive_preview_reads_them() {
    let task = task().await;
    std::fs::rename(&task.clone, task.clones.path().join("moved")).unwrap();

    let unused = task.manager.cleanup_plan(None).await.unwrap();
    assert!(unused.items.is_empty());
    assert_eq!(unused.skipped[0].reason, "its task is not archived");
    let archive = task.plan().await;
    assert!(archive.items.is_empty());
    assert_eq!(archive.skipped[0].reason, "git could not read it");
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
    assert_eq!(unused.skipped[0].reason, "its task is not archived");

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
async fn cleanup_keeps_local_commits_on_an_unmerged_branch_without_discard_consent() {
    let mut task = task().await;
    let tip = commit(&task.worktree(), "draft.txt", "local work");
    task.manager.set_archived(&task.id, true).await.unwrap();
    let plan = task.manager.cleanup_plan(None).await.unwrap();
    let item = &plan.items[0];
    assert!(item.worktree && item.branch_kept.is_some() && item.merged.is_none());
    assert_eq!(item.unsaved_commits, 0);
    let result = task
        .manager
        .clean_up(CleanupRequest {
            scope: CleanupScope::Unused,
            items: targets(&plan),
            discard_unsaved: false,
        })
        .await
        .unwrap();
    let outcome = &result.items[0];
    assert!(outcome.worktree_removed && !outcome.local_deleted && !outcome.remote_deleted);
    assert!(!task.worktree().exists());
    assert_eq!(task.tip(), tip);
    assert_eq!(
        git(
            &task.clone,
            &["show", &format!("{}:draft.txt", task.branch())]
        ),
        "content"
    );
    task.follow_up().await;
    assert_eq!(git(&task.worktree(), &["rev-parse", "HEAD"]), tip);
    assert!(matches!(
        within(task.io.inputs.recv()).await,
        Some(RunnerInput::UserMessage(text)) if text == "continue"
    ));
}

#[tokio::test]
async fn uncommitted_work_requires_explicit_consent_and_keeps_the_empty_branch() {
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
    // As GitHub lists it: it merged the root branch's tip, into `main`.
    let root_branch = root_repo.branch.clone().unwrap();
    let root_tip = git(&work, &["rev-parse", "HEAD"]);
    let pull = listed(
        9,
        PullRequestState::Merged,
        &root_branch,
        "main",
        Some(root_tip),
    );
    list_pulls(&manager, &root_repo.repo_id, vec![pull]);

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

#[tokio::test]
async fn the_last_check_discards_no_more_unsaved_work_than_the_item_was_cleared_for() {
    let task = task().await;
    let work = task.worktree();
    git(&work, &["checkout", "-q", "--detach"]);
    commit(&work, "lost.txt", "on no branch, after the dialog read it");
    std::fs::write(work.join("notes.txt"), "uncommitted\n").unwrap();
    let remove = |discard: crate::cleanup::Unsaved| {
        let session_repo_id = task.repo.id.clone();
        task.manager
            .command(&task.id, move |reply| Command::RemoveWorktree {
                session_repo_id,
                discard,
                commits_kept: true,
                reply,
            })
    };
    let files_only = crate::cleanup::Unsaved {
        uncommitted: 1,
        commits: 0,
    };
    let refused = remove(files_only).await.unwrap_err();
    assert!(
        refused.to_string().contains("1 unpushed commits"),
        "{refused}"
    );
    assert!(work.exists());

    let both = crate::cleanup::Unsaved {
        uncommitted: 1,
        commits: 1,
    };
    remove(both).await.unwrap();
    assert!(!work.exists());
}
