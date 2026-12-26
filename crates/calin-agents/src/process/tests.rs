use std::path::{Path, PathBuf};

use calin_proto::{
    EventBody, ItemContent, ItemStatus, PermissionDecision, PermissionMode, PermissionRequest,
};
use serde_json::json;

use super::*;
use crate::claude::mapper::Mapper;
use crate::claude::{ClaudeConfig, ClaudeRunner};
use crate::runner::{Runner, StartParams};
use crate::testing::{FakeCli, Step, steps_of};
use calin_testkit::alive;

/// Generous: a loaded machine must not turn a slow test into a failed one.
const TIMEOUT: Duration = Duration::from_secs(20);

const START_SEQ: u64 = 7;

fn fixture(name: &str) -> PathBuf {
    Path::new(env!("CARGO_MANIFEST_DIR"))
        .join("../../fixtures/claude/2.1.332")
        .join(format!("{name}.jsonl"))
}

fn records(fixture: &Path, dir: &str) -> Vec<Value> {
    std::fs::read_to_string(fixture)
        .unwrap()
        .lines()
        .map(|line| serde_json::from_str::<Value>(line).unwrap())
        .filter(|record| record["dir"] == dir)
        .map(|record| record["msg"].clone())
        .collect()
}

/// The text of the `turn`-th user message of a recording.
fn prompt(fixture: &Path, turn: usize) -> String {
    let users: Vec<Value> = records(fixture, "in")
        .into_iter()
        .filter(|message| message["type"] == "user")
        .collect();
    users[turn]["message"]["content"][0]["text"]
        .as_str()
        .unwrap()
        .to_owned()
}

/// What the mapper alone makes of a recording's output, for an agent in `cwd`.
fn mapped(fixture: &Path, cwd: &Path) -> Vec<RunnerOutput> {
    let mut mapper = Mapper::new(cwd.to_owned(), format!("claude-{START_SEQ}"));
    let mut outputs = Vec::new();
    for message in records(fixture, "out") {
        outputs.extend(mapper.message(&message));
    }
    outputs
}

fn params(fake: &FakeCli, prompt: &str) -> StartParams {
    StartParams {
        session_id: "s1".into(),
        agent_id: "a1".into(),
        prompt: prompt.into(),
        cwd: fake.workdir(),
        start_seq: START_SEQ,
        ..StartParams::default()
    }
}

fn start(fake: &FakeCli, prompt: &str) -> AgentHandle {
    start_with(fake.config(), params(fake, prompt))
}

fn start_with(config: ClaudeConfig, params: StartParams) -> AgentHandle {
    ClaudeRunner::new(config).start(params).unwrap()
}

async fn next(handle: &mut AgentHandle) -> Option<RunnerOutput> {
    timeout(TIMEOUT, handle.next_output())
        .await
        .expect("the agent went quiet")
}

/// Everything up to and including `TurnEnded`. `on_request` answers the
/// permission requests on the way.
async fn turn(
    handle: &mut AgentHandle,
    mut on_request: impl FnMut(&AgentHandle, &PermissionRequest),
) -> Vec<RunnerOutput> {
    let mut outputs = Vec::new();
    loop {
        let output = next(handle).await.expect("the agent ended mid-turn");
        if let RunnerOutput::PermissionRequest(ask) = &output {
            on_request(handle, &ask.request);
        }
        let ended = output == RunnerOutput::TurnEnded;
        assert!(
            !matches!(output, RunnerOutput::Exited(_)),
            "the agent exited mid-turn: {output:?} after {outputs:?}"
        );
        outputs.push(output);
        if ended {
            return outputs;
        }
    }
}

/// Everything up to `Exited`, which must be the last output, and the exit.
async fn until_exit(handle: &mut AgentHandle) -> (Vec<RunnerOutput>, Exit) {
    let mut outputs = Vec::new();
    loop {
        match next(handle).await.expect("the agent ended without an exit") {
            RunnerOutput::Exited(exit) => {
                assert_eq!(next(handle).await, None, "outputs after the exit");
                return (outputs, exit);
            }
            output => outputs.push(output),
        }
    }
}

/// `outputs` but `InputTaken`, which a recording made without the CLI's
/// echo gets at each turn's end, and the mapper alone never yields.
fn without_taken(outputs: Vec<RunnerOutput>) -> Vec<RunnerOutput> {
    outputs
        .into_iter()
        .filter(|output| *output != RunnerOutput::InputTaken)
        .collect()
}

fn allow(handle: &AgentHandle, request: &PermissionRequest) {
    handle
        .resolve_permission(request.id.clone(), PermissionDecision::Allow, None)
        .unwrap();
}

fn no_requests(_: &AgentHandle, request: &PermissionRequest) {
    panic!("unexpected request {request:?}");
}

fn statuses(outputs: &[RunnerOutput]) -> Vec<(String, ItemStatus)> {
    outputs
        .iter()
        .filter_map(|output| match output {
            RunnerOutput::Event(EventBody::ItemCompleted { item }) => match &item.content {
                ItemContent::Tool { name, .. } => Some((name.clone(), item.status)),
                _ => None,
            },
            _ => None,
        })
        .collect()
}

async fn gone(pids: &[u32]) {
    let all_gone = async {
        while pids.iter().any(|pid| alive(*pid)) {
            sleep(Duration::from_millis(10)).await;
        }
    };
    timeout(TIMEOUT, all_gone)
        .await
        .unwrap_or_else(|_| panic!("processes {pids:?} are still running"));
}

fn init() -> Step {
    Step::out(&json!({
        "type": "system", "subtype": "init", "session_id": "conversation-1", "model": "m",
    }))
}

fn bash_call() -> Step {
    Step::out(&json!({
        "type": "assistant", "parent_tool_use_id": null,
        "message": { "id": "msg_1", "content": [{
            "type": "tool_use", "id": "toolu_1", "name": "Bash", "input": { "command": "make" },
        }] },
    }))
}

fn success() -> Step {
    Step::out(&json!({ "type": "result", "subtype": "success", "is_error": false }))
}

#[tokio::test]
async fn compaction_stays_on_the_live_conversation_between_two_user_messages() {
    let fake = FakeCli::new(&[
        Step::In,
        Step::out(
            &json!({"type":"system","subtype":"init","session_id":"x","slash_commands":["compact"]}),
        ),
        success(),
        Step::In,
        Step::out(
            &json!({"type":"system","subtype":"compact_boundary","compact_metadata":{"trigger":"manual"}}),
        ),
        success(),
        Step::In,
        success(),
    ]);
    let mut handle = start(&fake, "first");
    let first = turn(&mut handle, no_requests).await;
    assert!(first.contains(&RunnerOutput::CompactionAvailable(true)));
    handle.compact().unwrap();
    let compact = turn(&mut handle, no_requests).await;
    assert!(
        compact.contains(&RunnerOutput::Event(EventBody::Compaction {
            action: calin_proto::CompactionAction::Observed,
            context: None,
        }))
    );
    handle.send_message("second").unwrap();
    turn(&mut handle, no_requests).await;
    handle.stop().unwrap();
    assert_eq!(until_exit(&mut handle).await, (vec![], Exit::Ok));
    assert_eq!(
        fake.stdin_but_context(),
        ["first", "/compact", "second"].map(Mapper::user_message)
    );
}

#[tokio::test]
async fn two_turns_run_in_one_process_and_a_permission_is_allowed() {
    let recording = fixture("two-turns-with-permission");
    let fake = FakeCli::replaying(&recording);
    let mut handle = start(&fake, &prompt(&recording, 0));
    // Nobody waits for this decision; nothing is written for it.
    handle
        .resolve_permission("no-such-request", PermissionDecision::Deny, None)
        .unwrap();

    let mut requests = 0;
    let mut outputs = turn(&mut handle, |handle, request| {
        requests += 1;
        allow(handle, request);
    })
    .await;
    // Recorded between turns: the CLI echoes each prompt as it reads it.
    handle.send_message(prompt(&recording, 1)).unwrap();
    outputs.extend(turn(&mut handle, no_requests).await);
    assert_eq!(turn_marks(&outputs), ["taken", "ended", "taken", "ended"]);
    assert_eq!(requests, 1);
    assert_eq!(outputs, mapped(&recording, &fake.workdir()));
    assert_eq!(
        statuses(&outputs),
        [
            ("Write".to_owned(), ItemStatus::Completed),
            ("Bash".to_owned(), ItemStatus::Failed)
        ]
    );

    handle.stop().unwrap();
    assert_eq!(until_exit(&mut handle).await, (vec![], Exit::Ok));
    // The CLI read exactly what the recording wrote: the two prompts in
    // order, one per turn, and the allow with the request's own input.
    assert_eq!(fake.stdin_but_context(), records(&recording, "in"));
    // And asked for the context size once at the start and once after each turn.
    let asked: Vec<_> = fake
        .stdin()
        .iter()
        .map(|line| line["request"]["subtype"] == "get_context_usage")
        .collect();
    assert_eq!(asked, [true, false, false, true, false, true]);
    let allowed = &fake.stdin_but_context()[1]["response"];
    assert_eq!(allowed["subtype"], "success");
    assert_eq!(
        allowed["response"],
        json!({
            "behavior": "allow",
            "updatedInput": { "content": "alpha\n", "file_path": "/work/made.txt" },
        })
    );
}

#[tokio::test]
async fn a_denial_reaches_the_cli_and_the_call_is_declined() {
    let recording = fixture("deny-permission");
    let fake = FakeCli::replaying(&recording);
    let mut handle = start(&fake, &prompt(&recording, 0));
    let outputs = turn(&mut handle, |handle, request| {
        handle
            .resolve_permission(
                request.id.clone(),
                PermissionDecision::Deny,
                Some("Not in this directory.".into()),
            )
            .unwrap();
    })
    .await;
    assert_eq!(
        without_taken(outputs.clone()),
        mapped(&recording, &fake.workdir())
    );
    assert_eq!(
        statuses(&outputs),
        [
            ("Write".to_owned(), ItemStatus::Declined),
            ("Write".to_owned(), ItemStatus::Declined)
        ]
    );

    handle.stop().unwrap();
    assert_eq!(until_exit(&mut handle).await.1, Exit::Ok);
    assert_eq!(fake.stdin_but_context(), records(&recording, "in"));
    for denied in &fake.stdin_but_context()[1..] {
        assert_eq!(denied["type"], "control_response");
        assert_eq!(
            denied["response"]["response"],
            json!({ "behavior": "deny", "message": "Not in this directory." })
        );
    }
}

#[tokio::test]
async fn interrupt_ends_the_turn_and_the_process_takes_the_next_one() {
    let recording = fixture("interrupt");
    let fake = FakeCli::replaying(&recording);
    let mut handle = start(&fake, &prompt(&recording, 0));
    // The fake reads the interrupt where the recording wrote it: while the
    // allowed command runs.
    let first = turn(&mut handle, |handle, request| {
        allow(handle, request);
        handle.interrupt().unwrap();
    })
    .await;
    assert_eq!(statuses(&first), [("Bash".to_owned(), ItemStatus::Failed)]);
    assert!(
        !first
            .iter()
            .any(|output| matches!(output, RunnerOutput::Event(EventBody::Error { .. }))),
        "an interrupted turn is not a failed one"
    );

    // Between turns there is nothing to interrupt, and nothing is written.
    handle.interrupt().unwrap();
    handle.send_message(prompt(&recording, 1)).unwrap();
    let second = turn(&mut handle, no_requests).await;
    let all: Vec<RunnerOutput> = first.into_iter().chain(second).collect();
    assert_eq!(without_taken(all), mapped(&recording, &fake.workdir()));

    handle.stop().unwrap();
    assert_eq!(until_exit(&mut handle).await, (vec![], Exit::Ok));
    let mut expected = records(&recording, "in");
    assert_eq!(expected[2]["request"]["subtype"], "interrupt");
    expected[2]["request_id"] = json!("calin-interrupt-1");
    assert_eq!(fake.stdin_but_context(), expected);
}

#[tokio::test]
async fn a_start_with_the_advisor_leaves_the_cli_environment_alone() {
    let fake = FakeCli::new(&[]);
    let mut handle = start_with(
        fake.config(),
        StartParams {
            advisor: true,
            ..params(&fake, "hello")
        },
    );
    handle.stop().unwrap();
    assert_eq!(until_exit(&mut handle).await, (vec![], Exit::Ok));
    // The CLI inherits whatever runs the tests: inside Claude Code that is "1".
    let name = "CLAUDE_CODE_DISABLE_ADVISOR_TOOL";
    assert_eq!(fake.env_var(name), std::env::var(name).ok());
}

#[tokio::test]
async fn the_cli_is_started_as_the_start_asks() {
    let fake = FakeCli::new(&[]);
    let other = tempfile::tempdir().unwrap();
    let mut handle = start_with(
        fake.config(),
        StartParams {
            permission_mode: PermissionMode::AcceptEdits,
            model: Some("haiku".into()),
            resume: Some("conversation-0".into()),
            add_dirs: vec![other.path().to_owned()],
            ..params(&fake, "hello")
        },
    );
    handle.stop().unwrap();
    assert_eq!(until_exit(&mut handle).await, (vec![], Exit::Ok));

    let expected = format!(
        "-p --input-format stream-json --output-format stream-json --verbose \
         --include-partial-messages --replay-user-messages --permission-prompt-tool stdio \
         --permission-mode acceptEdits \
         --model haiku --resume conversation-0 --add-dir {} \
         --settings {{\"bashOutputMaxChars\":16000}}",
        other.path().display()
    );
    assert_eq!(fake.args().join(" "), expected);
    // The advisor is off unless the start asks for it.
    assert_eq!(
        fake.env_var("CLAUDE_CODE_DISABLE_ADVISOR_TOOL").as_deref(),
        Some("1")
    );
    assert_eq!(
        fake.env_var("MAX_MCP_OUTPUT_TOKENS").as_deref(),
        Some("10000")
    );
    assert_eq!(
        fake.cwd().canonicalize().unwrap(),
        fake.workdir().canonicalize().unwrap()
    );
    // The prompt, then the stop: the unfinished turn is interrupted before
    // stdin closes, so that the CLI winds down instead of being cut off.
    assert_eq!(
        fake.stdin_but_context(),
        [
            json!({
                "type": "user",
                "message": { "role": "user", "content": [{ "type": "text", "text": "hello" }] },
            }),
            json!({
                "type": "control_request",
                "request_id": "calin-interrupt-1",
                "request": { "subtype": "interrupt" },
            }),
        ]
    );
}

#[tokio::test]
async fn stop_kills_the_whole_group_of_a_cli_that_will_not_exit() {
    let fake = FakeCli::new(&[Step::In, init(), Step::Spawn, bash_call(), Step::Hang]);
    let mut handle = start_with(
        ClaudeConfig {
            stop_grace: Duration::from_millis(100),
            ..fake.config()
        },
        params(&fake, "run make"),
    );
    assert!(matches!(
        next(&mut handle).await,
        Some(RunnerOutput::NativeSession { .. })
    ));
    assert!(matches!(
        next(&mut handle).await,
        Some(RunnerOutput::Event(EventBody::ItemStarted { .. }))
    ));
    let pids = [fake.pid(), fake.child_pid()];
    assert!(pids.iter().all(|pid| alive(*pid)));

    handle.stop().unwrap();
    let (outputs, exit) = until_exit(&mut handle).await;
    // The call that was running is closed, and a stop is not a failure.
    assert_eq!(
        statuses(&outputs),
        [("Bash".to_owned(), ItemStatus::Failed)]
    );
    assert_eq!(outputs.len(), 1);
    assert_eq!(exit, Exit::Ok);
    gone(&pids).await;
    assert!(matches!(
        handle.send_message("late"),
        Err(RunnerError::Gone)
    ));
}

#[tokio::test]
async fn dropping_the_handle_kills_the_group() {
    let fake = FakeCli::new(&[Step::In, Step::Spawn, init(), Step::Hang]);
    let mut handle = start(&fake, "work");
    assert!(matches!(
        next(&mut handle).await,
        Some(RunnerOutput::NativeSession { .. })
    ));
    let pids = [fake.pid(), fake.child_pid()];
    assert!(pids.iter().all(|pid| alive(*pid)));
    drop(handle);
    gone(&pids).await;
}

#[tokio::test]
async fn an_unexpected_exit_closes_the_items_and_reports_stderr() {
    let fake = FakeCli::new(&[
        Step::In,
        init(),
        bash_call(),
        Step::Stderr("fatal: the model melted".into()),
        Step::Exit(3),
    ]);
    let mut handle = start(&fake, "run make");
    let (outputs, exit) = until_exit(&mut handle).await;
    assert_eq!(outputs.len(), 3, "{outputs:?}");
    assert_eq!(
        statuses(&outputs),
        [("Bash".to_owned(), ItemStatus::Failed)]
    );
    assert_eq!(exit, Exit::Error("fatal: the model melted".into()));
}

#[tokio::test]
async fn a_silent_death_is_described_by_its_exit_status() {
    let fake = FakeCli::new(&[Step::In, Step::Exit(9)]);
    let mut handle = start(&fake, "hello");
    let (outputs, exit) = until_exit(&mut handle).await;
    assert_eq!(outputs, []);
    assert_eq!(
        exit,
        Exit::Error("claude ended unexpectedly (exit status: 9)".into())
    );
}

#[tokio::test]
async fn a_failed_resume_ends_the_turn_then_the_agent() {
    // The real CLI prints the error result, repeats it on stderr and exits.
    let recording = fixture("resume-missing");
    let said = "No conversation found with session ID: 00000000-0000-4000-8000-000000000000";
    let mut steps = steps_of(&recording);
    steps.extend([Step::Stderr(said.into()), Step::Exit(1)]);
    let fake = FakeCli::new(&steps);
    let mut handle = start(&fake, &prompt(&recording, 0));

    let outputs = without_taken(turn(&mut handle, no_requests).await);
    assert!(matches!(
        &outputs[outputs.len() - 2],
        RunnerOutput::Event(EventBody::Error { message })
            if message.starts_with("No conversation found")
    ));
    assert_eq!(
        until_exit(&mut handle).await,
        (vec![], Exit::Error(said.into()))
    );
}

#[tokio::test]
async fn a_flood_on_stderr_neither_blocks_the_cli_nor_the_report() {
    // Far more than a pipe holds: a CLI nobody reads from would stall here.
    let noise = "warning: ".to_owned() + &"x".repeat(200);
    let mut steps = vec![Step::In];
    steps.extend(std::iter::repeat_n(Step::Stderr(noise), 1000));
    steps.extend([init(), Step::Stderr("the last words".into()), Step::Exit(1)]);
    let fake = FakeCli::new(&steps);
    let mut handle = start(&fake, "hello");

    let (outputs, exit) = until_exit(&mut handle).await;
    assert_eq!(outputs.len(), 1, "the line after the flood arrived");
    let Exit::Error(message) = exit else {
        panic!("expected a failure");
    };
    assert!(message.ends_with("the last words"), "{message}");
    assert!(message.len() <= STDERR_TAIL);
}

#[tokio::test]
async fn a_turn_the_cli_took_by_itself_ends_no_turn_of_ours() {
    let fake = FakeCli::new(&[Step::In, init(), success(), init(), success()]);
    let mut handle = start(&fake, "hello");
    let first = turn(&mut handle, no_requests).await;
    // The prompt is taken by the turn's end: this CLI echoes nothing.
    assert_eq!(first.len(), 4, "conversation, usage, taken, end: {first:?}");

    handle.stop().unwrap();
    let (rest, exit) = until_exit(&mut handle).await;
    assert_eq!(exit, Exit::Ok);
    assert!(
        matches!(rest[..], [RunnerOutput::Event(EventBody::Usage { .. })]),
        "the second result's usage, but no second end: {rest:?}"
    );
}

/// The CLI's echo of a user message it read (`--replay-user-messages`),
/// as CLI 2.1.333 prints it.
fn replay(text: &str) -> Step {
    Step::out(&json!({
        "type": "user", "parent_tool_use_id": null, "isReplay": true,
        "message": { "role": "user", "content": [{ "type": "text", "text": text }] },
    }))
}

fn bash_result() -> Step {
    Step::out(&json!({
        "type": "user", "parent_tool_use_id": null,
        "message": { "role": "user", "content": [{
            "type": "tool_result", "tool_use_id": "toolu_1", "content": "ok",
        }] },
    }))
}

/// The outputs that say where a turn stands, in order.
fn turn_marks(outputs: &[RunnerOutput]) -> Vec<&'static str> {
    outputs
        .iter()
        .filter_map(|output| match output {
            RunnerOutput::InputTaken => Some("taken"),
            RunnerOutput::TurnEnded => Some("ended"),
            _ => None,
        })
        .collect()
}

/// The user texts the fake read from stdin.
fn user_texts(fake: &FakeCli) -> Vec<String> {
    fake.stdin()
        .iter()
        .filter(|line| line["type"] == "user")
        .map(|line| {
            line["message"]["content"][0]["text"]
                .as_str()
                .unwrap()
                .to_owned()
        })
        .collect()
}

#[tokio::test]
async fn a_message_mid_turn_is_written_at_once_and_read_in_that_turn() {
    let fake = FakeCli::new(&[
        Step::In,
        init(),
        replay("first"),
        bash_call(),
        // Read while the command runs: the CLI takes it at the next tool boundary.
        Step::In,
        bash_result(),
        replay("second"),
        success(),
    ]);
    let mut handle = start(&fake, "first");
    let mut outputs = Vec::new();
    while !outputs.iter().any(|output| {
        matches!(output, RunnerOutput::Event(EventBody::ItemStarted { item })
            if matches!(item.content, ItemContent::Tool { .. }))
    }) {
        outputs.push(next(&mut handle).await.unwrap());
    }
    handle.send_message("second").unwrap();
    outputs.extend(turn(&mut handle, no_requests).await);
    assert_eq!(turn_marks(&outputs), ["taken", "taken", "ended"]);
    assert_eq!(
        statuses(&outputs),
        [("Bash".to_owned(), ItemStatus::Completed)]
    );

    handle.stop().unwrap();
    assert_eq!(until_exit(&mut handle).await, (vec![], Exit::Ok));
    assert_eq!(user_texts(&fake), ["first", "second"]);
}

#[tokio::test]
async fn a_message_the_turn_ended_before_reading_gets_a_turn_the_cli_starts_by_itself() {
    let fake = FakeCli::new(&[
        Step::In,
        init(),
        replay("first"),
        // Read as the answer is written: there is no tool boundary left.
        Step::In,
        success(),
        init(),
        replay("second"),
        success(),
    ]);
    let mut handle = start(&fake, "first");
    assert_eq!(
        next(&mut handle).await,
        Some(RunnerOutput::NativeSession {
            id: "conversation-1".into(),
            model: Some("m".into())
        })
    );
    assert_eq!(next(&mut handle).await, Some(RunnerOutput::InputTaken));
    handle.send_message("second").unwrap();
    let mut outputs = turn(&mut handle, no_requests).await;
    // The first end is passed on: the orchestrator sees a text not yet
    // taken and knows another turn follows. That turn's end is not dropped.
    outputs.extend(turn(&mut handle, no_requests).await);
    assert_eq!(turn_marks(&outputs), ["ended", "taken", "ended"]);

    handle.stop().unwrap();
    assert_eq!(until_exit(&mut handle).await, (vec![], Exit::Ok));
    assert_eq!(user_texts(&fake), ["first", "second"]);
}

#[tokio::test]
async fn a_cli_that_never_echoes_what_it_read_has_each_text_taken_by_its_turn_end() {
    // Recorded before Calin asked for the echo: no replay at all.
    let fake = FakeCli::new(&[Step::In, init(), success(), Step::In, success()]);
    let mut handle = start(&fake, "first");
    let first = turn(&mut handle, no_requests).await;
    assert_eq!(turn_marks(&first), ["taken", "ended"]);
    handle.send_message("second").unwrap();
    let second = turn(&mut handle, no_requests).await;
    assert_eq!(turn_marks(&second), ["taken", "ended"]);
    handle.stop().unwrap();
    assert_eq!(until_exit(&mut handle).await.1, Exit::Ok);
}

#[tokio::test]
async fn a_cli_that_cannot_be_started_is_a_start_error() {
    let fake = FakeCli::new(&[]);
    let missing = ClaudeConfig {
        bin: Some("/nonexistent/calin/claude".into()),
        ..ClaudeConfig::default()
    };
    let error = ClaudeRunner::new(missing)
        .start(params(&fake, "hello"))
        .unwrap_err();
    assert!(
        matches!(&error, RunnerError::Start(message) if message.contains("/nonexistent/calin/claude")),
        "{error}"
    );

    let error = ClaudeRunner::new(fake.config())
        .start(StartParams {
            cwd: fake.workdir().join("not-there"),
            ..params(&fake, "hello")
        })
        .unwrap_err();
    assert!(
        matches!(&error, RunnerError::Start(message) if message.contains("not-there")),
        "{error}"
    );
}

#[tokio::test]
async fn a_short_conversation_ends_with_its_answer_or_says_why_not() {
    // Echoes each line it reads with "seen", until stdin closes.
    let script = r#"while IFS= read -r line; do printf '{"seen":%s}\n' "$line"; done"#;
    let sh = Path::new("/bin/sh");
    let cwd = std::env::temp_dir();
    let mut asked = 0;
    let answer = converse(
        sh,
        &["-c", script],
        &cwd,
        vec![json!(1)],
        |line| {
            asked += 1;
            match line["seen"].as_i64() {
                Some(1) => Talk::Write(vec![json!(2)]),
                Some(2) => Talk::Done("two"),
                _ => Talk::Wait,
            }
        },
        TIMEOUT,
    )
    .await;
    assert_eq!(answer, Ok("two"));
    assert_eq!(asked, 2);

    let silent = converse(
        sh,
        &["-c", "sleep 5"],
        &cwd,
        vec![],
        |_| Talk::Done(()),
        Duration::from_millis(100),
    )
    .await;
    assert_eq!(silent, Err("the CLI did not answer in time".to_owned()));
    let gone = converse(
        sh,
        &["-c", "exit 0"],
        &cwd,
        vec![],
        |_| Talk::Done(()),
        TIMEOUT,
    )
    .await;
    assert_eq!(gone, Err("the CLI exited without answering".to_owned()));
    let missing = converse(
        Path::new("/nonexistent/calin"),
        &[],
        &cwd,
        vec![],
        |_| Talk::Done(()),
        TIMEOUT,
    )
    .await;
    assert!(missing.unwrap_err().starts_with("/nonexistent/calin"));
}

#[tokio::test]
async fn every_cli_gets_the_environment_the_start_asks_for() {
    let started = |fake: &FakeCli| StartParams {
        env: vec![("CALIN_ARTIFACTS_DIR".into(), "/data/artifacts".into())],
        ..params(fake, "hello")
    };
    let claude = FakeCli::new(&[]);
    let codex = FakeCli::codex(&[]);
    let codex_runner = crate::codex::CodexRunner::new(codex.codex_config());
    for (fake, mut handle) in [
        (&claude, start_with(claude.config(), started(&claude))),
        (&codex, codex_runner.start(started(&codex)).unwrap()),
    ] {
        handle.stop().unwrap();
        until_exit(&mut handle).await;
        assert_eq!(
            fake.env_var("CALIN_ARTIFACTS_DIR").as_deref(),
            Some("/data/artifacts")
        );
    }
}
