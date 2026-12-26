//! Pull requests an agent opened without `gh pr create` in its command, or whose address its
//! output lost: GitHub says who created them and when, and the calls that ran then say which
//! session did (GitHub work spec, section 1).

use calin_agents::SubagentStart;
use calin_proto::{LinkOrigin, WorkKind};
use serde_json::{Value, json};

use super::created::{is_linked, links_of, shell};
use super::orchestration::{Played, Tree, all_events, end_turn, exit_on_stop, tree_of};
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

    // The look at the end of the turn finds it linked: one request each, one link.
    end_turn(manager, &tree.root).await;
    asked(manager, &gh, MINE, 2).await;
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
    manager.inner.opened.owe(now_ms());
    manager.check_opened().await;
    assert!(!gh.calls(MINE).is_empty());
    assert!(linked(manager, id).await.is_empty());
}

#[tokio::test]
async fn a_listing_links_none_and_is_no_reason_to_ask_before_the_turn_ends() {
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
    let publish = "./publish.sh --head feature-x";
    let child = two_at_work(&mut tree, publish, publish).await;
    let manager = tree.manager.clone();
    on_github(&gh, &[(9, "feature-x", "octocat", now_ms())]);
    ends(&child.io, "child", publish, "done").await;
    ends(&tree.root.io, "lead", publish, "done").await;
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
    events_until(manager, id, 0, is_linked).await;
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

const CREATE: &str = "gh pr create --head feature-x --fill 2>&1 | tail -1";
const ADDRESS: &str = "[{\"url\":\"https://github.com/tperraut/pony-home/pull/9\"}]";

/// The child creates pull request 9 while the lead runs `lead`, which prints its address first.
async fn child_creates_beside(lead: &str) {
    let gh = Gh::new();
    let mut tree = tree(&gh).await;
    let child = two_at_work(&mut tree, lead, CREATE).await;
    let manager = tree.manager.clone();
    on_github(&gh, &[(9, "feature-x", "octocat", now_ms())]);
    ends(&tree.root.io, "lead", lead, ADDRESS).await;
    end_turn(&manager, &tree.root).await;
    manager.check_opened().await;
    ends(&child.io, "child", CREATE, HINT).await;
    end_turn(&manager, &child).await;
    events_until(&manager, &child.id, 0, is_linked).await;
    let opened = [(9, LinkOrigin::Opened)];
    assert_eq!(linked(&manager, &child.id).await, opened, "{lead}");
    assert!(linked(&manager, &tree.root.id).await.is_empty(), "{lead}");
}

#[tokio::test]
async fn a_listing_beside_the_creation_of_a_child_does_not_take_its_pull_request() {
    child_creates_beside("gh pr list --json url").await;
}

#[tokio::test]
async fn a_creation_that_names_the_branch_beats_a_script_that_prints_the_address() {
    child_creates_beside("./report.sh").await;
}

#[tokio::test]
async fn a_delegation_that_reports_the_address_opened_nothing() {
    let gh = Gh::new();
    let tree = tree(&gh).await;
    let (manager, id, io) = (&tree.manager, &tree.root.id, &tree.root.io);
    let item = |status, output: Option<&str>| Item {
        id: "call".to_owned(),
        status,
        content: ItemContent::Tool {
            name: "Agent".to_owned(),
            tool_kind: ToolKind::Task,
            title: "List the pull requests".to_owned(),
            input: json!({}),
            output: output.map(str::to_owned),
            locations: Vec::new(),
        },
    };
    let item_started = EventBody::ItemStarted {
        item: item(ItemStatus::Running, None),
    };
    emit(io, RunnerOutput::Event(item_started)).await;
    on_github(&gh, &[(9, "by-hand", "octocat", now_ms())]);
    let item_completed = EventBody::ItemCompleted {
        item: item(ItemStatus::Completed, Some(ADDRESS)),
    };
    emit(io, RunnerOutput::Event(item_completed)).await;
    end_turn(manager, &tree.root).await;
    asked(manager, &gh, MINE, 1).await;
    assert!(linked(manager, id).await.is_empty());
}

#[tokio::test]
async fn a_branch_called_like_a_word_of_an_output_is_not_named_by_it() {
    let gh = Gh::new();
    let tree = tree(&gh).await;
    let (manager, id, io) = (&tree.manager, &tree.root.id, &tree.root.io);
    starts(io, "call", "cargo test").await;
    let pulls = [
        (9, "test", "octocat", now_ms()),
        (10, "ok", "octocat", now_ms()),
    ];
    on_github(&gh, &pulls);
    ends(io, "call", "cargo test", "test result: ok").await;
    end_turn(manager, &tree.root).await;
    asked(manager, &gh, MINE, 1).await;
    assert!(linked(manager, id).await.is_empty());
}

#[tokio::test]
async fn a_pull_request_opened_by_hand_after_the_agent_pushed_its_branch_is_not_the_agents() {
    let gh = Gh::new();
    let tree = tree(&gh).await;
    let (manager, id, io) = (&tree.manager, &tree.root.id, &tree.root.io);
    let push = "git push -u origin feature-x";
    starts(io, "call", push).await;
    ends(
        io,
        "call",
        push,
        " * [new branch]      feature-x -> feature-x",
    )
    .await;
    tokio::time::sleep(Duration::from_millis(3_100)).await;
    on_github(&gh, &[(9, "feature-x", "octocat", now_ms())]);
    end_turn(manager, &tree.root).await;
    asked(manager, &gh, MINE, 1).await;
    assert!(linked(manager, id).await.is_empty());
}

#[tokio::test]
async fn a_worktree_moved_to_another_branch_names_the_branch_it_is_on() {
    let gh = Gh::new();
    let tree = tree(&gh).await;
    let (manager, id, io) = (&tree.manager, &tree.root.id, &tree.root.io);
    let worktree = manager.get(id).await.unwrap().repos[0].path.clone();
    starts(io, "call", "./publish.sh").await;
    git(Path::new(&worktree), &["switch", "-c", "feature-x"]);
    on_github(&gh, &[(9, "feature-x", "octocat", now_ms())]);
    ends(io, "call", "./publish.sh", "done").await;
    end_turn(manager, &tree.root).await;
    events_until(manager, id, 0, is_linked).await;
    assert_eq!(linked(manager, id).await, [(9, LinkOrigin::Opened)]);
}

#[tokio::test]
async fn a_worktree_does_not_name_the_branch_of_a_fork() {
    let gh = Gh::new();
    let tree = tree(&gh).await;
    let (manager, id, io) = (&tree.manager, &tree.root.id, &tree.root.io);
    let session = manager.get(id).await.unwrap();
    let branch = session.repos[0].branch.clone().unwrap();
    starts(io, "call", "./publish.sh").await;
    let mut pull = node((9, &branch, "octocat", now_ms()));
    pull["isCrossRepository"] = json!(true);
    let answer = json!({"data": {"viewer": {"pullRequests": {"nodes": [pull]}}}});
    gh.set("my-pulls.json", &answer.to_string());
    ends(io, "call", "./publish.sh", "done").await;
    end_turn(manager, &tree.root).await;
    asked(manager, &gh, MINE, 1).await;
    assert!(linked(manager, id).await.is_empty());
}

#[tokio::test]
async fn a_creation_cut_by_an_interruption_or_a_stop_is_linked() {
    for stop in [true, false] {
        let gh = Gh::new();
        let mut tree = tree(&gh).await;
        let (manager, id) = (tree.manager.clone(), tree.root.id.clone());
        starts(&tree.root.io, "call", CREATE).await;
        let started = |event: &Event| matches!(event.body, EventBody::ItemStarted { .. });
        events_until(&manager, &id, 0, started).await;
        on_github(&gh, &[(9, "feature-x", "octocat", now_ms())]);
        if stop {
            let stopping = tokio::spawn({
                let (manager, id) = (manager.clone(), id.clone());
                async move { manager.stop(&id).await }
            });
            exit_on_stop(&mut tree.root).await;
            within(stopping).await.unwrap().unwrap();
        } else {
            manager.interrupt(&id).await.unwrap();
            let input = within(tree.root.io.inputs.recv()).await;
            assert_eq!(input, Some(RunnerInput::Interrupt));
            end_turn(&manager, &tree.root).await;
        }
        events_until(&manager, &id, 0, is_linked).await;
        assert_eq!(linked(&manager, &id).await, [(9, LinkOrigin::Opened)]);
    }
}

#[tokio::test]
async fn the_watcher_goes_on_while_a_check_waits_for_github() {
    let gh = Gh::new();
    let tree = tree_on(&gh, Duration::from_millis(20)).await;
    let manager = &tree.manager;
    let repo = manager.get(&tree.root.id).await.unwrap().repos[0]
        .repo_id
        .clone();
    gh.set("wait", "");
    let before = gh.calls(MINE).len();
    manager.turn_ended(now_ms());
    let held = async {
        while gh.calls(MINE).len() == before {
            tokio::time::sleep(Duration::from_millis(5)).await;
        }
        let board = &manager.inner.board;
        board.viewed([repo], calin_git::PullRequestStates::All);
        while gh.calls("pr list").is_empty() {
            tokio::time::sleep(Duration::from_millis(5)).await;
        }
    };
    let held = tokio::time::timeout(Duration::from_secs(3), held).await;
    gh.clear("wait");
    assert!(held.is_ok(), "the lists waited for the check");
}

#[tokio::test]
async fn a_limit_reached_while_a_check_waits_for_its_slot_keeps_it_from_asking() {
    let window = |remaining| calin_git::RateWindow {
        limit: 5_000,
        remaining,
        resets_at_ms: now_ms() + 60 * MINUTE,
    };
    for low_budget in [true, false] {
        let gh = Gh::new();
        let tree = tree(&gh).await;
        let manager = &tree.manager;
        let board = &manager.inner.board;
        manager.check_opened().await;
        let before = gh.calls(MINE).len();
        let slots = manager.inner.github_slots.acquire_many(4).await.unwrap();
        manager.inner.opened.owe(now_ms());
        let mut check = Box::pin(manager.check_opened());
        let waited = tokio::time::timeout(Duration::from_millis(100), &mut check).await;
        assert!(waited.is_err());
        if low_budget {
            board.watch_budget(window(1));
        } else {
            board.failed_everywhere("API rate limit exceeded");
        }
        drop(slots);
        check.await;
        assert_eq!(gh.calls(MINE).len(), before);
        if low_budget {
            board.watch_budget(window(5_000));
        } else {
            board.age(Duration::from_secs(3_600));
        }
        manager.check_opened().await;
        assert_eq!(gh.calls(MINE).len(), before + 1, "it stays owed");
    }
}

/// The session's log, out of the way until it is put back.
struct Hidden {
    log: std::path::PathBuf,
}

impl Hidden {
    fn of(manager: &SessionManager, id: &str) -> Self {
        let log = manager.store().home().log_path(id);
        std::fs::rename(&log, log.with_extension("hidden")).unwrap();
        Self { log }
    }

    fn put_back(self) {
        std::fs::rename(self.log.with_extension("hidden"), &self.log).unwrap();
    }
}

#[tokio::test]
async fn a_log_that_cannot_be_read_leaves_the_pull_request_undecided_until_it_can() {
    let gh = Gh::new();
    let mut tree = tree_on(&gh, Duration::from_millis(20)).await;
    let script = "./publish.sh --head feature-x";
    let child = two_at_work(&mut tree, script, CREATE).await;
    let manager = tree.manager.clone();
    ends(&child.io, "child", CREATE, HINT).await;
    let completed = |event: &Event| matches!(event.body, EventBody::ItemCompleted { .. });
    events_until(&manager, &child.id, 0, completed).await;
    let hidden = Hidden::of(&manager, &child.id);
    on_github(&gh, &[(9, "feature-x", "octocat", now_ms())]);
    ends(&tree.root.io, "lead", script, "done").await;
    end_turn(&manager, &tree.root).await;
    let before = gh.calls(MINE).len();
    within(async {
        while gh.calls(MINE).len() < before + 3 {
            tokio::time::sleep(Duration::from_millis(5)).await;
        }
    })
    .await;
    assert!(linked(&manager, &tree.root.id).await.is_empty());
    hidden.put_back();
    events_until(&manager, &child.id, 0, is_linked).await;
    assert_eq!(linked(&manager, &child.id).await, [(9, LinkOrigin::Opened)]);
    assert!(linked(&manager, &tree.root.id).await.is_empty());
}

#[tokio::test]
async fn a_log_that_ends_too_early_decides_nothing() {
    let gh = Gh::new();
    let mut tree = tree(&gh).await;
    let script = "./publish.sh --head feature-x";
    let child = two_at_work(&mut tree, script, CREATE).await;
    let manager = tree.manager.clone();
    ends(&child.io, "child", CREATE, HINT).await;
    events_until(&manager, &child.id, 0, is_completed).await;
    let hidden = Hidden::of(&manager, &child.id);
    let whole = std::fs::read_to_string(hidden.log.with_extension("hidden")).unwrap();
    let first = whole.lines().next().unwrap();
    std::fs::write(&hidden.log, format!("{first}\n")).unwrap();
    on_github(&gh, &[(9, "feature-x", "octocat", now_ms())]);
    ends(&tree.root.io, "lead", script, "done").await;
    end_turn(&manager, &tree.root).await;
    asked(&manager, &gh, MINE, 1).await;
    assert!(linked(&manager, &tree.root.id).await.is_empty());
    hidden.put_back();
}

fn is_completed(event: &Event) -> bool {
    matches!(event.body, EventBody::ItemCompleted { .. })
}

/// What is linked once a call has run and, more than the tolerance later, `pull` is created.
async fn linked_after(command: &str, output: &str, pull: Value) -> Vec<(u32, LinkOrigin)> {
    let gh = Gh::new();
    let tree = tree(&gh).await;
    let (manager, id, io) = (&tree.manager, &tree.root.id, &tree.root.io);
    starts(io, "call", command).await;
    ends(io, "call", command, output).await;
    events_until(manager, id, 0, is_completed).await;
    tokio::time::sleep(Duration::from_millis(3_100)).await;
    on_github(&gh, &[]);
    let mut pull = pull;
    pull["createdAt"] = node((0, "", "", now_ms()))["createdAt"].clone();
    let answer = json!({"data": {"viewer": {"pullRequests": {"nodes": [pull]}}}});
    gh.set("my-pulls.json", &answer.to_string());
    end_turn(manager, &tree.root).await;
    manager.inner.opened.owe(now_ms());
    manager.check_opened().await;
    linked(manager, id).await
}

#[tokio::test]
async fn a_creation_counts_only_for_the_repository_it_names() {
    let pull = || node((9, "release", "octocat", 0));
    let api = "gh api repos/tperraut/other/pulls -f title=T -f head=release -f base=main";
    let made = r#"{"html_url":"https://github.com/tperraut/other/pull/42"}"#;
    assert_eq!(linked_after(api, made, pull()).await, []);
    let create = "gh pr create -R tperraut/other --head release --fill | tail -1";
    assert_eq!(linked_after(create, HINT, pull()).await, []);
    let create = "gh pr create -R tperraut/pony-home --head release --fill | tail -1";
    let opened = [(9, LinkOrigin::Opened)];
    assert_eq!(linked_after(create, HINT, pull()).await, opened);
}

#[tokio::test]
async fn a_creation_that_made_one_pull_request_is_no_evidence_for_the_next() {
    let create = "git push origin release && gh pr create --head release --fill";
    let made = "https://github.com/tperraut/pony-home/pull/8";
    let first = [(8, LinkOrigin::Opened)];
    let next = node((9, "release", "octocat", 0));
    assert_eq!(linked_after(create, made, next.clone()).await, first);
    let mut fork = next;
    fork["isCrossRepository"] = json!(true);
    let lost = "gh pr create --head release --fill | tail -1";
    assert_eq!(linked_after(lost, HINT, fork.clone()).await, []);
    let own = "gh pr create --head octocat:release --fill | tail -1";
    let opened = [(9, LinkOrigin::Opened)];
    assert_eq!(linked_after(own, HINT, fork).await, opened);
}

#[tokio::test]
async fn a_creation_whose_address_was_lost_makes_one_pull_request_only() {
    let gh = Gh::new();
    let tree = tree(&gh).await;
    let (manager, id, io) = (&tree.manager, &tree.root.id, &tree.root.io);
    starts(io, "call", CREATE).await;
    let first = (8, "feature-x", "octocat", now_ms());
    on_github(&gh, &[first]);
    ends(io, "call", CREATE, HINT).await;
    end_turn(manager, &tree.root).await;
    events_until(manager, id, 0, is_linked).await;
    tokio::time::sleep(Duration::from_millis(3_100)).await;
    on_github(&gh, &[(9, "feature-x", "octocat", now_ms()), first]);
    manager.inner.opened.owe(now_ms());
    manager.check_opened().await;
    assert_eq!(linked(manager, id).await, [(8, LinkOrigin::Opened)]);
}

#[tokio::test]
async fn a_dry_run_of_gh_creates_nothing() {
    let command = "gh pr create --dry-run --head release --base main --fill";
    let output = "Would have created a Pull Request with:";
    let pull = node((9, "release", "octocat", 0));
    assert_eq!(linked_after(command, output, pull).await, []);
}

#[tokio::test]
async fn an_address_a_wider_reading_finds_is_left_to_the_creation_time() {
    let gh = Gh::new();
    let tree = tree(&gh).await;
    let (manager, id, io) = (&tree.manager, &tree.root.id, &tree.root.io);
    let command = r#"url="$(gh pr view --json url -q .url || gh pr create --fill)"; echo "$url""#;
    starts(io, "call", command).await;
    let hour_ago = now_ms() - 60 * MINUTE;
    on_github(&gh, &[(9, "existing", "octocat", hour_ago)]);
    let output = "https://github.com/tperraut/pony-home/pull/9";
    ends(io, "call", command, output).await;
    end_turn(manager, &tree.root).await;
    manager.inner.opened.owe(now_ms());
    manager.check_opened().await;
    assert!(linked(manager, id).await.is_empty());
}

#[tokio::test]
async fn no_log_is_read_when_no_pull_request_is_sought() {
    let gh = Gh::new();
    let tree = tree_on(&gh, Duration::from_millis(20)).await;
    let manager = &tree.manager;
    manager.check_opened().await;
    let _hidden = Hidden::of(manager, &tree.root.id);
    manager.inner.opened.owe(now_ms());
    manager.check_opened().await;
    let before = gh.calls(MINE).len();
    tokio::time::sleep(Duration::from_millis(300)).await;
    assert_eq!(gh.calls(MINE).len(), before, "nothing is left to decide");
}
