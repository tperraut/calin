//! Taking back a message that still waits (the "Messages" semantics in
//! `calin-proto/src/api.rs`): never handed after that, `input_withdrawn` on
//! record, the text as typed and its files given back; refused once the
//! agent has it.

use calin_proto::WithdrawnMessage;

use super::live_input::{call_started, live_turn_on, running_call, started, writing_turn, written};
use super::*;

/// The id of the user's message `text` in the session's log.
async fn message_id(manager: &SessionManager, session_id: &str, text: &str) -> String {
    let events = manager
        .store()
        .subscribe(session_id, 0)
        .await
        .unwrap()
        .backlog;
    events
        .iter()
        .find(|event| matches!(&event.body, EventBody::UserMessage { text: t, .. } if t == text))
        .map(|event| event.id.clone())
        .expect("the message is in the log")
}

fn typed(text: &str) -> WithdrawnMessage {
    WithdrawnMessage {
        text: text.to_owned(),
        attachments: Vec::new(),
    }
}

fn refused<T: std::fmt::Debug>(result: Result<T>) -> bool {
    matches!(result, Err(Error::Conflict(_)))
}

#[tokio::test]
async fn a_held_message_taken_back_never_reaches_the_agent() {
    let mut f = fixture().await;
    let (id, mut io) = writing_turn(&mut f).await;
    f.manager.send_message(&id, "second").await.unwrap();
    let second = message_id(&f.manager, &id, "second").await;
    let back = f.manager.withdraw_message(&id, &second).await.unwrap();
    assert_eq!(back, typed("second"));
    // Once only.
    assert!(refused(f.manager.withdraw_message(&id, &second).await));
    // The agent's next step and the end of its turn find nothing to hand.
    emit(&io, call_started("t1")).await;
    emit(&io, RunnerOutput::TurnEnded).await;

    let events = events_until(&f.manager, &id, 0, is_status(SessionStatus::Review)).await;
    assert_eq!(
        labels(&events)[4..],
        [
            "item_started",
            "user_message:second",
            "input_queued:nextstep",
            "input_withdrawn",
            "item_started",
            "agent_status:idle",
            "session_status:review",
        ]
    );
    // The message stays in the log; what follows names it.
    assert_eq!(events[5].id, second);
    assert_eq!(
        events[7].body,
        EventBody::InputWithdrawn {
            input_id: second.clone()
        }
    );
    assert_eq!(events[7].parent_id.as_ref(), Some(&second));
    assert!(io.inputs.try_recv().is_err());
}

#[tokio::test]
async fn a_message_the_agent_was_written_or_has_cannot_be_taken_back() {
    let mut f = fixture().await;
    let (id, mut io) = live_turn_on(&f.manager, &mut f.starts, running_call("t1")).await;
    // The prompt started the turn: it never waited.
    let first = message_id(&f.manager, &id, "first").await;
    assert!(refused(f.manager.withdraw_message(&id, &first).await));
    // Written while a tool call runs: it is the agent's to read.
    f.manager.send_message(&id, "second").await.unwrap();
    assert_eq!(within(io.inputs.recv()).await, written("second"));
    let second = message_id(&f.manager, &id, "second").await;
    assert!(refused(f.manager.withdraw_message(&id, &second).await));
    emit(&io, RunnerOutput::InputTaken).await;
    events_until(&f.manager, &id, 0, |event| {
        matches!(event.body, EventBody::InputHanded { .. })
    })
    .await;
    assert!(refused(f.manager.withdraw_message(&id, &second).await));
    let events = f.manager.store().subscribe(&id, 0).await.unwrap().backlog;
    assert!(
        !labels(&events).contains(&"input_withdrawn".to_owned()),
        "{:?}",
        labels(&events)
    );
}

#[tokio::test]
async fn only_a_message_of_the_users_in_the_session_can_be_taken_back() {
    let mut f = fixture().await;
    let (id, _io) = writing_turn(&mut f).await;
    let missing = |result: Result<WithdrawnMessage>| matches!(result, Err(Error::Missing(_)));
    assert!(missing(f.manager.withdraw_message(&id, "unknown").await));
    // An event of the agent's is no message of the user's.
    let events = f.manager.store().subscribe(&id, 0).await.unwrap().backlog;
    let started = events
        .iter()
        .find(|event| matches!(event.body, EventBody::ItemStarted { .. }))
        .unwrap();
    assert!(missing(f.manager.withdraw_message(&id, &started.id).await));
    // Nor is the user's message of another session.
    f.manager.send_message(&id, "second").await.unwrap();
    let second = message_id(&f.manager, &id, "second").await;
    let other = f
        .manager
        .create_session(request("other", None))
        .await
        .unwrap()
        .session
        .id;
    assert!(missing(f.manager.withdraw_message(&other, &second).await));
    assert!(matches!(
        f.manager.withdraw_message("no-such-session", &second).await,
        Err(Error::NotFound(_))
    ));
}

#[tokio::test]
async fn a_message_waiting_for_the_turn_to_end_taken_back_leaves_the_session_to_rest() {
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
    let second = message_id(&f.manager, &id, "second").await;
    assert_eq!(
        f.manager.withdraw_message(&id, &second).await.unwrap(),
        typed("second")
    );
    emit(&io, RunnerOutput::TurnEnded).await;

    let events = events_until(&f.manager, &id, 0, is_status(SessionStatus::Review)).await;
    assert_eq!(
        labels(&events)[4..],
        [
            "item_started",
            "user_message:second",
            "input_queued:turnend",
            "input_withdrawn",
            "agent_status:idle",
            "session_status:review",
        ]
    );
    assert!(io.inputs.try_recv().is_err());
}

#[tokio::test]
async fn a_held_message_a_stop_dropped_is_never_handed_and_can_be_taken_back() {
    let mut f = fixture().await;
    let (id, mut io) = writing_turn(&mut f).await;
    f.manager.send_message(&id, "second").await.unwrap();
    let stopping = tokio::spawn({
        let (manager, id) = (f.manager.clone(), id.clone());
        async move { manager.stop(&id).await }
    });
    assert_eq!(within(io.inputs.recv()).await, Some(RunnerInput::Stop));
    emit(&io, RunnerOutput::Exited(Exit::Ok)).await;
    within(stopping).await.unwrap().unwrap();

    let second = message_id(&f.manager, &id, "second").await;
    assert_eq!(
        f.manager.withdraw_message(&id, &second).await.unwrap(),
        typed("second")
    );
    // The next message continues the session with itself alone.
    f.manager.send_message(&id, "third").await.unwrap();
    let (again, _io) = within(f.starts.recv()).await.unwrap();
    assert_eq!(again.prompt, "third");
}

#[tokio::test]
async fn a_held_message_a_restart_dropped_is_never_handed_and_can_be_taken_back() {
    let mut f = fixture().await;
    let (id, io) = writing_turn(&mut f).await;
    f.manager.send_message(&id, "second").await.unwrap();
    let second = message_id(&f.manager, &id, "second").await;
    // The process dies here.
    f.manager.store().close().await;
    let Fixture {
        dir,
        manager,
        starts,
    } = f;
    drop((manager, starts, io));

    // Like every input that waited: the session failed with the restart,
    // and nothing hands the message any more.
    let (manager, mut starts) = manager_in(&dir, false).await;
    assert_eq!(
        manager.get(&id).await.unwrap().session.status,
        SessionStatus::Failed
    );
    assert_eq!(
        manager.withdraw_message(&id, &second).await.unwrap(),
        typed("second")
    );
    manager
        .send_message(&id, "after the restart")
        .await
        .unwrap();
    let (again, _io) = within(starts.recv()).await.unwrap();
    assert_eq!(again.prompt, "after the restart");
    let events = manager.store().subscribe(&id, 0).await.unwrap().backlog;
    let handed = events.iter().any(
        |event| matches!(&event.body, EventBody::InputHanded { input_id } if *input_id == second),
    );
    assert!(!handed, "{:?}", labels(&events));
}

#[tokio::test]
async fn a_message_taken_back_stays_taken_back_across_a_restart() {
    let mut f = fixture().await;
    let (id, io) = writing_turn(&mut f).await;
    f.manager.send_message(&id, "second").await.unwrap();
    let second = message_id(&f.manager, &id, "second").await;
    f.manager.withdraw_message(&id, &second).await.unwrap();
    f.manager.store().close().await;
    let Fixture {
        dir,
        manager,
        starts,
    } = f;
    drop((manager, starts, io));

    let (manager, mut starts) = manager_in(&dir, false).await;
    assert!(refused(manager.withdraw_message(&id, &second).await));
    manager
        .send_message(&id, "after the restart")
        .await
        .unwrap();
    let (again, _io) = within(starts.recv()).await.unwrap();
    assert_eq!(again.prompt, "after the restart");
}
