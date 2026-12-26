//! Pull requests and issues an agent creates with `gh` in a shell call: the
//! session is linked to them as the call completes (GitHub work spec,
//! section 1), without a listing and without asking GitHub.

use calin_agents::SubagentStart;
use calin_proto::{LinkOrigin, WorkKind, WorkLink, WorkRef};

use super::orchestration::{Tree, all_events, end_turn, tree_with_remote};
use super::*;
use crate::manager::links::SeenPullRequest;
use crate::store::LinkFilter;

const PULL: &str = "https://github.com/acme/api/pull/12";
/// What `gh pr create` prints when its output is not a terminal.
const PR_OUTPUT: &str = "\nCreating pull request for tp-fix into main in acme/api\n\n\
     https://github.com/acme/api/pull/12\n";

async fn on_github() -> Tree {
    tree_with_remote(
        PermissionMode::Autonomous,
        Some("git@github.com:acme/api.git"),
    )
    .await
}

pub(super) async fn archived_with_agent_pull() -> Tree {
    let tree = on_github().await;
    ran(&tree.root.io, "gh pr create --fill", PR_OUTPUT).await;
    end_turn(&tree.manager, &tree.root).await;
    tree.manager
        .set_archived(&tree.root.id, true)
        .await
        .unwrap();
    tree.manager.shutdown().await;
    tree.manager.store().close().await;
    tree
}

pub(super) fn shell(id: &str, command: &str, output: &str, status: ItemStatus) -> Item {
    Item {
        id: id.to_owned(),
        status,
        content: ItemContent::Tool {
            name: "Bash".to_owned(),
            tool_kind: ToolKind::Execute,
            title: command.to_owned(),
            input: serde_json::json!({ "command": command }),
            output: Some(output.to_owned()),
            locations: Vec::new(),
        },
    }
}

/// The agent runs `command`, which printed `output`.
async fn ran(io: &AgentIo, command: &str, output: &str) {
    let id = format!("call-{}", command.len());
    let started = EventBody::ItemStarted {
        item: shell(&id, command, "", ItemStatus::Running),
    };
    emit(io, RunnerOutput::Event(started)).await;
    let done = shell(&id, command, output, ItemStatus::Completed);
    emit(
        io,
        RunnerOutput::Event(EventBody::ItemCompleted { item: done }),
    )
    .await;
}

pub(super) fn is_linked(event: &Event) -> bool {
    matches!(event.body, EventBody::WorkLinked { .. })
}

pub(super) async fn links_of(manager: &SessionManager, id: &str) -> Vec<WorkLink> {
    manager.links(LinkFilter::session(id)).await.unwrap()
}

fn api_item(tree: &[calin_proto::Repo], kind: WorkKind, number: u32) -> WorkRef {
    WorkRef {
        repo_id: tree[0].id.clone(),
        kind,
        number,
    }
}

#[tokio::test]
async fn a_pull_request_the_agent_creates_is_linked_when_the_call_completes() {
    let tree = on_github().await;
    let (manager, id, io) = (&tree.manager, &tree.root.id, &tree.root.io);
    let lead = tree.root.agent.agent_id.clone();
    let after = manager.get(id).await.unwrap().session.head_seq;
    ran(
        io,
        "cd api && git push -u origin tp-fix && gh pr create --draft --title 'Fix it' --fill",
        PR_OUTPUT,
    )
    .await;
    let events = events_until(manager, id, after, is_linked).await;

    // Caused by the call that made it, by the agent that ran it.
    let linked = events.last().unwrap();
    let completed = events
        .iter()
        .find(|event| matches!(event.body, EventBody::ItemCompleted { .. }))
        .unwrap();
    assert_eq!(linked.parent_id.as_ref(), Some(&completed.id));
    assert_eq!(linked.agent_id.as_deref(), Some(lead.as_str()));

    let repos = manager.list_repos().await;
    let links = links_of(manager, id).await;
    assert_eq!(links.len(), 1);
    let link = &links[0];
    assert_eq!(link.repo_id, repos[0].id);
    assert_eq!((link.kind, link.number), (WorkKind::PullRequest, 12));
    assert_eq!(link.url, PULL);
    assert_eq!(link.title, "Fix it");
    assert_eq!(link.origin, LinkOrigin::Opened);

    // The row counts it, and the card lists it as not read yet.
    let session = manager.get(id).await.unwrap().session;
    assert_eq!(
        session.linked_pull_requests,
        [api_item(&repos, WorkKind::PullRequest, 12)]
    );
    let card = manager.session_pull_requests(id).await.unwrap();
    assert_eq!(card.len(), 1);
    assert_eq!((card[0].number, card[0].title.as_str()), (12, "Fix it"));
    assert_eq!(card[0].unread, Some(true));
    assert_eq!(card[0].sessions[0].session_id, *id);
    // The GitHub table's Task column.
    let by_item = manager.sessions_by_item(&repos[0].id).await.unwrap();
    assert_eq!(by_item[&(WorkKind::PullRequest, 12)].len(), 1);
    // The watcher now reads the repo, so that a merge is seen.
    assert!(manager.linked_repos().await.unwrap().contains(&repos[0].id));
}

#[tokio::test]
async fn without_a_title_in_the_command_the_link_is_titled_by_its_number() {
    let tree = on_github().await;
    let (manager, id) = (&tree.manager, &tree.root.id);
    let after = manager.get(id).await.unwrap().session.head_seq;
    ran(&tree.root.io, "gh pr create --fill", PR_OUTPUT).await;
    events_until(manager, id, after, is_linked).await;
    assert_eq!(links_of(manager, id).await[0].title, "#12");
}

#[tokio::test]
async fn an_issue_the_agent_creates_is_linked_and_shows_on_the_row_and_the_issues_table() {
    let tree = on_github().await;
    let (manager, id) = (&tree.manager, &tree.root.id);
    let after = manager.get(id).await.unwrap().session.head_seq;
    ran(
        &tree.root.io,
        "gh issue create --title 'Flaky test' --body 'seen twice'",
        "https://github.com/acme/api/issues/7\n",
    )
    .await;
    events_until(manager, id, after, is_linked).await;

    let repos = manager.list_repos().await;
    let links = links_of(manager, id).await;
    assert_eq!(links.len(), 1);
    assert_eq!(
        (links[0].kind, links[0].number, links[0].origin),
        (WorkKind::Issue, 7, LinkOrigin::Opened)
    );
    let session = manager.get(id).await.unwrap().session;
    assert_eq!(
        session
            .linked_issues
            .iter()
            .map(|issue| (issue.number, issue.title.as_str()))
            .collect::<Vec<_>>(),
        [(7, "Flaky test")]
    );
    let by_item = manager.sessions_by_item(&repos[0].id).await.unwrap();
    let on_issue = &by_item[&(WorkKind::Issue, 7)];
    assert_eq!(on_issue[0].session_id, *id);
    assert_eq!(on_issue[0].origin, LinkOrigin::Opened);
}

#[tokio::test]
async fn what_is_not_a_creation_of_a_repo_of_the_catalog_links_nothing() {
    let tree = on_github().await;
    let (manager, id) = (&tree.manager, &tree.root.id);
    let io = &tree.root.io;
    let after = manager.get(id).await.unwrap().session.head_seq;
    // A repo outside the catalog: a forged or a foreign address.
    ran(
        io,
        "gh pr create --fill",
        "https://github.com/evil/repo/pull/1\n",
    )
    .await;
    // Only viewed, listed or echoed, whatever the output says.
    ran(io, "gh pr view 12", "https://github.com/acme/api/pull/12\n").await;
    ran(
        io,
        "gh pr list --json url -q '.[].url'",
        "https://github.com/acme/api/pull/13\n",
    )
    .await;
    ran(
        io,
        "echo gh pr create && echo https://github.com/acme/api/pull/14",
        "gh pr create\nhttps://github.com/acme/api/pull/14\n",
    )
    .await;
    // `--web` and a failure print no address.
    ran(
        io,
        "gh pr create --web",
        "Opening github.com/acme/api/pull/new/x in your browser.\n",
    )
    .await;
    // A call that failed, even if it printed an address.
    let failed = shell(
        "failed",
        "gh pr create --fill",
        "https://github.com/acme/api/pull/15\n",
        ItemStatus::Failed,
    );
    emit(
        io,
        RunnerOutput::Event(EventBody::ItemCompleted { item: failed }),
    )
    .await;
    // Another tool than a shell.
    let mut search = shell("search", "gh pr create", PR_OUTPUT, ItemStatus::Completed);
    if let ItemContent::Tool { tool_kind, .. } = &mut search.content {
        *tool_kind = ToolKind::Fetch;
    }
    emit(
        io,
        RunnerOutput::Event(EventBody::ItemCompleted { item: search }),
    )
    .await;
    // Everything above is on record once the turn has ended.
    end_turn(manager, &tree.root).await;

    assert!(links_of(manager, id).await.is_empty());
    let events = all_events(manager, id).await;
    assert!(
        events
            .iter()
            .all(|event| !is_linked(event) || event.seq <= after)
    );
}

#[tokio::test]
async fn the_same_pull_request_seen_twice_or_found_by_its_branch_is_one_link() {
    let tree = on_github().await;
    let (manager, id) = (&tree.manager, &tree.root.id);
    let io = &tree.root.io;
    let after = manager.get(id).await.unwrap().session.head_seq;
    ran(io, "gh pr create --fill", PR_OUTPUT).await;
    ran(io, "gh pr create --fill --draft", PR_OUTPUT).await;
    end_turn(manager, &tree.root).await;
    assert_eq!(links_of(manager, id).await.len(), 1);

    // The listing that finds it by the session's branch adds nothing.
    let repos = manager.list_repos().await;
    let branch = manager.get(id).await.unwrap().repos[0]
        .branch
        .clone()
        .unwrap();
    let seen = SeenPullRequest {
        repo_id: repos[0].id.clone(),
        number: 12,
        url: PULL.to_owned(),
        title: "Fix it".to_owned(),
        branch,
    };
    assert_eq!(manager.link_by_branch(&seen).await.unwrap(), 0);
    let target = ReviewTarget::Url { url: PULL.into() };
    let existing = manager
        .agent_link_pull_request(&tree.root.agent, target)
        .await
        .unwrap();
    assert_eq!(existing.repo_id, repos[0].id);
    let links = links_of(manager, id).await;
    assert_eq!(links.len(), 1);
    assert_eq!(existing, links[0]);
    assert_eq!(links[0].origin, LinkOrigin::Opened);
    let linked = all_events(manager, id)
        .await
        .iter()
        .filter(|e| is_linked(e))
        .count();
    assert_eq!(linked, 1);
    assert!(after < manager.get(id).await.unwrap().session.head_seq);
}

#[tokio::test]
async fn a_branch_the_agent_did_not_name_as_the_session_did_is_found_only_by_the_call() {
    // The agent pushed `elsewhere`, not the session's branch: the listing's
    // branch rule finds nothing, and the call is what links it.
    let tree = on_github().await;
    let (manager, id) = (&tree.manager, &tree.root.id);
    let repos = manager.list_repos().await;
    let seen = SeenPullRequest {
        repo_id: repos[0].id.clone(),
        number: 12,
        url: PULL.to_owned(),
        title: "Fix it".to_owned(),
        branch: "elsewhere".to_owned(),
    };
    assert_eq!(manager.link_by_branch(&seen).await.unwrap(), 0);
    assert!(links_of(manager, id).await.is_empty());
    let after = manager.get(id).await.unwrap().session.head_seq;
    ran(
        &tree.root.io,
        "git push origin HEAD:elsewhere && gh pr create --head elsewhere --fill",
        PR_OUTPUT,
    )
    .await;
    events_until(manager, id, after, is_linked).await;
    assert_eq!(links_of(manager, id).await.len(), 1);
}

#[tokio::test]
async fn a_subagent_of_the_process_links_to_the_session_as_itself() {
    let tree = on_github().await;
    let (manager, id, io) = (&tree.manager, &tree.root.id, &tree.root.io);
    let lead = tree.root.agent.agent_id.clone();
    let task = shell("task-1", "explore", "", ItemStatus::Running);
    emit(
        io,
        RunnerOutput::Event(EventBody::ItemStarted { item: task }),
    )
    .await;
    emit(
        io,
        RunnerOutput::SubagentStarted(SubagentStart {
            key: "k1".to_owned(),
            parent: None,
            role: "coder".to_owned(),
            description: "opens the pull request".to_owned(),
            item_id: Some("task-1".to_owned()),
        }),
    )
    .await;
    let after = manager.get(id).await.unwrap().session.head_seq;
    let done = shell(
        "sub-1",
        "gh pr create --fill",
        PR_OUTPUT,
        ItemStatus::Completed,
    );
    emit(
        io,
        RunnerOutput::SubagentEvent {
            key: "k1".to_owned(),
            body: EventBody::ItemCompleted { item: done },
        },
    )
    .await;
    let events = events_until(manager, id, after, is_linked).await;
    let linked = events.last().unwrap();
    assert!(linked.agent_id.is_some());
    assert_ne!(linked.agent_id.as_deref(), Some(lead.as_str()));
    assert_eq!(links_of(manager, id).await.len(), 1);
}

#[tokio::test]
async fn a_child_session_links_to_itself_and_the_root_card_lists_it() {
    let mut tree = on_github().await;
    let (_, child) = tree.dispatch_with("Write the docs", "Do it.", None).await;
    let manager = tree.manager.clone();
    let after = manager.get(&child.id).await.unwrap().session.head_seq;
    ran(&child.io, "gh pr create --title 'Docs' --fill", PR_OUTPUT).await;
    events_until(&manager, &child.id, after, is_linked).await;

    assert_eq!(links_of(&manager, &child.id).await.len(), 1);
    assert!(links_of(&manager, &tree.root.id).await.is_empty());
    let card = manager.session_pull_requests(&tree.root.id).await.unwrap();
    assert_eq!(card.len(), 1);
    assert_eq!(card[0].title, "Docs");
    assert_eq!(card[0].sessions[0].session_id, child.id);
}

#[tokio::test]
async fn the_links_survive_a_rebuild_of_the_index() {
    let tree = on_github().await;
    let (manager, id) = (&tree.manager, &tree.root.id);
    let after = manager.get(id).await.unwrap().session.head_seq;
    ran(
        &tree.root.io,
        "gh pr create --title 'Fix it' --fill",
        PR_OUTPUT,
    )
    .await;
    ran(
        &tree.root.io,
        "gh issue create --title 'Flaky'",
        "https://github.com/acme/api/issues/7\n",
    )
    .await;
    events_until(manager, id, after, |event| {
        matches!(&event.body, EventBody::WorkLinked { link } if link.kind == WorkKind::Issue)
    })
    .await;
    let before = manager.get(id).await.unwrap();
    assert_eq!(before.links.len(), 2);

    manager.shutdown().await;
    manager.store().close().await;
    std::fs::remove_file(Home::new(tree._dir.path()).db_path()).unwrap();
    let (reopened, _starts) = manager_in(&tree._dir, false).await;
    let again = reopened.get(id).await.unwrap();
    assert_eq!(again.links, before.links);
    assert_eq!(
        again.session.linked_pull_requests,
        before.session.linked_pull_requests
    );
    assert_eq!(again.session.linked_issues, before.session.linked_issues);
}
