//! The Work page's lists in dry run (GitHub work spec, section 2): the
//! samples and what the dry run's own ships recorded, each with its sessions.

use calin_proto::{
    CheckState, FromIssue, IssueState, LinkOrigin, PullRequestState, RunState, ShipRequest,
};

use super::*;
use crate::PullRequestStates;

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
        .work_pull_requests(None, PullRequestStates::All)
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
        .work_pull_requests(Some(&api.id), PullRequestStates::Open)
        .await
        .unwrap();
    let numbers: Vec<u32> = open.items.iter().map(|pull| pull.number).collect();
    assert_eq!(numbers, [1, 6, 5], "the merged one is left out");

    let issues = manager.work_issues(None, IssueState::Open).await.unwrap();
    let four = issues
        .items
        .iter()
        .find(|item| item.issue.number == 4)
        .unwrap();
    assert_eq!(four.sessions[0].origin, LinkOrigin::StartedFrom);
    assert_eq!(four.sessions[0].title, "Fix it");

    let runs = manager.work_runs(None).await.unwrap();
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
async fn without_github_a_repo_not_on_it_is_left_out_and_one_named_is_refused() {
    let dir = TempDir::new().unwrap();
    let clones = TempDir::new().unwrap();
    // Not a dry run, and `gh` does not exist; the clone has no `origin`.
    let (manager, _starts) = manager_in(&dir, false).await;
    let api = registered(&manager, clones.path(), "api").await;
    let all = manager
        .work_pull_requests(None, PullRequestStates::Open)
        .await
        .unwrap();
    assert!(all.items.is_empty() && all.problems.is_empty());
    let named = manager
        .work_pull_requests(Some(&api.id), PullRequestStates::Open)
        .await
        .unwrap_err();
    assert!(matches!(named, Error::Conflict(_)), "{named:?}");
    let unknown = manager.work_runs(Some("nope")).await.unwrap_err();
    assert!(matches!(unknown, Error::Missing(_)), "{unknown:?}");
}
