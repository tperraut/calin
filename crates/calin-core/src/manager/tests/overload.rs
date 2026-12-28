use calin_agents::{Discovery, DiscoveryFuture, MockRunner, Retry};
use calin_proto::{Fallback, ModelInfo, RunnerModel};

use super::auto_resume::said;
use super::orchestration::{Played, all_events, end_turn, input, nothing_for, play, say};
use super::*;
use crate::{ManualClock, SharedClock};

struct CatalogPuppet(Puppet);

impl Runner for CatalogPuppet {
    fn id(&self) -> &str {
        self.0.id()
    }

    fn discover(&self) -> DiscoveryFuture {
        if self.id() == "mock" {
            return MockRunner::default().discover();
        }
        Box::pin(async {
            let models = ["b", "a", "c"].map(|id| ModelInfo {
                id: id.into(),
                label: id.into(),
                description: String::new(),
                default: id == "a",
                output_price: None,
            });
            Discovery {
                signed_in: Some(true),
                models: Ok(models.into()),
            }
        })
    }

    fn takes_input_mid_turn(&self) -> bool {
        self.0.takes_input_mid_turn()
    }

    fn start(&self, params: StartParams) -> std::result::Result<AgentHandle, RunnerError> {
        self.0.start(params)
    }
}

async fn session(model: Option<&str>) -> (Fixture, Played, Arc<ManualClock>) {
    let dir = TempDir::new().unwrap();
    let clock = Arc::new(ManualClock::new(1_800_000_000_000));
    let config = ManagerConfig {
        clock: SharedClock::new(clock.clone()),
        ..config()
    };
    let store = Store::open(Home::new(dir.path())).await.unwrap();
    let (mut registry, _) = registry(false);
    let (sender, mut starts) = mpsc::unbounded_channel();
    for id in ["codex", "mock", "custom"] {
        registry.register(Arc::new(CatalogPuppet(Puppet {
            id,
            starts: sender.clone(),
            mid_turn: id == "mock",
        })));
    }
    let manager = SessionManager::start_with(store, registry, config)
        .await
        .unwrap();
    let mut request = request("publish once", Some("codex"));
    request.model = model.map(str::to_owned);
    manager.create_session(request).await.unwrap();
    let root = play(&mut starts).await;
    (
        Fixture {
            dir,
            manager,
            starts,
        },
        root,
        clock,
    )
}

async fn native(agent: &Played) {
    emit(
        &agent.io,
        RunnerOutput::NativeSession {
            id: "thread".into(),
            model: Some(agent.params.model.clone().unwrap_or_else(|| "a".into())),
        },
    )
    .await;
}

const BUSY: RunnerOutput = RunnerOutput::Retry(Retry::Overloaded);

async fn repeated(agent: &mut Played) {
    native(agent).await;
    emit(&agent.io, BUSY).await;
    emit(&agent.io, BUSY).await;
    assert_eq!(
        within(agent.io.inputs.recv()).await,
        Some(RunnerInput::Interrupt)
    );
}

async fn switched(starts: &mut Starts, agent: &mut Played, model: &str) -> Played {
    emit(&agent.io, RunnerOutput::TurnEnded).await;
    obey_stop(&mut agent.io).await;
    let next = play(starts).await;
    assert_eq!(next.agent, agent.agent);
    assert_eq!(next.params.resume.as_deref(), Some("thread"));
    assert_eq!(next.params.model.as_deref(), Some(model));
    next
}

#[tokio::test]
async fn recovery_uses_the_catalog_of_the_runner_that_reported_overload() {
    let (mut f, _, _) = session(None).await;
    let mut request = request("publish once", Some("custom"));
    request.model = Some("a".into());
    f.manager.create_session(request).await.unwrap();
    let mut agent = play(&mut f.starts).await;
    repeated(&mut agent).await;
    let next = switched(&mut f.starts, &mut agent, "b").await;
    let notices = said(&all_events(&f.manager, &next.id).await);
    assert!(notices.iter().any(|s| s.contains("Custom model `b`")));
}

#[tokio::test]
async fn mock_overload_recovers_with_its_own_catalog_and_cooldown() {
    let (mut f, root, _) = session(Some("mock-1")).await;
    let mut demo = request("publish once", Some("mock"));
    demo.model = Some("mock-1".into());
    f.manager.create_session(demo).await.unwrap();
    let mut mock = play(&mut f.starts).await;
    emit(&mock.io, RunnerOutput::InputTaken).await;
    repeated(&mut mock).await;
    let next = switched(&mut f.starts, &mut mock, "mock-2").await;
    assert_eq!(next.params.prompt, mock.params.prompt);
    let notices = said(&all_events(&f.manager, &next.id).await);
    assert_eq!(
        notices
            .iter()
            .filter(|s| s.contains("Mock model `mock-1` is overloaded. Mock is retrying."))
            .count(),
        2
    );
    assert!(
        notices
            .iter()
            .any(|s| s.contains("Continuing on Mock model `mock-2`"))
    );
    assert!(notices.iter().all(|s| !s.contains("Codex")));
    for (runner, expected) in [("mock", "mock-2"), ("codex", "mock-1")] {
        let spec = ChildSpec {
            runner: Some(runner.into()),
            model: Some("mock-1".into()),
            ..ChildSpec::default()
        };
        let child = f
            .manager
            .agent_dispatch_on(&root.agent, "worker", "work", None, spec)
            .await
            .unwrap();
        assert_eq!(child.session.selected_model.as_deref(), Some(expected));
    }
    let dispatches = said(&all_events(&f.manager, &root.id).await);
    assert_eq!(dispatches.len(), 1);
    assert!(dispatches[0].contains("Skipping Mock model `mock-1`"));
}

#[tokio::test]
async fn progress_and_unrelated_retries_break_the_overload_streak() {
    let (f, mut root, _) = session(None).await;
    native(&root).await;
    emit(&root.io, BUSY).await;
    say(&root, "m", "in progress").await;
    emit(&root.io, BUSY).await;
    emit(&root.io, RunnerOutput::Retry(Retry::Other)).await;
    emit(&root.io, BUSY).await;
    end_turn(&f.manager, &root).await;
    nothing_for(&mut root);
    let events = all_events(&f.manager, &root.id).await;
    let notices = said(&events);
    assert_eq!(notices.len(), 4, "{notices:?}");
    assert_eq!(notices.iter().filter(|s| s.contains("overload")).count(), 3);
    assert!(events.iter().all(|e| !matches!(
        e.body,
        EventBody::Limits { .. } | EventBody::ModelChanged { .. }
    )));
}

#[tokio::test]
async fn child_continues_once_on_the_preferred_model_and_keeps_queued_input() {
    let (mut f, root, _) = session(Some("a")).await;
    let manager = &f.manager;
    manager
        .update_settings(Settings {
            fallback: Fallback {
                enabled: true,
                order: [("mock", "b"), ("codex", "missing"), ("codex", "c")]
                    .map(|(runner, model)| RunnerModel {
                        runner: runner.into(),
                        model: Some(model.into()),
                    })
                    .into(),
            },
            ..Settings::default()
        })
        .await
        .unwrap();
    let settings = manager.settings().await;
    manager
        .agent_dispatch(&root.agent, "worker", "publish once", None)
        .await
        .unwrap();
    let mut child = play(&mut f.starts).await;
    say(&child, "m", "already published").await;
    manager.send_message(&child.id, "first").await.unwrap();
    repeated(&mut child).await;
    manager.send_message(&child.id, "second").await.unwrap();
    let mut next = switched(&mut f.starts, &mut child, "c").await;
    assert!(next.params.prompt.contains("Continue"));
    assert!(!next.params.prompt.contains("publish once"));
    for text in ["first", "second"] {
        emit(&next.io, RunnerOutput::TurnEnded).await;
        assert_eq!(input(&mut next).await, text);
    }
    assert_eq!(settings, manager.settings().await);
    assert_eq!(
        manager
            .get(&child.id)
            .await
            .unwrap()
            .session
            .selected_model
            .as_deref(),
        Some("c")
    );
    assert!(
        !all_events(manager, &root.id)
            .await
            .iter()
            .any(|e| matches!(e.body, EventBody::MessageReceived { .. }))
    );
}

#[tokio::test]
async fn dispatch_skips_an_overloaded_model_until_expiry() {
    for model in [None, Some("a")] {
        let (mut f, root, clock) = session(model).await;
        let manager = &f.manager;
        manager
            .agent_dispatch(&root.agent, "worker", "work", None)
            .await
            .unwrap();
        let mut child = play(&mut f.starts).await;
        repeated(&mut child).await;
        let running = switched(&mut f.starts, &mut child, "b").await;
        assert_eq!(running.params.prompt, child.params.prompt);
        clock.advance(599_999);
        for requested in [None, Some("a")] {
            let spec = ChildSpec {
                model: requested.map(str::to_owned),
                ..ChildSpec::default()
            };
            let dispatched = manager
                .agent_dispatch_on(&root.agent, "another", "work", None, spec)
                .await
                .unwrap();
            assert_eq!(dispatched.session.selected_model.as_deref(), Some("b"));
        }
        clock.advance(1);
        let fresh = manager
            .agent_dispatch(&root.agent, "fresh", "work", None)
            .await
            .unwrap();
        assert_eq!(fresh.session.selected_model.as_deref(), model);
    }
}

#[tokio::test]
async fn recovery_keeps_an_unanswered_follow_up_and_never_replays_a_tool_call() {
    let (mut f, mut root, _) = session(Some("a")).await;
    say(&root, "m", "published").await;
    f.manager
        .send_message(&root.id, "deploy once")
        .await
        .unwrap();
    emit(&root.io, RunnerOutput::TurnEnded).await;
    assert_eq!(input(&mut root).await, "deploy once");
    repeated(&mut root).await;
    let mut second = switched(&mut f.starts, &mut root, "b").await;
    assert_eq!(second.params.prompt, "deploy once");
    let call = tool("deploy", ToolKind::Execute, ItemStatus::Running, &[]);
    emit(
        &second.io,
        RunnerOutput::Event(EventBody::ItemStarted { item: call }),
    )
    .await;
    repeated(&mut second).await;
    let last = switched(&mut f.starts, &mut second, "c").await;
    assert!(last.params.prompt.contains("Continue"));
    assert!(!last.params.prompt.contains("deploy once"));
}

#[tokio::test]
async fn terminal_overload_switches_without_a_retry_or_interrupt() {
    let (mut f, mut root, _) = session(Some("a")).await;
    native(&root).await;
    f.manager.send_message(&root.id, "queued").await.unwrap();
    emit(&root.io, RunnerOutput::Retry(Retry::OverloadFailed)).await;
    let mut next = switched(&mut f.starts, &mut root, "b").await;
    assert_eq!(next.params.prompt, root.params.prompt);
    emit(&next.io, RunnerOutput::TurnEnded).await;
    assert_eq!(input(&mut next).await, "queued");
    let notices = said(&all_events(&f.manager, &root.id).await);
    assert_eq!(
        notices
            .iter()
            .filter(|s| s.contains("Continuing on"))
            .count(),
        1
    );
    assert!(!notices.iter().any(|s| s.contains("retrying")));
}

#[tokio::test]
async fn recovery_never_cycles_even_when_the_first_model_becomes_available_again() {
    let (mut f, mut root, clock) = session(Some("c")).await;
    repeated(&mut root).await;
    let mut second = switched(&mut f.starts, &mut root, "a").await;
    clock.advance(600_000);
    native(&second).await;
    emit(&second.io, BUSY).await;
    emit(&second.io, RunnerOutput::Retry(Retry::OverloadFailed)).await;
    let mut last = switched(&mut f.starts, &mut second, "b").await;
    assert_eq!(last.params.prompt, root.params.prompt);
    native(&last).await;
    emit(&last.io, BUSY).await;
    emit(&last.io, BUSY).await;
    end_turn(&f.manager, &last).await;
    nothing_for(&mut last);
    assert!(
        said(&all_events(&f.manager, &last.id).await)
            .iter()
            .any(|s| s.contains("No other Codex model"))
    );
}

#[tokio::test]
async fn recovery_rechecks_other_sessions_before_resuming_and_refuses_exhausted_dispatch() {
    let (mut f, mut root, _) = session(Some("a")).await;
    let mut request = request("another task", Some("codex"));
    request.model = Some("b".into());
    f.manager.create_session(request).await.unwrap();
    let mut other = play(&mut f.starts).await;
    repeated(&mut root).await;
    repeated(&mut other).await;
    let mut last = switched(&mut f.starts, &mut root, "c").await;
    native(&last).await;
    emit(&last.io, BUSY).await;
    emit(&last.io, BUSY).await;
    end_turn(&f.manager, &last).await;
    nothing_for(&mut last);
    assert!(matches!(
        f.manager.agent_dispatch(&other.agent,"worker","work",None).await,
        Err(Error::Conflict(reason)) if reason.contains("No other Codex model")
    ));
    emit(&other.io, RunnerOutput::TurnEnded).await;
    assert_eq!(input(&mut other).await, other.params.prompt);
}

#[tokio::test]
async fn a_user_model_choice_or_a_different_retry_does_not_drop_the_interrupted_turn() {
    for choice in [None, Some("c")] {
        let (mut f, mut root, _) = session(None).await;
        repeated(&mut root).await;
        if let Some(model) = choice {
            f.manager
                .set_model(&root.id, Some(model.into()))
                .await
                .unwrap();
        } else {
            emit(&root.io, RunnerOutput::Retry(Retry::Other)).await;
        }
        let next = switched(&mut f.starts, &mut root, choice.unwrap_or("b")).await;
        assert_eq!(next.params.prompt, root.params.prompt);
    }
}

#[tokio::test]
async fn terminal_overload_resumes_on_the_model_chosen_between_retries() {
    let (mut f, mut root, _) = session(Some("a")).await;
    native(&root).await;
    emit(&root.io, BUSY).await;
    events_until(&f.manager, &root.id, 0, |event| {
        said(std::slice::from_ref(event))
            .iter()
            .any(|text| text.contains("is retrying"))
    })
    .await;
    f.manager
        .set_model(&root.id, Some("c".into()))
        .await
        .unwrap();
    emit(&root.io, BUSY).await;
    emit(&root.io, RunnerOutput::Retry(Retry::OverloadFailed)).await;
    let next = switched(&mut f.starts, &mut root, "c").await;
    assert_eq!(next.params.prompt, root.params.prompt);
    let notices = said(&all_events(&f.manager, &root.id).await);
    assert_eq!(notices.iter().filter(|s| s.contains("Skipping")).count(), 1);
}

#[tokio::test]
async fn a_successful_retry_wins_the_interrupt_race() {
    let (mut f, mut root, _) = session(None).await;
    repeated(&mut root).await;
    emit(&root.io, RunnerOutput::Retry(Retry::Finished)).await;
    end_turn(&f.manager, &root).await;
    events_until(&f.manager, &root.id, 0, is_status(SessionStatus::Review)).await;
    nothing_for(&mut root);
    assert!(f.starts.try_recv().is_err());
}

#[tokio::test]
async fn a_clean_exit_instead_of_turn_end_keeps_the_continuation_ahead_of_the_queue() {
    let (mut f, mut root, _) = session(Some("a")).await;
    repeated(&mut root).await;
    f.manager.send_message(&root.id, "queued").await.unwrap();
    emit(&root.io, RunnerOutput::Exited(Exit::Ok)).await;
    let mut next = play(&mut f.starts).await;
    assert_eq!(next.params.model.as_deref(), Some("b"));
    assert_eq!(next.params.resume.as_deref(), Some("thread"));
    emit(&next.io, RunnerOutput::TurnEnded).await;
    assert_eq!(input(&mut next).await, "queued");
}

#[tokio::test]
async fn missing_native_conversation_never_replays_a_task() {
    let (mut f, mut root, _) = session(Some("a")).await;
    emit(&root.io, BUSY).await;
    emit(&root.io, BUSY).await;
    end_turn(&f.manager, &root).await;
    nothing_for(&mut root);
    assert!(f.starts.try_recv().is_err());
    assert!(
        said(&all_events(&f.manager, &root.id).await)
            .iter()
            .any(|s| s.contains("no conversation"))
    );
}

#[tokio::test]
async fn parent_cancellation_prevents_a_retrying_child_from_switching_models() {
    let (mut f, root, _) = session(Some("a")).await;
    f.manager
        .agent_dispatch(&root.agent, "worker", "work", None)
        .await
        .unwrap();
    let mut child = play(&mut f.starts).await;
    repeated(&mut child).await;
    let cancel = f.manager.agent_cancel_child(&root.agent, &child.id);
    let (result, ()) = tokio::join!(cancel, obey_stop(&mut child.io));
    result.unwrap();
    let ended = f.manager.get(&child.id).await.unwrap().session;
    assert_eq!(ended.status, SessionStatus::Cancelled);
    assert_eq!(ended.selected_model.as_deref(), Some("a"));
    assert!(f.starts.try_recv().is_err());
}

#[tokio::test]
async fn user_interrupt_or_stop_during_recovery_cancels_the_switch() {
    for stop in [false, true] {
        let (mut f, mut root, _) = session(None).await;
        repeated(&mut root).await;
        if stop {
            let (result, ()) = tokio::join!(f.manager.stop(&root.id), obey_stop(&mut root.io));
            result.unwrap();
        } else {
            f.manager.interrupt(&root.id).await.unwrap();
            end_turn(&f.manager, &root).await;
            nothing_for(&mut root);
        }
        assert!(f.starts.try_recv().is_err());
        assert_eq!(
            f.manager
                .get(&root.id)
                .await
                .unwrap()
                .session
                .selected_model,
            None
        );
    }
}

#[tokio::test]
async fn listed_models_carry_the_output_price_of_their_own_runner() {
    let (fixture, _root, _clock) = session(None).await;
    let catalog = br#"{"openai":{"models":{"a":{"cost":{"input":2,"output":8}}}},
        "anthropic":{"models":{"b":{"cost":{"input":4,"output":20}}}}}"#;
    let prices = async |runner: &str| {
        let runners = fixture.manager.runners().await;
        let found = runners.into_iter().find(|one| one.id == runner).unwrap();
        let priced = found.models.into_iter().map(|m| (m.id, m.output_price));
        priced.collect::<Vec<_>>()
    };
    let none = ["b", "a", "c"].map(|id| (id.to_owned(), None));
    assert_eq!(prices("codex").await, none);
    let store = fixture.manager.store();
    store.set_model_prices(catalog.to_vec()).await.unwrap();
    assert_eq!(prices("custom").await, none);
    let [b, _, c] = none;
    assert_eq!(prices("codex").await, [b, ("a".to_owned(), Some(8.0)), c]);
}
