//! The Work page's lists in dry run (GitHub work spec, section 2): the
//! samples and what the dry run's own ships recorded, each with its sessions.

use calin_proto::{
    CheckState, FromIssue, IssueState, LinkOrigin, PullRequestState, RunState, ShipRequest,
};

use super::*;
use crate::PullRequestStates;

#[tokio::test]
async fn a_session_from_several_issues_shows_on_each_of_them_and_a_reindex_keeps_that() {
    let dir = TempDir::new().unwrap();
    let clones = TempDir::new().unwrap();
    let (manager, _starts) = manager_in(&dir, true).await;
    let api = registered(&manager, clones.path(), "api").await;
    let web = registered(&manager, clones.path(), "web").await;
    let mut wanted = request("Fix them", None);
    wanted.issues = [(&api, 4), (&api, 2), (&web, 3)]
        .into_iter()
        .map(|(repo, number)| FromIssue {
            repo_id: repo.id.clone(),
            number,
        })
        .collect();
    let id = manager.create_session(wanted).await.unwrap().session.id;
    events_until(&manager, &id, 0, is_status(SessionStatus::Review)).await;

    let on_each = |manager: &SessionManager| {
        let (api_id, web_id, id) = (api.id.clone(), web.id.clone(), id.clone());
        let manager = manager.clone();
        async move {
            let issues = manager
                .work_issues(None, IssueState::Open, false, false)
                .await
                .unwrap();
            let mut found: Vec<(String, u32)> = issues
                .items
                .iter()
                .filter(|item| item.sessions.iter().any(|link| link.session_id == id))
                .map(|item| (item.repo_id.clone(), item.issue.number))
                .collect();
            found.sort();
            let mut wanted = vec![(api_id.clone(), 2), (api_id, 4), (web_id, 3)];
            wanted.sort();
            assert_eq!(found, wanted);
        }
    };
    on_each(&manager).await;
    let session = manager.get(&id).await.unwrap().session;
    assert_eq!(session.issue.as_ref().map(|issue| issue.number), Some(4));
    assert_eq!(session.linked_issues.len(), 2);

    // The index is a projection: rebuilt from the logs, it says the same.
    manager.shutdown().await;
    manager.store().close().await;
    std::fs::remove_file(Home::new(dir.path()).db_path()).unwrap();
    let (again, _starts) = manager_in(&dir, true).await;
    on_each(&again).await;
}

#[tokio::test]
async fn the_work_lists_agree_with_each_other_and_name_their_sessions() {
    let dir = TempDir::new().unwrap();
    let clones = TempDir::new().unwrap();
    let (manager, _starts) = manager_in(&dir, true).await;
    let api = registered(&manager, clones.path(), "api").await;
    let mut wanted = request("Fix it", None);
    wanted.repos = vec![attach(&api, None)];
    wanted.issue = Some(FromIssue {
        repo_id: api.id.clone(),
        number: 4,
    });
    let id = manager.create_session(wanted).await.unwrap().session.id;
    events_until(&manager, &id, 0, is_status(SessionStatus::Review)).await;
    let head = manager.get(&id).await.unwrap().session.head_seq;
    manager.ship(&id, ShipRequest::default()).await.unwrap();
    events_until(&manager, &id, head, is_status(SessionStatus::Shipping)).await;

    let all = manager
        .work_pull_requests(None, PullRequestStates::All, false)
        .await
        .unwrap();
    assert!(all.problems.is_empty(), "{:?}", all.problems);
    let numbers: Vec<u32> = all.items.iter().map(|pull| pull.number).collect();
    assert_eq!(numbers, [1, 7, 6, 5], "the newest first");
    let shipped = &all.items[0];
    assert_eq!(shipped.repo_id, api.id);
    assert_eq!(shipped.state, PullRequestState::Draft);
    assert_eq!(shipped.sessions.len(), 1);
    assert_eq!(shipped.sessions[0].session_id, id);
    assert_eq!(shipped.sessions[0].origin, LinkOrigin::Opened);
    assert_eq!(all.items[3].checks, CheckState::Failing);

    let open = manager
        .work_pull_requests(Some(&api.id), PullRequestStates::Open, false)
        .await
        .unwrap();
    let numbers: Vec<u32> = open.items.iter().map(|pull| pull.number).collect();
    assert_eq!(numbers, [1, 6, 5], "the merged one is left out");

    let issues = manager
        .work_issues(None, IssueState::Open, false, false)
        .await
        .unwrap();
    let four = issues
        .items
        .iter()
        .find(|item| item.issue.number == 4)
        .unwrap();
    assert_eq!(four.sessions[0].origin, LinkOrigin::StartedFrom);
    // A session started from an issue is named after it.
    assert_eq!(four.sessions[0].title, four.issue.title);
    // "Mine" needs who "me" is, and the dates and assignees to filter on.
    assert_eq!(issues.viewer.as_deref(), Some("sample-user"));
    assert_eq!(all.viewer.as_deref(), Some("sample-user"));
    assert!(
        four.issue
            .created_at
            .is_some_and(|at| at < four.issue.updated_at)
    );
    assert!(four.issue.assignees.is_some());

    let runs = manager.work_runs(None, false).await.unwrap();
    let failing = runs
        .items
        .iter()
        .find(|run| run.state == RunState::Failure)
        .unwrap();
    assert_eq!(failing.pull_request, Some(5));
    assert!(
        runs.items
            .iter()
            .any(|run| run.branch.as_deref() == Some("main"))
    );

    let five = manager.pull_request_detail(&api.id, 5).await.unwrap();
    assert_eq!(five.pull_request.repo_id, api.id);
    assert!(
        five.checks
            .iter()
            .any(|check| check.state == RunState::Failure)
    );
    assert!(!five.comments.is_empty());
    // The samples name their repo `owner/repo` too: the preview reads by it before the lists.
    let repository = five.pull_request.repository.clone().unwrap();
    let by_name = manager.pull_request_detail(&repository, 5).await.unwrap();
    assert_eq!(by_name.pull_request.repo_id, api.id);
    let one = manager.pull_request_detail(&api.id, 1).await.unwrap();
    assert_eq!(one.pull_request.sessions[0].session_id, id);
    for (repo, number) in [(api.id.as_str(), 99), ("nope", 1)] {
        let err = manager.pull_request_detail(repo, number).await.unwrap_err();
        assert!(
            matches!(err, Error::Missing(_)),
            "{repo} #{number}: {err:?}"
        );
    }
    let detail = manager.issue(&api.id, 4).await.unwrap();
    assert_eq!(detail.comments.len(), 1);
}

#[tokio::test]
async fn a_pull_request_is_found_by_owner_and_repo_as_well_as_by_catalog_id() {
    let dir = TempDir::new().unwrap();
    let clones = TempDir::new().unwrap();
    let (manager, _starts) = manager_in(&dir, true).await;
    let path = git_repo(clones.path(), "api");
    git(
        &path,
        &["remote", "add", "origin", "git@github.com:Acme/api.git"],
    );
    let api = manager
        .register_repo(RegisterRepoRequest {
            path: path.to_str().unwrap().to_owned(),
            name: None,
        })
        .await
        .unwrap();
    // A merged pull request is in no open list: its preview names the repo as GitHub does.
    let by_name = manager.pull_request_detail("acme/api", 5).await.unwrap();
    assert_eq!(
        (
            by_name.pull_request.repo_id.as_str(),
            by_name.pull_request.number
        ),
        (api.id.as_str(), 5)
    );
    let err = manager
        .pull_request_detail("acme/web", 5)
        .await
        .unwrap_err();
    assert!(matches!(err, Error::Missing(_)), "{err:?}");
    // What is done through that name is the catalog repo's, whichever name reads it after.
    manager
        .comment("acme/api", WorkKind::PullRequest, 5, "Seen from the task")
        .await
        .unwrap();
    let by_id = manager.pull_request_detail(&api.id, 5).await.unwrap();
    assert!(
        by_id
            .comments
            .iter()
            .any(|comment| comment.body == "Seen from the task")
    );
}

#[tokio::test]
async fn without_github_a_repo_not_on_it_is_left_out_and_one_named_is_refused() {
    let dir = TempDir::new().unwrap();
    let clones = TempDir::new().unwrap();
    // Not a dry run, and `gh` does not exist; the clone has no `origin`.
    let (manager, _starts) = manager_in(&dir, false).await;
    let api = registered(&manager, clones.path(), "api").await;
    let all = manager
        .work_pull_requests(None, PullRequestStates::Open, false)
        .await
        .unwrap();
    assert!(all.items.is_empty() && all.problems.is_empty());
    let named = manager
        .work_pull_requests(Some(&api.id), PullRequestStates::Open, false)
        .await
        .unwrap_err();
    assert!(matches!(named, Error::Conflict(_)), "{named:?}");
    let unknown = manager.work_runs(Some("nope"), false).await.unwrap_err();
    assert!(matches!(unknown, Error::Missing(_)), "{unknown:?}");
}

#[tokio::test]
async fn each_action_shows_on_the_samples_and_a_merge_needs_its_confirmation() {
    use calin_proto::{MergeMethod, MergeRequest, WorkKind};
    let dir = TempDir::new().unwrap();
    let clones = TempDir::new().unwrap();
    let (manager, _starts) = manager_in(&dir, true).await;
    let api = registered(&manager, clones.path(), "api").await;
    let id = api.id.as_str();

    manager
        .comment(id, WorkKind::PullRequest, 5, "  Looks **good**  ")
        .await
        .unwrap();
    let five = manager.pull_request_detail(id, 5).await.unwrap();
    assert_eq!(five.comments.last().unwrap().body, "Looks **good**");
    for blank in ["", "   "] {
        let err = manager
            .comment(id, WorkKind::Issue, 4, blank)
            .await
            .unwrap_err();
        assert!(matches!(err, Error::Invalid(_)), "{err:?}");
    }
    let missing = manager
        .comment(id, WorkKind::Issue, 99, "x")
        .await
        .unwrap_err();
    assert!(matches!(missing, Error::Missing(_)), "{missing:?}");

    manager.request_review(id, 5, "@octocat").await.unwrap();
    let asked = manager
        .pull_request_detail(id, 5)
        .await
        .unwrap()
        .review_requests;
    assert!(asked.contains(&"octocat".to_owned()), "{asked:?}");
    let err = manager.request_review(id, 5, "--admin").await.unwrap_err();
    assert!(matches!(err, Error::Invalid(_)), "{err:?}");

    // `@copilot` is kept as it is, not read as the login `copilot`.
    manager.request_review(id, 5, " @copilot ").await.unwrap();
    let asked = manager
        .pull_request_detail(id, 5)
        .await
        .unwrap()
        .review_requests;
    assert!(asked.contains(&"@copilot".to_owned()), "{asked:?}");
    assert!(!asked.contains(&"copilot".to_owned()), "{asked:?}");
    for bad in ["@copilot x", "@copilot/", "copilot;x"] {
        let err = manager.request_review(id, 5, bad).await.unwrap_err();
        assert!(matches!(err, Error::Invalid(_)), "{bad}: {err:?}");
    }

    // A draft cannot be merged; marked ready, it can, once confirmed for its
    // head commit.
    let head = manager
        .pull_request_detail(id, 6)
        .await
        .unwrap()
        .head_sha
        .unwrap();
    let merge_at = |confirm: u32, head: Option<&str>| MergeRequest {
        method: MergeMethod::Squash,
        confirm,
        head_sha: head.map(str::to_owned),
    };
    let merge = |confirm: u32| merge_at(confirm, Some(&head));
    let draft = manager.merge(id, 6, merge(6)).await.unwrap_err();
    assert!(matches!(draft, Error::Conflict(_)), "{draft:?}");
    manager.mark_ready(id, 6).await.unwrap();
    assert!(matches!(
        manager.mark_ready(id, 6).await,
        Err(Error::Conflict(_))
    ));
    let wrong = manager.merge(id, 6, merge(5)).await.unwrap_err();
    assert!(matches!(wrong, Error::Invalid(_)), "{wrong:?}");
    // No head, or not a commit id: refused before anything is asked of GitHub.
    let upper = head.to_uppercase();
    let short = &head[..12];
    for bad in [
        None,
        Some("HEAD"),
        Some(upper.as_str()),
        Some(short),
        Some("--admin"),
    ] {
        let err = manager.merge(id, 6, merge_at(6, bad)).await.unwrap_err();
        assert!(matches!(err, Error::Invalid(_)), "{bad:?}: {err:?}");
    }
    // Another commit than the head now: the pull request moved since the dialog.
    let moved = "f".repeat(40);
    let err = manager
        .merge(id, 6, merge_at(6, Some(&moved)))
        .await
        .unwrap_err();
    assert!(matches!(err, Error::Conflict(_)), "{err:?}");
    manager.merge(id, 6, merge(6)).await.unwrap();
    let six = manager
        .pull_request_detail(id, 6)
        .await
        .unwrap()
        .pull_request;
    assert_eq!(six.state, PullRequestState::Merged);

    manager
        .set_issue_state(id, 4, IssueState::Closed)
        .await
        .unwrap();
    let closed = manager
        .work_issues(Some(id), IssueState::Closed, false, false)
        .await
        .unwrap();
    let four = closed.items.iter().find(|item| item.issue.number == 4);
    // Closed without a reason is closed as completed, as GitHub does.
    assert_eq!(
        four.map(|item| item.issue.state_reason),
        Some(Some(calin_proto::IssueStateReason::Completed))
    );

    let failed = manager.work_runs(Some(id), false).await.unwrap().items;
    let run = failed
        .iter()
        .find(|run| run.state == RunState::Failure)
        .unwrap();
    manager.rerun_failed(id, run.id).await.unwrap();
    let again = manager.work_runs(Some(id), false).await.unwrap().items;
    let rerun = again.iter().find(|one| one.id == run.id).unwrap();
    assert_eq!(rerun.state, RunState::Queued);
}

#[tokio::test]
async fn failing_ci_goes_to_a_new_session_on_the_branch_then_to_that_session() {
    use calin_proto::{PullRequestPreset, PullRequestSessionRequest};
    let dir = TempDir::new().unwrap();
    let clones = TempDir::new().unwrap();
    let (manager, _starts) = manager_in(&dir, true).await;
    let api = registered(&manager, clones.path(), "api").await;
    let id = api.id.as_str();

    let sent = manager.send_failing_ci(id, 5, None).await.unwrap();
    assert!(sent.started);
    events_until(&manager, &sent.session_id, 0, parked).await;
    let started = manager.get(&sent.session_id).await.unwrap();
    assert_eq!(
        started.repos[0].branch.as_deref(),
        Some("sample/bump-dependencies")
    );
    assert!(
        started.session.prompt.contains("ci / test"),
        "{}",
        started.session.prompt
    );
    assert!(started.session.prompt.contains("panicked"));
    assert!(started.links.iter().any(|link| link.number == 5));

    let again = manager.send_failing_ci(id, 5, None).await.unwrap();
    assert!(!again.started);
    assert_eq!(again.session_id, sent.session_id);
    let stranger = manager
        .send_failing_ci(id, 5, Some("nope".to_owned()))
        .await
        .unwrap_err();
    assert!(matches!(stranger, Error::Invalid(_)), "{stranger:?}");
    // The draft's run is still going: nothing failed yet.
    let none = manager.send_failing_ci(id, 6, None).await.unwrap_err();
    assert!(matches!(none, Error::Conflict(_)), "{none:?}");

    let review = PullRequestSessionRequest {
        preset: PullRequestPreset::Review,
        permission_mode: None,
    };
    let reviewing = manager
        .session_from_pull_request(id, 6, review.clone())
        .await
        .unwrap();
    let reviewing_id = reviewing.session.id.clone();
    events_until(&manager, &reviewing_id, 0, parked).await;
    let reviewing = manager.get(&reviewing_id).await.unwrap();
    assert_eq!(
        reviewing.repos[0].branch.as_deref(),
        Some("sample/dark-theme")
    );
    assert!(reviewing.session.title.starts_with("Review #6"));
    let merged = manager
        .session_from_pull_request(id, 7, review)
        .await
        .unwrap_err();
    assert!(matches!(merged, Error::Conflict(_)), "{merged:?}");
}

/// The mock asks before it acts in `ask` mode: a session is ready to look at
/// once it waits for that answer, or is in review.
fn parked(event: &Event) -> bool {
    is_status(SessionStatus::Waiting)(event) || is_status(SessionStatus::Review)(event)
}

#[tokio::test]
async fn what_the_watcher_reads_goes_to_the_session_that_opened_it_once() {
    let dir = TempDir::new().unwrap();
    let clones = TempDir::new().unwrap();
    let (manager, _starts) = manager_in(&dir, true).await;
    let api = registered(&manager, clones.path(), "api").await;
    let mut wanted = request("Fix it", None);
    wanted.repos = vec![attach(&api, None)];
    let id = manager.create_session(wanted).await.unwrap().session.id;
    events_until(&manager, &id, 0, is_status(SessionStatus::Review)).await;
    let head = manager.get(&id).await.unwrap().session.head_seq;
    manager.ship(&id, ShipRequest::default()).await.unwrap();
    events_until(&manager, &id, head, is_status(SessionStatus::Shipping)).await;
    // The user goes on with it: back in review, outside the shipping watch.
    let head = manager.get(&id).await.unwrap().session.head_seq;
    manager.send_message(&id, "one more thing").await.unwrap();
    events_until(&manager, &id, head, is_status(SessionStatus::Review)).await;

    let mut seen = manager
        .work_pull_requests(Some(&api.id), PullRequestStates::All, false)
        .await
        .unwrap()
        .items
        .into_iter()
        .find(|pull| pull.number == 1)
        .unwrap();
    seen.state = PullRequestState::Open;
    seen.checks = CheckState::Failing;
    let head = manager.get(&id).await.unwrap().session.head_seq;
    manager
        .observe(&api.id, std::slice::from_ref(&seen))
        .await
        .unwrap();
    let events = events_until(&manager, &id, head, |event| {
        matches!(event.body, EventBody::PullRequestUpdated { .. })
    })
    .await;
    let recorded = manager.get(&id).await.unwrap();
    assert_eq!(recorded.pull_requests[0].checks, CheckState::Failing);
    assert_eq!(
        recorded.session.pull_requests[0].state,
        PullRequestState::Open
    );
    assert_eq!(
        manager.list().await.unwrap()[0].pull_requests[0].checks,
        CheckState::Failing
    );
    // The same again changes nothing.
    let head = events.last().unwrap().seq;
    manager.observe(&api.id, &[seen]).await.unwrap();
    tokio::time::sleep(Duration::from_millis(200)).await;
    assert_eq!(manager.get(&id).await.unwrap().session.head_seq, head);
}

#[tokio::test]
async fn a_project_shows_only_once_named_and_its_items_move_and_join() {
    use calin_proto::{Settings, WorkKind, WorkRef};
    let dir = TempDir::new().unwrap();
    let clones = TempDir::new().unwrap();
    let (manager, _starts) = manager_in(&dir, true).await;
    let api = registered(&manager, clones.path(), "api").await;
    let none = manager.project_view().await.unwrap();
    assert!(!none.configured && none.board.is_none());
    assert!(matches!(
        manager.move_project_item("x", "y").await,
        Err(Error::Conflict(_))
    ));
    let bad = Settings {
        github_project: Some("not a project".to_owned()),
        ..Settings::default()
    };
    assert!(matches!(
        manager.update_settings(bad).await,
        Err(Error::Invalid(_))
    ));
    // The Work page's issues show sprint and priority only with a project; every third sample
    // issue has none.
    let issues = manager
        .work_issues(None, IssueState::Open, false, false)
        .await
        .unwrap();
    assert_eq!(issues.project_fields, None);
    assert!(issues.items.iter().all(|item| item.sprint.is_none()));
    let named = Settings {
        github_project: Some("acme/1".to_owned()),
        ..Settings::default()
    };
    manager.update_settings(named).await.unwrap();

    let issues = manager
        .work_issues(None, IssueState::Open, false, false)
        .await
        .unwrap();
    assert_eq!(issues.project_fields, Some(true));
    let sprint_of = |number: u32| {
        issues
            .items
            .iter()
            .find(|item| item.issue.number == number)
            .map(|item| item.sprint.clone())
    };
    assert_eq!(
        sprint_of(4).flatten().map(|s| s.title),
        Some("Sprint 25".to_owned())
    );
    assert_eq!(sprint_of(3), Some(None));
    // The sample statuses and priorities have colours, as GitHub's do.
    let coloured = |number: u32| {
        issues
            .items
            .iter()
            .find(|item| item.issue.number == number)
            .map(|item| {
                (
                    item.priority.as_ref().and_then(|p| p.color),
                    item.status.as_ref().and_then(|s| s.color),
                )
            })
    };
    assert_eq!(
        coloured(4),
        Some((
            Some(calin_proto::ChoiceColor::Red),
            Some(calin_proto::ChoiceColor::Yellow)
        ))
    );
    assert_eq!(coloured(3), Some((None, None)));
    // Mine alone: the sample issues assigned to the sample user.
    let mine = manager
        .work_issues(None, IssueState::Open, true, false)
        .await
        .unwrap();
    assert!(mine.items.iter().all(|item| {
        item.issue
            .assignees
            .as_ref()
            .is_some_and(|logins| logins.iter().any(|login| login == "sample-user"))
    }));
    assert!(!mine.items.is_empty() && mine.items.len() < issues.items.len());

    let view = manager.project_view().await.unwrap();
    assert_eq!(view.project.as_deref(), Some("acme/1"));
    let board = view.board.unwrap();
    assert_eq!(board.statuses.len(), 4);
    let five = board
        .items
        .iter()
        .find(|item| item.number == Some(5))
        .unwrap()
        .clone();
    assert_eq!(five.repo_id.as_deref(), Some(api.id.as_str()));
    let done = board.statuses[3].id.clone();
    manager.move_project_item(&five.id, &done).await.unwrap();
    assert!(matches!(
        manager.move_project_item(&five.id, "nope").await,
        Err(Error::Missing(_))
    ));
    let three = WorkRef {
        repo_id: api.id.clone(),
        kind: WorkKind::Issue,
        number: 3,
    };
    manager.add_to_project(three).await.unwrap();
    let board = manager.project_view().await.unwrap().board.unwrap();
    let moved = board.items.iter().find(|item| item.id == five.id).unwrap();
    assert_eq!(moved.status_id.as_deref(), Some(done.as_str()));
    assert!(board.items.iter().any(|item| item.number == Some(3)));
}

#[tokio::test]
async fn an_impact_report_is_a_read_only_session_whose_last_text_is_the_report() {
    let dir = TempDir::new().unwrap();
    let clones = TempDir::new().unwrap();
    let (manager, _starts) = manager_in(&dir, true).await;
    let api = registered(&manager, clones.path(), "api").await;
    let started = manager.start_impact_report(&api.id, 6, None).await.unwrap();
    let id = started.session.id.clone();
    assert!(started.session.title.starts_with("Impact report #6"));
    assert!(started.session.prompt.contains("gh pr diff 6"));
    events_until(&manager, &id, 0, is_status(SessionStatus::Review)).await;
    let detail = manager.get(&id).await.unwrap();
    assert_eq!(detail.repos[0].mode, RepoMode::Read);
    let report = manager.impact_report(&id).await.unwrap();
    assert_eq!(
        (report.repo_id.as_str(), report.number),
        (api.id.as_str(), 6)
    );
    assert!(report.markdown.unwrap().contains("**What to test.**"));
    // The pull request names its impact session.
    let six = manager.pull_request_detail(&api.id, 6).await.unwrap();
    assert!(
        six.pull_request
            .sessions
            .iter()
            .any(|one| one.session_id == id && one.origin == LinkOrigin::Impact)
    );
    let plain = manager.create_session(request("x", None)).await.unwrap();
    let missing = manager.impact_report(&plain.session.id).await.unwrap_err();
    assert!(matches!(missing, Error::Missing(_)), "{missing:?}");
    let unknown = manager
        .start_impact_report(&api.id, 99, None)
        .await
        .unwrap_err();
    assert!(matches!(unknown, Error::Missing(_)), "{unknown:?}");
}

#[tokio::test]
async fn a_made_up_pull_request_has_a_made_up_diff_and_an_unknown_number_has_none() {
    use calin_proto::ChangeStatus;
    let dir = TempDir::new().unwrap();
    let clones = TempDir::new().unwrap();
    let (manager, _starts) = manager_in(&dir, true).await;
    let api = registered(&manager, clones.path(), "api").await;

    let diff = manager.pull_request_diff(&api.id, 5).await.unwrap();
    let rows: Vec<_> = diff
        .files
        .iter()
        .map(|file| (file.path.as_str(), file.status, file.added, file.removed))
        .collect();
    assert_eq!(
        rows,
        [
            ("src/greeting.rs", ChangeStatus::Modified, 3, 2),
            ("docs/notes.md", ChangeStatus::Added, 3, 0),
            ("src/legacy.rs", ChangeStatus::Deleted, 0, 2),
        ]
    );
    assert!(!diff.truncated);
    for (repo, number) in [(api.id.as_str(), 99), ("nope", 5)] {
        let err = manager.pull_request_diff(repo, number).await.unwrap_err();
        assert!(
            matches!(err, Error::Missing(_)),
            "{repo} #{number}: {err:?}"
        );
    }
}

#[tokio::test]
async fn without_a_dry_run_the_diff_comes_from_gh_pr_diff_run_in_the_repo() {
    use crate::testing::write_executable;
    let bin = TempDir::new().unwrap();
    // `gh pr diff <n>` prints a patch; the arguments and the folder it ran in are logged.
    write_executable(
        &bin.path().join("gh"),
        r#"#!/bin/sh
root=$(dirname "$0")
case "$1 $2" in
"auth status") exit 0 ;;
"pr diff")
  printf '%s|%s\n' "$(basename "$PWD")" "$*" >> "$root/log"
  printf 'diff --git a/a.txt b/a.txt\n--- a/a.txt\n+++ b/a.txt\n@@ -1 +1 @@\n-x\n+y\n' ;;
*) echo "unexpected: $*" >&2; exit 2 ;;
esac
"#,
    );
    let dir = TempDir::new().unwrap();
    let clones = TempDir::new().unwrap();
    let config = ManagerConfig {
        gh_bin: bin.path().join("gh"),
        ..config()
    };
    let (manager, _starts) = manager_with(&dir, false, config).await;
    let api = registered(&manager, clones.path(), "api").await;
    git(
        Path::new(&api.path),
        &["remote", "add", "origin", "https://github.com/acme/api.git"],
    );
    let diff = manager.pull_request_diff(&api.id, 12).await.unwrap();
    assert_eq!(diff.files.len(), 1);
    assert_eq!((diff.files[0].added, diff.files[0].removed), (1, 1));
    let log = std::fs::read_to_string(bin.path().join("log")).unwrap();
    assert_eq!(log, "api|pr diff 12 --color=never\n");
}
