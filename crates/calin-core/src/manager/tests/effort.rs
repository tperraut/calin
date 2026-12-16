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

    let second = restart(&mut f, &id, &mut io).await.0;
    assert_eq!(second.effort, Some(Effort::Xhigh));
    assert_eq!(second.resume.as_deref(), Some("conversation-1"));
    assert_eq!(second.agent_id, first.agent_id);
    assert_eq!(second.prompt, "more");
}

async fn restart(f: &mut Fixture, id: &str, io: &mut AgentIo) -> (StartParams, AgentIo) {
    let sending = f.manager.send_message(id, "more");
    let (sent, ()) = tokio::join!(sending, obey_stop(io));
    sent.unwrap();
    within(f.starts.recv()).await.unwrap()
}

#[tokio::test]
async fn a_model_change_waits_for_the_turn_and_keeps_usage_on_the_model_that_ran() {
    let mut f = fixture().await;
    let mut wanted = request("go", Some("puppet"));
    wanted.model = Some("opus".into());
    wanted.effort = Some(Effort::High);
    let id = f.manager.create_session(wanted).await.unwrap().session.id;
    let (first, mut io) = within(f.starts.recv()).await.unwrap();
    for _ in 0..2 {
        f.manager
            .set_model(&id, Some("sonnet".into()))
            .await
            .unwrap();
    }
    assert!(matches!(
        io.inputs.try_recv(),
        Err(mpsc::error::TryRecvError::Empty)
    ));
    emit(
        &io,
        RunnerOutput::NativeSession {
            id: "conv".into(),
            model: Some("opus-v1".into()),
        },
    )
    .await;
    emit(
        &io,
        RunnerOutput::Event(EventBody::Usage {
            cache_read: None,
            cache_write: None,
            cost_usd: 1.0,
            tokens_in: 100,
            tokens_out: 20,
        }),
    )
    .await;
    emit(&io, RunnerOutput::TurnEnded).await;
    let events = events_until(&f.manager, &id, 0, is_status(SessionStatus::Review)).await;
    let changes: Vec<_> = events
        .iter()
        .filter(|e| matches!(e.body, EventBody::ModelChanged { .. }))
        .collect();
    assert_eq!(changes.len(), 1);
    assert_eq!(changes[0].agent_id.as_ref(), Some(&first.agent_id));
    let team = f.manager.team(&id).await.unwrap();
    assert_eq!(team[0].selected_model.as_deref(), Some("sonnet"));
    assert_eq!(team[0].model.as_deref(), Some("opus-v1"));
    let usage = f
        .manager
        .usage(None, None, UsageBy::Model, UsageFilter::default())
        .await
        .unwrap();
    assert_eq!(usage.rows.len(), 1);
    assert_eq!(usage.rows[0].key, "opus-v1");
    let (second, io) = restart(&mut f, &id, &mut io).await;
    assert_eq!(second.model.as_deref(), Some("sonnet"));
    assert_eq!(second.effort, first.effort);
    assert_eq!(second.resume.as_deref(), Some("conv"));
    assert_eq!(second.agent_id, first.agent_id);
    emit(
        &io,
        RunnerOutput::NativeSession {
            id: "conv".into(),
            model: Some("sonnet-v2".into()),
        },
    )
    .await;
    emit(&io, RunnerOutput::TurnEnded).await;
    events_until(
        &f.manager,
        &id,
        events.len() as u64,
        is_status(SessionStatus::Review),
    )
    .await;
    let detail = f.manager.get(&id).await.unwrap();
    assert_eq!(detail.session.model.as_deref(), Some("sonnet-v2"));
    f.manager
        .set_model(&id, Some("sonnet".into()))
        .await
        .unwrap();
    f.manager.store().close().await;
    drop((f.manager, io));
    std::fs::remove_file(f.dir.path().join("calin.db")).unwrap();
    let (manager, mut starts) = manager_in(&f.dir, false).await;
    assert_eq!(manager.get(&id).await.unwrap(), detail);
    manager.send_message(&id, "after restart").await.unwrap();
    let (third, _io) = within(starts.recv()).await.unwrap();
    assert_eq!(third.model.as_deref(), Some("sonnet"));
    assert_eq!(third.resume.as_deref(), Some("conv"));
}

#[tokio::test]
async fn a_queued_message_starts_the_next_turn_on_the_selected_model() {
    let mut f = fixture().await;
    let created = f
        .manager
        .create_session(request("go", Some("puppet")))
        .await
        .unwrap();
    let id = created.session.id;
    let (first, mut io) = within(f.starts.recv()).await.unwrap();
    f.manager.send_message(&id, "queued").await.unwrap();
    f.manager
        .set_model(&id, Some("sonnet".into()))
        .await
        .unwrap();
    emit(&io, RunnerOutput::TurnEnded).await;
    obey_stop(&mut io).await;
    let (second, _io) = within(f.starts.recv()).await.unwrap();
    assert_eq!(second.agent_id, first.agent_id);
    assert_eq!(second.prompt, "queued");
    assert_eq!(second.model.as_deref(), Some("sonnet"));
}

#[tokio::test]
async fn restoring_the_runner_default_survives_restart_and_a_mock_report() {
    let dir = TempDir::new().unwrap();
    let (manager, _) = manager_in(&dir, true).await;
    let mut wanted = request("go", None);
    wanted.model = Some("mock-2".into());
    let id = manager.create_session(wanted).await.unwrap().session.id;
    let events = events_until(&manager, &id, 0, is_status(SessionStatus::Review)).await;
    manager.set_model(&id, None).await.unwrap();
    manager.store().close().await;
    drop(manager);
    let (manager, _) = manager_in(&dir, true).await;
    manager.send_message(&id, "more").await.unwrap();
    events_until(
        &manager,
        &id,
        events.len() as u64,
        is_status(SessionStatus::Review),
    )
    .await;
    let team = manager.team(&id).await.unwrap();
    assert_eq!(team[0].selected_model, None);
    assert_eq!(team[0].model.as_deref(), Some("mock-1"));
    manager.set_archived(&id, true).await.unwrap();
    let refused = manager.set_model(&id, Some("mock-2".into())).await;
    assert!(matches!(refused, Err(Error::Conflict(_))));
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
