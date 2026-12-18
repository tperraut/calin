use super::orchestration::{all_events, head, text_item};
use super::*;
use calin_proto::{Effort, IdleChoice, IdleMode, IdleResumeReason as Reason, TaskPreferences};

#[tokio::test]
async fn saved_task_preferences_survive_restart() {
    let dir = TempDir::new().unwrap();
    let (manager, _) = manager_in(&dir, false).await;
    let mut settings = serde_json::to_value(manager.settings().await).unwrap();
    let prefs = serde_json::json!({"idle_handoff":"ask","check_output":false});
    settings["task_preferences"] = prefs.clone();
    manager
        .update_settings(serde_json::from_value(settings).unwrap())
        .await
        .unwrap();
    manager.shutdown().await;
    manager.store().close().await;
    let (manager, _) = manager_in(&dir, false).await;
    assert_eq!(
        serde_json::to_value(manager.settings().await).unwrap()["task_preferences"],
        prefs
    );
}

async fn ask_default(manager: &SessionManager) {
    let mut settings = manager.settings().await;
    settings.task_preferences = Some(TaskPreferences {
        idle_handoff: Some(IdleMode::Ask),
        check_output: None,
    });
    manager.update_settings(settings).await.unwrap();
}

#[tokio::test]
async fn ask_leaves_uploads_staged_until_a_single_confirmed_send() {
    let dir = TempDir::new().unwrap();
    let (manager, mut starts) = manager_with(&dir, false, enabled()).await;
    let (first, mut original) = ready(&manager, &mut starts, vec![]).await;
    let id = &first.session_id;
    ask_default(&manager).await;
    let shot = manager
        .stage_attachment("test.png".into(), super::attachments::PNG.to_vec())
        .await
        .unwrap();
    let ids = [shot.id];
    let before = all_events(&manager, id).await;
    let offer = manager
        .send_follow_up(id, "check again", &ids, Some(IdleChoice::Check))
        .await
        .unwrap()
        .unwrap();
    assert_eq!(all_events(&manager, id).await, before);
    assert!(manager.attachments(id).await.unwrap().is_empty());
    assert!(starts.try_recv().is_err());
    let choice = Some(IdleChoice::Fresh(offer.after_seq));
    let send = manager.send_follow_up(id, "check again", &ids, choice);
    let (sent, ()) = tokio::join!(send, obey_stop(&mut original));
    assert!(sent.unwrap().is_none());
    let (next, _io) = within(starts.recv()).await.unwrap();
    assert_eq!(next.resume, None);
    assert_eq!(next.prompt.matches("check again").count(), 1);
    assert_eq!(manager.attachments(id).await.unwrap().len(), 1);
    assert!(
        manager
            .send_follow_up(id, "check again", &[], choice)
            .await
            .is_err()
    );
}

#[tokio::test]
async fn ask_resumes_for_older_clients_explicit_resume_and_ineligible_input() {
    let dir = TempDir::new().unwrap();
    let (manager, mut starts) = manager_with(&dir, false, enabled()).await;
    ask_default(&manager).await;
    for (text, choice) in [
        ("continue", None),
        ("/resume continue", Some(IdleChoice::Check)),
        ("continue", Some(IdleChoice::Check)),
    ] {
        let (first, mut old) = ready(&manager, &mut starts, vec![]).await;
        let id = &first.session_id;
        if choice.is_some() && text == "continue" {
            let after = head(&manager, id).await;
            emit(&old, usage(500)).await;
            events_until(&manager, id, after, |_| true).await;
        }
        assert!(
            manager
                .send_follow_up(id, text, &[], choice)
                .await
                .unwrap()
                .is_none()
        );
        assert_eq!(
            within(old.inputs.recv()).await,
            Some(RunnerInput::UserMessage("continue".into()))
        );
    }
}

#[tokio::test]
async fn stale_choice_does_not_consume_a_draft() {
    let dir = TempDir::new().unwrap();
    let (manager, mut starts) = manager_with(&dir, false, enabled()).await;
    let (first, old) = ready(&manager, &mut starts, vec![]).await;
    let id = &first.session_id;
    ask_default(&manager).await;
    let offer = manager
        .send_follow_up(id, "continue", &[], Some(IdleChoice::Check))
        .await
        .unwrap()
        .unwrap();
    emit(&old, usage(2)).await;
    events_until(&manager, id, offer.after_seq, |_| true).await;
    let before = head(&manager, id).await;
    assert!(matches!(
        manager
            .send_follow_up(
                id,
                "continue",
                &[],
                Some(IdleChoice::Fresh(offer.after_seq))
            )
            .await,
        Err(Error::Conflict(_))
    ));
    assert_eq!(head(&manager, id).await, before);
}

#[tokio::test]
async fn task_off_survives_restart_and_wins_over_saved_and_launch_defaults() {
    let dir = TempDir::new().unwrap();
    let (manager, mut starts) = manager_with(&dir, false, enabled()).await;
    let mut wanted = request("Review the parser", Some("puppet"));
    wanted.task_preferences = Some(TaskPreferences {
        idle_handoff: Some(IdleMode::Off),
        check_output: None,
    });
    let id = manager.create_session(wanted).await.unwrap().session.id;
    let (_, old) = within(starts.recv()).await.unwrap();
    emit(&old, native("first")).await;
    emit(
        &old,
        RunnerOutput::Event(EventBody::ItemCompleted {
            item: text_item("result", "Checked"),
        }),
    )
    .await;
    emit(&old, usage(123_456)).await;
    emit(&old, RunnerOutput::TurnEnded).await;
    events_until(&manager, &id, 0, is_status(SessionStatus::Review)).await;
    manager.shutdown().await;
    manager.store().close().await;
    drop((manager, old));
    let (manager, mut starts) = manager_with(&dir, false, enabled()).await;
    ask_default(&manager).await;
    assert!(
        manager
            .send_follow_up(&id, "go", &[], Some(IdleChoice::Check))
            .await
            .unwrap()
            .is_none()
    );
    let (next, _io) = within(starts.recv()).await.unwrap();
    assert_eq!(next.resume.as_deref(), Some("first"));
    assert!(
        !all_events(&manager, &id)
            .await
            .iter()
            .any(|e| matches!(e.body, EventBody::IdleReturn { .. }))
    );
}

fn enabled() -> ManagerConfig {
    ManagerConfig {
        idle_handoff: Some(IdleHandoff {
            observe_only: false,
            min_idle: Duration::ZERO,
            ..IdleHandoff::default()
        }),
        ..config()
    }
}

fn usage(tokens: u64) -> RunnerOutput {
    RunnerOutput::Event(EventBody::ContextUsage {
        used_tokens: tokens,
        max_tokens: 200_000,
        categories: vec![],
        details: vec![],
        estimated: false,
    })
}

fn native(id: &str) -> RunnerOutput {
    RunnerOutput::NativeSession {
        id: id.into(),
        model: Some("large".into()),
    }
}

async fn ready(
    manager: &SessionManager,
    starts: &mut Starts,
    repos: Vec<AttachRepoRequest>,
) -> (StartParams, AgentIo) {
    let mut wanted = request_in(
        PermissionMode::Ask,
        "Fix the parser without dependencies",
        Some("puppet"),
    );
    wanted.repos = repos;
    wanted.model = Some("large".into());
    wanted.effort = Some(Effort::High);
    let id = manager.create_session(wanted).await.unwrap().session.id;
    let (params, io) = within(starts.recv()).await.unwrap();
    emit(&io, native("original")).await;
    for path in std::iter::once(&params.cwd).chain(&params.add_dirs) {
        if !params.add_dirs.is_empty() {
            write_file(path, "parser.rs", "work in progress");
        }
    }
    emit(
        &io,
        RunnerOutput::Event(EventBody::ItemCompleted {
            item: text_item("summary", "Updated parser and tested Unicode"),
        }),
    )
    .await;
    emit(&io, usage(100_000)).await;
    emit(&io, RunnerOutput::TurnEnded).await;
    events_until(manager, &id, 0, is_status(SessionStatus::Review)).await;
    (params, io)
}

#[tokio::test]
async fn restart_after_review_uses_a_fresh_lead_once_in_both_worktrees() {
    let dir = TempDir::new().unwrap();
    let (manager, mut starts) = manager_with(&dir, false, config()).await;
    let api = registered(&manager, dir.path(), "api").await;
    let web = registered(&manager, dir.path(), "web").await;
    let (first, original) = ready(
        &manager,
        &mut starts,
        vec![attach(&api, None), attach(&web, None)],
    )
    .await;
    let id = &first.session_id;
    manager.shutdown().await;
    assert_eq!(
        manager.get(id).await.unwrap().session.status,
        SessionStatus::Review
    );
    manager.store().close().await;
    drop((manager, original));
    let (manager, mut starts) = manager_with(&dir, false, enabled()).await;
    let shot = manager
        .stage_attachment("test.png".into(), super::attachments::PNG.to_vec())
        .await
        .unwrap();
    manager
        .send_message_with(id, "Check the result", std::slice::from_ref(&shot.id))
        .await
        .unwrap();
    let (next, io) = within(starts.recv()).await.unwrap();
    assert_eq!(next.resume, None);
    assert_ne!(next.agent_id, first.agent_id);
    assert_eq!(next.cwd, first.cwd);
    assert_eq!(next.add_dirs, first.add_dirs);
    assert_eq!(next.add_dirs.len(), 1);
    for path in [&next.cwd, &next.add_dirs[0]] {
        assert_eq!(
            std::fs::read_to_string(path.join("parser.rs")).unwrap(),
            "work in progress"
        );
        assert!(
            next.system_prompt
                .as_deref()
                .unwrap()
                .contains(path.to_str().unwrap())
        );
    }
    assert!(next.prompt.contains("parser.rs"));
    assert!(next.prompt.contains("api") && next.prompt.contains("web"));
    assert_eq!(next.model, first.model);
    assert_eq!(next.effort, first.effort);
    assert_eq!(next.permission_mode, first.permission_mode);
    assert!(next.prompt.contains("without dependencies"));
    assert!(next.prompt.contains("tested Unicode"));
    assert_eq!(next.prompt.matches("Check the result").count(), 1);
    assert_eq!(next.prompt.matches(&shot.id).count(), 1);
    emit(&io, native("replacement")).await;
    emit(&io, RunnerOutput::TurnEnded).await;
    events_until(
        &manager,
        id,
        next.start_seq,
        is_status(SessionStatus::Review),
    )
    .await;
    manager.store().close().await;
    drop((manager, io));
    std::fs::remove_file(dir.path().join("calin.db")).unwrap();
    let (manager, mut starts) = manager_with(&dir, false, enabled()).await;
    manager
        .send_message(id, "continue after restart")
        .await
        .unwrap();
    let (again, _) = within(starts.recv()).await.unwrap();
    assert_eq!(again.resume.as_deref(), Some("replacement"));
    assert_eq!(again.prompt, "continue after restart");
    assert_eq!(again.agent_id, next.agent_id);
    assert_eq!(
        all_events(&manager, id)
            .await
            .iter()
            .filter(|event| matches!(event.body, EventBody::IdleReturn { fresh: true, .. }))
            .count(),
        1
    );
}

#[tokio::test]
async fn process_failure_or_crash_before_acknowledgement_preserves_the_original_resume() {
    for crash in [true, false] {
        let dir = TempDir::new().unwrap();
        let (manager, mut starts) = manager_with(&dir, false, enabled()).await;
        let (first, mut old) = ready(&manager, &mut starts, vec![]).await;
        let id = &first.session_id;
        let (sent, ()) = tokio::join!(manager.send_message(id, "check once"), obey_stop(&mut old));
        sent.unwrap();
        let (next, new) = within(starts.recv()).await.unwrap();
        assert_eq!(next.resume, None);
        if !crash {
            emit(
                &new,
                RunnerOutput::Exited(Exit::Error("start failed".into())),
            )
            .await;
            events_until(
                &manager,
                id,
                next.start_seq,
                is_status(SessionStatus::Failed),
            )
            .await;
        }
        manager.store().close().await;
        drop((manager, starts, new));
        let (manager, mut starts) = manager_with(&dir, false, enabled()).await;
        assert_eq!(
            manager.get(id).await.unwrap().session.status,
            SessionStatus::Failed
        );
        assert!(starts.try_recv().is_err());
        manager.send_message(id, "recover").await.unwrap();
        let (retry, _) = within(starts.recv()).await.unwrap();
        assert_eq!(retry.agent_id, first.agent_id);
        assert_eq!(retry.resume.as_deref(), Some("original"));
        assert_eq!(retry.prompt, "recover");
    }
}

#[tokio::test]
async fn stale_or_estimated_context_and_a_changed_model_keep_the_live_conversation() {
    let dir = TempDir::new().unwrap();
    let (manager, mut starts) = manager_with(&dir, false, enabled()).await;
    let mut estimated = usage(150_000);
    if let RunnerOutput::Event(EventBody::ContextUsage { estimated, .. }) = &mut estimated {
        *estimated = true;
    }
    for output in [
        estimated,
        usage(99_999),
        RunnerOutput::Event(EventBody::Compaction {
            action: calin_proto::CompactionAction::Observed,
            context: None,
        }),
        native("changed"),
        RunnerOutput::NativeSession {
            id: "original".into(),
            model: Some("small".into()),
        },
    ] {
        let (first, mut io) = ready(&manager, &mut starts, vec![]).await;
        let id = &first.session_id;
        let after = head(&manager, id).await;
        emit(&io, output).await;
        events_until(&manager, id, after, |_| true).await;
        manager.send_message(id, "stay").await.unwrap();
        assert_eq!(
            within(io.inputs.recv()).await,
            Some(RunnerInput::UserMessage("stay".into()))
        );
        assert!(starts.try_recv().is_err());
    }
}

#[tokio::test]
async fn a_context_update_while_stopping_invalidates_the_checkpoint() {
    let dir = TempDir::new().unwrap();
    let (manager, mut starts) = manager_with(&dir, false, enabled()).await;
    let (first, mut io) = ready(&manager, &mut starts, vec![]).await;
    let (sent, ()) = tokio::join!(manager.send_message(&first.session_id, "continue"), async {
        assert_eq!(within(io.inputs.recv()).await, Some(RunnerInput::Stop));
        emit(&io, usage(5)).await;
        emit(&io, RunnerOutput::Exited(Exit::Ok)).await;
    });
    sent.unwrap();
    let (next, _) = within(starts.recv()).await.unwrap();
    assert_eq!(next.resume.as_deref(), Some("original"));
    assert_eq!(next.prompt, "continue");
}

#[tokio::test]
async fn waiting_for_a_slot_never_turns_a_queued_message_into_a_handoff() {
    let dir = TempDir::new().unwrap();
    let (manager, mut starts) = manager_with(&dir, false, enabled()).await;
    super::queue::set_limit(&manager, 1).await;
    let (first, mut io) = ready(&manager, &mut starts, vec![]).await;
    let id = &first.session_id;
    manager
        .create_session(request("occupy slot", Some("puppet")))
        .await
        .unwrap();
    let (_, busy) = within(starts.recv()).await.unwrap();
    manager.send_message(id, "wait").await.unwrap();
    assert_eq!(
        manager.get(id).await.unwrap().session.status,
        SessionStatus::Queued
    );
    emit(&busy, RunnerOutput::TurnEnded).await;
    assert_eq!(
        within(io.inputs.recv()).await,
        Some(RunnerInput::UserMessage("wait".into()))
    );
    assert!(starts.try_recv().is_err());
}

#[tokio::test]
async fn matched_mock_tasks_finish_the_follow_up_and_reread_on_both_paths() {
    for observe_only in [true, false] {
        let dir = TempDir::new().unwrap();
        let config = ManagerConfig {
            idle_handoff: Some(IdleHandoff {
                observe_only,
                min_idle: Duration::ZERO,
                min_tokens: 1,
            }),
            ..config()
        };
        let (manager, _) = manager_with(&dir, true, config).await;
        let id = manager
            .create_session(request("Check the parser", None))
            .await
            .unwrap()
            .session
            .id;
        let mut after = 0;
        let last = if observe_only {
            "Read the result again"
        } else {
            "/resume Read the result again"
        };
        for message in [None, Some("Check the format"), Some(last)] {
            if let Some(text) = message {
                manager.send_message(&id, text).await.unwrap();
            }
            let turn = events_until(&manager, &id, after, is_status(SessionStatus::Review)).await;
            after = turn.last().unwrap().seq;
        }
        let events = all_events(&manager, &id).await;
        let mut decisions = vec![];
        for event in events {
            if let EventBody::IdleReturn {
                reason,
                eligible,
                fresh,
                checkpoint_bytes,
                ..
            } = event.body
            {
                assert!(eligible);
                assert_eq!(
                    reason,
                    if observe_only {
                        Some(Reason::ObserveOnly)
                    } else if fresh {
                        None
                    } else {
                        Some(Reason::ResumeRequested)
                    }
                );
                decisions.push((fresh, checkpoint_bytes.unwrap()));
            }
        }
        assert_eq!(decisions.len(), 2);
        assert_eq!(decisions[0].0, !observe_only);
        assert!(!decisions[1].0);
        let usage = manager
            .usage(None, None, UsageBy::Session, UsageFilter::default())
            .await
            .unwrap()
            .analytics
            .unwrap()
            .current;
        assert_eq!(
            (usage.tasks, usage.sessions, usage.failed_sessions),
            (1, 1, 0)
        );
        assert_eq!((usage.tokens_in, usage.tokens_out), (3600, 1050));
        assert_eq!(
            (usage.cache_read, usage.cache_write),
            (Some(2400), Some(300))
        );
        let leads = manager
            .get(&id)
            .await
            .unwrap()
            .agents
            .into_iter()
            .filter(|agent| agent.kind == AgentKind::Process)
            .count();
        assert_eq!(leads, if observe_only { 1 } else { 2 });
        println!(
            "observe={observe_only} turns=3 mock_usage={usage:?} prefix_bytes_sent={}",
            if observe_only { 0 } else { decisions[0].1 }
        );
    }
}

#[tokio::test]
async fn failed_spawn_cannot_replace_the_previous_lead() {
    let dir = TempDir::new().unwrap();
    let (manager, mut starts) = manager_with(&dir, false, enabled()).await;
    let (first, mut old) = ready(&manager, &mut starts, vec![]).await;
    let id = &first.session_id;
    drop(starts);
    let (sent, ()) = tokio::join!(manager.send_message(id, "check once"), obey_stop(&mut old));
    sent.unwrap();
    let detail = manager.get(id).await.unwrap();
    assert_eq!(detail.session.status, SessionStatus::Failed);
    assert_eq!(detail.agents.len(), 1);
    assert_eq!(
        detail.agents[0].native_session_id.as_deref(),
        Some("original")
    );
}

#[tokio::test]
async fn a_selection_before_dispatch_keeps_the_native_conversation() {
    let dir = TempDir::new().unwrap();
    let (manager, mut starts) = manager_with(&dir, false, enabled()).await;
    let (first, mut old) = ready(&manager, &mut starts, vec![]).await;
    let id = &first.session_id;
    manager.set_model(id, Some("small".into())).await.unwrap();
    let (sent, ()) = tokio::join!(manager.send_message(id, "continue"), obey_stop(&mut old));
    sent.unwrap();
    let (next, _) = within(starts.recv()).await.unwrap();
    assert_eq!(next.model.as_deref(), Some("small"));
    assert_eq!(next.resume.as_deref(), Some("original"));
    assert_eq!(next.prompt, "continue");
}

#[tokio::test]
async fn a_clean_turn_without_a_new_reading_never_inherits_the_previous_one() {
    let dir = TempDir::new().unwrap();
    let (manager, mut starts) = manager_with(&dir, false, enabled()).await;
    let (first, mut old) = ready(&manager, &mut starts, vec![]).await;
    let id = &first.session_id;
    let after = head(&manager, id).await;
    manager.send_message(id, "/resume stay").await.unwrap();
    assert_eq!(
        within(old.inputs.recv()).await,
        Some(RunnerInput::UserMessage("stay".into()))
    );
    emit(
        &old,
        RunnerOutput::Event(EventBody::ItemCompleted {
            item: text_item("next", "One more change"),
        }),
    )
    .await;
    emit(&old, RunnerOutput::TurnEnded).await;
    events_until(&manager, id, after, is_status(SessionStatus::Review)).await;
    manager.send_message(id, "more").await.unwrap();
    assert_eq!(
        within(old.inputs.recv()).await,
        Some(RunnerInput::UserMessage("more".into()))
    );
}

#[tokio::test]
async fn working_child_keeps_the_leads_conversation_open() {
    let dir = TempDir::new().unwrap();
    let (manager, mut starts) = manager_with(&dir, false, enabled()).await;
    let (first, mut old) = ready(&manager, &mut starts, vec![]).await;
    let root = AgentRef {
        session_id: first.session_id,
        agent_id: first.agent_id,
    };
    manager
        .agent_dispatch(&root, "review", "Review the fix", None)
        .await
        .unwrap();
    let (_child, _io) = within(starts.recv()).await.unwrap();
    manager
        .send_message(&root.session_id, "stay")
        .await
        .unwrap();
    assert_eq!(
        within(old.inputs.recv()).await,
        Some(RunnerInput::UserMessage("stay".into()))
    );
}

#[tokio::test]
async fn progress_followed_by_a_failed_tool_or_interrupt_is_not_a_result() {
    let dir = TempDir::new().unwrap();
    let config = ManagerConfig {
        idle_handoff: Some(IdleHandoff {
            min_idle: Duration::ZERO,
            ..IdleHandoff::default()
        }),
        ..config()
    };
    let (manager, mut starts) = manager_with(&dir, false, config).await;
    for interrupted in [false, true] {
        let id = manager
            .create_session(request("Fix the parser", Some("puppet")))
            .await
            .unwrap()
            .session
            .id;
        let (_, mut io) = within(starts.recv()).await.unwrap();
        emit(&io, native("original")).await;
        emit(
            &io,
            RunnerOutput::Event(EventBody::ItemCompleted {
                item: text_item("progress", "Starting checks"),
            }),
        )
        .await;
        emit(&io, usage(120_000)).await;
        if interrupted {
            events_until(&manager, &id, 0, |event| {
                matches!(event.body, EventBody::ContextUsage { .. })
            })
            .await;
            manager.interrupt(&id).await.unwrap();
            assert_eq!(within(io.inputs.recv()).await, Some(RunnerInput::Interrupt));
        } else {
            emit(
                &io,
                RunnerOutput::Event(EventBody::ItemCompleted {
                    item: tool("make check", ToolKind::Execute, ItemStatus::Failed, &[]),
                }),
            )
            .await;
        }
        emit(&io, RunnerOutput::TurnEnded).await;
        events_until(&manager, &id, 0, is_status(SessionStatus::Review)).await;
        manager.send_message(&id, "continue").await.unwrap();
        let events = all_events(&manager, &id).await;
        let decision = events
            .iter()
            .find(|e| matches!(e.body, EventBody::IdleReturn { .. }))
            .unwrap();
        let mut wire = serde_json::to_value(&decision.body).unwrap();
        wire.as_object_mut().unwrap().remove("reason");
        assert!(matches!(
            serde_json::from_value::<EventBody>(wire).unwrap(),
            EventBody::IdleReturn { reason: None, .. }
        ));
        assert_return(
            &events,
            120_000,
            None,
            Some(if interrupted {
                Reason::Interrupted
            } else {
                Reason::MissingResult
            }),
        );
    }
}

#[tokio::test]
async fn a_gap_before_idle_replays_the_missing_usage_for_recent_input() {
    let dir = TempDir::new().unwrap();
    let config = ManagerConfig {
        idle_handoff: Some(IdleHandoff::default()),
        ..config()
    };
    let (manager, mut starts) = manager_with(&dir, false, config).await;
    let id = manager
        .create_session(request("Fix the parser", Some("puppet")))
        .await
        .unwrap()
        .session
        .id;
    let (first, io) = within(starts.recv()).await.unwrap();
    emit(&io, native("original")).await;
    events_until(&manager, &id, 0, |event| {
        matches!(event.body, EventBody::AgentSession { .. })
    })
    .await;
    let RunnerOutput::Event(body) = usage(120_000) else {
        unreachable!()
    };
    manager
        .store()
        .append(
            &id,
            crate::store::EventDraft::new(body).agent(first.agent_id),
        )
        .await
        .unwrap();
    emit(&io, RunnerOutput::TurnEnded).await;
    events_until(&manager, &id, 0, is_status(SessionStatus::Review)).await;
    manager.send_message(&id, "go").await.unwrap();
    assert_return(
        &all_events(&manager, &id).await,
        120_000,
        None,
        Some(Reason::Recent),
    );
}

#[tokio::test]
async fn recent_input_records_the_live_reading_without_reopening_the_log() {
    let dir = TempDir::new().unwrap();
    let config = ManagerConfig {
        idle_handoff: Some(IdleHandoff::default()),
        ..config()
    };
    let (manager, mut starts) = manager_with(&dir, false, config).await;
    let (first, mut old) = ready(&manager, &mut starts, vec![]).await;
    let id = &first.session_id;
    let after = head(&manager, id).await;
    emit(&old, usage(123_456)).await;
    events_until(&manager, id, after, |event| {
        matches!(event.body, EventBody::ContextUsage { .. })
    })
    .await;
    let log = manager.store().home().log_path(id);
    let moved = dir.path().join("open-log");
    std::fs::rename(&log, &moved).unwrap();
    manager.send_message(id, "go").await.unwrap();
    std::fs::rename(&moved, &log).unwrap();
    assert_eq!(
        within(old.inputs.recv()).await,
        Some(RunnerInput::UserMessage("go".into()))
    );
    assert_return(
        &all_events(&manager, id).await,
        123_456,
        None,
        Some(Reason::Recent),
    );
}

#[tokio::test]
async fn only_the_last_reading_after_idle_counts_and_the_event_times_measure_the_gap() {
    let dir = TempDir::new().unwrap();
    let (manager, mut starts) = manager_with(&dir, false, enabled()).await;
    let (first, mut old) = ready(&manager, &mut starts, vec![]).await;
    let id = &first.session_id;
    let after = head(&manager, id).await;
    emit(&old, usage(100_001)).await;
    events_until(&manager, id, after, |e| {
        matches!(e.body, EventBody::ContextUsage { .. })
    })
    .await;
    let (sent, ()) = tokio::join!(manager.send_message(id, "go"), obey_stop(&mut old));
    sent.unwrap();
    let (next, _io) = within(starts.recv()).await.unwrap();
    assert_return(
        &all_events(&manager, id).await,
        100_001,
        Some((next.prompt.len() - "go".len()) as u32),
        None,
    );
}

fn assert_return(
    events: &[Event],
    tokens: u64,
    checkpoint_bytes: Option<u32>,
    reason: Option<Reason>,
) {
    let idle = events
        .iter()
        .find(|e| {
            matches!(
                e.body,
                EventBody::AgentStatus {
                    status: AgentStatus::Idle
                }
            )
        })
        .unwrap();
    let message = events
        .iter()
        .rev()
        .find(|e| matches!(e.body, EventBody::UserMessage { .. }))
        .unwrap();
    let decision = events
        .iter()
        .find(|e| matches!(e.body, EventBody::IdleReturn { .. }))
        .unwrap();
    assert_eq!(decision.parent_id.as_ref(), Some(&message.id));
    assert_eq!(
        decision.body,
        EventBody::IdleReturn {
            reason,
            idle_ms: Some(message.ts - idle.ts),
            used_tokens: Some(tokens),
            eligible: checkpoint_bytes.is_some(),
            fresh: checkpoint_bytes.is_some(),
            checkpoint_bytes,
        }
    );
}
