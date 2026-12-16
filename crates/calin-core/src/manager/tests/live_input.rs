//! Input for a lead whose turn runs: for an agent that takes it mid-turn,
//! held by Calin until a tool call of the agent's own runs and written
//! then; queued with what it waits for otherwise. An interrupt runs what
//! waits, and an interrupt the agent ignores restarts it.

use calin_proto::InputWait;

use super::*;

/// A session on the live puppet whose agent read its prompt and works on
/// `working` (a text item: nothing it is written is read before its next
/// tool call returns; a tool call: what it is written is read when it returns).
pub(super) async fn live_turn_on(
    manager: &SessionManager,
    starts: &mut Starts,
    working: Item,
) -> (String, AgentIo) {
    let id = manager
        .create_session(request("first", Some(LIVE_PUPPET)))
        .await
        .unwrap()
        .session
        .id;
    let (_, io) = within(starts.recv()).await.unwrap();
    emit(&io, RunnerOutput::InputTaken).await;
    emit(
        &io,
        RunnerOutput::Event(EventBody::ItemStarted { item: working }),
    )
    .await;
    events_until(manager, &id, 0, |event| {
        matches!(event.body, EventBody::ItemStarted { .. })
    })
    .await;
    (id, io)
}

/// [`live_turn_on`] a tool call: the agent reads what it is written when the call returns.
async fn live_turn(f: &mut Fixture) -> (String, AgentIo) {
    live_turn_on(&f.manager, &mut f.starts, running_call("t1")).await
}

/// [`live_turn_on`] a text: the agent reads nothing before its next tool call returns.
pub(super) async fn writing_turn(f: &mut Fixture) -> (String, AgentIo) {
    live_turn_on(&f.manager, &mut f.starts, item("i1")).await
}

pub(super) fn running_call(id: &str) -> Item {
    tool(id, ToolKind::Execute, ItemStatus::Running, &[])
}

pub(super) fn started(id: &str) -> RunnerOutput {
    RunnerOutput::Event(EventBody::ItemStarted { item: item(id) })
}

pub(super) fn call_started(id: &str) -> RunnerOutput {
    RunnerOutput::Event(EventBody::ItemStarted {
        item: running_call(id),
    })
}

/// The user message `text` as the agent is written it.
pub(super) fn written(text: &str) -> Option<RunnerInput> {
    Some(RunnerInput::UserMessage(text.to_owned()))
}

#[tokio::test]
async fn a_message_while_a_tool_call_runs_goes_at_once_to_an_agent_that_takes_it() {
    let mut f = fixture().await;
    let (id, mut io) = live_turn(&mut f).await;
    f.manager.send_message(&id, "second").await.unwrap();
    // Written at once: the agent reads it when the call returns.
    assert_eq!(
        within(io.inputs.recv()).await,
        Some(RunnerInput::UserMessage("second".to_owned()))
    );
    // Read at the agent's next step, in the same turn.
    emit(&io, RunnerOutput::InputTaken).await;
    emit(&io, started("i2")).await;
    emit(&io, RunnerOutput::TurnEnded).await;

    let events = events_until(&f.manager, &id, 0, is_status(SessionStatus::Review)).await;
    assert_eq!(
        labels(&events),
        [
            "session_status:queued",
            "user_message:first",
            "session_status:running",
            "agent_spawned",
            "item_started",
            "user_message:second",
            "input_queued:nextstep:written",
            "input_handed",
            // One turn: no rest in between.
            "item_started",
            "agent_status:idle",
            "session_status:review",
        ]
    );
    let message = events[5].id.clone();
    assert_eq!(
        events[6].body,
        EventBody::InputQueued {
            input_id: message.clone(),
            until: InputWait::NextStep,
            written: Some(true),
        }
    );
    assert_eq!(
        events[7].body,
        EventBody::InputHanded {
            input_id: message.clone()
        }
    );
    assert_eq!(
        events[7].agent_id.as_deref(),
        Some(lead_id(&events).as_str())
    );
    // What the agent does once it read the message answers it.
    for event in &events[6..9] {
        assert_eq!(event.parent_id.as_ref(), Some(&message));
    }
    // Written once.
    assert!(io.inputs.try_recv().is_err());
}

#[tokio::test]
async fn a_pending_model_change_holds_input_even_during_a_live_tool_call() {
    let mut f = fixture().await;
    let (id, mut io) = live_turn(&mut f).await;
    f.manager
        .set_model(&id, Some("sonnet".into()))
        .await
        .unwrap();
    f.manager.send_message(&id, "second").await.unwrap();
    assert!(matches!(
        io.inputs.try_recv(),
        Err(mpsc::error::TryRecvError::Empty)
    ));
    emit(&io, RunnerOutput::TurnEnded).await;
    obey_stop(&mut io).await;
    let (second, io) = within(f.starts.recv()).await.unwrap();
    assert_eq!(second.model.as_deref(), Some("sonnet"));
    assert_eq!(second.prompt, "second");
    emit(&io, RunnerOutput::InputTaken).await;
    emit(&io, RunnerOutput::TurnEnded).await;
    let events = events_until(&f.manager, &id, 0, is_status(SessionStatus::Review)).await;
    let input: Vec<_> = labels(&events)
        .into_iter()
        .filter(|label| label.starts_with("input_"))
        .collect();
    assert_eq!(input, ["input_queued:turnend", "input_handed"]);
}

#[tokio::test]
async fn restoring_the_running_model_releases_a_held_message_to_the_live_tool_call() {
    let mut f = fixture().await;
    let (id, mut io) = writing_turn(&mut f).await;
    f.manager.send_message(&id, "second").await.unwrap();
    f.manager
        .set_model(&id, Some("sonnet".into()))
        .await
        .unwrap();
    emit(&io, call_started("t1")).await;
    emit(&io, started("i2")).await;
    events_until(
        &f.manager,
        &id,
        0,
        |event| matches!(&event.body, EventBody::ItemStarted { item } if item.id == "i2"),
    )
    .await;
    assert!(matches!(
        io.inputs.try_recv(),
        Err(mpsc::error::TryRecvError::Empty)
    ));
    f.manager.set_model(&id, None).await.unwrap();
    assert_eq!(within(io.inputs.recv()).await, written("second"));
}

#[tokio::test]
async fn a_message_the_turn_ended_before_reading_runs_in_a_turn_of_its_own_with_no_rest() {
    let mut f = fixture().await;
    let (id, mut io) = live_turn(&mut f).await;
    f.manager.send_message(&id, "second").await.unwrap();
    assert_eq!(
        within(io.inputs.recv()).await,
        Some(RunnerInput::UserMessage("second".to_owned()))
    );
    // The turn ends before the agent read it: the agent reads it in a turn
    // it starts by itself, and nothing is written to it again.
    emit(&io, RunnerOutput::TurnEnded).await;
    emit(&io, RunnerOutput::InputTaken).await;
    emit(&io, started("i2")).await;
    emit(&io, RunnerOutput::TurnEnded).await;

    let events = events_until(&f.manager, &id, 0, is_status(SessionStatus::Review)).await;
    assert_eq!(
        labels(&events)[4..],
        [
            "item_started",
            "user_message:second",
            "input_queued:nextstep:written",
            // One turn ends and the message's begins: the session stays running.
            "agent_status:idle",
            "agent_status:running",
            "input_handed",
            "item_started",
            "agent_status:idle",
            "session_status:review",
        ]
    );
    assert_eq!(events[8].parent_id.as_ref(), Some(&events[5].id));
    assert_eq!(events[10].parent_id.as_ref(), Some(&events[5].id));
    assert!(io.inputs.try_recv().is_err());
}

#[tokio::test]
async fn a_message_while_the_agent_writes_waits_in_calin_until_a_tool_call_of_its_own_runs() {
    let mut f = fixture().await;
    let (id, mut io) = writing_turn(&mut f).await;
    f.manager.send_message(&id, "second").await.unwrap();
    // Nothing reads it before the agent's next tool call returns: Calin
    // holds it until one runs, so that it can still be taken back.
    assert!(io.inputs.try_recv().is_err());
    emit(&io, call_started("t1")).await;
    assert_eq!(within(io.inputs.recv()).await, written("second"));
    emit(&io, RunnerOutput::InputTaken).await;
    emit(&io, started("i2")).await;
    emit(&io, RunnerOutput::TurnEnded).await;

    let events = events_until(&f.manager, &id, 0, is_status(SessionStatus::Review)).await;
    assert_eq!(
        labels(&events)[4..],
        [
            "item_started",
            "user_message:second",
            "input_queued:nextstep",
            "item_started",
            "input_queued:nextstep:written",
            "input_handed",
            "item_started",
            "agent_status:idle",
            "session_status:review",
        ]
    );
    assert!(io.inputs.try_recv().is_err());
}

#[tokio::test]
async fn messages_still_held_when_the_turn_ends_start_the_next_turn_in_order() {
    let mut f = fixture().await;
    let (id, mut io) = writing_turn(&mut f).await;
    f.manager.send_message(&id, "second").await.unwrap();
    f.manager.send_message(&id, "third").await.unwrap();
    assert!(io.inputs.try_recv().is_err());
    emit(&io, RunnerOutput::TurnEnded).await;
    // The oldest starts the next turn; the next one waits for that turn's
    // first tool call, as it would have in the turn before.
    assert_eq!(within(io.inputs.recv()).await, written("second"));
    emit(&io, RunnerOutput::InputTaken).await;
    events_until(&f.manager, &id, 0, |event| {
        matches!(event.body, EventBody::InputHanded { .. })
    })
    .await;
    assert!(io.inputs.try_recv().is_err());
    emit(&io, call_started("t2")).await;
    assert_eq!(within(io.inputs.recv()).await, written("third"));
    emit(&io, RunnerOutput::InputTaken).await;
    emit(&io, RunnerOutput::TurnEnded).await;

    let events = events_until(&f.manager, &id, 0, is_status(SessionStatus::Review)).await;
    assert_eq!(
        labels(&events)[4..],
        [
            "item_started",
            "user_message:second",
            "input_queued:nextstep",
            "user_message:third",
            "input_queued:nextstep",
            "agent_status:idle",
            "agent_status:running",
            "input_handed",
            "item_started",
            "input_queued:nextstep:written",
            "input_handed",
            "agent_status:idle",
            "session_status:review",
        ]
    );
    assert!(io.inputs.try_recv().is_err());
}

#[tokio::test]
async fn an_interrupt_keeps_a_held_message_out_of_the_ending_turn_for_the_next_one() {
    let mut f = fixture().await;
    let (id, mut io) = writing_turn(&mut f).await;
    f.manager.send_message(&id, "second").await.unwrap();
    f.manager.interrupt(&id).await.unwrap();
    assert_eq!(within(io.inputs.recv()).await, Some(RunnerInput::Interrupt));
    // A call that starts while the turn ends gets nothing.
    emit(&io, call_started("t1")).await;
    emit(&io, RunnerOutput::TurnEnded).await;
    assert_eq!(within(io.inputs.recv()).await, written("second"));
    emit(&io, RunnerOutput::InputTaken).await;
    emit(&io, RunnerOutput::TurnEnded).await;

    let events = events_until(&f.manager, &id, 0, is_status(SessionStatus::Review)).await;
    let labels = labels(&events);
    assert!(
        !labels.contains(&"input_queued:nextstep:written".to_owned()),
        "{labels:?}"
    );
    assert_eq!(
        labels[labels.len() - 5..],
        [
            "agent_status:idle",
            "agent_status:running",
            "input_handed",
            "agent_status:idle",
            "session_status:review",
        ]
    );
}

#[tokio::test]
async fn a_message_for_an_agent_that_cannot_take_it_mid_turn_is_queued_until_the_turn_ends() {
    let mut f = fixture().await;
    let id = f
        .manager
        .create_session(request("first", Some("puppet")))
        .await
        .unwrap()
        .session
        .id;
    let (_, mut io) = within(f.starts.recv()).await.unwrap();
    emit(&io, started("i1")).await;
    events_until(&f.manager, &id, 0, |event| {
        matches!(event.body, EventBody::ItemStarted { .. })
    })
    .await;
    f.manager.send_message(&id, "second").await.unwrap();
    assert!(io.inputs.try_recv().is_err());
    emit(&io, RunnerOutput::TurnEnded).await;
    assert_eq!(
        within(io.inputs.recv()).await,
        Some(RunnerInput::UserMessage("second".to_owned()))
    );
    emit(&io, RunnerOutput::TurnEnded).await;
    let events = events_until(&f.manager, &id, 0, is_status(SessionStatus::Review)).await;
    assert_eq!(
        labels(&events)[4..],
        [
            "item_started",
            "user_message:second",
            "input_queued:turnend",
            "agent_status:idle",
            "agent_status:running",
            // Handed over with the next turn's start.
            "input_handed",
            "agent_status:idle",
            "session_status:review",
        ]
    );
}

#[tokio::test]
async fn a_message_during_an_interrupted_turn_waits_for_its_end_then_runs_at_once() {
    let mut f = fixture().await;
    let (id, mut io) = live_turn(&mut f).await;
    f.manager.interrupt(&id).await.unwrap();
    assert_eq!(within(io.inputs.recv()).await, Some(RunnerInput::Interrupt));
    // The turn is on its way out: the message is not written into it.
    f.manager.send_message(&id, "after").await.unwrap();
    assert!(io.inputs.try_recv().is_err());
    emit(&io, RunnerOutput::TurnEnded).await;
    assert_eq!(
        within(io.inputs.recv()).await,
        Some(RunnerInput::UserMessage("after".to_owned()))
    );
    emit(&io, RunnerOutput::InputTaken).await;
    emit(&io, RunnerOutput::TurnEnded).await;
    let events = events_until(&f.manager, &id, 0, is_status(SessionStatus::Review)).await;
    assert_eq!(
        labels(&events)[4..],
        [
            "item_started",
            "user_message:after",
            "input_queued:turnend",
            "agent_status:idle",
            "agent_status:running",
            "input_handed",
            "agent_status:idle",
            "session_status:review",
        ]
    );
}

/// A manager whose interrupted turns get `grace` to end.
async fn impatient(dir: &TempDir, grace: Duration) -> (SessionManager, Starts) {
    let config = ManagerConfig {
        interrupt_grace: grace,
        ..config()
    };
    manager_with(dir, false, config).await
}

#[tokio::test]
async fn an_interrupt_the_agent_ignores_restarts_it_on_its_conversation_with_what_waits() {
    let dir = TempDir::new().unwrap();
    let (manager, mut starts) = impatient(&dir, Duration::from_millis(200)).await;
    let id = manager
        .create_session(request("first", Some("puppet")))
        .await
        .unwrap()
        .session
        .id;
    let (_, mut io) = within(starts.recv()).await.unwrap();
    let announced = RunnerOutput::NativeSession {
        id: "conversation-1".to_owned(),
        model: None,
    };
    emit(&io, announced).await;
    let call = tool("t1", ToolKind::Execute, ItemStatus::Running, &[]);
    emit(
        &io,
        RunnerOutput::Event(EventBody::ItemStarted { item: call.clone() }),
    )
    .await;
    events_until(&manager, &id, 0, |event| {
        matches!(event.body, EventBody::ItemStarted { .. })
    })
    .await;
    manager.send_message(&id, "after").await.unwrap();
    manager.interrupt(&id).await.unwrap();
    assert_eq!(within(io.inputs.recv()).await, Some(RunnerInput::Interrupt));
    // The agent never ends its turn: after the grace it is stopped...
    assert_eq!(within(io.inputs.recv()).await, Some(RunnerInput::Stop));
    emit(&io, RunnerOutput::Exited(Exit::Ok)).await;
    // ...and started again on its conversation, with what waited.
    let (again, io) = within(starts.recv()).await.unwrap();
    assert_eq!(again.resume.as_deref(), Some("conversation-1"));
    assert_eq!(again.prompt, "after");
    emit(&io, RunnerOutput::TurnEnded).await;

    let events = events_until(&manager, &id, 0, is_status(SessionStatus::Review)).await;
    let labels = labels(&events);
    let closed = events
        .iter()
        .find_map(|event| match &event.body {
            EventBody::ItemCompleted { item } if item.id == "t1" => Some(item.clone()),
            _ => None,
        })
        .expect("the open tool call is closed in the log");
    assert_eq!(closed.status, ItemStatus::Failed);
    assert_eq!(
        labels[labels.len() - 5..],
        [
            "agent_status:done",
            "agent_status:running",
            "input_handed",
            "agent_status:idle",
            "session_status:review",
        ]
    );
    assert!(
        labels
            .iter()
            .any(|label| label.starts_with("error:") && label.contains("did not end its turn")),
        "{labels:?}"
    );
}

#[tokio::test]
async fn an_ignored_interrupt_with_nothing_waiting_leaves_the_session_in_review() {
    let dir = TempDir::new().unwrap();
    let (manager, mut starts) = impatient(&dir, Duration::from_millis(200)).await;
    let id = manager
        .create_session(request("first", Some("puppet")))
        .await
        .unwrap()
        .session
        .id;
    let (_, mut io) = within(starts.recv()).await.unwrap();
    emit(&io, started("i1")).await;
    events_until(&manager, &id, 0, |event| {
        matches!(event.body, EventBody::ItemStarted { .. })
    })
    .await;
    manager.interrupt(&id).await.unwrap();
    assert_eq!(within(io.inputs.recv()).await, Some(RunnerInput::Interrupt));
    // Gone without a word: the stop's grace runs out.
    assert_eq!(within(io.inputs.recv()).await, Some(RunnerInput::Stop));
    drop(io);
    let events = events_until(&manager, &id, 0, is_status(SessionStatus::Review)).await;
    let closed = events
        .iter()
        .any(|event| matches!(&event.body, EventBody::ItemCompleted { item } if item.id == "i1"));
    assert!(closed, "{:?}", labels(&events));
    assert_eq!(
        manager.get(&id).await.unwrap().session.status,
        SessionStatus::Review
    );
}

#[tokio::test]
async fn a_message_during_a_mock_turn_is_answered_in_that_turn() {
    let dir = TempDir::new().unwrap();
    let store = Store::open(Home::new(dir.path())).await.unwrap();
    let registry = RunnerRegistry::new(RegistryConfig {
        dry_run: false,
        mock: MockConfig {
            delay: Duration::from_millis(20),
            ..MockConfig::default()
        },
        claude: None,
        codex: None,
    });
    let manager = SessionManager::start_with(store, registry, config())
        .await
        .unwrap();
    let id = manager
        .create_session(request("first", None))
        .await
        .unwrap()
        .session
        .id;
    events_until(&manager, &id, 0, |event| {
        matches!(event.body, EventBody::ItemStarted { .. })
    })
    .await;
    manager.send_message(&id, "mind the docs").await.unwrap();
    let events = events_until(&manager, &id, 0, is_status(SessionStatus::Review)).await;
    let labels = labels(&events);
    let idle = labels.iter().filter(|l| *l == "agent_status:idle").count();
    assert_eq!(idle, 1, "one turn: {labels:?}");
    let handed = labels
        .iter()
        .position(|label| label == "input_handed")
        .expect("the message was handed over");
    let answered = events[handed..].iter().any(|event| {
        matches!(&event.body, EventBody::ItemCompleted { item }
            if matches!(&item.content, ItemContent::Text { text } if text.contains("mind the docs")))
    });
    assert!(answered, "{labels:?}");
}
