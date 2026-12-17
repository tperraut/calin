//! Links between sessions and issues and pull requests (GitHub work spec,
//! section 1), in dry run: the items are the made-up samples.

use calin_proto::{FromIssue, LinkOrigin, ShipRequest, WorkKind, WorkLink, WorkRef};

use super::*;
use crate::manager::links::SeenPullRequest;
use crate::store::LinkFilter;

fn item(repo: &Repo, kind: WorkKind, number: u32) -> WorkRef {
    WorkRef {
        repo_id: repo.id.clone(),
        kind,
        number,
    }
}

fn origins(links: &[WorkLink]) -> Vec<(WorkKind, u32, LinkOrigin)> {
    links
        .iter()
        .map(|link| (link.kind, link.number, link.origin))
        .collect()
}

#[tokio::test]
async fn a_session_links_its_issue_what_it_opened_and_what_the_user_linked_and_a_reindex_keeps_them()
 {
    let dir = TempDir::new().unwrap();
    let clones = TempDir::new().unwrap();
    let (manager, _starts) = manager_in(&dir, true).await;
    let api = registered(&manager, clones.path(), "api").await;
    let web = registered(&manager, clones.path(), "web").await;
    let mut wanted = request("Fix it", None);
    wanted.repos = vec![attach(&api, None)];
    wanted.issue = Some(FromIssue {
        repo_id: api.id.clone(),
        number: 4,
    });
    let id = manager.create_session(wanted).await.unwrap().session.id;
    events_until(&manager, &id, 0, is_status(SessionStatus::Review)).await;

    // Another repo's issue and a pull request nobody opened from Calin.
    let linked = manager
        .link(&id, item(&web, WorkKind::Issue, 3))
        .await
        .unwrap();
    assert_eq!(linked.origin, LinkOrigin::User);
    assert_eq!(linked.url, "https://example.invalid/web/issues/3");
    manager
        .link(&id, item(&api, WorkKind::PullRequest, 5))
        .await
        .unwrap();
    // The mock left a note in the repo: shipping opens a made-up pull request.
    let head = manager.get(&id).await.unwrap().session.head_seq;
    manager.ship(&id, ShipRequest::default()).await.unwrap();
    events_until(&manager, &id, head, is_status(SessionStatus::Shipping)).await;

    let links = manager.get(&id).await.unwrap().links;
    assert_eq!(
        origins(&links),
        [
            (WorkKind::Issue, 4, LinkOrigin::StartedFrom),
            (WorkKind::Issue, 3, LinkOrigin::User),
            (WorkKind::PullRequest, 5, LinkOrigin::User),
            (WorkKind::PullRequest, 1, LinkOrigin::Opened),
        ]
    );
    let opened = &links[3];
    assert_eq!(opened.repo_id, api.id);
    // What the watcher compares GitHub's answer with: the session and its pull request.
    let recorded = manager
        .store()
        .recorded_pull_requests(&api.id)
        .await
        .unwrap();
    assert_eq!(recorded.len(), 1);
    assert_eq!(recorded[0].session_id, id);
    assert_eq!(recorded[0].pull_request.number, 1);
    assert_eq!(recorded[0].branch, opened.branch);
    assert!(
        opened
            .branch
            .as_deref()
            .is_some_and(|b| b.starts_with("calin/"))
    );

    // The one query, by item and by repo.
    let by_item = manager
        .links(LinkFilter::item(&item(&web, WorkKind::Issue, 3)))
        .await
        .unwrap();
    assert_eq!(by_item.len(), 1);
    let on_web = LinkFilter {
        repo_id: Some(web.id.clone()),
        ..LinkFilter::default()
    };
    assert_eq!(manager.links(on_web.clone()).await.unwrap().len(), 1);

    // The index is a projection: rebuilt, it says the same.
    manager.shutdown().await;
    manager.store().close().await;
    std::fs::remove_file(Home::new(dir.path()).db_path()).unwrap();
    let (again, _starts) = manager_in(&dir, true).await;
    assert_eq!(again.get(&id).await.unwrap().links, links);
}

#[tokio::test]
async fn only_what_was_linked_by_hand_or_by_branch_can_be_unlinked() {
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

    let two = item(&api, WorkKind::Issue, 2);
    let (_, mut upserts) = manager.store().subscribe_sessions().await.unwrap();
    manager.link(&id, two.clone()).await.unwrap();
    // The session is announced at once, with the issue in short, in the
    // list and alone; the issue it started from is not one of them.
    let announced = loop {
        let next = tokio::time::timeout(Duration::from_secs(5), upserts.recv_session())
            .await
            .unwrap()
            .unwrap();
        if next.id == id {
            break next;
        }
    };
    let numbers = |session: &calin_proto::Session| -> Vec<u32> {
        session
            .linked_issues
            .iter()
            .map(|issue| issue.number)
            .collect()
    };
    assert_eq!(numbers(&announced), [2]);
    assert_eq!(announced.linked_issues[0].repo_id, api.id);
    assert!(!announced.linked_issues[0].title.is_empty());
    let listed = manager.list().await.unwrap();
    assert_eq!(numbers(&listed[0]), [2]);
    assert_eq!(numbers(&manager.get(&id).await.unwrap().session), [2]);
    let again = manager.link(&id, two.clone()).await.unwrap_err();
    assert!(matches!(again, Error::Conflict(_)), "{again:?}");
    // The issue it started from is linked already, and stays.
    let own = item(&api, WorkKind::Issue, 4);
    assert!(matches!(
        manager.link(&id, own.clone()).await,
        Err(Error::Conflict(_))
    ));
    assert!(matches!(
        manager.unlink(&id, own).await,
        Err(Error::Conflict(_))
    ));

    manager.unlink(&id, two.clone()).await.unwrap();
    assert!(numbers(&manager.list().await.unwrap()[0]).is_empty());
    assert!(matches!(
        manager.unlink(&id, two.clone()).await,
        Err(Error::Missing(_))
    ));
    // Linked again after it was removed.
    manager.link(&id, two).await.unwrap();
    let links = manager.get(&id).await.unwrap().links;
    assert_eq!(
        origins(&links),
        [
            (WorkKind::Issue, 4, LinkOrigin::StartedFrom),
            (WorkKind::Issue, 2, LinkOrigin::User),
        ]
    );
}

#[tokio::test]
async fn a_pull_request_linked_by_hand_is_on_the_row_and_its_card_until_it_is_unlinked() {
    let dir = TempDir::new().unwrap();
    let clones = TempDir::new().unwrap();
    let (manager, _starts) = manager_in(&dir, true).await;
    let api = registered(&manager, clones.path(), "api").await;
    let mut wanted = request("Fix it", None);
    wanted.repos = vec![attach(&api, None)];
    let id = manager.create_session(wanted).await.unwrap().session.id;
    events_until(&manager, &id, 0, is_status(SessionStatus::Review)).await;
    // The mock left a note in the repo: shipping opens a made-up pull request, #1.
    let head = manager.get(&id).await.unwrap().session.head_seq;
    manager.ship(&id, ShipRequest::default()).await.unwrap();
    events_until(&manager, &id, head, is_status(SessionStatus::Shipping)).await;

    let five = item(&api, WorkKind::PullRequest, 5);
    let (_, mut upserts) = manager.store().subscribe_sessions().await.unwrap();
    manager.link(&id, five.clone()).await.unwrap();
    // Announced at once with the pull request in short, beside the one it opened.
    let announced = loop {
        let next = tokio::time::timeout(Duration::from_secs(5), upserts.recv_session())
            .await
            .unwrap()
            .unwrap();
        if next.id == id && !next.linked_pull_requests.is_empty() {
            break next;
        }
    };
    assert_eq!(announced.linked_pull_requests, std::slice::from_ref(&five));
    assert_eq!(announced.pull_requests.len(), 1);
    assert!(announced.linked_issues.is_empty());
    let listed = manager.list().await.unwrap();
    assert_eq!(listed[0].linked_pull_requests, std::slice::from_ref(&five));

    // The card: what it opened and what it is linked to, each once, the
    // linked one as the samples say (dry run's list), named as linked by hand.
    let card = manager.session_pull_requests(&id).await.unwrap();
    let summary: Vec<_> = card
        .iter()
        .map(|one| (one.number, one.sessions[0].origin, one.unread))
        .collect();
    assert_eq!(
        summary,
        [(1, LinkOrigin::Opened, None), (5, LinkOrigin::User, None)]
    );
    assert!(!card[1].title.is_empty());

    manager.unlink(&id, five).await.unwrap();
    let after = manager.get(&id).await.unwrap().session;
    assert!(after.linked_pull_requests.is_empty());
    let card = manager.session_pull_requests(&id).await.unwrap();
    assert_eq!(card.iter().map(|one| one.number).collect::<Vec<_>>(), [1]);
}

#[tokio::test]
async fn review_links_show_once_on_the_calling_session_and_can_be_removed() {
    let dir = TempDir::new().unwrap();
    let clones = TempDir::new().unwrap();
    let (manager, _starts) = manager_in(&dir, true).await;
    manager.set_tool_endpoint("http://127.0.0.1:4680/api/v1/mcp");
    let web = registered(&manager, clones.path(), "web").await;
    let session = manager
        .create_session(request("Review", None))
        .await
        .unwrap();
    let id = session.session.id;
    let events = events_until(&manager, &id, 0, is_status(SessionStatus::Review)).await;
    let agent = AgentRef {
        session_id: id.clone(),
        agent_id: lead_id(&events),
    };
    let url = ReviewTarget::Url {
        url: "https://github.com/Sample-Org/web/pull/5".into(),
    };
    let numbered = |repo: &str| ReviewTarget::Number {
        repo: repo.into(),
        number: 5u32.try_into().unwrap(),
    };
    let unknown = AgentRef {
        session_id: id.clone(),
        agent_id: "not-the-lead".into(),
    };
    assert!(matches!(
        manager
            .agent_link_pull_request(&unknown, numbered("web"))
            .await,
        Err(Error::Conflict(_))
    ));
    let (link, concurrent) = tokio::join!(
        manager.agent_link_pull_request(&agent, url),
        manager.agent_link_pull_request(&agent, numbered("web")),
    );
    let link = link.unwrap();
    assert_eq!(concurrent.unwrap(), link);
    let added = manager
        .store()
        .subscribe(&id, events.last().unwrap().seq)
        .await
        .unwrap()
        .backlog;
    let linked: Vec<_> = added
        .iter()
        .filter(|event| matches!(event.body, EventBody::WorkLinked { .. }))
        .collect();
    assert_eq!(linked.len(), 1);
    assert_eq!(linked[0].agent_id.as_ref(), Some(&agent.agent_id));
    assert_eq!(link.origin, LinkOrigin::User);
    assert_eq!(link.url, "https://example.invalid/web/pull/5");
    assert_eq!(link.title, "Sample pull request: bump the dependencies");
    let detail = manager.get(&id).await.unwrap();
    let five = item(&web, WorkKind::PullRequest, 5);
    assert_eq!(
        detail.session.linked_pull_requests,
        std::slice::from_ref(&five)
    );
    assert!(detail.session.pull_requests.is_empty());
    assert!(detail.repos.is_empty());
    assert_eq!(detail.links, std::slice::from_ref(&link));
    let again = manager
        .agent_link_pull_request(&agent, numbered("sample-org/web"))
        .await
        .unwrap();
    assert_eq!(again, link);
    assert_eq!(
        manager.get(&id).await.unwrap().session.head_seq,
        detail.session.head_seq
    );
    assert!(matches!(
        manager.link(&id, five.clone()).await,
        Err(Error::Conflict(_))
    ));
    manager.unlink(&id, five).await.unwrap();
    let after = manager.get(&id).await.unwrap();
    assert!(after.session.linked_pull_requests.is_empty());
    assert!(after.links.is_empty());
}

#[tokio::test]
async fn an_unknown_session_repo_or_item_is_refused() {
    let dir = TempDir::new().unwrap();
    let clones = TempDir::new().unwrap();
    let (manager, _starts) = manager_in(&dir, true).await;
    let api = registered(&manager, clones.path(), "api").await;
    let id = manager
        .create_session(request("x", None))
        .await
        .unwrap()
        .session
        .id;
    let missing = manager
        .link("nope", item(&api, WorkKind::Issue, 4))
        .await
        .unwrap_err();
    assert!(matches!(missing, Error::NotFound(_)), "{missing:?}");
    for wrong in [
        item(&api, WorkKind::Issue, 99),
        item(&api, WorkKind::PullRequest, 99),
        WorkRef {
            repo_id: "nope".to_owned(),
            kind: WorkKind::Issue,
            number: 1,
        },
    ] {
        let err = manager.link(&id, wrong.clone()).await.unwrap_err();
        assert!(matches!(err, Error::Invalid(_)), "{wrong:?}: {err:?}");
    }
}

#[tokio::test]
async fn a_pull_request_on_a_sessions_branch_is_linked_once() {
    let dir = TempDir::new().unwrap();
    let clones = TempDir::new().unwrap();
    let (manager, _starts) = manager_in(&dir, true).await;
    let api = registered(&manager, clones.path(), "api").await;
    let mut wanted = request("Fix it", None);
    wanted.repos = vec![attach(&api, None)];
    let detail = manager.create_session(wanted).await.unwrap();
    let id = detail.session.id;
    events_until(&manager, &id, 0, is_status(SessionStatus::Review)).await;
    let branch = manager.get(&id).await.unwrap().repos[0]
        .branch
        .clone()
        .unwrap();

    let seen = SeenPullRequest {
        repo_id: api.id.clone(),
        number: 42,
        url: "https://example.invalid/api/pull/42".to_owned(),
        title: "Opened on GitHub".to_owned(),
        branch: branch.clone(),
    };
    assert_eq!(manager.link_by_branch(&seen).await.unwrap(), 1);
    assert_eq!(manager.link_by_branch(&seen).await.unwrap(), 0);
    let elsewhere = SeenPullRequest {
        branch: "someone/else".to_owned(),
        number: 43,
        ..seen.clone()
    };
    assert_eq!(manager.link_by_branch(&elsewhere).await.unwrap(), 0);

    let on_branch = LinkFilter {
        branch: Some(branch.clone()),
        ..LinkFilter::default()
    };
    let links = manager.links(on_branch).await.unwrap();
    assert_eq!(
        origins(&links),
        [(WorkKind::PullRequest, 42, LinkOrigin::Branch)]
    );
    assert_eq!(links[0].session_id, id);
    assert_eq!(links[0].branch.as_deref(), Some(branch.as_str()));
    // A branch link can be removed like a link by hand.
    manager
        .unlink(&id, item(&api, WorkKind::PullRequest, 42))
        .await
        .unwrap();
    assert_eq!(manager.get(&id).await.unwrap().links, []);
}
