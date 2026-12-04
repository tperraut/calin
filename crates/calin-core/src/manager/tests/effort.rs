//! The lead's effort: from the request or the settings, handed to the
//! runner, and changed between turns by starting the agent again on its
//! own conversation.

use calin_agents::RunnerInput;
use calin_proto::Effort;

use super::*;

#[tokio::test]
async fn an_effort_change_starts_the_lead_again_on_its_conversation() {
    let mut f = fixture().await;
    f.manager
        .update_settings(Settings {
            default_efforts: [("puppet".to_owned(), Effort::Low)].into(),
            ..Settings::default()
        })
        .await
        .unwrap();
    let created = f
        .manager
        .create_session(request("go", Some("puppet")))
        .await
        .unwrap();
    assert_eq!(created.session.effort, Some(Effort::Low));
    let id = created.session.id;
    let (first, mut io) = within(f.starts.recv()).await.unwrap();
    assert_eq!(first.effort, Some(Effort::Low));
    let announced = RunnerOutput::NativeSession {
        id: "conversation-1".to_owned(),
        model: None,
    };
    emit(&io, announced).await;
    emit(&io, RunnerOutput::TurnEnded).await;
    let events = events_until(&f.manager, &id, 0, is_status(SessionStatus::Review)).await;
    let detail = f.manager.get(&id).await.unwrap();
    assert_eq!(detail.agents[0].effort, Some(Effort::Low));

    f.manager
        .set_effort(&id, Some(Effort::Xhigh))
        .await
        .unwrap();
    // The same again records nothing.
    f.manager
        .set_effort(&id, Some(Effort::Xhigh))
        .await
        .unwrap();
    let detail = f.manager.get(&id).await.unwrap();
    assert_eq!(detail.session.effort, Some(Effort::Xhigh));
    assert_eq!(detail.agents[0].effort, Some(Effort::Xhigh));
    assert_eq!(detail.session.head_seq, events.len() as u64 + 1);

    // The next message stops the running agent and starts it again, on the
    // same conversation, with the new effort.
    let sending = f.manager.send_message(&id, "more");
    let (sent, stopped) = tokio::join!(sending, async {
        let input = within(io.inputs.recv()).await;
        emit(&io, RunnerOutput::Exited(Exit::Ok)).await;
        input
    });
    sent.unwrap();
    assert_eq!(stopped, Some(RunnerInput::Stop));
    let (second, _io) = within(f.starts.recv()).await.unwrap();
    assert_eq!(second.effort, Some(Effort::Xhigh));
    assert_eq!(second.resume.as_deref(), Some("conversation-1"));
    assert_eq!(second.agent_id, first.agent_id);
    assert_eq!(second.prompt, "more");
}

#[tokio::test]
async fn the_request_wins_over_the_default_and_an_archived_session_refuses() {
    let dir = TempDir::new().unwrap();
    let (manager, _starts) = manager_in(&dir, true).await;
    manager
        .update_settings(Settings {
            default_efforts: [("mock".to_owned(), Effort::Low)].into(),
            ..Settings::default()
        })
        .await
        .unwrap();
    let mut wanted = request("go", None);
    wanted.effort = Some(Effort::Medium);
    let id = manager.create_session(wanted).await.unwrap().session.id;
    events_until(&manager, &id, 0, is_status(SessionStatus::Review)).await;
    let detail = manager.get(&id).await.unwrap();
    assert_eq!(detail.session.effort, Some(Effort::Medium));
    assert_eq!(detail.agents[0].effort, Some(Effort::Medium));
    // The mock takes a change like any runner, and goes on.
    manager.set_effort(&id, None).await.unwrap();
    manager.send_message(&id, "again").await.unwrap();
    let seen = detail.session.head_seq + 1;
    events_until(&manager, &id, seen, is_status(SessionStatus::Review)).await;
    assert_eq!(manager.get(&id).await.unwrap().session.effort, None);

    manager.set_archived(&id, true).await.unwrap();
    let refused = manager.set_effort(&id, Some(Effort::High)).await;
    assert!(matches!(refused, Err(Error::Conflict(_))), "{refused:?}");
}
