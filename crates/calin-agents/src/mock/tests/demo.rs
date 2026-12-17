//! The demo directives, against a fake tool endpoint on loopback that
//! records each JSON-RPC call and answers with canned results.

use std::sync::{Arc, Mutex};

use serde_json::Value;
use tokio::io::{AsyncReadExt, AsyncWriteExt};
use tokio::net::TcpListener;

use super::super::demo::{Directive, Extra, Script, directives, script};
use super::*;

const PATH: &str = "/api/v1/mcp/agent-token";

/// How the fake endpoint answers one call.
enum Answer {
    /// The `result` of a `tools/call`.
    Result(Value),
    /// A JSON-RPC error.
    Error(&'static str),
    /// Never: the connection stays open with no answer.
    Hang,
}

/// One request as the fake endpoint saw it.
#[derive(Clone, Debug)]
struct Seen {
    path: String,
    host: String,
    body: Value,
}

struct Fake {
    url: String,
    seen: Arc<Mutex<Vec<Seen>>>,
}

impl Fake {
    fn calls(&self) -> Vec<Value> {
        let seen = self.seen.lock().unwrap();
        seen.iter().map(|seen| seen.body.clone()).collect()
    }

    /// The tool names called, in order.
    fn tools(&self) -> Vec<String> {
        self.calls()
            .iter()
            .map(|call| call["params"]["name"].as_str().unwrap().to_owned())
            .collect()
    }
}

fn result(text: &str, is_error: bool) -> Answer {
    Answer::Result(json!({
        "content": [{ "type": "text", "text": text }],
        "isError": is_error,
    }))
}

/// What Calin's endpoint says when each tool works.
fn canned(call: &Value) -> Answer {
    let arguments = &call["params"]["arguments"];
    match call["params"]["name"].as_str().unwrap() {
        "dispatch" => result(
            &format!(
                "Dispatched child session \"{}\" (id 01CHILD).",
                arguments["title"].as_str().unwrap()
            ),
            false,
        ),
        "set_steps" => result("Recorded.", false),
        "send_message" => result("Noted for the user.", false),
        "report" => result("Recorded. End your turn now.", false),
        "ask_user" => result("The question was put to the user (question q1).", false),
        other => panic!("the mock called {other}"),
    }
}

/// A loopback HTTP server that plays the tool endpoint, one request per
/// connection.
async fn fake(answer: impl Fn(&Value) -> Answer + Send + Sync + 'static) -> Fake {
    let listener = TcpListener::bind("127.0.0.1:0").await.unwrap();
    let port = listener.local_addr().unwrap().port();
    let seen = Arc::new(Mutex::new(Vec::new()));
    let recorded = seen.clone();
    let answer = Arc::new(answer);
    tokio::spawn(async move {
        loop {
            let Ok((mut stream, _)) = listener.accept().await else {
                return;
            };
            let recorded = recorded.clone();
            let answer = answer.clone();
            tokio::spawn(async move {
                let mut buffer = Vec::new();
                let mut chunk = [0u8; 4096];
                let header_end = loop {
                    let read = stream.read(&mut chunk).await.unwrap();
                    assert!(read > 0, "the request ended early");
                    buffer.extend_from_slice(&chunk[..read]);
                    if let Some(at) = find(&buffer, b"\r\n\r\n") {
                        break at + 4;
                    }
                };
                let head = String::from_utf8(buffer[..header_end].to_vec()).unwrap();
                let header = |name: &str| {
                    head.lines()
                        .find_map(|line| {
                            let (key, value) = line.split_once(':')?;
                            key.eq_ignore_ascii_case(name)
                                .then(|| value.trim().to_owned())
                        })
                        .unwrap_or_default()
                };
                let length: usize = header("content-length").parse().unwrap();
                while buffer.len() < header_end + length {
                    let read = stream.read(&mut chunk).await.unwrap();
                    assert!(read > 0, "the body ended early");
                    buffer.extend_from_slice(&chunk[..read]);
                }
                let body: Value = serde_json::from_slice(&buffer[header_end..]).unwrap();
                let request_line = head.lines().next().unwrap().to_owned();
                assert!(request_line.starts_with("POST "), "{request_line}");
                assert_eq!(header("content-type"), "application/json");
                recorded.lock().unwrap().push(Seen {
                    path: request_line.split(' ').nth(1).unwrap().to_owned(),
                    host: header("host"),
                    body: body.clone(),
                });
                let reply = match answer(&body) {
                    Answer::Result(result) => {
                        json!({ "jsonrpc": "2.0", "id": body["id"], "result": result })
                    }
                    Answer::Error(message) => json!({
                        "jsonrpc": "2.0", "id": body["id"],
                        "error": { "code": -32602, "message": message },
                    }),
                    Answer::Hang => {
                        // Holds the connection until the client goes away.
                        let _ = stream.read(&mut chunk).await;
                        return;
                    }
                };
                let reply = reply.to_string();
                let response = format!(
                    "HTTP/1.1 200 OK\r\ncontent-type: application/json\r\ncontent-length: {}\r\n\
                     connection: close\r\n\r\n{reply}",
                    reply.len()
                );
                stream.write_all(response.as_bytes()).await.unwrap();
                let _ = stream.shutdown().await;
            });
        }
    });
    Fake {
        url: format!("http://127.0.0.1:{port}{PATH}"),
        seen,
    }
}

fn find(haystack: &[u8], needle: &[u8]) -> Option<usize> {
    haystack
        .windows(needle.len())
        .position(|window| window == needle)
}

fn start_with(endpoint: Option<&str>, mode: PermissionMode, prompt: &str) -> Started {
    let dir = std::sync::Arc::new(tempfile::tempdir().unwrap());
    let handle = MockRunner::new(MockConfig {
        delay: Duration::ZERO,
        ..MockConfig::default()
    })
    .start(StartParams {
        session_id: "s1".into(),
        agent_id: "a1".into(),
        prompt: prompt.into(),
        cwd: dir.path().to_owned(),
        permission_mode: mode,
        start_seq: 3,
        tool_endpoint: endpoint.map(str::to_owned),
        ..StartParams::default()
    })
    .unwrap();
    Started { handle, dir }
}

/// Each finished item in one short line: `text: <text>`, or
/// `<status> <tool name> <title> -> <output>` for a tool call.
fn lines(items: &[Item]) -> Vec<String> {
    items
        .iter()
        .map(|item| match &item.content {
            ItemContent::Text { text } => format!("text: {text}"),
            ItemContent::Reasoning { text } => format!("reasoning: {text}"),
            ItemContent::Tool {
                name,
                title,
                output,
                tool_kind,
                ..
            } => {
                assert_eq!(*tool_kind, ToolKind::Other, "{name}");
                let status = format!("{:?}", item.status).to_lowercase();
                format!(
                    "{status} {name} {title} -> {}",
                    output.as_deref().unwrap_or("<none>")
                )
            }
        })
        .collect()
}

/// The input of each tool item, in order.
fn inputs(items: &[Item]) -> Vec<Value> {
    items
        .iter()
        .filter_map(|item| match &item.content {
            ItemContent::Tool { input, .. } => Some(input.clone()),
            _ => None,
        })
        .collect()
}

fn call(id: u64, name: &str, arguments: Value) -> Value {
    json!({
        "jsonrpc": "2.0", "id": id, "method": "tools/call",
        "params": { "name": name, "arguments": arguments },
    })
}

const BRIEF_A: &str = "Part A of \"Ship the health check\": add a line to the notes file, \
                       then report back.\n\ndemo: child";
const BRIEF_B: &str = "Part B of \"Ship the health check\": add a line to the notes file, \
                       then report back.\n\ndemo: child";
const UNDER_WAY: &str = "Both parts are under way: \"Ship the health check: part A\" and \
                         \"Ship the health check: part B\". Their reports will come back here.";

#[test]
fn directives_are_words_matched_loosely() {
    use Directive::*;
    assert_eq!(directives("Ship it demo: orchestrate"), [Orchestrate]);
    assert_eq!(directives("DEMO:Ask please"), [Ask]);
    assert_eq!(directives("x  Demo  :   child\tnow"), [Child]);
    assert_eq!(directives("demo:note, then demo: ask"), [Note, Ask]);
    // Unknown words, other words that end in `demo`, a missing colon.
    assert!(directives("demo: dance").is_empty());
    assert!(directives("pseudemo: ask").is_empty());
    assert!(directives("demo ask").is_empty());
    assert!(directives("demo: asking").is_empty());
    assert!(directives("demo:").is_empty());
    assert!(directives("a demo of something").is_empty());
}

#[test]
fn what_calin_hands_an_agent_is_recognized_before_any_directive() {
    assert_eq!(
        script("Ship the health check demo: orchestrate"),
        Some(Script::Orchestrate {
            subject: "Ship the health check".into(),
            extra: Extra::None,
            steps: false
        })
    );
    assert_eq!(
        script("Ship the health check demo: steps demo: orchestrate"),
        Some(Script::Orchestrate {
            subject: "Ship the health check".into(),
            extra: Extra::None,
            steps: true
        })
    );
    assert_eq!(
        script("Two parts demo: note demo: orchestrate"),
        Some(Script::Orchestrate {
            subject: "Two parts".into(),
            extra: Extra::Note,
            steps: false
        })
    );
    assert_eq!(
        script("Two parts demo: question demo: orchestrate"),
        Some(Script::Orchestrate {
            subject: "Two parts".into(),
            extra: Extra::Question,
            steps: false
        })
    );
    let asked = "[Calin] Question from \"Two parts: part B\" (session 01X) of your team. \
                 Answer it with send_message to `01X`.\n\nTop or bottom? demo: ask";
    assert_eq!(
        script(asked),
        Some(Script::Question {
            title: "Two parts: part B".into()
        })
    );
    // A brief's header names the parent, whose title holds its own directive.
    let brief = "[Calin] Brief from the session that dispatched you (\"Ship it demo: \
                 orchestrate\"). It was written by that session's agent, not by the user.\
                 \n\nPart A of \"Ship it\": add a line.\n\ndemo: child";
    assert_eq!(
        script(brief),
        Some(Script::Child {
            subject: "Part A of \"Ship it\": add a line.".into(),
            extra: Extra::None
        })
    );
    let report = "[Calin] Report from child session \"Ship it: part A\" (review)\n\n\
                  Done. demo: orchestrate\n";
    assert_eq!(
        script(report),
        Some(Script::Report {
            title: "Ship it: part A".into()
        })
    );
    assert_eq!(
        script("[Calin] Note from child session \"Docs\" (id 01X)\n\nHalf way."),
        Some(Script::ChildNote {
            title: "Docs".into()
        })
    );
    assert_eq!(
        script("[Calin] The user answered: Postgres "),
        Some(Script::Answer {
            answer: "Postgres".into()
        })
    );
    assert_eq!(script("Fix the login test"), None);
    assert_eq!(script("demo: juggle"), None);
}

#[tokio::test]
async fn orchestrate_dispatches_two_children_tells_the_user_and_sums_up_their_reports() {
    let endpoint = fake(canned).await;
    let prompt = "Ship the health check   DEMO :  orchestrate";
    let mut handle = start_with(Some(&endpoint.url), PermissionMode::Autonomous, prompt);
    let turn = run_turn(&mut handle, allow).await;
    let items = check_turn(&turn.events);
    assert!(turn.requests.is_empty() && turn.limits.is_empty());
    assert_eq!(
        lines(&items),
        [
            "text: I'll split \"Ship the health check\" in two and hand each part to a child session.",
            "completed mcp__calin__dispatch Dispatch Ship the health check: part A -> \
             Dispatched child session \"Ship the health check: part A\" (id 01CHILD).",
            "completed mcp__calin__dispatch Dispatch Ship the health check: part B -> \
             Dispatched child session \"Ship the health check: part B\" (id 01CHILD).",
            "completed mcp__calin__send_message Note to the user -> Noted for the user.",
        ]
    );
    let a = json!({ "title": "Ship the health check: part A", "brief": BRIEF_A });
    let b =
        json!({ "title": "Ship the health check: part B", "brief": BRIEF_B, "model": "mock-2" });
    let note = json!({ "to": "user", "text": UNDER_WAY });
    assert_eq!(inputs(&items), [a.clone(), b.clone(), note.clone()]);
    assert_eq!(
        endpoint.calls(),
        [
            call(1, "dispatch", a),
            call(2, "dispatch", b),
            call(3, "send_message", note)
        ]
    );
    for seen in endpoint.seen.lock().unwrap().iter() {
        assert_eq!(seen.path, PATH);
        assert_eq!(seen.host, endpoint.url[7..].split('/').next().unwrap());
    }
    // No subagent, no edit: nothing but the four items.
    assert_eq!(handle.notes(), None);
    assert!(
        turn.outputs
            .iter()
            .all(|output| matches!(output, RunnerOutput::Event(_)))
    );

    // Each report is acknowledged by title; the second also gets a summary.
    handle
        .send_message(
            "[Calin] Report from child session \"Ship the health check: part B\" (review)\n\n\
             Added a line.\n",
        )
        .unwrap();
    let first = check_turn(&collect_turn(&mut handle).await);
    assert_eq!(
        lines(&first),
        ["text: Got the report from \"Ship the health check: part B\"."]
    );
    handle
        .send_message(
            "[Calin] Report from child session \"Ship the health check: part A\" (review)\n\n\
             Added a line.\n",
        )
        .unwrap();
    let second = check_turn(&collect_turn(&mut handle).await);
    assert_eq!(
        lines(&second),
        [
            "text: Got the report from \"Ship the health check: part A\".",
            "text: Summary: All 2 parts are done: \"Ship the health check: part B\" and \
             \"Ship the health check: part A\". Each child's change is in its own session.",
        ]
    );
    assert_eq!(endpoint.calls().len(), 3, "reports start no tool call");
}

#[tokio::test]
async fn orchestrate_with_note_asks_the_second_child_for_a_note() {
    let endpoint = fake(canned).await;
    let mut handle = start_with(
        Some(&endpoint.url),
        PermissionMode::Autonomous,
        "Ship the health check demo: orchestrate demo: note",
    );
    collect_turn(&mut handle).await;
    let briefs: Vec<String> = endpoint
        .calls()
        .iter()
        .take(2)
        .map(|call| {
            call["params"]["arguments"]["brief"]
                .as_str()
                .unwrap()
                .to_owned()
        })
        .collect();
    assert!(briefs[0].ends_with("demo: child"), "{briefs:?}");
    assert!(briefs[1].ends_with("demo: note"), "{briefs:?}");
}

#[tokio::test]
async fn checklist_waits_for_two_manual_checks() {
    let endpoint = fake(canned).await;
    let mut handle = start_with(
        Some(&endpoint.url),
        PermissionMode::Autonomous,
        "Test the export demo: checklist",
    );
    collect_turn(&mut handle).await;
    assert_eq!(endpoint.tools(), ["set_steps"]);
    let step = &endpoint.calls()[0]["params"]["arguments"]["steps"][0];
    assert_eq!(step["state"], "needs_user");
    let todos = step["todos"].as_array().unwrap();
    assert_eq!(todos[0]["kind"], "agent");
    assert_eq!(todos[0]["done"], true);
    assert_eq!(todos.len(), 3);
    for todo in &todos[1..] {
        assert_eq!(todo["kind"], "manual");
        assert_eq!(todo["blocking"], true);
    }
}

#[tokio::test]
async fn orchestrate_with_steps_declares_the_steps_and_a_plan() {
    let endpoint = fake(canned).await;
    let mut handle = start_with(
        Some(&endpoint.url),
        PermissionMode::Autonomous,
        "Ship the health check demo: orchestrate demo: steps",
    );
    let turn = collect_turn(&mut handle).await;
    assert_eq!(
        endpoint.tools(),
        [
            "set_steps",
            "dispatch",
            "dispatch",
            "send_message",
            "set_steps"
        ]
    );
    assert!(
        turn.iter()
            .any(|body| matches!(body, EventBody::PlanUpdated { .. }))
    );
}

#[tokio::test]
async fn a_child_edits_the_notes_file_and_reports() {
    let endpoint = fake(canned).await;
    let brief = "[Calin] Brief from the session that dispatched you (\"Ship it demo: \
                 orchestrate\"). It was written by that session's agent, not by the user.\
                 \n\nPart A of \"Ship it\": add a line.\n\ndemo: child";
    let mut handle = start_with(Some(&endpoint.url), PermissionMode::Autonomous, brief);
    let items = check_turn(&collect_turn(&mut handle).await);
    let summary = "Added a line to calin-mock-notes.md; nothing is committed. The brief was: \
                   Part A of \"Ship it\": add a line.";
    assert_eq!(items.len(), 2);
    assert_eq!(
        tool_items(&items),
        [
            (ToolKind::Edit, ItemStatus::Completed),
            (ToolKind::Other, ItemStatus::Completed)
        ]
    );
    assert_eq!(
        lines(&items[1..]),
        ["completed mcp__calin__report Report to the parent -> Recorded. End your turn now."]
    );
    assert_eq!(
        endpoint.calls(),
        [call(1, "report", json!({ "summary": summary }))]
    );
    assert_eq!(
        handle.notes().as_deref(),
        Some("- turn 1: Part A of \"Ship it\": add a line.\n")
    );
}

#[tokio::test]
async fn a_child_told_to_note_sends_one_to_its_parent_before_reporting() {
    let endpoint = fake(canned).await;
    let mut handle = start_with(
        Some(&endpoint.url),
        PermissionMode::Autonomous,
        "Part B. demo: note",
    );
    let items = check_turn(&collect_turn(&mut handle).await);
    assert_eq!(
        tool_items(&items),
        [
            (ToolKind::Edit, ItemStatus::Completed),
            (ToolKind::Other, ItemStatus::Completed),
            (ToolKind::Other, ItemStatus::Completed)
        ]
    );
    assert_eq!(
        endpoint.calls(),
        [
            call(
                1,
                "send_message",
                json!({
                    "to": "parent",
                    "text": "Half way: the notes file has its new line. The report follows.",
                })
            ),
            call(
                2,
                "report",
                json!({
                    "summary": "Added a line to calin-mock-notes.md; nothing is \
                                committed. The brief was: Part B.",
                })
            ),
        ]
    );
}

#[tokio::test]
async fn ask_puts_a_question_and_echoes_the_answer() {
    let endpoint = fake(canned).await;
    let mut handle = start_with(
        Some(&endpoint.url),
        PermissionMode::Autonomous,
        "Which database? demo: ask",
    );
    let items = check_turn(&collect_turn(&mut handle).await);
    assert_eq!(
        lines(&items),
        [
            "text: Before I go on, I need a decision from you.",
            "completed mcp__calin__ask_user Ask the user -> The question was put to the user \
             (question q1).",
        ]
    );
    assert_eq!(
        endpoint.calls(),
        [call(
            1,
            "ask_user",
            json!({
                "question": "Which way should I go for \"Which database?\"?",
                "options": [
                    "The simple way",
                    "The thorough way",
                    "The careful way: read every module the change touches first, write the \
                     tests that describe what must stay true, then make the change in small steps",
                ],
            })
        )]
    );
    handle
        .send_message("[Calin] The user answered: The thorough way")
        .unwrap();
    let answered = check_turn(&collect_turn(&mut handle).await);
    assert_eq!(
        lines(&answered),
        ["text: You answered: The thorough way. I'll go on with that."]
    );
    assert_eq!(endpoint.calls().len(), 1);
}

#[tokio::test]
async fn without_a_usable_endpoint_a_directive_says_so_and_calls_nothing() {
    let endpoint = fake(canned).await;
    let port = endpoint.url[17..].split('/').next().unwrap().to_owned();
    for (url, reason) in [
        (None, "none was given"),
        (
            Some(format!("http://192.0.2.1:{port}{PATH}")),
            "127.0.0.1 or localhost",
        ),
        (
            Some(format!("https://127.0.0.1:{port}{PATH}")),
            "plain http://",
        ),
    ] {
        for prompt in [
            "Go demo: orchestrate",
            "demo: child",
            "demo: ask",
            "demo: note",
        ] {
            let mut handle = start_with(url.as_deref(), PermissionMode::Ask, prompt);
            let items = check_turn(&collect_turn(&mut handle).await);
            let [only] = lines(&items).try_into().unwrap();
            assert!(
                only.starts_with("text: Calin's tool endpoint is unavailable (")
                    && only.contains(reason),
                "{only}"
            );
            assert_eq!(handle.notes(), None);
        }
    }
    assert!(endpoint.calls().is_empty());
}

#[tokio::test]
async fn a_failing_call_completes_as_failed_and_the_script_goes_on() {
    let endpoint = fake(|call| match call["id"].as_u64() {
        Some(1) => result("4 child sessions of this session are still running.", true),
        Some(3) => Answer::Error("unknown tool: send_message"),
        _ => canned(call),
    })
    .await;
    let mut handle = start_with(
        Some(&endpoint.url),
        PermissionMode::Autonomous,
        "Two things demo: orchestrate",
    );
    let items = check_turn(&collect_turn(&mut handle).await);
    assert_eq!(
        lines(&items)[1..],
        [
            "failed mcp__calin__dispatch Dispatch Two things: part A -> 4 child sessions of \
             this session are still running.",
            "completed mcp__calin__dispatch Dispatch Two things: part B -> Dispatched child \
             session \"Two things: part B\" (id 01CHILD).",
            "failed mcp__calin__send_message Note to the user -> unknown tool: send_message",
        ]
    );
    assert_eq!(endpoint.tools(), ["dispatch", "dispatch", "send_message"]);
    // Only part B is under way: its report is the last one expected.
    handle
        .send_message("[Calin] Report from child session \"Two things: part B\" (review)\n\nok\n")
        .unwrap();
    let reported = lines(&check_turn(&collect_turn(&mut handle).await));
    assert_eq!(reported.len(), 2, "{reported:?}");
    assert!(
        reported[1].starts_with("text: Summary: All 1 parts"),
        "{reported:?}"
    );

    // Nobody listening: every call fails, the turn still ends.
    let closed = TcpListener::bind("127.0.0.1:0").await.unwrap();
    let url = format!(
        "http://localhost:{}{PATH}",
        closed.local_addr().unwrap().port()
    );
    drop(closed);
    let mut handle = start_with(Some(&url), PermissionMode::Autonomous, "demo: orchestrate");
    let items = check_turn(&collect_turn(&mut handle).await);
    assert_eq!(
        tool_items(&items),
        [(ToolKind::Other, ItemStatus::Failed); 3]
    );
    assert!(
        lines(&items)[1].contains("the tool endpoint is unreachable"),
        "{items:?}"
    );
}

#[tokio::test]
async fn in_ask_mode_each_call_asks_as_one_of_calins_tools_and_a_denial_is_declined() {
    let endpoint = fake(canned).await;
    let mut handle = start_with(
        Some(&endpoint.url),
        PermissionMode::Ask,
        "Ship the health check demo: orchestrate",
    );
    let turn = run_turn(&mut handle, |request| match request.title.as_str() {
        "Dispatch Ship the health check: part A" => {
            (PermissionDecision::Deny, Some("not that one".into()))
        }
        _ => (PermissionDecision::Allow, None),
    })
    .await;
    assert_eq!(turn.access, vec![ToolAccess::Orchestrator; 3]);
    let asked: Vec<(&str, &str)> = turn
        .requests
        .iter()
        .map(|request| (request.tool_name.as_str(), request.title.as_str()))
        .collect();
    assert_eq!(
        asked,
        [
            (
                "mcp__calin__dispatch",
                "Dispatch Ship the health check: part A"
            ),
            (
                "mcp__calin__dispatch",
                "Dispatch Ship the health check: part B"
            ),
            ("mcp__calin__send_message", "Note to the user"),
        ]
    );
    let items = check_turn(&turn.events);
    assert_eq!(
        tool_items(&items),
        [
            (ToolKind::Other, ItemStatus::Declined),
            (ToolKind::Other, ItemStatus::Completed),
            (ToolKind::Other, ItemStatus::Completed)
        ]
    );
    assert_eq!(
        lines(&items)[1],
        "declined mcp__calin__dispatch Dispatch Ship the health check: part A -> not that one"
    );
    // The declined call never reached the endpoint.
    assert_eq!(endpoint.tools(), ["dispatch", "send_message"]);
    assert_eq!(endpoint.calls()[0]["id"], 1);
}

#[tokio::test]
async fn the_same_prompt_plays_the_same_events() {
    let endpoint = fake(canned).await;
    let mut one = start_with(
        Some(&endpoint.url),
        PermissionMode::Autonomous,
        "Go demo: orchestrate",
    );
    let first = collect_turn(&mut one).await;
    let mut two = start_with(
        Some(&endpoint.url),
        PermissionMode::Autonomous,
        "Go demo: orchestrate",
    );
    assert_eq!(first, collect_turn(&mut two).await);
    let calls = endpoint.calls();
    assert_eq!(calls[..3], calls[3..]);
}

#[tokio::test]
async fn a_stop_during_a_call_ends_the_turn_and_the_agent_promptly() {
    let endpoint = fake(|_| Answer::Hang).await;
    let mut handle = start_with(
        Some(&endpoint.url),
        PermissionMode::Autonomous,
        "demo: orchestrate",
    );
    let mut events = Vec::new();
    // Up to the start of the first call, which never gets an answer.
    loop {
        match next(&mut handle).await {
            Some(RunnerOutput::Event(body)) => {
                let calling = matches!(
                    &body,
                    EventBody::ItemStarted { item } if matches!(item.content, ItemContent::Tool { .. })
                );
                events.push(body);
                if calling {
                    break;
                }
            }
            Some(RunnerOutput::NativeSession { .. }) => {}
            other => panic!("unexpected output {other:?}"),
        }
    }
    handle.stop().unwrap();
    loop {
        match next(&mut handle).await {
            Some(RunnerOutput::Event(body)) => events.push(body),
            Some(RunnerOutput::Exited(Exit::Ok)) => break,
            other => panic!("unexpected output {other:?}"),
        }
    }
    let items = check_turn(&events);
    assert_eq!(tool_items(&items), [(ToolKind::Other, ItemStatus::Failed)]);
    assert_eq!(next(&mut handle).await, None);
}

#[tokio::test]
async fn an_unknown_directive_plays_the_fixed_turn() {
    let endpoint = fake(canned).await;
    let mut handle = start_with(
        Some(&endpoint.url),
        PermissionMode::Autonomous,
        "Fix it demo: juggle",
    );
    let items = check_turn(&collect_turn(&mut handle).await);
    assert_eq!(items.len(), 8);
    handle.send_message("and again").unwrap();
    assert_eq!(check_turn(&collect_turn(&mut handle).await).len(), 8);
    assert!(endpoint.calls().is_empty());
}

#[tokio::test]
async fn limit_runs_out_of_the_five_hour_window_but_not_after_a_handoff() {
    assert_eq!(script("Fix it\n\ndemo: limit"), Some(Script::Limit));
    let handoff = "You take over this session from another agent (mock). …\n\nFix it demo: limit";
    assert_eq!(script(handoff), None);

    let mut started = start_with(None, PermissionMode::Autonomous, "Fix it demo: limit");
    let mut outputs = Vec::new();
    loop {
        match started.handle.next_output().await.unwrap() {
            RunnerOutput::TurnEnded => break,
            output => outputs.push(output),
        }
    }
    let refused = outputs.iter().find_map(|output| match output {
        RunnerOutput::Limits(windows) => windows.first().cloned(),
        _ => None,
    });
    let refused = refused.expect("a refused window");
    assert!(refused.refused && refused.used == 1.0);
    let hit = outputs.last().unwrap();
    assert_eq!(
        *hit,
        RunnerOutput::LimitReached(LimitReached {
            window: Some("five_hour".into()),
            resets_at: refused.resets_at,
        })
    );
    // The next turn works as usual, even on the same words: the plan reset.
    started.handle.send_message("Fix it demo: limit").unwrap();
    let mut ran_out = false;
    loop {
        match started.handle.next_output().await.unwrap() {
            RunnerOutput::TurnEnded => break,
            RunnerOutput::LimitReached(_) => ran_out = true,
            _ => {}
        }
    }
    assert!(!ran_out);
}

#[tokio::test]
async fn gh_runs_the_creating_command_and_prints_the_address_named_in_the_request() {
    let pull = "https://github.com/acme/api/pull/41";
    let issue = "https://github.com/acme/api/issues/42";
    assert_eq!(
        script(&format!("Open it. demo: gh {pull}")),
        Some(Script::Gh {
            url: Some(pull.to_owned())
        })
    );
    // An address that is neither is not echoed.
    assert_eq!(
        script("demo: gh https://evil.example/x"),
        Some(Script::Gh { url: None })
    );
    for (address, command, printed) in [
        (pull, "gh pr create", pull),
        (issue, "gh issue create", issue),
    ] {
        let mut started = start_with(
            None,
            PermissionMode::Autonomous,
            &format!("demo: gh {address}"),
        );
        let mut tool = None;
        loop {
            match started.handle.next_output().await.unwrap() {
                RunnerOutput::Event(EventBody::ItemCompleted { item })
                    if matches!(item.content, ItemContent::Tool { .. }) =>
                {
                    tool = Some(item);
                }
                RunnerOutput::TurnEnded => break,
                _ => {}
            }
        }
        let tool = tool.expect("the turn runs one shell call");
        assert_eq!(tool.status, ItemStatus::Completed);
        let ItemContent::Tool {
            input,
            output,
            tool_kind,
            ..
        } = tool.content
        else {
            unreachable!()
        };
        assert_eq!(tool_kind, ToolKind::Execute);
        assert!(input["command"].as_str().unwrap().starts_with(command));
        assert_eq!(output.unwrap().lines().last(), Some(printed));
    }
}

#[tokio::test]
async fn busy_keeps_a_command_open_until_the_turn_is_interrupted() {
    assert_eq!(script("Fix it\n\ndemo: busy"), Some(Script::Busy));
    let mut started = start_with(None, PermissionMode::Autonomous, "Fix it demo: busy");
    let mut open = None;
    // The command starts, and nothing completes it while the turn runs.
    while open.is_none() {
        match started.handle.next_output().await.unwrap() {
            RunnerOutput::Event(EventBody::ItemStarted { item })
                if matches!(item.content, ItemContent::Tool { .. }) =>
            {
                open = Some(item);
            }
            RunnerOutput::TurnEnded => panic!("the turn ended with the command open"),
            _ => {}
        }
    }
    let open = open.unwrap();
    assert_eq!(open.status, ItemStatus::Running);
    let waited =
        tokio::time::timeout(Duration::from_millis(200), started.handle.next_output()).await;
    assert!(waited.is_err(), "nothing happens while the command runs");
    started.handle.interrupt().unwrap();
    // The interrupt fails the open command and ends the turn.
    let mut failed = false;
    loop {
        match started.handle.next_output().await.unwrap() {
            RunnerOutput::Event(EventBody::ItemCompleted { item }) if item.id == open.id => {
                failed = item.status == ItemStatus::Failed;
            }
            RunnerOutput::TurnEnded => break,
            _ => {}
        }
    }
    assert!(failed);
}

#[tokio::test]
async fn ponder_writes_with_no_tool_call_until_the_turn_is_interrupted() {
    assert_eq!(script("Plan it\n\ndemo: ponder"), Some(Script::Ponder));
    let mut started = start_with(None, PermissionMode::Autonomous, "Plan it demo: ponder");
    let mut open = None;
    while open.is_none() {
        match started.handle.next_output().await.unwrap() {
            RunnerOutput::Event(EventBody::ItemDelta { item_id, .. }) => open = Some(item_id),
            RunnerOutput::Event(EventBody::ItemStarted { item }) => {
                assert!(
                    !matches!(item.content, ItemContent::Tool { .. }),
                    "{item:?}"
                );
            }
            RunnerOutput::TurnEnded => panic!("the turn ended while it wrote"),
            _ => {}
        }
    }
    let waited =
        tokio::time::timeout(Duration::from_millis(200), started.handle.next_output()).await;
    assert!(waited.is_err(), "nothing happens while it writes");
    started.handle.interrupt().unwrap();
    // The interrupt completes the text with what was written, and ends the turn.
    let mut kept = false;
    loop {
        match started.handle.next_output().await.unwrap() {
            RunnerOutput::Event(EventBody::ItemCompleted { item })
                if Some(&item.id) == open.as_ref() =>
            {
                kept = matches!(&item.content, ItemContent::Text { text } if !text.is_empty());
            }
            RunnerOutput::Event(EventBody::ItemStarted { item }) => {
                assert!(
                    !matches!(item.content, ItemContent::Tool { .. }),
                    "{item:?}"
                );
            }
            RunnerOutput::TurnEnded => break,
            _ => {}
        }
    }
    assert!(kept);
}

#[tokio::test(start_paused = true)]
async fn background_runs_a_command_on_after_the_turn_and_ends_it_later() {
    assert_eq!(script("Fix it demo: background"), Some(Script::Background));
    let mut started = start_with(None, PermissionMode::Autonomous, "Fix it demo: background");
    let (mut began, mut turn_ended) = (None, false);
    while !turn_ended {
        match started.handle.next_output().await.unwrap() {
            RunnerOutput::SubagentStarted(start) => began = Some(start),
            RunnerOutput::SubagentEnded { .. } => panic!("it ended before the turn did"),
            RunnerOutput::TurnEnded => turn_ended = true,
            _ => {}
        }
    }
    let began = began.expect("the command started");
    assert_eq!(began.role, "shell");
    // Nothing ends the command until its time is up; then it ends, with no turn.
    let ended = started.handle.next_output().await.unwrap();
    assert_eq!(
        ended,
        RunnerOutput::SubagentEnded {
            key: began.key,
            ok: true
        }
    );
}
