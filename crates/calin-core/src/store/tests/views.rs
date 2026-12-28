//! The graph and the timeline of a session tree, built from events appended
//! by hand so that every id and every moment is known.

use std::collections::BTreeMap;
use std::time::Instant;

use calin_proto::{
    AgentMessage, EdgeKind, Graph, GraphEdge, Item, ItemContent, ItemStatus, MessageKind, NodeKind,
    SpanKind, Timeline, TimelineSpan,
};

use super::*;

const API: &str = "repo-api";
const DOCS: &str = "repo-docs";

async fn add(store: &Store, session_id: &str, draft: EventDraft) -> Arc<Event> {
    store.append(session_id, draft).await.unwrap()
}

/// Lets the clock move on, so that what follows is later than what came before.
async fn tick() {
    tokio::time::sleep(Duration::from_millis(3)).await;
}

fn spawned(agent: Agent) -> EventBody {
    EventBody::AgentSpawned { agent }
}

fn subagent(id: &str, session_id: &str, parent: &str, role: &str) -> Agent {
    Agent {
        parent_agent_id: Some(parent.to_owned()),
        kind: AgentKind::Subagent,
        role: role.to_owned(),
        model: None,
        ..agent(id, session_id)
    }
}

fn agent_status(status: AgentStatus) -> EventBody {
    EventBody::AgentStatus { status }
}

fn tool(id: &str, kind: ToolKind, title: &str, status: ItemStatus) -> Item {
    Item {
        id: id.to_owned(),
        status,
        content: ItemContent::Tool {
            name: "Tool".to_owned(),
            tool_kind: kind,
            title: title.to_owned(),
            input: serde_json::json!({}),
            output: None,
            locations: Vec::new(),
        },
    }
}

fn started(item: Item) -> EventBody {
    EventBody::ItemStarted { item }
}

fn completed(item: Item) -> EventBody {
    EventBody::ItemCompleted { item }
}

#[tokio::test]
async fn conversation_keeps_open_rows_and_their_causes_across_the_cut() {
    let dir = TempDir::new().unwrap();
    let store = open(&dir).await;
    let id = store.create_session(new_session("p")).await.unwrap().id;
    let brief = letter(
        "brief",
        MessageKind::Dispatch,
        ("parent", Some("P")),
        (&id, Some("L")),
        "start",
    );
    add(
        &store,
        &id,
        EventDraft::new(EventBody::MessageReceived { message: brief }),
    )
    .await;
    let queued = add(&store, &id, message(0)).await;
    let draft = |body| EventDraft::new(body).agent("L");
    let mut request = permission_request("check");
    request.item_id = Some("call".into());
    let delta = |item: &str| EventBody::ItemDelta {
        item_id: item.into(),
        delta: calin_proto::ItemDelta::Output {
            text: "partial".into(),
        },
    };
    for body in [
        EventBody::InputQueued {
            input_id: queued.id.clone(),
            until: calin_proto::InputWait::TurnEnd,
            written: None,
        },
        EventBody::QuestionAsked {
            question: calin_proto::Question {
                id: "q".into(),
                text: "Why?".into(),
                options: vec![],
                gate: false,
            },
        },
        started(tool("call", ToolKind::Execute, "run", ItemStatus::Running)),
        EventBody::PermissionRequested { request },
        delta("call"),
        EventBody::PlanUpdated { entries: vec![] },
    ] {
        add(&store, &id, draft(body)).await;
    }
    let pending = read_log(&store, &id);
    for i in 1..=61 {
        add(&store, &id, message(i)).await;
    }
    let snap = store.conversation(&id, false).await.unwrap();
    assert!(snap.has_older);
    assert!(snap.events.starts_with(&pending));
    assert_eq!(snap.recent_from, pending.len() as u64 + 2);
    assert!(snap.events.windows(2).all(|pair| pair[0].seq < pair[1].seq));
    let store = reopen_with_v23_index(&dir, store, &id).await;
    assert_eq!(store.conversation(&id, false).await.unwrap(), snap);
    let next = add(&store, &id, draft(delta("call"))).await;
    let tail = store.subscribe(&id, snap.head_seq).await.unwrap();
    assert_eq!(tail.backlog, [(*next).clone()]);
    for body in [
        resolved("check"),
        completed(tool(
            "call",
            ToolKind::Execute,
            "run",
            ItemStatus::Completed,
        )),
        EventBody::InputHanded {
            input_id: queued.id.clone(),
        },
        EventBody::QuestionAnswered {
            question_id: "q".into(),
            answer: "ok".into(),
            by: DecisionSource::User,
        },
    ] {
        add(&store, &id, draft(body)).await;
    }
    let closed = store.conversation(&id, false).await.unwrap();
    assert_eq!(closed.events.len(), 62);
    assert_eq!(closed.events.first(), pending.first());
    assert_eq!(closed.events.get(1), pending.last());
    assert!(closed.head_seq > closed.events.last().unwrap().seq);
    assert_eq!((closed.prompts, closed.questions), (62, 1));
    let full = store.conversation(&id, true).await.unwrap();
    assert_eq!(full.recent_from, 1);
    assert_eq!((full.prompts, full.questions), (62, 1));
}

async fn reopen_with_v23_index(dir: &TempDir, store: Store, id: &str) -> Store {
    store.close().await;
    let log = store.home().log_path(id);
    let bytes = std::fs::read(&log).unwrap();
    let db = rusqlite::Connection::open(store.home().db_path()).unwrap();
    db.execute_batch(
        "ALTER TABLE events DROP COLUMN conversation_key;
         ALTER TABLE events DROP COLUMN tool_item_id;
         ALTER TABLE events DROP COLUMN item_kind;
         PRAGMA user_version = 23;",
    )
    .unwrap();
    drop(db);
    let reopened = open(dir).await;
    assert_eq!(std::fs::read(log).unwrap(), bytes);
    reopened
}

#[tokio::test]
async fn conversation_reads_a_compact_tail_from_a_long_reindexed_log() {
    let dir = TempDir::new().unwrap();
    let store = open(&dir).await;
    let id = store.create_session(new_session("long")).await.unwrap().id;
    store.close().await;
    let home = Home::new(dir.path());
    let mut lines = vec![
        (0, None, repo("r", &id, API, RepoMode::Write)),
        (1, None, status(SessionStatus::Running).body),
    ];
    for i in 1..=797 {
        let key = format!("call-{i}");
        let call = |state| {
            if i % 2 == 1 {
                Item {
                    id: key.clone(),
                    status: state,
                    content: ItemContent::Text {
                        text: "Summary".into(),
                    },
                }
            } else {
                tool(&key, ToolKind::Read, "file", state)
            }
        };
        lines.push((i, Some("lead"), started(call(ItemStatus::Running))));
        for _ in 0..8 {
            lines.push((
                i,
                Some("lead"),
                EventBody::ItemDelta {
                    item_id: key.clone(),
                    delta: calin_proto::ItemDelta::Output {
                        text: "x".repeat(400),
                    },
                },
            ));
        }
        lines.push((i, Some("lead"), completed(call(ItemStatus::Completed))));
        lines.push((i, Some("lead"), EventBody::PlanUpdated { entries: vec![] }));
        lines.push((
            i,
            Some("lead"),
            EventBody::ContextUsage {
                used_tokens: i as u64,
                max_tokens: 1000,
                categories: vec![],
                details: vec![],
                estimated: false,
            },
        ));
    }
    write_log(&home, &id, lines);
    let store = open(&dir).await;
    let snap = store.conversation(&id, false).await.unwrap();
    assert_eq!(snap.head_seq, 9566);
    assert!(snap.has_older);
    assert_eq!(snap.events.len(), 2 + 60 * 2 + 2);
    assert_eq!(snap.events[0].seq, 1);
    assert_eq!(snap.events[1].seq, 2);
    assert_eq!(snap.events[2].seq, 9566 - 60 * 12 + 1);
    assert_eq!(snap.events[122].seq, 9565);
    assert_eq!(snap.events[123].seq, 9566);
}

#[tokio::test]
async fn conversation_keeps_complete_tool_runs_and_the_lead_page_before_a_busy_subagent() {
    let dir = TempDir::new().unwrap();
    let store = open(&dir).await;
    let id = store.create_session(new_session("p")).await.unwrap().id;
    store.close().await;
    let mut lines = vec![(0, None, spawned(agent("L", &id)))];
    let call = |key: &str, kind| completed(tool(key, kind, "do", ItemStatus::Completed));
    for i in 0..70 {
        lines.push((i, None, message(i as u64).body));
    }
    for i in 0..80 {
        lines.push((80 + i, Some("L"), call(&format!("t{i}"), ToolKind::Read)));
    }
    lines.push((160, Some("L"), call("delegate", ToolKind::Task)));
    lines.push((161, Some("L"), spawned(subagent("S", &id, "L", "helper"))));
    for i in 0..80 {
        lines.push((162 + i, Some("S"), call(&format!("s{i}"), ToolKind::Read)));
    }
    write_log(&Home::new(dir.path()), &id, lines);
    let store = open(&dir).await;
    let recent = store.conversation(&id, false).await.unwrap();
    assert!(recent.has_older);
    let tail = read_log(&store, &id);
    assert!(recent.events.ends_with(&tail[42..]));
    assert!(recent.recent_from <= 43);
}

#[tokio::test]
async fn conversation_stops_at_the_recent_subagents_own_delegation() {
    let dir = TempDir::new().unwrap();
    let store = open(&dir).await;
    let id = store.create_session(new_session("p")).await.unwrap().id;
    add(&store, &id, EventDraft::new(spawned(agent("L", &id)))).await;
    for (name, named, total) in [("early", false, 175), ("recent", true, 350)] {
        for i in 0..100 {
            add(&store, &id, message(i)).await;
        }
        let task = |state| tool(name, ToolKind::Task, "delegate", state);
        let lead = |body| EventDraft::new(body).agent("L");
        let call = add(&store, &id, lead(started(task(ItemStatus::Running)))).await;
        let spawn = spawned(subagent(name, &id, "L", "helper"));
        add(
            &store,
            &id,
            lead(spawn).parent(named.then(|| call.id.clone())),
        )
        .await;
        for i in 0..75 {
            add(&store, &id, message(i)).await;
        }
        let body = completed(tool(
            &format!("read-{name}"),
            ToolKind::Read,
            "file",
            ItemStatus::Completed,
        ));
        add(&store, &id, EventDraft::new(body).agent(name)).await;
        add(&store, &id, lead(completed(task(ItemStatus::Completed)))).await;
        let snapshot = store.conversation(&id, false).await.unwrap();
        assert_eq!(snapshot.recent_from, call.seq);
        assert!(snapshot.has_older);
        assert_eq!(snapshot.prompts, total);
        assert_eq!(
            snapshot
                .events
                .iter()
                .filter(|e| matches!(e.body, EventBody::UserMessage { .. }))
                .count(),
            75
        );
    }
}

#[tokio::test]
async fn conversation_keeps_older_locations_and_errors_as_context() {
    let dir = TempDir::new().unwrap();
    let store = open(&dir).await;
    let id = store.create_session(new_session("p")).await.unwrap().id;
    let mut read = tool("read", ToolKind::Read, "file", ItemStatus::Completed);
    if let ItemContent::Tool { locations, .. } = &mut read.content {
        locations.push("/repo/file.rs".into());
    }
    add(&store, &id, EventDraft::new(completed(read))).await;
    add(
        &store,
        &id,
        EventDraft::new(EventBody::Error {
            message: "Limit".into(),
        }),
    )
    .await;
    let context = read_log(&store, &id);
    for i in 1..=65 {
        add(&store, &id, message(i)).await;
    }
    let recent = store.conversation(&id, false).await.unwrap();
    assert!(recent.events.starts_with(&context));
    assert_eq!(recent.recent_from, 8);
}

#[tokio::test]
async fn conversation_retains_item_order_but_skips_replaced_deltas_and_withdrawals() {
    let dir = TempDir::new().unwrap();
    let store = open(&dir).await;
    let id = store.create_session(new_session("p")).await.unwrap().id;
    let start = started(tool("x", ToolKind::Execute, "run", ItemStatus::Running));
    let end = completed(tool("x", ToolKind::Execute, "run", ItemStatus::Completed));
    let user = add(&store, &id, message(1)).await;
    for body in [
        start.clone(),
        end.clone(),
        start,
        EventBody::ItemDelta {
            item_id: "x".into(),
            delta: calin_proto::ItemDelta::Output { text: "out".into() },
        },
        EventBody::InputWithdrawn {
            input_id: user.id.clone(),
        },
        end,
    ] {
        add(&store, &id, EventDraft::new(body)).await;
    }
    let snap = store.conversation(&id, false).await.unwrap();
    assert!(!snap.has_older);
    assert_eq!(snap.recent_from, 1);
    let all = read_log(&store, &id);
    assert_eq!(snap.events, [all[1].clone(), all[6].clone()]);
    assert_eq!(snap.head_seq, 7);
    assert_eq!((snap.prompts, snap.questions), (1, 0));
}

fn repo(id: &str, session_id: &str, repo_id: &str, mode: RepoMode) -> EventBody {
    EventBody::RepoAttached {
        repo: SessionRepo {
            id: id.to_owned(),
            session_id: session_id.to_owned(),
            repo_id: repo_id.to_owned(),
            name: repo_id.trim_start_matches("repo-").to_owned(),
            mode,
            path: format!("/work/{id}"),
            branch: None,
            base_ref: None,
            primary: false,
        },
    }
}

fn changed(session_repo_id: &str, path: &str) -> EventBody {
    EventBody::FileChanged {
        session_repo_id: Some(session_repo_id.to_owned()),
        path: path.to_owned(),
        op: FileOp::Edit,
    }
}

fn letter(
    id: &str,
    kind: MessageKind,
    from: (&str, Option<&str>),
    to: (&str, Option<&str>),
    body: &str,
) -> AgentMessage {
    AgentMessage {
        id: id.to_owned(),
        kind,
        from_session_id: from.0.to_owned(),
        from_agent_id: from.1.map(str::to_owned),
        to_session_id: to.0.to_owned(),
        to_agent_id: to.1.map(str::to_owned),
        body: body.to_owned(),
        in_reply_to: None,
        ts: 0,
    }
}

/// Appends `message_sent` to the sender's log and `message_received` to the
/// recipient's, as the manager does. Returns the received event.
async fn send(store: &Store, message: AgentMessage) -> Arc<Event> {
    let mut sent = EventDraft::new(EventBody::MessageSent {
        message: message.clone(),
    });
    sent.agent_id = message.from_agent_id.clone();
    let sent = add(store, &message.from_session_id.clone(), sent).await;
    let to = message.to_session_id.clone();
    let received = EventDraft::new(EventBody::MessageReceived { message });
    add(store, &to, received.parent(Some(sent.id.clone()))).await
}

/// A root session with a lead (`L`), a subagent of it (`S`) and a child
/// session whose lead (`CL`) it dispatched, and the moments in between.
struct Scene {
    root: String,
    child: String,
    /// Timestamps of the newest event at five moments: the lead's first
    /// change, the subagent done, the dispatch sent, the child's lead
    /// started, and everything.
    moments: [i64; 5],
    /// The user's prompt and the brief as the child received it.
    prompt: Arc<Event>,
    brief: Arc<Event>,
    /// The root lead going idle: the end of its turn.
    lead_idle: Arc<Event>,
}

const LONG_NOTE: &str = "This second note is deliberately much longer than eighty characters so that its excerpt has to be cut";

async fn scene(store: &Store) -> Scene {
    let root = store
        .create_session(NewSession {
            title: "Root task".to_owned(),
            ..new_session("Build it")
        })
        .await
        .unwrap()
        .id;
    let r = root.as_str();
    add(store, r, status(SessionStatus::Queued)).await;
    let prompt = add(store, r, message(1)).await;
    tick().await;
    add(store, r, status(SessionStatus::Running)).await;
    add(
        store,
        r,
        EventDraft::new(repo("r-api", r, API, RepoMode::Write)),
    )
    .await;
    add(
        store,
        r,
        EventDraft::new(repo("r-docs", r, DOCS, RepoMode::Read)),
    )
    .await;
    let lead = EventDraft::new(spawned(agent("L", r))).parent(Some(prompt.id.clone()));
    add(store, r, lead).await;
    let by_lead = |body| EventDraft::new(body).agent("L");
    let by_sub = |body| EventDraft::new(body).agent("S");
    let edit = tool("i1", ToolKind::Edit, "src/a.rs", ItemStatus::Running);
    add(store, r, by_lead(started(edit.clone()))).await;
    tick().await;
    add(
        store,
        r,
        by_lead(completed(Item {
            status: ItemStatus::Completed,
            ..edit
        })),
    )
    .await;
    let first = add(store, r, by_lead(changed("r-api", "src/a.rs"))).await;
    tick().await;

    let task = tool(
        "task-1",
        ToolKind::Task,
        "Explore the code",
        ItemStatus::Running,
    );
    let call = add(store, r, by_lead(started(task.clone()))).await;
    let sub = spawned(subagent("S", r, "L", "explorer"));
    add(store, r, EventDraft::new(sub).parent(Some(call.id.clone()))).await;
    let read = tool("i2", ToolKind::Read, "src/b.rs", ItemStatus::Running);
    add(store, r, by_sub(started(read.clone()))).await;
    tick().await;
    add(
        store,
        r,
        by_sub(completed(Item {
            status: ItemStatus::Failed,
            ..read
        })),
    )
    .await;
    add(store, r, by_sub(changed("r-api", "src/b.rs"))).await;
    add(store, r, by_sub(agent_status(AgentStatus::Done))).await;
    let done = by_lead(completed(Item {
        status: ItemStatus::Completed,
        ..task
    }));
    let second = add(store, r, done).await;
    tick().await;

    let child = store
        .create_session(NewSession {
            title: "Docs child".to_owned(),
            dispatch: Some(Dispatch {
                parent_session_id: root.clone(),
                root_session_id: root.clone(),
                agent_id: "L".to_owned(),
                lead_agent_id: "CL".to_owned(),
                message_id: "m-dispatch".to_owned(),
                start_points: BTreeMap::new(),
            }),
            ..new_session("Write the docs")
        })
        .await
        .unwrap()
        .id;
    let c = child.as_str();
    add(store, c, status(SessionStatus::Queued)).await;
    let dispatch = letter(
        "m-dispatch",
        MessageKind::Dispatch,
        (r, Some("L")),
        (c, Some("CL")),
        "\n  Write the docs  \nand more",
    );
    let brief = send(store, dispatch).await;
    let third = brief.ts;
    tick().await;

    add(store, c, status(SessionStatus::Running)).await;
    add(
        store,
        c,
        EventDraft::new(repo("c-api", c, API, RepoMode::Write)),
    )
    .await;
    // Attached for writing here and for reading in the root.
    add(
        store,
        c,
        EventDraft::new(repo("c-docs", c, DOCS, RepoMode::Write)),
    )
    .await;
    let child_lead = EventDraft::new(spawned(agent("CL", c))).parent(Some(brief.id.clone()));
    let fourth = add(store, c, child_lead).await;
    tick().await;

    let by_child = |body| EventDraft::new(body).agent("CL");
    add(store, c, by_child(changed("c-docs", "guide.md"))).await;
    add(store, c, by_child(changed("c-docs", "index.md"))).await;
    let note =
        |id: &str, body: &str| letter(id, MessageKind::Note, (r, Some("L")), (c, Some("CL")), body);
    send(
        store,
        letter(
            "m-up",
            MessageKind::Note,
            (c, Some("CL")),
            (r, Some("L")),
            "Half way",
        ),
    )
    .await;
    send(
        store,
        letter(
            "m-user",
            MessageKind::Note,
            (r, Some("L")),
            (r, None),
            "FYI",
        ),
    )
    .await;
    send(store, note("m-down-1", "First note")).await;
    tick().await;
    send(store, note("m-down-2", LONG_NOTE)).await;
    add(store, c, by_child(agent_status(AgentStatus::Idle))).await;
    add(store, c, status(SessionStatus::Review)).await;
    let report = letter(
        "m-report",
        MessageKind::Report,
        (c, Some("CL")),
        (r, Some("L")),
        "Done.\nDetails",
    );
    send(store, report).await;
    // The user saves a file in the editor.
    add(store, r, EventDraft::new(changed("r-api", "README.md"))).await;
    let asked = EventDraft::new(EventBody::SessionStatus {
        status: SessionStatus::Waiting,
        reason: Some("question".to_owned()),
    });
    add(store, r, asked).await;
    tick().await;
    add(store, r, status(SessionStatus::Running)).await;
    let lead_idle = add(store, r, by_lead(agent_status(AgentStatus::Idle))).await;
    let last = add(store, r, status(SessionStatus::Review)).await;
    Scene {
        root,
        child,
        moments: [first.ts, second.ts, third, fourth.ts, last.ts],
        prompt,
        brief,
        lead_idle,
    }
}

fn node_ids(graph: &Graph) -> Vec<&str> {
    graph.nodes.iter().map(|node| node.id.as_str()).collect()
}

fn edge<'a>(graph: &'a Graph, id: &str) -> &'a GraphEdge {
    let found = graph.edges.iter().find(|edge| edge.id == id);
    found.unwrap_or_else(|| panic!("no edge {id} among {:?}", edge_ids(graph)))
}

fn edge_ids(graph: &Graph) -> Vec<&str> {
    graph.edges.iter().map(|edge| edge.id.as_str()).collect()
}

#[tokio::test]
async fn the_graph_has_stable_ids_one_node_per_repo_and_one_edge_per_relation() {
    let dir = TempDir::new().unwrap();
    let store = open(&dir).await;
    let scene = scene(&store).await;
    let graph = store.graph(&scene.root, None).await.unwrap();
    // Whichever session of the tree is asked.
    assert_eq!(store.graph(&scene.child, None).await.unwrap(), graph);
    assert_eq!(graph.root_session_id, scene.root);
    assert_eq!(graph.at, graph.to_ts);
    assert!(graph.from_ts <= scene.prompt.ts && graph.to_ts == scene.moments[4]);

    // The user, the agents in spawn-tree order, the repos by name.
    assert_eq!(
        node_ids(&graph),
        [
            "user",
            "agent:L",
            "agent:S",
            "agent:CL",
            "repo:repo-api",
            "repo:repo-docs"
        ]
    );
    let node = |id: &str| graph.nodes.iter().find(|node| node.id == id).unwrap();
    let user = node("user");
    assert_eq!(
        (user.kind, user.parent_id.as_deref()),
        (NodeKind::User, None)
    );
    assert!(user.agent.is_none() && user.session_id.is_none());

    let lead = node("agent:L");
    assert_eq!(lead.kind, NodeKind::Agent);
    assert_eq!(lead.label, "Root task");
    assert_eq!(lead.parent_id.as_deref(), Some("user"));
    assert_eq!(lead.session_id.as_ref(), Some(&scene.root));
    assert_eq!(lead.session_status, Some(SessionStatus::Review));
    assert_eq!(lead.session_title.as_deref(), Some("Root task"));
    assert_eq!(lead.agent.as_ref().unwrap().status, AgentStatus::Idle);

    let sub = node("agent:S");
    assert_eq!(sub.label, "Explore the code");
    assert_eq!(sub.parent_id.as_deref(), Some("agent:L"));
    assert_eq!(sub.agent.as_ref().unwrap().status, AgentStatus::Done);
    assert_eq!(sub.agent.as_ref().unwrap().role, "explorer");
    // Only a session's lead carries the session.
    assert_eq!(
        (sub.session_status, sub.session_title.as_deref()),
        (None, None)
    );
    assert_eq!(sub.session_id.as_ref(), Some(&scene.root));

    let child = node("agent:CL");
    assert_eq!(child.label, "Docs child");
    assert_eq!(child.parent_id.as_deref(), Some("agent:L"));
    assert_eq!(child.session_id.as_ref(), Some(&scene.child));
    assert_eq!(child.session_status, Some(SessionStatus::Review));

    // One node per registry repo, with the strongest mode it was attached in.
    let api = node("repo:repo-api");
    assert_eq!((api.kind, api.label.as_str()), (NodeKind::Repo, "api"));
    assert_eq!(api.repo_id.as_deref(), Some(API));
    assert_eq!(api.repo_mode, Some(RepoMode::Write));
    assert_eq!(api.parent_id, None);
    assert_eq!(node("repo:repo-docs").repo_mode, Some(RepoMode::Write));

    let mut ids = edge_ids(&graph);
    ids.sort_unstable();
    assert_eq!(
        ids,
        [
            "changed:agent:CL:repo:repo-docs",
            "changed:agent:L:repo:repo-api",
            "changed:agent:S:repo:repo-api",
            "changed:user:repo:repo-api",
            "dispatched:agent:L:agent:CL",
            "message:agent:CL:agent:L",
            "message:agent:L:agent:CL",
            "message:agent:L:user",
            "report:agent:CL:agent:L",
            "spawned:agent:L:agent:S",
        ]
    );
    for edge in &graph.edges {
        let kind = serde_json::to_value(edge.kind).unwrap();
        let id = format!("{}:{}:{}", kind.as_str().unwrap(), edge.from, edge.to);
        assert_eq!(edge.id, id);
        assert!(node_ids(&graph).contains(&edge.from.as_str()), "{id}");
        assert!(node_ids(&graph).contains(&edge.to.as_str()), "{id}");
        assert!(edge.last_ts >= graph.from_ts && edge.last_ts <= graph.to_ts);
    }
    let spawned = edge(&graph, "spawned:agent:L:agent:S");
    assert_eq!((spawned.kind, spawned.count), (EdgeKind::Spawned, 1));
    assert_eq!(spawned.label.as_deref(), Some("Explore the code"));
    let dispatched = edge(&graph, "dispatched:agent:L:agent:CL");
    assert_eq!(
        (dispatched.kind, dispatched.count),
        (EdgeKind::Dispatched, 1)
    );
    // The first line that says something.
    assert_eq!(dispatched.label.as_deref(), Some("Write the docs"));
    assert!(dispatched.last_ts > scene.moments[1] && dispatched.last_ts <= scene.moments[2]);
    // Two notes one way are one edge: its label is the newest, cut to fit.
    let notes = edge(&graph, "message:agent:L:agent:CL");
    assert_eq!((notes.kind, notes.count), (EdgeKind::Message, 2));
    let label = notes.label.as_deref().unwrap();
    assert_eq!(label.chars().count(), 80);
    assert!(label.ends_with('…') && LONG_NOTE.starts_with(label.trim_end_matches('…')));
    assert_eq!(
        edge(&graph, "message:agent:CL:agent:L").label.as_deref(),
        Some("Half way")
    );
    assert_eq!(edge(&graph, "message:agent:L:user").count, 1);
    let report = edge(&graph, "report:agent:CL:agent:L");
    assert_eq!(
        (report.kind, report.label.as_deref()),
        (EdgeKind::Report, Some("Done."))
    );
    // Files changed: counted, labelled with the newest path.
    let docs = edge(&graph, "changed:agent:CL:repo:repo-docs");
    assert_eq!((docs.kind, docs.count), (EdgeKind::Changed, 2));
    assert_eq!(docs.label.as_deref(), Some("index.md"));
    assert_eq!(
        edge(&graph, "changed:agent:S:repo:repo-api")
            .label
            .as_deref(),
        Some("src/b.rs")
    );
    assert_eq!(
        edge(&graph, "changed:user:repo:repo-api").label.as_deref(),
        Some("README.md")
    );

    assert!(matches!(
        store.graph("01ARZ3NDEKTSV4RRFFQ69G5FAV", None).await,
        Err(Error::NotFound(_))
    ));
}

#[tokio::test]
async fn a_graph_in_the_past_holds_only_what_had_happened_by_then() {
    let dir = TempDir::new().unwrap();
    let store = open(&dir).await;
    let scene = scene(&store).await;
    let at = |moment: usize| store.graph(&scene.root, Some(scene.moments[moment]));
    let status_of = |graph: &Graph, id: &str| {
        let node = graph.nodes.iter().find(|node| node.id == id).unwrap();
        (node.agent.as_ref().unwrap().status, node.session_status)
    };

    // The lead made its first change; nobody else exists yet.
    let first = at(0).await.unwrap();
    assert_eq!(first.at, scene.moments[0]);
    assert_eq!(
        node_ids(&first),
        ["user", "agent:L", "repo:repo-api", "repo:repo-docs"]
    );
    assert_eq!(edge_ids(&first), ["changed:agent:L:repo:repo-api"]);
    let running = (AgentStatus::Running, Some(SessionStatus::Running));
    assert_eq!(status_of(&first, "agent:L"), running);
    // Read-only then: the child that writes to it comes later.
    let docs = first
        .nodes
        .iter()
        .find(|node| node.id == "repo:repo-docs")
        .unwrap();
    assert_eq!(docs.repo_mode, Some(RepoMode::Read));

    // The subagent came and went.
    let second = at(1).await.unwrap();
    assert_eq!(node_ids(&second)[..3], ["user", "agent:L", "agent:S"]);
    assert_eq!(status_of(&second, "agent:S"), (AgentStatus::Done, None));
    assert_eq!(
        edge_ids(&second),
        [
            "changed:agent:L:repo:repo-api",
            "changed:agent:S:repo:repo-api",
            "spawned:agent:L:agent:S"
        ]
    );

    // The brief is sent, but the child's agent has not started: an edge
    // needs both its ends.
    let third = at(2).await.unwrap();
    assert_eq!(node_ids(&third), node_ids(&second));
    assert_eq!(edge_ids(&third), edge_ids(&second));

    // Now it has, and the dispatch shows; its session is running.
    let fourth = at(3).await.unwrap();
    assert!(node_ids(&fourth).contains(&"agent:CL"));
    assert!(edge_ids(&fourth).contains(&"dispatched:agent:L:agent:CL"));
    assert_eq!(status_of(&fourth, "agent:CL"), running);
    assert_eq!(status_of(&fourth, "agent:L"), running);
    assert!(
        !edge_ids(&fourth)
            .iter()
            .any(|id| id.starts_with("message:"))
    );
    let docs = fourth
        .nodes
        .iter()
        .find(|node| node.id == "repo:repo-docs")
        .unwrap();
    assert_eq!(docs.repo_mode, Some(RepoMode::Write));
    assert_eq!((fourth.from_ts, fourth.to_ts), (first.from_ts, first.to_ts));

    // The newest moment is the present; outside the tree's range `at` clamps.
    let now = store.graph(&scene.root, None).await.unwrap();
    assert_eq!(at(4).await.unwrap(), now);
    assert_eq!(store.graph(&scene.root, Some(i64::MAX)).await.unwrap(), now);
    let earliest = store.graph(&scene.root, Some(now.from_ts)).await.unwrap();
    for before in [0, -5, now.from_ts - 1] {
        let clamped = store.graph(&scene.root, Some(before)).await.unwrap();
        assert_eq!(clamped.at, now.from_ts);
        assert_eq!(clamped, earliest);
    }
    // At the very start there is the user, and whatever the first
    // millisecond already held.
    assert_eq!(earliest.nodes[0].id, "user");
    assert!(earliest.edges.is_empty());
}

/// An arrow's id, kind, origin, target and label.
type ArrowShape<'a> = (
    &'a str,
    EdgeKind,
    Option<&'a str>,
    Option<&'a str>,
    Option<&'a str>,
);

fn lane_ids(timeline: &Timeline) -> Vec<&str> {
    timeline
        .lanes
        .iter()
        .map(|lane| lane.agent.id.as_str())
        .collect()
}

fn spans<'a>(timeline: &'a Timeline, agent: &str) -> &'a [TimelineSpan] {
    let lane = timeline.lanes.iter().find(|lane| lane.agent.id == agent);
    &lane.unwrap_or_else(|| panic!("no lane of {agent}")).spans
}

fn span_shapes(spans: &[TimelineSpan]) -> Vec<(SpanKind, &str, Option<ItemStatus>, bool)> {
    spans
        .iter()
        .map(|span| {
            (
                span.kind,
                span.title.as_str(),
                span.status,
                span.end.is_some(),
            )
        })
        .collect()
}

#[tokio::test]
async fn the_timeline_has_a_lane_per_agent_spans_that_nest_and_arrows_between_lanes() {
    let dir = TempDir::new().unwrap();
    let store = open(&dir).await;
    let scene = scene(&store).await;
    let timeline = store.timeline(&scene.child).await.unwrap();
    assert_eq!(store.timeline(&scene.root).await.unwrap(), timeline);
    assert_eq!(timeline.root_session_id, scene.root);
    let graph = store.graph(&scene.root, None).await.unwrap();
    assert_eq!(
        (timeline.from_ts, timeline.to_ts),
        (graph.from_ts, graph.to_ts)
    );

    // A parent before its children, siblings by start time.
    assert_eq!(lane_ids(&timeline), ["L", "S", "CL"]);
    let parents: Vec<Option<&str>> = timeline
        .lanes
        .iter()
        .map(|lane| lane.parent_id.as_deref())
        .collect();
    assert_eq!(parents, [Some("user"), Some("agent:L"), Some("agent:L")]);
    assert_eq!(timeline.lanes[2].session_id, scene.child);
    assert_eq!(timeline.lanes[1].session_id, scene.root);

    let lead = spans(&timeline, "L");
    assert_eq!(
        span_shapes(lead),
        [
            (SpanKind::Turn, "message 1", None, true),
            (
                SpanKind::Tool,
                "src/a.rs",
                Some(ItemStatus::Completed),
                true
            ),
            (
                SpanKind::Tool,
                "Explore the code",
                Some(ItemStatus::Completed),
                true
            ),
            (SpanKind::Waiting, "Waiting for an answer", None, true),
        ]
    );
    // A turn runs from the input that started it to the end of the turn.
    let turn = &lead[0];
    assert_eq!(turn.start, scene.prompt.ts);
    assert_eq!(turn.end, Some(scene.lead_idle.ts));
    assert_eq!(lead[1].tool_kind, Some(ToolKind::Edit));
    assert_eq!((turn.tool_kind, turn.status), (None, None));
    for lane in &timeline.lanes {
        let spans = &lane.spans;
        assert!(spans.is_sorted_by_key(|span| span.start));
        let turns: Vec<&TimelineSpan> = spans
            .iter()
            .filter(|span| span.kind == SpanKind::Turn)
            .collect();
        for span in spans.iter().filter(|span| span.kind != SpanKind::Turn) {
            let end = span.end.unwrap();
            assert!(end > span.start, "{} is empty", span.title);
            // Tool and waiting spans lie inside turn spans.
            assert!(
                turns
                    .iter()
                    .any(|turn| turn.start <= span.start && end <= turn.end.unwrap()),
                "{} is outside every turn",
                span.title
            );
        }
        let ids: HashSet<&str> = spans.iter().map(|span| span.id.as_str()).collect();
        assert_eq!(ids.len(), spans.len());
    }

    // A subagent's one turn is its whole life, named by what it was asked.
    let sub = spans(&timeline, "S");
    assert_eq!(
        span_shapes(sub),
        [
            (SpanKind::Turn, "Explore the code", None, true),
            (SpanKind::Tool, "src/b.rs", Some(ItemStatus::Failed), true),
        ]
    );
    assert!(lead[2].start <= sub[0].start && sub[0].end.unwrap() <= lead[2].end.unwrap());
    // A child's first turn starts with its brief.
    let child = spans(&timeline, "CL");
    assert_eq!(
        span_shapes(child),
        [(SpanKind::Turn, "Write the docs", None, true)]
    );
    assert_eq!(child[0].start, scene.brief.ts);

    let arrows: Vec<ArrowShape<'_>> = timeline
        .arrows
        .iter()
        .map(|arrow| {
            (
                arrow.id.as_str(),
                arrow.kind,
                arrow.from_agent_id.as_deref(),
                arrow.to_agent_id.as_deref(),
                arrow.label.as_deref(),
            )
        })
        .collect();
    assert!(timeline.arrows.is_sorted_by_key(|arrow| arrow.ts));
    let cut: String = LONG_NOTE.chars().take(79).chain(['…']).collect();
    assert_eq!(
        arrows,
        [
            (
                "spawned:S",
                EdgeKind::Spawned,
                Some("L"),
                Some("S"),
                Some("Explore the code")
            ),
            (
                "message:m-dispatch",
                EdgeKind::Dispatched,
                Some("L"),
                Some("CL"),
                Some("Write the docs")
            ),
            (
                "message:m-up",
                EdgeKind::Message,
                Some("CL"),
                Some("L"),
                Some("Half way")
            ),
            (
                "message:m-user",
                EdgeKind::Message,
                Some("L"),
                None,
                Some("FYI")
            ),
            (
                "message:m-down-1",
                EdgeKind::Message,
                Some("L"),
                Some("CL"),
                Some("First note")
            ),
            (
                "message:m-down-2",
                EdgeKind::Message,
                Some("L"),
                Some("CL"),
                Some(cut.as_str())
            ),
            (
                "message:m-report",
                EdgeKind::Report,
                Some("CL"),
                Some("L"),
                Some("Done.")
            ),
        ]
    );
    let sent = timeline.arrows[1].ts;
    assert!(sent > scene.moments[1] && sent <= scene.moments[2]);

    assert!(matches!(
        store.timeline("01ARZ3NDEKTSV4RRFFQ69G5FAV").await,
        Err(Error::NotFound(_))
    ));
}

#[tokio::test]
async fn open_spans_have_no_end_and_a_queued_input_starts_its_turn_where_the_last_one_ended() {
    let dir = TempDir::new().unwrap();
    let store = open(&dir).await;
    let id = store.create_session(new_session("p")).await.unwrap().id;
    let s = id.as_str();
    let first = add(&store, s, message(1)).await;
    add(&store, s, status(SessionStatus::Running)).await;
    // The setup command of a repo: nobody's tool call, so in nobody's lane.
    let setup = tool(
        "setup-1",
        ToolKind::Execute,
        "make deps",
        ItemStatus::Running,
    );
    add(&store, s, EventDraft::new(started(setup))).await;
    // Nothing to show before an agent exists.
    let empty = store.timeline(s).await.unwrap();
    assert!(empty.lanes.is_empty() && empty.arrows.is_empty());
    assert_eq!(store.graph(s, None).await.unwrap().nodes.len(), 1);

    let lead = EventDraft::new(spawned(agent("L", s))).parent(Some(first.id.clone()));
    add(&store, s, lead).await;
    let by_lead = |body| EventDraft::new(body).agent("L");
    let run = tool("i1", ToolKind::Execute, "cargo test", ItemStatus::Running);
    add(&store, s, by_lead(started(run))).await;
    let asked = EventDraft::new(EventBody::SessionStatus {
        status: SessionStatus::Waiting,
        reason: Some("permission".to_owned()),
    });
    add(&store, s, asked).await;
    // A message sent while the turn runs waits for it.
    let queued = add(&store, s, message(2)).await;

    let open_now = store.timeline(s).await.unwrap();
    assert_eq!(
        span_shapes(spans(&open_now, "L")),
        [
            (SpanKind::Turn, "message 1", None, false),
            (
                SpanKind::Tool,
                "cargo test",
                Some(ItemStatus::Running),
                false
            ),
            (SpanKind::Waiting, "Waiting for permission", None, false),
        ]
    );

    tick().await;
    add(&store, s, status(SessionStatus::Running)).await;
    // The turn ends with a call the agent never completed: it ends with it.
    let ended = add(&store, s, by_lead(agent_status(AgentStatus::Idle))).await;
    let next = by_lead(agent_status(AgentStatus::Running)).parent(Some(queued.id.clone()));
    add(&store, s, next).await;
    tick().await;
    let timeline = store.timeline(s).await.unwrap();
    let lead = spans(&timeline, "L");
    assert_eq!(
        span_shapes(lead),
        [
            (SpanKind::Turn, "message 1", None, true),
            (SpanKind::Tool, "cargo test", Some(ItemStatus::Failed), true),
            (SpanKind::Waiting, "Waiting for permission", None, true),
            (SpanKind::Turn, "message 2", None, false),
        ]
    );
    assert_eq!(lead[0].end, Some(ended.ts));
    assert_eq!(lead[1].end, Some(ended.ts));
    // Not where the message was sent: the agent was busy until then.
    assert!(queued.ts < ended.ts);
    assert_eq!(lead[3].start, ended.ts);
    assert!(lead[3].id.starts_with("turn:"));
}

#[tokio::test]
async fn a_starting_agent_keeps_its_turn_and_a_wait_without_a_reason_is_plain_waiting() {
    let dir = TempDir::new().unwrap();
    let store = open(&dir).await;
    let id = store.create_session(new_session("w")).await.unwrap().id;
    let s = id.as_str();
    let first = add(&store, s, message(1)).await;
    let lead = EventDraft::new(spawned(agent("L", s))).parent(Some(first.id.clone()));
    add(&store, s, lead).await;
    let starting = EventDraft::new(agent_status(AgentStatus::Starting)).agent("L");
    add(&store, s, starting).await;
    let waiting = EventDraft::new(EventBody::SessionStatus {
        status: SessionStatus::Waiting,
        reason: None,
    });
    add(&store, s, waiting).await;

    let timeline = store.timeline(s).await.unwrap();
    assert_eq!(
        span_shapes(spans(&timeline, "L")),
        [
            (SpanKind::Turn, "message 1", None, false),
            (SpanKind::Waiting, "Waiting", None, false),
        ]
    );
}

/// Tool calls per session of the large tree.
const TOOL_CALLS: usize = 21;

/// A tree of 20 sessions and 5,000 events, shaped like real ones: turns of
/// streamed text, tool calls, file changes, a subagent and messages.
async fn large_tree(store: &Store) -> String {
    let root = store.create_session(new_session("root")).await.unwrap().id;
    let mut sessions = vec![root.clone()];
    for index in 1..20 {
        let child = NewSession {
            dispatch: Some(Dispatch {
                parent_session_id: root.clone(),
                root_session_id: root.clone(),
                agent_id: "lead-0".to_owned(),
                lead_agent_id: format!("lead-{index}"),
                message_id: format!("dispatch-{index}"),
                start_points: BTreeMap::new(),
            }),
            ..new_session(&format!("child {index}"))
        };
        sessions.push(store.create_session(child).await.unwrap().id);
    }
    for (index, session) in sessions.iter().enumerate() {
        let s = session.as_str();
        let lead = format!("lead-{index}");
        let sub = format!("sub-{index}");
        let by_lead = |body| EventDraft::new(body).agent(lead.clone());
        add(store, s, status(SessionStatus::Queued)).await;
        let prompt = match index {
            0 => add(store, s, message(0)).await,
            _ => {
                let id = format!("dispatch-{index}");
                let from = (root.as_str(), Some("lead-0"));
                send(
                    store,
                    letter(&id, MessageKind::Dispatch, from, (s, Some(&lead)), "do it"),
                )
                .await
            }
        };
        add(store, s, status(SessionStatus::Running)).await;
        let attached = format!("{s}-api");
        add(
            store,
            s,
            EventDraft::new(repo(&attached, s, API, RepoMode::Write)),
        )
        .await;
        add(
            store,
            s,
            EventDraft::new(spawned(agent(&lead, s))).parent(Some(prompt.id.clone())),
        )
        .await;
        let task = tool("task", ToolKind::Task, "Look around", ItemStatus::Running);
        let call = add(store, s, by_lead(started(task.clone()))).await;
        let spawn = spawned(subagent(&sub, s, &lead, "explorer"));
        add(
            store,
            s,
            EventDraft::new(spawn).parent(Some(call.id.clone())),
        )
        .await;
        add(
            store,
            s,
            EventDraft::new(agent_status(AgentStatus::Done)).agent(sub.clone()),
        )
        .await;
        add(
            store,
            s,
            by_lead(completed(Item {
                status: ItemStatus::Completed,
                ..task
            })),
        )
        .await;
        // Twelve events a tool call: with the dozen around them, over 250
        // a session.
        for step in 1..=TOOL_CALLS {
            let id = format!("item-{step}");
            let edit = tool(
                &id,
                ToolKind::Edit,
                &format!("src/file{step}.rs"),
                ItemStatus::Running,
            );
            add(store, s, by_lead(started(edit.clone()))).await;
            for chunk in 0..9 {
                let delta = EventBody::ItemDelta {
                    item_id: id.clone(),
                    delta: calin_proto::ItemDelta::Output {
                        text: format!("chunk {chunk}\n"),
                    },
                };
                add(store, s, by_lead(delta)).await;
            }
            add(
                store,
                s,
                by_lead(completed(Item {
                    status: ItemStatus::Completed,
                    ..edit
                })),
            )
            .await;
            add(
                store,
                s,
                by_lead(changed(&attached, &format!("src/file{step}.rs"))),
            )
            .await;
        }
        add(store, s, by_lead(agent_status(AgentStatus::Idle))).await;
        add(store, s, status(SessionStatus::Review)).await;
        if index > 0 {
            let id = format!("report-{index}");
            let to = (root.as_str(), Some("lead-0"));
            send(
                store,
                letter(&id, MessageKind::Report, (s, Some(&lead)), to, "done"),
            )
            .await;
        }
    }
    root
}

#[tokio::test(flavor = "multi_thread", worker_threads = 2)]
async fn the_graph_and_the_timeline_of_a_large_tree_are_read_quickly() {
    let dir = TempDir::new().unwrap();
    let store = open(&dir).await;
    let root = large_tree(&store).await;
    let sessions = store.sessions().await.unwrap();
    let events: u64 = sessions.iter().map(|session| session.head_seq).sum();
    assert_eq!(sessions.len(), 20);
    assert!(events >= 5_000, "only {events} events");

    let graph = store.graph(&root, None).await.unwrap();
    // The user, 20 leads, 20 subagents and the one repo they all share.
    assert_eq!(graph.nodes.len(), 42);
    assert_eq!(graph.edges.len(), 20 + 19 + 19 + 20);
    let changed = graph
        .edges
        .iter()
        .filter(|edge| edge.kind == EdgeKind::Changed);
    assert_eq!(
        changed.map(|edge| edge.count).sum::<u32>(),
        20 * TOOL_CALLS as u32
    );
    let timeline = store.timeline(&root).await.unwrap();
    assert_eq!(timeline.lanes.len(), 40);
    assert_eq!(timeline.arrows.len(), 20 + 19 + 19);
    let spans: usize = timeline.lanes.iter().map(|lane| lane.spans.len()).sum();
    // Per session: the lead's turn, its calls and the one that ran the
    // subagent, and the subagent's turn.
    assert_eq!(spans, 20 * (2 + TOOL_CALLS) + 20);

    // The target is 50 ms a request (the "Graph and timeline" task of M3).
    // The bound here is ten times that, so that only a change of order (a
    // scan per event, a log read per request) fails it, not a slow machine.
    let middle = (graph.from_ts + graph.to_ts) / 2;
    let rounds = 10;
    let started = Instant::now();
    for _ in 0..rounds {
        store.graph(&root, None).await.unwrap();
        store.graph(&root, Some(middle)).await.unwrap();
    }
    let per_graph = started.elapsed() / (2 * rounds);
    let started = Instant::now();
    for _ in 0..rounds {
        store.timeline(&root).await.unwrap();
    }
    let per_timeline = started.elapsed() / rounds;
    println!(
        "graph: {per_graph:?} a request, timeline: {per_timeline:?} a request, over {events} events"
    );
    let bound = Duration::from_millis(500);
    assert!(per_graph < bound, "a graph took {per_graph:?}");
    assert!(per_timeline < bound, "a timeline took {per_timeline:?}");
}

#[tokio::test]
async fn the_views_are_the_same_after_the_index_is_rebuilt_from_the_logs() {
    let dir = TempDir::new().unwrap();
    let store = open(&dir).await;
    let scene = scene(&store).await;
    let mut before = Vec::new();
    for moment in scene.moments {
        before.push(store.graph(&scene.root, Some(moment)).await.unwrap());
    }
    before.push(store.graph(&scene.child, None).await.unwrap());
    let timeline = store.timeline(&scene.root).await.unwrap();
    assert!(store.open_questions(None).await.unwrap().is_empty());
    store.close().await;

    // The index is gone: everything comes back from the logs.
    for name in ["calin.db", "calin.db-wal", "calin.db-shm"] {
        let _ = std::fs::remove_file(dir.path().join(name));
    }
    let store = open(&dir).await;
    let mut after = Vec::new();
    for moment in scene.moments {
        after.push(store.graph(&scene.root, Some(moment)).await.unwrap());
    }
    after.push(store.graph(&scene.child, None).await.unwrap());
    assert_eq!(after, before);
    assert_eq!(store.timeline(&scene.root).await.unwrap(), timeline);
    assert_eq!(store.timeline(&scene.child).await.unwrap(), timeline);
    // The child is still a child.
    let child = store.session(&scene.child).await.unwrap().session;
    assert_eq!(child.parent_session_id.as_ref(), Some(&scene.root));
    assert_eq!(child.root_session_id, scene.root);
    let setup = store.setup(&scene.child).await.unwrap();
    assert_eq!(setup.dispatch.unwrap().lead_agent_id, "CL");
}

#[tokio::test]
async fn questions_are_projected_as_open_until_they_are_answered() {
    let dir = TempDir::new().unwrap();
    let store = open(&dir).await;
    let id = store.create_session(new_session("p")).await.unwrap().id;
    let question = calin_proto::Question {
        id: "q1".to_owned(),
        text: "Which color?".to_owned(),
        options: vec!["blue".to_owned()],
        gate: false,
    };
    let asked = EventDraft::new(EventBody::QuestionAsked { question }).agent("L");
    let asked = add(&store, &id, asked).await;
    assert_eq!(
        store.question_answered(&id, "q1").await.unwrap(),
        Some(false)
    );
    assert_eq!(store.question_answered(&id, "q2").await.unwrap(), None);
    let open_now = store.open_questions(Some(&id)).await.unwrap();
    assert_eq!(
        open_now,
        [OpenQuestion {
            session_id: id.clone(),
            question_id: "q1".to_owned(),
            agent_id: Some("L".to_owned()),
            event_id: asked.id.clone(),
        }]
    );
    assert_eq!(store.open_questions(None).await.unwrap(), open_now);

    let answered = EventBody::QuestionAnswered {
        question_id: "q1".to_owned(),
        answer: "blue".to_owned(),
        by: DecisionSource::User,
    };
    add(&store, &id, EventDraft::new(answered).agent("L")).await;
    assert_eq!(
        store.question_answered(&id, "q1").await.unwrap(),
        Some(true)
    );
    assert!(store.open_questions(None).await.unwrap().is_empty());
}

fn lead_activity(team: &[calin_proto::TeamMember], session_id: &str) -> calin_proto::AgentActivity {
    let member = team.iter().find(|m| m.session_id == session_id).unwrap();
    member.activity.clone().expect("the lead has an activity")
}

#[tokio::test]
async fn an_agent_activity_has_its_open_tools_its_last_output_and_the_sessions_it_waits_for() {
    let dir = TempDir::new().unwrap();
    let store = open(&dir).await;
    let root = store.create_session(new_session("plan")).await.unwrap().id;
    let r = root.as_str();
    let first = add(&store, r, message(1)).await;
    add(&store, r, status(SessionStatus::Running)).await;
    let lead = EventDraft::new(spawned(agent("L", r))).parent(Some(first.id.clone()));
    add(&store, r, lead).await;
    let by_lead = |body| EventDraft::new(body).agent("L");

    // Two open calls: the oldest one shows, with how many are open.
    let long_title = "x".repeat(300);
    let test = tool("i1", ToolKind::Execute, "cargo test", ItemStatus::Running);
    let test_event = add(&store, r, by_lead(started(test.clone()))).await;
    tick().await;
    let long = tool("i2", ToolKind::Search, &long_title, ItemStatus::Running);
    let last = add(&store, r, by_lead(started(long))).await;
    let team = store.team(r).await.unwrap();
    let activity = lead_activity(&team, r);
    let running = activity.running.clone().unwrap();
    assert_eq!(
        (running.kind, running.title.as_str(), running.started_at),
        (ToolKind::Execute, "cargo test", test_event.ts)
    );
    assert_eq!(activity.open_tools, 2);
    assert_eq!(activity.last_output_at, Some(last.ts));
    assert_eq!(activity.turn_started_at, Some(first.ts));
    assert!(activity.waiting_for.is_empty());

    // The oldest ends: the next one shows, its title cut.
    tick().await;
    let done = Item {
        status: ItemStatus::Completed,
        ..test
    };
    let ended = add(&store, r, by_lead(completed(done))).await;
    let activity = lead_activity(&store.team(r).await.unwrap(), r);
    assert_eq!(activity.open_tools, 1);
    let running = activity.running.unwrap();
    assert_eq!(running.kind, ToolKind::Search);
    assert!(running.title.chars().count() <= 121, "{}", running.title);
    assert_eq!(activity.last_output_at, Some(ended.ts));

    // The graph carries the same thing on the agent's node.
    let graph = store.graph(r, None).await.unwrap();
    let node = graph.nodes.iter().find(|n| n.id == "agent:L").unwrap();
    assert_eq!(node.activity.as_ref().unwrap().open_tools, 1);

    // A child session is dispatched while the lead works: no waiting yet.
    let child = store
        .create_session(NewSession {
            title: "Write the docs".to_owned(),
            role: Some("coder".to_owned()),
            dispatch: Some(Dispatch {
                parent_session_id: root.clone(),
                root_session_id: root.clone(),
                agent_id: "L".to_owned(),
                lead_agent_id: "CL".to_owned(),
                message_id: "m-dispatch".to_owned(),
                start_points: BTreeMap::new(),
            }),
            ..new_session("Write the docs")
        })
        .await
        .unwrap()
        .id;
    add(&store, &child, status(SessionStatus::Running)).await;
    let team = store.team(r).await.unwrap();
    assert!(lead_activity(&team, r).waiting_for.is_empty());

    // The lead's turn ends: it waits for the running child.
    tick().await;
    add(&store, r, by_lead(agent_status(AgentStatus::Idle))).await;
    add(&store, r, status(SessionStatus::Review)).await;
    let team = store.team(r).await.unwrap();
    let activity = lead_activity(&team, r);
    assert_eq!(activity.open_tools, 0);
    assert_eq!(activity.turn_started_at, None);
    let waiting: Vec<_> = activity
        .waiting_for
        .iter()
        .map(|w| (w.session_id.as_str(), w.role.as_deref(), w.title.as_str()))
        .collect();
    assert_eq!(waiting, [(child.as_str(), Some("coder"), "Write the docs")]);

    // The child reached its own end: nothing is left to wait for.
    add(&store, &child, status(SessionStatus::Review)).await;
    let team = store.team(r).await.unwrap();
    assert!(lead_activity(&team, r).waiting_for.is_empty());

    // A graph in the past says nothing about what happens now.
    let past = store.graph(r, Some(first.ts)).await.unwrap();
    assert!(past.nodes.iter().all(|n| n.activity.is_none()));
}

#[tokio::test]
async fn a_failure_and_the_end_of_a_turn_are_dated_and_survive_a_reindex() {
    let dir = TempDir::new().unwrap();
    let store = open(&dir).await;
    let root = store.create_session(new_session("plan")).await.unwrap();
    let r = root.id.as_str();
    let turns_to = async |id: &str, status| {
        tick().await;
        add(&store, r, EventDraft::new(agent_status(status)).agent(id)).await
    };
    add(&store, r, status(SessionStatus::Running)).await;
    add(&store, r, EventDraft::new(spawned(agent("L", r)))).await;
    for id in ["cmd", "retried"] {
        let shell = spawned(subagent(id, r, "L", "shell"));
        add(&store, r, EventDraft::new(shell)).await;
    }
    let child = store.create_session(new_child(&root)).await.unwrap().id;
    add(&store, &child, status(SessionStatus::Running)).await;
    let team = store.team(r).await.unwrap();
    assert_eq!(lead_activity(&team, r).last_turn_ended_at, None);
    assert!(team.iter().all(|member| member.failed_at.is_none()));

    // A command has no output: only its own end says when it failed.
    let ended = turns_to("L", AgentStatus::Idle).await;
    let command_failed = turns_to("cmd", AgentStatus::Failed).await;
    turns_to("retried", AgentStatus::Failed).await;
    turns_to("retried", AgentStatus::Running).await;
    let child_failed = add(&store, &child, status(SessionStatus::Failed)).await;
    // The next turn runs: the last one that ended is still the first.
    turns_to("L", AgentStatus::Running).await;

    let check = async |store: &Store| {
        let team = store.team(r).await.unwrap();
        let lead = lead_activity(&team, r);
        assert_eq!(lead.last_turn_ended_at, Some(ended.ts));
        assert!(lead.turn_started_at.is_some());
        assert_eq!(lead.failed_at, None);
        let failed_at = |id: &str| team.iter().find(|m| m.session_id == id).unwrap().failed_at;
        assert_eq!(failed_at(r), None);
        assert_eq!(failed_at(&child), Some(child_failed.ts));
        let graph = store.graph(r, None).await.unwrap();
        let activity = |id: &str| {
            let node = graph.nodes.iter().find(|node| node.id == id).unwrap();
            node.activity.clone().unwrap()
        };
        let command = activity("agent:cmd");
        assert_eq!(command.failed_at, Some(command_failed.ts));
        assert_eq!(command.last_turn_ended_at, Some(command_failed.ts));
        assert_eq!(activity("agent:retried").failed_at, None);
    };
    check(&store).await;
    store.close().await;
    std::fs::remove_file(store.home().db_path()).unwrap();
    let store = open(&dir).await;
    check(&store).await;

    // Continued, the child has no failure any more.
    add(&store, &child, status(SessionStatus::Running)).await;
    let team = store.team(r).await.unwrap();
    assert!(team.iter().all(|member| member.failed_at.is_none()));
}
