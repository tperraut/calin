//! Pull requests an agent opened without `gh pr create` in its command, or whose address its
//! output lost: GitHub says who created them and when, and the calls that ran then say which
//! session did (GitHub work spec, section 1).

use calin_agents::SubagentStart;
use calin_proto::{LinkOrigin, WorkKind};
use serde_json::{Value, json};

use super::created::{is_linked, links_of, shell};
use super::orchestration::{Played, Tree, all_events, end_turn, tree_of};
use super::work_budget::Gh;
use super::*;
use crate::manager::opened::is_call;

const HOME: &str = "git@github.com:tperraut/pony-home.git";
const TOOLSMITH: &str = "/Users/me/home/tools/toolsmith-repo install media-fetch \
     -m \"feat(tools): add media-fetch\" --why \"shrink large media\"";
const TOOLSMITH_OUTPUT: &str = "installed media-fetch\nbranch=tp-tool-media-fetch\n\
     commit=4f0c2d1\npr=https://github.com/tperraut/pony-home/pull/35\n";
/// What `gh pr create … 2>&1 | tail -1` leaves (issue #74).
const HINT: &str =
    "  - Event subscriptions are in preview and may not be enabled for your account.\n";
const BY_NUMBER: &str = "api graphql -f query=query MissingPulls";
const MINE: &str = "api graphql -f query=query MyPulls";
const MINUTE: i64 = 60_000;

/// A pull request as GitHub describes it: `(number, head branch, author, created at)`.
type Pull<'a> = (u32, &'a str, &'a str, i64);

fn node((number, branch, author, created_at): Pull) -> Value {
    let created_at = jiff::Timestamp::from_second(created_at / 1000)
        .unwrap()
        .to_string();
    json!({
        "number": number,
        "title": format!("Pull request {number}"),
        "state": "OPEN",
        "isDraft": true,
        "author": {"login": author},
        "createdAt": created_at,
        "updatedAt": created_at,
        "url": format!("https://github.com/tperraut/pony-home/pull/{number}"),
        "headRefName": branch,
        "isCrossRepository": false,
    })
}

/// GitHub holds `pulls`; the signed-in user is `octocat`, whose list has none of the future.
fn on_github(gh: &Gh, pulls: &[Pull]) {
    let by_number: serde_json::Map<String, Value> = pulls
        .iter()
        .map(|pull| (format!("p{}", pull.0), node(*pull)))
        .collect();
    let answer = json!({"data": {"repository": by_number}});
    gh.set("missing.json", &answer.to_string());
    let mine: Vec<Value> = pulls
        .iter()
        .filter(|pull| pull.2 == "octocat" && pull.3 <= now_ms())
        .map(|pull| node(*pull))
        .collect();
    let answer = json!({"data": {"viewer": {"pullRequests": {"nodes": mine}}}});
    gh.set("my-pulls.json", &answer.to_string());
}

async fn tree_on(gh: &Gh, poll: Duration) -> Tree {
    on_github(gh, &[]);
    let dir = TempDir::new().unwrap();
    let config = ManagerConfig {
        pull_request_poll: poll,
        ..gh.config()
    };
    let (manager, starts) = manager_with(&dir, false, config).await;
    let fixture = Fixture {
        dir,
        manager,
        starts,
    };
    tree_of(PermissionMode::Autonomous, Some(HOME), fixture).await
}

async fn tree(gh: &Gh) -> Tree {
    tree_on(gh, Duration::from_secs(600)).await
}

async fn starts(io: &AgentIo, id: &str, command: &str) {
    let item = shell(id, command, "", ItemStatus::Running);
    emit(io, RunnerOutput::Event(EventBody::ItemStarted { item })).await;
}

async fn ends(io: &AgentIo, id: &str, command: &str, output: &str) {
    let item = shell(id, command, output, ItemStatus::Completed);
    emit(io, RunnerOutput::Event(EventBody::ItemCompleted { item })).await;
}

/// Waits until `gh` was asked `what` `times` times and what followed from it is on record.
async fn asked(manager: &SessionManager, gh: &Gh, what: &str, times: usize) {
    within(async {
        while gh.calls(what).len() < times {
            tokio::time::sleep(Duration::from_millis(5)).await;
        }
    })
    .await;
    manager.check_opened().await;
    assert_eq!(gh.calls(what).len(), times, "{what}");
}

async fn linked(manager: &SessionManager, id: &str) -> Vec<(u32, LinkOrigin)> {
    let links = links_of(manager, id).await;
    links.iter().map(|one| (one.number, one.origin)).collect()
}

#[tokio::test]
async fn a_script_that_opens_a_pull_request_links_it_as_the_subagent_that_ran_it() {
    let gh = Gh::new();
    let tree = tree(&gh).await;
    let (manager, id, io) = (&tree.manager, &tree.root.id, &tree.root.io);
    let start = SubagentStart {
        key: "k1".to_owned(),
        parent: None,
        role: "toolsmith".to_owned(),
        description: "adds the tool".to_owned(),
        item_id: None,
    };
    emit(io, RunnerOutput::SubagentStarted(start)).await;
    let by_subagent = |body| RunnerOutput::SubagentEvent {
        key: "k1".to_owned(),
        body,
    };
    let item = shell("call", TOOLSMITH, "", ItemStatus::Running);
    emit(io, by_subagent(EventBody::ItemStarted { item })).await;
    on_github(&gh, &[(35, "tp-tool-media-fetch", "octocat", now_ms())]);
    let item = shell("call", TOOLSMITH, TOOLSMITH_OUTPUT, ItemStatus::Completed);
    emit(io, by_subagent(EventBody::ItemCompleted { item })).await;

    let events = events_until(manager, id, 0, is_linked).await;
    let completed = events
        .iter()
        .find(|event| matches!(event.body, EventBody::ItemCompleted { .. }))
        .unwrap();
    let event = events.last().unwrap();
    assert_eq!(event.parent_id.as_ref(), Some(&completed.id));
    assert!(event.agent_id.is_some());
    assert_eq!(event.agent_id, completed.agent_id);
    assert_ne!(event.agent_id.as_ref(), Some(&tree.root.agent.agent_id));

    let links = links_of(manager, id).await;
    assert_eq!(links.len(), 1);
    assert_eq!(links[0].kind, WorkKind::PullRequest);
    assert_eq!((links[0].number, links[0].origin), (35, LinkOrigin::Opened));
    assert_eq!(links[0].title, "Pull request 35");
    assert_eq!(links[0].branch.as_deref(), Some("tp-tool-media-fetch"));

    // The turn's own check finds it linked: one request each, one link.
    end_turn(manager, &tree.root).await;
    asked(manager, &gh, MINE, 1).await;
    asked(manager, &gh, BY_NUMBER, 1).await;
    let events = all_events(manager, id).await;
    assert_eq!(events.iter().filter(|event| is_linked(event)).count(), 1);
}

#[tokio::test]
async fn a_pull_request_whose_address_the_output_lost_is_linked_as_the_turn_ends() {
    let gh = Gh::new();
    let tree = tree(&gh).await;
    let (manager, id, io) = (&tree.manager, &tree.root.id, &tree.root.io);
    let command = "gh pr create --head feature-x --fill 2>&1 | tail -1";
    starts(io, "call", command).await;
    on_github(&gh, &[(74, "feature-x", "octocat", now_ms())]);
    ends(io, "call", command, HINT).await;
    end_turn(manager, &tree.root).await;
    events_until(manager, id, 0, is_linked).await;
    assert_eq!(linked(manager, id).await, [(74, LinkOrigin::Opened)]);
    assert!(
        gh.calls(BY_NUMBER).is_empty(),
        "there was no address to ask about"
    );
    assert_eq!(gh.calls(MINE).len(), 1);
}

#[tokio::test]
async fn any_tool_can_print_the_address_even_one_that_failed_after_it() {
    let gh = Gh::new();
    let tree = tree(&gh).await;
    let (manager, id, io) = (&tree.manager, &tree.root.id, &tree.root.io);
    let item = |status, output: Option<&str>| Item {
        id: "call".to_owned(),
        status,
        content: ItemContent::Tool {
            name: "mcp__github__create_pull_request".to_owned(),
            tool_kind: ToolKind::Other,
            title: "create_pull_request".to_owned(),
            input: json!({"head": "feature-x"}),
            output: output.map(str::to_owned),
            locations: Vec::new(),
        },
    };
    let started = item(ItemStatus::Running, None);
    emit(
        io,
        RunnerOutput::Event(EventBody::ItemStarted { item: started }),
    )
    .await;
    on_github(&gh, &[(8, "feature-x", "octocat", now_ms())]);
    let output = "{\"html_url\":\"https://github.com/tperraut/pony-home/pull/8\",\"id\":1}";
    let done = item(ItemStatus::Failed, Some(output));
    emit(
        io,
        RunnerOutput::Event(EventBody::ItemCompleted { item: done }),
    )
    .await;
    events_until(manager, id, 0, is_linked).await;
    assert_eq!(linked(manager, id).await, [(8, LinkOrigin::Opened)]);
}

#[tokio::test]
async fn what_someone_else_opened_or_was_opened_at_another_time_is_not_linked() {
    let gh = Gh::new();
    let tree = tree(&gh).await;
    let (manager, id, io) = (&tree.manager, &tree.root.id, &tree.root.io);
    starts(io, "call", "./status.sh").await;
    on_github(
        &gh,
        &[
            (1, "theirs", "hubot", now_ms()),
            (2, "earlier", "octocat", now_ms() - MINUTE),
            (3, "later", "octocat", now_ms() + MINUTE),
        ],
    );
    let output = "https://github.com/tperraut/pony-home/pull/1 \
         https://github.com/tperraut/pony-home/pull/2 \
         https://github.com/tperraut/pony-home/pull/3 \
         https://github.com/elsewhere/repo/pull/4";
    ends(io, "call", "./status.sh", output).await;
    end_turn(manager, &tree.root).await;
    asked(manager, &gh, MINE, 1).await;
    asked(manager, &gh, BY_NUMBER, 1).await;
    assert!(linked(manager, id).await.is_empty());
}

#[tokio::test]
async fn a_listing_of_older_pull_requests_links_none_and_asks_about_the_newest_few_once() {
    let gh = Gh::new();
    let tree = tree(&gh).await;
    let (manager, id, io) = (&tree.manager, &tree.root.id, &tree.root.io);
    let old = now_ms() - 10 * MINUTE;
    let pulls: Vec<Pull> = (1..=40).map(|n| (n, "old", "octocat", old)).collect();
    on_github(&gh, &pulls);
    let command = "gh pr list --json url -q '.[].url'";
    let output: String = (1..=40)
        .map(|n| format!("https://github.com/tperraut/pony-home/pull/{n}\n"))
        .collect();
    for call in ["one", "two"] {
        starts(io, call, command).await;
        ends(io, call, command, &output).await;
    }
    end_turn(manager, &tree.root).await;
    asked(manager, &gh, MINE, 1).await;
    asked(manager, &gh, BY_NUMBER, 1).await;
    let query = gh.calls(BY_NUMBER).remove(0);
    assert_eq!(query.matches("pullRequest(number:").count(), 5);
    assert!(query.contains("number:40") && !query.contains("number:35)"));
    assert!(linked(manager, id).await.is_empty());
}

/// The lead and a child of it, each with a call running.
async fn two_at_work(tree: &mut Tree, lead: &str, child: &str) -> Played {
    let (_, played) = tree.dispatch_with("Write the docs", "Do it.", None).await;
    starts(&tree.root.io, "lead", lead).await;
    starts(&played.io, "child", child).await;
    played
}

#[tokio::test]
async fn of_two_sessions_at_work_the_one_that_names_the_branch_opened_it() {
    let gh = Gh::new();
    let mut tree = tree(&gh).await;
    let command = "gh pr create --head feature-x --fill | tail -1";
    let child = two_at_work(&mut tree, "make check", command).await;
    let manager = tree.manager.clone();
    on_github(&gh, &[(9, "feature-x", "octocat", now_ms())]);
    ends(&child.io, "child", command, HINT).await;
    ends(&tree.root.io, "lead", "make check", "on feature-x-2: ok").await;
    end_turn(&manager, &tree.root).await;
    events_until(&manager, &child.id, 0, is_linked).await;
    assert_eq!(linked(&manager, &child.id).await, [(9, LinkOrigin::Opened)]);
    assert!(linked(&manager, &tree.root.id).await.is_empty());
}

#[tokio::test]
async fn two_sessions_that_may_both_have_opened_it_are_not_linked() {
    let gh = Gh::new();
    let mut tree = tree(&gh).await;
    let (lead, publish) = ("git log feature-x", "./publish.sh feature-x");
    let child = two_at_work(&mut tree, lead, publish).await;
    let manager = tree.manager.clone();
    on_github(&gh, &[(9, "feature-x", "octocat", now_ms())]);
    ends(&child.io, "child", publish, "done").await;
    ends(&tree.root.io, "lead", lead, "ok").await;
    end_turn(&manager, &tree.root).await;
    asked(&manager, &gh, MINE, 1).await;
    assert!(linked(&manager, &child.id).await.is_empty());
    assert!(linked(&manager, &tree.root.id).await.is_empty());
}

#[tokio::test]
async fn a_pull_request_opened_by_hand_while_one_session_has_a_call_running_is_not_linked() {
    let gh = Gh::new();
    let tree = tree(&gh).await;
    let (manager, id, io) = (&tree.manager, &tree.root.id, &tree.root.io);
    starts(io, "call", "make check").await;
    on_github(&gh, &[(9, "by-hand", "octocat", now_ms())]);
    ends(io, "call", "make check", "ok").await;
    end_turn(manager, &tree.root).await;
    asked(manager, &gh, MINE, 1).await;
    assert!(linked(manager, id).await.is_empty());
}

#[tokio::test]
async fn a_script_that_says_nothing_opened_the_one_on_its_sessions_branch() {
    let gh = Gh::new();
    let tree = tree(&gh).await;
    let (manager, id, io) = (&tree.manager, &tree.root.id, &tree.root.io);
    let session = manager.get(id).await.unwrap();
    let branch = session.repos[0].branch.clone().unwrap();
    starts(io, "call", "./publish.sh").await;
    on_github(&gh, &[(9, &branch, "octocat", now_ms())]);
    ends(io, "call", "./publish.sh", "done").await;
    end_turn(manager, &tree.root).await;
    events_until(manager, id, 0, is_linked).await;
    assert_eq!(linked(manager, id).await, [(9, LinkOrigin::Opened)]);
}

#[tokio::test]
async fn another_sessions_branch_is_not_credited_to_whoever_was_running() {
    let gh = Gh::new();
    let mut tree = tree(&gh).await;
    let (_, child) = tree.dispatch_with("Write the docs", "Do it.", None).await;
    let manager = tree.manager.clone();
    let branch = manager.get(&child.id).await.unwrap().repos[0]
        .branch
        .clone()
        .unwrap();
    starts(&tree.root.io, "lead", "make check").await;
    on_github(&gh, &[(9, &branch, "octocat", now_ms())]);
    ends(&tree.root.io, "lead", "make check", "ok").await;
    end_turn(&manager, &tree.root).await;
    asked(&manager, &gh, MINE, 1).await;
    assert!(linked(&manager, &tree.root.id).await.is_empty());
}

#[tokio::test]
async fn a_call_left_in_the_background_opened_what_it_names() {
    let gh = Gh::new();
    let tree = tree(&gh).await;
    let (manager, id, io) = (&tree.manager, &tree.root.id, &tree.root.io);
    let command = "make check && gh pr create --head feature-x --fill";
    starts(io, "call", command).await;
    ends(io, "call", command, "Command running in background").await;
    tokio::time::sleep(Duration::from_millis(3_100)).await;
    on_github(&gh, &[(9, "feature-x", "octocat", now_ms())]);
    end_turn(manager, &tree.root).await;
    events_until(manager, id, 0, is_linked).await;
    assert_eq!(linked(manager, id).await, [(9, LinkOrigin::Opened)]);
}

#[tokio::test]
async fn a_failed_read_is_tried_again_and_never_holds_up_the_turn() {
    let gh = Gh::new();
    let tree = tree_on(&gh, Duration::from_millis(20)).await;
    let (manager, id, io) = (&tree.manager, &tree.root.id, &tree.root.io);
    starts(io, "call", TOOLSMITH).await;
    on_github(&gh, &[(35, "tp-tool-media-fetch", "octocat", now_ms())]);
    gh.set("limit", "HTTP 502: Bad Gateway");
    ends(io, "call", TOOLSMITH, TOOLSMITH_OUTPUT).await;
    end_turn(manager, &tree.root).await;
    within(async {
        while gh.calls(MINE).len() < 2 {
            tokio::time::sleep(Duration::from_millis(5)).await;
        }
    })
    .await;
    assert!(linked(manager, id).await.is_empty());
    gh.clear("limit");
    events_until(manager, id, 0, is_linked).await;
    assert_eq!(linked(manager, id).await, [(35, LinkOrigin::Opened)]);
}

#[tokio::test]
async fn while_the_rate_limit_is_reached_nothing_is_asked() {
    let gh = Gh::new();
    let tree = tree(&gh).await;
    let (manager, id, io) = (&tree.manager, &tree.root.id, &tree.root.io);
    manager.check_opened().await;
    let before = gh.calls("api graphql").len();
    let board = &manager.inner.board;
    board.failed_everywhere("API rate limit exceeded");
    starts(io, "call", TOOLSMITH).await;
    on_github(&gh, &[(35, "tp-tool-media-fetch", "octocat", now_ms())]);
    ends(io, "call", TOOLSMITH, TOOLSMITH_OUTPUT).await;
    end_turn(manager, &tree.root).await;
    manager.check_opened().await;
    assert_eq!(gh.calls("api graphql").len(), before);
    board.age(Duration::from_secs(3_600));
    manager.check_opened().await;
    assert_eq!(linked(manager, id).await, [(35, LinkOrigin::Opened)]);
}

#[tokio::test]
async fn a_check_a_restart_cut_off_is_made_after_it() {
    let gh = Gh::new();
    let tree = tree(&gh).await;
    let (manager, id, io) = (&tree.manager, &tree.root.id, &tree.root.io);
    starts(io, "call", TOOLSMITH).await;
    on_github(&gh, &[(35, "tp-tool-media-fetch", "octocat", now_ms())]);
    gh.set("limit", "HTTP 502: Bad Gateway");
    ends(io, "call", TOOLSMITH, TOOLSMITH_OUTPUT).await;
    end_turn(manager, &tree.root).await;
    manager.shutdown().await;
    manager.store().close().await;
    gh.clear("limit");
    let (reopened, _starts) = manager_with(&tree._dir, false, gh.config()).await;
    events_until(&reopened, id, 0, is_linked).await;
    assert_eq!(linked(&reopened, id).await, [(35, LinkOrigin::Opened)]);
}

#[tokio::test]
async fn a_dry_run_asks_nobody() {
    let gh = Gh::new();
    let dir = TempDir::new().unwrap();
    let config = ManagerConfig {
        pull_request_poll: Duration::from_millis(20),
        ..gh.config()
    };
    let (manager, _starts) = manager_with(&dir, true, config).await;
    let clones = TempDir::new().unwrap();
    let home = registered(&manager, clones.path(), "home").await;
    git(Path::new(&home.path), &["remote", "add", "origin", HOME]);
    let prompt = "demo: gh https://github.com/tperraut/pony-home/pull/35";
    let mut wanted = request(prompt, None);
    wanted.repos = vec![attach(&home, None)];
    let id = manager.create_session(wanted).await.unwrap().session.id;
    let events = events_until(&manager, &id, 0, is_status(SessionStatus::Review)).await;
    let called =
        |event: &Event| matches!(&event.body, EventBody::ItemCompleted { item } if is_call(item));
    assert!(events.iter().any(called));
    manager.check_opened().await;
    assert!(gh.calls("").is_empty());
}
