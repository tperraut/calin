//! Agents working together: subagents inside one process, child sessions
//! dispatched through Calin's tools, the notes and reports between them and
//! the questions an agent puts to the user.

use calin_agents::{PermissionAsk, SubagentStart, ToolAccess};
use calin_proto::{
    Agent, AgentMessage, Attention, EdgeKind, MessageKind, Question, Step, StepState,
};

use super::*;
use crate::manager::{CompactionDecision, Dispatched, DispatchedRepo, NoteOutcome};
use crate::tokens::AgentRef;

const TOOLS: &str = "http://127.0.0.1:4680/api/v1/mcp";

fn context(used_tokens: u64, max_tokens: u64) -> RunnerOutput {
    RunnerOutput::Event(EventBody::ContextUsage {
        used_tokens,
        max_tokens,
        categories: vec![],
        details: vec![],
        estimated: false,
    })
}

#[tokio::test]
async fn compaction_is_suggested_once_per_crossing_and_only_to_the_root_planner() {
    let mut tree = tree().await;
    let mut child = tree.dispatch("write").await;
    let manager = &tree.manager;
    emit(&child.io, context(80, 100)).await;
    emit(&child.io, RunnerOutput::CompactionAvailable(true)).await;
    for (used, max) in [
        (25, 100),
        (99, 0),
        (26, 100),
        (27, 100),
        (99, 0),
        (0, 100),
        (28, 100),
    ] {
        emit(&child.io, context(used, max)).await;
    }
    end_turn(manager, &child).await;
    nothing_for(&mut child);
    nothing_for(&mut tree.root);
    let events = all_events(manager, &child.id).await;
    let suggested = events
        .iter()
        .filter(|e| label(e) == "compaction:Suggested")
        .collect::<Vec<_>>();
    assert_eq!(suggested.len(), 1);
    assert_eq!(
        serde_json::to_value(&suggested[0].body).unwrap(),
        serde_json::json!({
            "type": "compaction",
            "action": "suggested",
            "context": { "threshold_percent": 25, "used_tokens": 26, "max_tokens": 100 }
        })
    );
    assert!(matches!(
        events[suggested[0].seq as usize - 2].body,
        EventBody::ContextUsage {
            used_tokens: 26,
            max_tokens: 100,
            ..
        }
    ));
    assert_eq!(
        suggested[0].parent_id.as_ref(),
        Some(&events[suggested[0].seq as usize - 2].id)
    );
    assert!(manager.take_compaction_suggestions(&child.agent).is_empty());
    end_turn(manager, &tree.root).await;
    let report = input(&mut tree.root).await;
    assert!(
        report.contains("decide_compaction") && report.contains(&child.id),
        "{report}"
    );
    assert!(
        manager
            .take_compaction_suggestions(&tree.root.agent)
            .is_empty()
    );
}

#[tokio::test]
async fn compaction_expires_when_the_current_threshold_no_longer_qualifies() {
    let tree = tree().await;
    let root = &tree.root;
    let manager = &tree.manager;
    emit(&root.io, RunnerOutput::CompactionAvailable(true)).await;
    emit(&root.io, context(25, 100)).await;
    until_label(manager, &root.id, 0, "context_usage").await;
    assert!(matches!(
        manager
            .agent_decide_compaction(&root.agent, &root.id, CompactionDecision::Compact)
            .await,
        Err(Error::Conflict(_))
    ));
    emit(&root.io, context(40, 100)).await;
    until_label(manager, &root.id, 0, "compaction:Suggested").await;
    manager
        .update_settings(Settings {
            compaction_threshold_percent: Some(40),
            ..Settings::default()
        })
        .await
        .unwrap();
    assert!(manager.take_compaction_suggestions(&root.agent).is_empty());
    assert!(matches!(
        manager
            .agent_decide_compaction(&root.agent, &root.id, CompactionDecision::Compact)
            .await,
        Err(Error::Conflict(_))
    ));
}

#[tokio::test]
async fn compaction_rejects_a_stopped_descendant_without_restarting_its_driver() {
    let mut tree = tree().await;
    let mut child = tree.dispatch("write").await;
    let manager = &tree.manager;
    emit(&child.io, RunnerOutput::CompactionAvailable(true)).await;
    emit(&child.io, context(40, 100)).await;
    until_label(manager, &child.id, 0, "compaction:Suggested").await;
    let id = child.id.clone();
    let (stopped, ()) = tokio::join!(manager.stop(&id), exit_on_stop(&mut child));
    stopped.unwrap();
    assert!(
        manager
            .take_compaction_suggestions(&tree.root.agent)
            .is_empty()
    );
    assert!(matches!(
        manager.agent_decide_compaction(&tree.root.agent, &id, CompactionDecision::Compact).await,
        Err(Error::Conflict(message)) if message.contains("no longer active")
    ));
}

#[tokio::test]
async fn choosing_a_new_model_cancels_pending_compaction() {
    let mut tree = tree().await;
    let root = &mut tree.root;
    let manager = &tree.manager;
    emit(&root.io, RunnerOutput::CompactionAvailable(true)).await;
    emit(&root.io, context(40, 100)).await;
    until_label(manager, &root.id, 0, "compaction:Suggested").await;
    manager
        .agent_decide_compaction(&root.agent, &root.id, CompactionDecision::Compact)
        .await
        .unwrap();
    manager
        .set_model(&root.id, Some("sonnet".into()))
        .await
        .unwrap();
    let events = all_events(manager, &root.id).await;
    assert!(events.iter().any(|e| label(e) == "compaction:Failed"));
    emit(&root.io, context(50, 100)).await;
    end_turn(manager, root).await;
    nothing_for(root);
    assert!(manager.take_compaction_suggestions(&root.agent).is_empty());
}

#[tokio::test]
async fn compaction_rechecks_approval_before_sending_to_the_provider() {
    for changed in [
        None,
        Some(context(0, 100)),
        Some(context(80, 0)),
        Some(context(25, 100)),
        Some(RunnerOutput::Event(EventBody::ContextUsage {
            used_tokens: 80,
            max_tokens: 100,
            estimated: true,
            categories: vec![],
            details: vec![],
        })),
        Some(RunnerOutput::CompactionAvailable(false)),
        Some(context(80, 200)),
        Some(RunnerOutput::NativeSession {
            id: "another".into(),
            model: Some("new-model".into()),
        }),
    ] {
        let mut tree = tree().await;
        let root = &mut tree.root;
        let manager = &tree.manager;
        emit(&root.io, RunnerOutput::CompactionAvailable(true)).await;
        emit(&root.io, context(30, 100)).await;
        until_label(manager, &root.id, 0, "compaction:Suggested").await;
        manager
            .agent_decide_compaction(&root.agent, &root.id, CompactionDecision::Compact)
            .await
            .unwrap();
        if let Some(output) = changed {
            emit(&root.io, output).await;
        } else {
            manager
                .update_settings(Settings {
                    compaction_threshold_percent: Some(31),
                    ..Settings::default()
                })
                .await
                .unwrap();
        }
        end_turn(manager, root).await;
        nothing_for(root);
        assert!(
            all_events(manager, &root.id)
                .await
                .iter()
                .any(|e| label(e) == "compaction:Failed")
        );
    }
}

#[tokio::test]
async fn compaction_defer_keeps_the_latest_context_without_repeating_the_note() {
    let tree = tree().await;
    let root = &tree.root;
    let manager = &tree.manager;
    emit(&root.io, RunnerOutput::CompactionAvailable(true)).await;
    emit(&root.io, context(30, 100)).await;
    until_label(manager, &root.id, 0, "compaction:Suggested").await;
    manager
        .agent_decide_compaction(&root.agent, &root.id, CompactionDecision::Defer)
        .await
        .unwrap();
    for used in [40, 50, 60] {
        let after = head(manager, &root.id).await;
        emit(&root.io, context(used, 100)).await;
        until_label(manager, &root.id, after, "context_usage").await;
        assert!(manager.take_compaction_suggestions(&root.agent).is_empty());
    }
    manager
        .update_settings(Settings {
            compaction_threshold_percent: Some(45),
            ..Settings::default()
        })
        .await
        .unwrap();
    manager
        .agent_decide_compaction(&root.agent, &root.id, CompactionDecision::Compact)
        .await
        .unwrap();
}

#[tokio::test]
async fn compaction_withdraws_stale_suggestions_if_support_disappears() {
    let mut tree = tree().await;
    let root = &mut tree.root;
    emit(&root.io, RunnerOutput::CompactionAvailable(true)).await;
    emit(&root.io, context(26, 100)).await;
    emit(&root.io, RunnerOutput::CompactionAvailable(false)).await;
    end_turn(&tree.manager, root).await;
    assert!(
        tree.manager
            .take_compaction_suggestions(&root.agent)
            .is_empty()
    );
}

#[tokio::test]
async fn compaction_requires_a_planner_even_at_the_root() {
    let Fixture {
        manager,
        mut starts,
        dir: _dir,
    } = fixture().await;
    manager.set_tool_endpoint(TOOLS);
    let mut req = request("review", Some("puppet"));
    req.role = Some("reviewer".into());
    manager.create_session(req).await.unwrap();
    let root = play(&mut starts).await;
    assert!(!manager.is_root_planner(&root.agent));
    emit(&root.io, RunnerOutput::CompactionAvailable(true)).await;
    emit(&root.io, context(30, 100)).await;
    end_turn(&manager, &root).await;
    assert!(manager.take_compaction_suggestions(&root.agent).is_empty());
    assert!(matches!(
        manager
            .agent_decide_compaction(&root.agent, &root.id, CompactionDecision::Compact)
            .await,
        Err(Error::Conflict(_))
    ));
}

#[tokio::test]
async fn compaction_of_self_waits_for_a_turn_boundary_and_holds_following_input() {
    use calin_proto::CompactionAction;
    let mut tree = tree().await;
    let root = &mut tree.root;
    let manager = &tree.manager;
    emit(&root.io, RunnerOutput::CompactionAvailable(true)).await;
    emit(&root.io, context(301, 1200)).await;
    until_label(manager, &root.id, 0, "compaction:Suggested").await;
    for decision in [CompactionDecision::Defer, CompactionDecision::Compact] {
        manager
            .agent_decide_compaction(&root.agent, &root.id, decision)
            .await
            .unwrap();
    }
    assert!(
        manager
            .agent_decide_compaction(&root.agent, &root.id, CompactionDecision::Compact)
            .await
            .is_err()
    );
    nothing_for(root);
    emit(&root.io, RunnerOutput::TurnEnded).await;
    assert_eq!(
        within(root.io.inputs.recv()).await,
        Some(RunnerInput::Compact)
    );
    manager.send_message(&root.id, "next").await.unwrap();
    nothing_for(root);
    emit(&root.io, observed_compaction()).await;
    emit(&root.io, context(100, 1200)).await;
    emit(&root.io, RunnerOutput::TurnEnded).await;
    assert_eq!(input(root).await, "next");
    emit(&root.io, context(302, 1200)).await;
    end_turn(manager, root).await;
    let actions = all_events(manager, &root.id)
        .await
        .into_iter()
        .filter_map(|e| match e.body {
            EventBody::Compaction { action, .. } => Some(action),
            _ => None,
        })
        .collect::<Vec<_>>();
    assert_eq!(
        actions,
        [
            CompactionAction::Suggested,
            CompactionAction::Deferred,
            CompactionAction::Requested,
            CompactionAction::Completed,
            CompactionAction::Suggested
        ]
    );
}

#[tokio::test]
async fn compaction_respects_team_and_planner_boundaries_and_rearms_after_a_decline() {
    let mut tree = tree().await;
    let root = tree.root.agent.clone();
    let planner = tree.dispatch_in(&root, "Plan", "planner").await;
    let mut coder = tree.dispatch_in(&planner.agent, "Code", "coder").await;
    let manager = &tree.manager;
    manager
        .update_settings(Settings {
            compaction_threshold_percent: Some(50),
            ..Settings::default()
        })
        .await
        .unwrap();
    manager
        .create_session(request("unrelated", Some("puppet")))
        .await
        .unwrap();
    let other = play(&mut tree.starts).await;
    emit(&coder.io, RunnerOutput::CompactionAvailable(true)).await;
    emit(&coder.io, context(500, 1000)).await;
    emit(&coder.io, context(u64::MAX / 2 + 1, u64::MAX)).await;
    let first = until_label(manager, &coder.id, 0, "compaction:Suggested").await;
    assert_eq!(
        first.iter().filter(|e| label(e) == "context_usage").count(),
        2
    );
    assert!(
        manager
            .take_compaction_suggestions(&planner.agent)
            .is_empty()
    );
    for denied in [&other.agent, &planner.agent, &coder.agent] {
        assert!(matches!(
            manager
                .agent_decide_compaction(denied, &coder.id, CompactionDecision::Compact)
                .await,
            Err(Error::Conflict(_))
        ));
    }
    manager
        .agent_decide_compaction(&root, &coder.id, CompactionDecision::Decline)
        .await
        .unwrap();
    let after = head(manager, &coder.id).await;
    for (used, max) in [(90, 100), (50, 100), (51, 100)] {
        emit(&coder.io, context(used, max)).await;
    }
    let second = until_label(manager, &coder.id, after, "compaction:Suggested").await;
    assert_eq!(second.len(), 4);
    nothing_for(&mut coder);
    manager
        .agent_decide_compaction(&root, &coder.id, CompactionDecision::Compact)
        .await
        .unwrap();
    emit(&coder.io, RunnerOutput::TurnEnded).await;
    assert_eq!(
        within(coder.io.inputs.recv()).await,
        Some(RunnerInput::Compact)
    );
}

fn observed_compaction() -> RunnerOutput {
    RunnerOutput::Event(EventBody::Compaction {
        action: calin_proto::CompactionAction::Observed,
        context: None,
    })
}

#[tokio::test]
async fn provider_compaction_supersedes_an_unsent_request() {
    let mut tree = tree().await;
    let root = &mut tree.root;
    let manager = &tree.manager;
    emit(&root.io, RunnerOutput::CompactionAvailable(true)).await;
    emit(&root.io, context(40, 100)).await;
    until_label(manager, &root.id, 0, "compaction:Suggested").await;
    manager
        .agent_decide_compaction(&root.agent, &root.id, CompactionDecision::Compact)
        .await
        .unwrap();
    emit(&root.io, observed_compaction()).await;
    end_turn(manager, root).await;
    nothing_for(root);
    let outcomes = labels(&all_events(manager, &root.id).await)
        .into_iter()
        .filter(|s| s.starts_with("compaction:"))
        .collect::<Vec<_>>();
    assert_eq!(
        outcomes,
        [
            "compaction:Suggested",
            "compaction:Requested",
            "compaction:Failed",
            "compaction:Observed"
        ]
    );
}

#[tokio::test]
async fn compaction_records_one_outcome_on_stop_or_process_exit() {
    for (started, confirmed) in [(false, false), (true, false), (true, true)] {
        let mut tree = tree().await;
        let mut child = tree.dispatch("write").await;
        let manager = &tree.manager;
        emit(&child.io, RunnerOutput::CompactionAvailable(true)).await;
        emit(&child.io, context(40, 100)).await;
        until_label(manager, &child.id, 0, "compaction:Suggested").await;
        manager
            .agent_decide_compaction(&tree.root.agent, &child.id, CompactionDecision::Compact)
            .await
            .unwrap();
        if started {
            emit(&child.io, RunnerOutput::TurnEnded).await;
            assert_eq!(
                within(child.io.inputs.recv()).await,
                Some(RunnerInput::Compact)
            );
            if confirmed {
                emit(&child.io, observed_compaction()).await;
            }
            emit(&child.io, RunnerOutput::Exited(Exit::Ok)).await;
            until_label(manager, &child.id, 0, "session_status:review").await;
        } else {
            let id = child.id.clone();
            let (stopped, ()) = tokio::join!(manager.stop(&id), exit_on_stop(&mut child));
            stopped.unwrap();
        }
        let outcomes = labels(&all_events(manager, &child.id).await)
            .into_iter()
            .filter(|s| s.starts_with("compaction:"))
            .collect::<Vec<_>>();
        assert_eq!(
            outcomes,
            [
                "compaction:Suggested",
                "compaction:Requested",
                if confirmed {
                    "compaction:Completed"
                } else {
                    "compaction:Failed"
                }
            ]
        );
    }
}

#[tokio::test]
async fn idle_compaction_refuses_an_interrupt_already_in_the_driver_queue() {
    let mut tree = tree().await;
    let mut child = tree.dispatch("write").await;
    let manager = &tree.manager;
    emit(&child.io, RunnerOutput::CompactionAvailable(true)).await;
    emit(&child.io, context(40, 100)).await;
    end_turn(manager, &child).await;
    until_label(manager, &child.id, 0, "session_status:review").await;
    manager
        .agent_decide_compaction(&tree.root.agent, &child.id, CompactionDecision::Compact)
        .await
        .unwrap();
    assert_eq!(
        within(child.io.inputs.recv()).await,
        Some(RunnerInput::Compact)
    );
    assert!(matches!(
        manager.interrupt(&child.id).await,
        Err(Error::Conflict(_))
    ));
    let stale = manager
        .command(&child.id, |reply| Command::Interrupt { reply })
        .await;
    assert!(matches!(stale, Err(Error::Conflict(_))));
    nothing_for(&mut child);
    emit(&child.io, observed_compaction()).await;
    end_turn(manager, &child).await;
    assert_eq!(status(manager, &child.id).await, SessionStatus::Review);
}

#[tokio::test]
async fn restart_closes_compaction_requests_once_in_active_and_idle_sessions() {
    let mut tree = tree().await;
    let mut child = tree.dispatch("write").await;
    let root = &tree.root;
    let manager = &tree.manager;
    for session in [&child, root] {
        emit(&session.io, RunnerOutput::CompactionAvailable(true)).await;
        emit(&session.io, context(40, 100)).await;
        until_label(manager, &session.id, 0, "compaction:Suggested").await;
    }
    end_turn(manager, &child).await;
    until_label(manager, &child.id, 0, "session_status:review").await;
    for target in [&child, root] {
        manager
            .agent_decide_compaction(&root.agent, &target.id, CompactionDecision::Compact)
            .await
            .unwrap();
    }
    assert_eq!(
        within(child.io.inputs.recv()).await,
        Some(RunnerInput::Compact)
    );
    let ids = [root.id.clone(), child.id.clone()];
    manager.store().close().await;
    let Tree {
        _dir: dir,
        clones: _clones,
        manager,
        starts,
        root,
        ..
    } = tree;
    drop((manager, starts, root, child));
    for _ in 0..2 {
        let (manager, _starts) = manager_in(&dir, false).await;
        for id in &ids {
            let events = all_events(&manager, id).await;
            let request = events
                .iter()
                .find(|e| label(e) == "compaction:Requested")
                .unwrap();
            let failures = events
                .iter()
                .filter(|e| label(e) == "compaction:Failed")
                .collect::<Vec<_>>();
            assert_eq!(failures.len(), 1);
            assert_eq!(failures[0].parent_id.as_ref(), Some(&request.id));
            assert_eq!(failures[0].agent_id, request.agent_id);
        }
        let idle = manager.get(&ids[1]).await.unwrap();
        assert_eq!(idle.session.status, SessionStatus::Review);
        assert!(idle.agents.iter().all(|a| a.status != AgentStatus::Running));
        manager.store().close().await;
    }
}

#[tokio::test]
async fn compaction_of_idle_child_only_resumes_for_new_work() {
    let mut tree = tree().await;
    let mut child = tree.dispatch("write").await;
    let manager = &tree.manager;
    emit(&child.io, RunnerOutput::CompactionAvailable(true)).await;
    emit(&child.io, context(40, 100)).await;
    end_turn(manager, &child).await;
    until_label(manager, &child.id, 0, "session_status:review").await;
    let before = head(manager, &child.id).await;
    manager
        .agent_decide_compaction(&tree.root.agent, &child.id, CompactionDecision::Compact)
        .await
        .unwrap();
    assert_eq!(
        within(child.io.inputs.recv()).await,
        Some(RunnerInput::Compact)
    );
    assert_eq!(status(manager, &child.id).await, SessionStatus::Review);
    manager.send_message(&child.id, "next").await.unwrap();
    nothing_for(&mut child);
    emit(&child.io, observed_compaction()).await;
    emit(&child.io, RunnerOutput::TurnEnded).await;
    assert_eq!(input(&mut child).await, "next");
    let events = all_events(manager, &child.id).await;
    let resumes: Vec<_> = events
        .iter()
        .filter(|e| e.seq > before && label(e) == "session_status:running")
        .collect();
    assert_eq!(resumes.len(), 1);
    assert!(
        events
            .iter()
            .any(|e| e.seq < resumes[0].seq && label(e) == "compaction:Completed")
    );
}

#[tokio::test]
async fn compaction_limit_holds_only_the_next_message_and_never_replays_previous_work() {
    let mut tree = tree().await;
    let root = &mut tree.root;
    let manager = &tree.manager;
    emit(&root.io, RunnerOutput::CompactionAvailable(true)).await;
    emit(&root.io, context(40, 100)).await;
    until_label(manager, &root.id, 0, "compaction:Suggested").await;
    manager
        .agent_decide_compaction(&root.agent, &root.id, CompactionDecision::Compact)
        .await
        .unwrap();
    emit(&root.io, RunnerOutput::TurnEnded).await;
    limit_with_pending_message(manager, root).await;
}

#[tokio::test]
async fn compaction_limit_on_idle_child_keeps_the_queued_message() {
    let mut tree = tree().await;
    let mut child = tree.dispatch("write").await;
    let manager = &tree.manager;
    emit(&child.io, RunnerOutput::CompactionAvailable(true)).await;
    emit(&child.io, context(40, 100)).await;
    end_turn(manager, &child).await;
    until_label(manager, &child.id, 0, "session_status:review").await;
    manager
        .agent_decide_compaction(&tree.root.agent, &child.id, CompactionDecision::Compact)
        .await
        .unwrap();
    limit_with_pending_message(manager, &mut child).await;
}

async fn limit_with_pending_message(manager: &SessionManager, root: &mut Played) {
    assert_eq!(
        within(root.io.inputs.recv()).await,
        Some(RunnerInput::Compact)
    );
    manager.send_message(&root.id, "next").await.unwrap();
    emit(
        &root.io,
        RunnerOutput::LimitReached(calin_agents::LimitReached {
            window: Some("five_hour".into()),
            resets_at: None,
        }),
    )
    .await;
    emit(&root.io, RunnerOutput::TurnEnded).await;
    let events = until_label(manager, &root.id, 0, "session_status:waiting").await;
    assert!(events.iter().any(|e| label(e) == "compaction:Failed"));
    nothing_for(root);
    manager.resume(&root.id).await.unwrap();
    assert_eq!(input(root).await, "next");
}

#[tokio::test]
async fn compaction_never_resolves_a_permission_request_or_bypasses_a_denial() {
    let mut tree = tree_in(PermissionMode::Ask).await;
    let root = &mut tree.root;
    let manager = &tree.manager;
    emit(&root.io, RunnerOutput::CompactionAvailable(true)).await;
    emit(&root.io, context(50, 100)).await;
    emit(&root.io, ask("bash", None)).await;
    waiting_request(manager, &root.id, 0).await;
    assert!(matches!(
        manager
            .agent_decide_compaction(&root.agent, &root.id, CompactionDecision::Compact)
            .await,
        Err(Error::Conflict(_))
    ));
    nothing_for(root);
    manager
        .resolve_permission(&root.id, "bash", PermissionDecision::Deny, None)
        .await
        .unwrap();
    assert!(matches!(
        within(root.io.inputs.recv()).await,
        Some(RunnerInput::PermissionDecision {
            decision: PermissionDecision::Deny,
            ..
        })
    ));
    end_turn(manager, root).await;
    nothing_for(root);
}

/// One session on the puppet runner: who its agent is and the agent's end.
pub(super) struct Played {
    pub(super) id: String,
    pub(super) agent: AgentRef,
    pub(super) params: StartParams,
    pub(super) io: AgentIo,
}

/// A root session ("start") with `api` attached for writing, its agent
/// started and its first turn still running; children are dispatched from it.
pub(super) struct Tree {
    pub(super) manager: SessionManager,
    pub(super) starts: Starts,
    pub(super) _dir: TempDir,
    clones: TempDir,
    pub(super) root: Played,
}

/// Takes the agent the puppet runner was just asked to start.
pub(super) async fn play(starts: &mut Starts) -> Played {
    let (params, io) = within(starts.recv()).await.unwrap();
    Played {
        id: params.session_id.clone(),
        agent: AgentRef {
            session_id: params.session_id.clone(),
            agent_id: params.agent_id.clone(),
        },
        params,
        io,
    }
}

async fn tree_in(mode: PermissionMode) -> Tree {
    tree_with_remote(mode, None).await
}

/// A tree whose `api` clone has `remote` as its `origin`, when given.
pub(super) async fn tree_with_remote(mode: PermissionMode, remote: Option<&str>) -> Tree {
    tree_of(mode, remote, fixture().await).await
}

pub(super) async fn tree_of(mode: PermissionMode, remote: Option<&str>, fixture: Fixture) -> Tree {
    let Fixture {
        manager,
        mut starts,
        dir,
    } = fixture;
    manager.set_tool_endpoint(TOOLS);
    let clones = TempDir::new().unwrap();
    let path = git_repo(clones.path(), "api");
    if let Some(remote) = remote {
        git(&path, &["remote", "add", "origin", remote]);
    }
    let api = manager
        .register_repo(RegisterRepoRequest {
            path: path.to_str().unwrap().to_owned(),
            name: None,
        })
        .await
        .unwrap();
    let mut wanted = request_in(mode, "start", Some("puppet"));
    wanted.repos = vec![attach(&api, None)];
    manager.create_session(wanted).await.unwrap();
    let root = play(&mut starts).await;
    Tree {
        manager,
        starts,
        _dir: dir,
        clones,
        root,
    }
}

pub(super) async fn tree() -> Tree {
    tree_in(PermissionMode::Autonomous).await
}

impl Tree {
    pub(super) async fn dispatch_with(
        &mut self,
        title: &str,
        brief: &str,
        repos: Option<&[&str]>,
    ) -> (Dispatched, Played) {
        let repos = repos.map(|names| names.iter().map(|name| (*name).to_owned()).collect());
        let dispatched = self
            .manager
            .agent_dispatch(&self.root.agent, title, brief, repos);
        let dispatched = within(dispatched).await.unwrap();
        let child = play(&mut self.starts).await;
        assert_eq!(child.id, dispatched.session.id);
        (dispatched, child)
    }

    /// Dispatches a child of the root with every `write` repo and takes its agent.
    pub(super) async fn dispatch(&mut self, title: &str) -> Played {
        self.dispatch_with(title, "Do the thing.", None).await.1
    }
}

pub(super) async fn all_events(manager: &SessionManager, id: &str) -> Vec<Event> {
    manager.store().subscribe(id, 0).await.unwrap().backlog
}

pub(super) async fn head(manager: &SessionManager, id: &str) -> u64 {
    manager.get(id).await.unwrap().session.head_seq
}

pub(super) async fn status(manager: &SessionManager, id: &str) -> SessionStatus {
    manager.get(id).await.unwrap().session.status
}

/// The session's events after `after`, up to the first with this label.
pub(super) async fn until_label(
    manager: &SessionManager,
    id: &str,
    after: u64,
    wanted: &str,
) -> Vec<Event> {
    events_until(manager, id, after, |event| label(event) == wanted).await
}

pub(super) async fn end_turn(manager: &SessionManager, played: &Played) {
    let after = head(manager, &played.id).await;
    emit(&played.io, RunnerOutput::TurnEnded).await;
    until_label(manager, &played.id, after, "agent_status:idle").await;
}

/// What the agent is handed next.
pub(super) async fn input(played: &mut Played) -> String {
    match within(played.io.inputs.recv()).await {
        Some(RunnerInput::UserMessage(text)) => text,
        other => panic!("expected a message for the agent, got {other:?}"),
    }
}

pub(super) fn nothing_for(played: &mut Played) {
    assert!(
        played.io.inputs.try_recv().is_err(),
        "the agent of {} was handed something",
        played.id
    );
}

/// Obeys the stop request the agent is about to get.
pub(super) async fn exit_on_stop(played: &mut Played) {
    assert_eq!(
        within(played.io.inputs.recv()).await,
        Some(RunnerInput::Stop)
    );
    emit(&played.io, RunnerOutput::Exited(Exit::Ok)).await;
}

pub(super) fn sent(events: &[Event]) -> Vec<(&Event, &AgentMessage)> {
    events
        .iter()
        .filter_map(|event| match &event.body {
            EventBody::MessageSent { message } => Some((event, message)),
            _ => None,
        })
        .collect()
}

pub(super) fn received(events: &[Event]) -> Vec<(&Event, &AgentMessage)> {
    events
        .iter()
        .filter_map(|event| match &event.body {
            EventBody::MessageReceived { message } => Some((event, message)),
            _ => None,
        })
        .collect()
}

pub(super) async fn repo_path(manager: &SessionManager, id: &str, name: &str) -> PathBuf {
    let repos = manager.get(id).await.unwrap().repos;
    let repo = repos.iter().find(|repo| repo.name == name);
    PathBuf::from(
        &repo
            .unwrap_or_else(|| panic!("{id} has no repo {name}"))
            .path,
    )
}

pub(super) fn commit(dir: &Path, file: &str, message: &str) -> String {
    write_file(dir, file, "content\n");
    git(dir, &["add", "-A"]);
    git(dir, &["commit", "-q", "-m", message]);
    git(dir, &["rev-parse", "HEAD"])
}

pub(super) fn text_item(id: &str, text: &str) -> Item {
    Item {
        id: id.to_owned(),
        status: ItemStatus::Completed,
        content: ItemContent::Text {
            text: text.to_owned(),
        },
    }
}

/// The agent says `text`, as one finished item.
pub(super) async fn say(played: &Played, id: &str, text: &str) {
    let running = EventBody::ItemStarted { item: item(id) };
    emit(&played.io, RunnerOutput::Event(running)).await;
    let done = EventBody::ItemCompleted {
        item: text_item(id, text),
    };
    emit(&played.io, RunnerOutput::Event(done)).await;
}

fn by_subagent(key: &str, body: EventBody) -> RunnerOutput {
    RunnerOutput::SubagentEvent {
        key: key.to_owned(),
        body,
    }
}

fn subagent(key: &str, parent: Option<&str>, role: &str, item_id: &str) -> RunnerOutput {
    RunnerOutput::SubagentStarted(SubagentStart {
        key: key.to_owned(),
        parent: parent.map(str::to_owned),
        role: role.to_owned(),
        description: format!("work of {key}"),
        item_id: Some(item_id.to_owned()),
    })
}

fn event_of_item<'a>(events: &'a [Event], item_id: &str, started: bool) -> &'a Event {
    let found = events.iter().find(|event| match &event.body {
        EventBody::ItemStarted { item } => started && item.id == item_id,
        EventBody::ItemCompleted { item } => !started && item.id == item_id,
        _ => false,
    });
    found.unwrap_or_else(|| panic!("no event of item {item_id}"))
}

#[tokio::test]
async fn subagents_are_agents_of_their_own_and_their_events_are_theirs() {
    let Tree {
        manager,
        root,
        _dir,
        clones: _clones,
        ..
    } = tree().await;
    let mut root = root;
    let io = &root.io;
    let lead = root.agent.agent_id.clone();
    let work = repo_path(&manager, &root.id, "api").await;
    let edited = work.join("src/x.rs").to_str().unwrap().to_owned();

    let task = |id: &str, status| tool(id, ToolKind::Task, status, &[]);
    let started = |item| EventBody::ItemStarted { item };
    let completed = |item| EventBody::ItemCompleted { item };
    emit(
        io,
        RunnerOutput::Event(started(task("task-1", ItemStatus::Running))),
    )
    .await;
    emit(io, subagent("k1", None, "explorer", "task-1")).await;
    let edit = |status| tool("e1", ToolKind::Edit, status, &[&edited]);
    emit(io, by_subagent("k1", started(edit(ItemStatus::Running)))).await;
    emit(
        io,
        by_subagent("k1", completed(edit(ItemStatus::Completed))),
    )
    .await;
    // The subagent asks; in `autonomous` mode the policy answers at once.
    let request = PermissionRequest {
        id: "p1".to_owned(),
        tool_name: "Bash".to_owned(),
        tool_kind: ToolKind::Execute,
        title: "ls".to_owned(),
        input: serde_json::json!({ "command": "ls" }),
        item_id: None,
        asks_user: None,
    };
    let asked = PermissionAsk {
        request,
        access: ToolAccess::Other,
        subagent: Some("k1".to_owned()),
    };
    emit(io, RunnerOutput::PermissionRequest(asked)).await;
    assert!(matches!(
        within(root.io.inputs.recv()).await,
        Some(RunnerInput::PermissionDecision { request_id, decision: PermissionDecision::Allow, .. })
            if request_id == "p1"
    ));
    let io = &root.io;
    // It starts a subagent of its own, which fails.
    emit(
        io,
        by_subagent("k1", started(task("task-2", ItemStatus::Running))),
    )
    .await;
    emit(io, subagent("k2", Some("k1"), "reviewer", "task-2")).await;
    emit(io, by_subagent("k2", started(item("t2")))).await;
    emit(io, by_subagent("k2", completed(text_item("t2", "nested")))).await;
    emit(
        io,
        RunnerOutput::SubagentEnded {
            key: "k2".to_owned(),
            ok: false,
        },
    )
    .await;
    emit(
        io,
        by_subagent("k1", completed(task("task-2", ItemStatus::Failed))),
    )
    .await;
    emit(
        io,
        RunnerOutput::SubagentEnded {
            key: "k1".to_owned(),
            ok: true,
        },
    )
    .await;
    emit(
        io,
        RunnerOutput::Event(completed(task("task-1", ItemStatus::Completed))),
    )
    .await;
    // Output that names a subagent that is not running is the lead's.
    emit(io, by_subagent("k1", started(item("late")))).await;
    emit(
        io,
        by_subagent("nobody", completed(text_item("late", "late"))),
    )
    .await;
    let usage = EventBody::Usage {
        cache_read: None,
        cache_write: None,
        cost_usd: 0.5,
        tokens_in: 100,
        tokens_out: 10,
    };
    emit(io, RunnerOutput::Event(usage)).await;
    emit(io, RunnerOutput::TurnEnded).await;
    let events = events_until(&manager, &root.id, 0, is_status(SessionStatus::Review)).await;

    let spawns: Vec<(&Event, &Agent)> = events
        .iter()
        .filter_map(|event| match &event.body {
            EventBody::AgentSpawned { agent } => Some((event, agent)),
            _ => None,
        })
        .collect();
    assert_eq!(spawns.len(), 3);
    let (first_event, first) = spawns[1];
    let (second_event, second) = spawns[2];
    assert_eq!(first.kind, AgentKind::Subagent);
    assert_eq!(first.parent_agent_id.as_ref(), Some(&lead));
    assert_eq!(
        (first.role.as_str(), first.runner.as_str()),
        ("explorer", "puppet")
    );
    assert_eq!(
        (first.status, first.model.as_ref()),
        (AgentStatus::Running, None)
    );
    assert_eq!(first.session_id, root.id);
    // Spawned by the tool call that started it; recorded by the orchestrator.
    let call = event_of_item(&events, "task-1", true);
    assert_eq!(first_event.parent_id.as_ref(), Some(&call.id));
    assert_eq!(first_event.agent_id, None);
    assert_eq!(call.agent_id.as_ref(), Some(&lead));
    // A subagent's subagent hangs under it.
    assert_eq!(second.kind, AgentKind::Subagent);
    assert_eq!(second.parent_agent_id.as_ref(), Some(&first.id));
    assert_eq!(second.role, "reviewer");
    let nested_call = event_of_item(&events, "task-2", true);
    assert_eq!(second_event.parent_id.as_ref(), Some(&nested_call.id));
    assert_eq!(nested_call.agent_id.as_ref(), Some(&first.id));

    let author = |event: &Event| event.agent_id.clone().unwrap();
    for item in ["e1", "task-2"] {
        assert_eq!(
            author(event_of_item(&events, item, true)),
            first.id,
            "{item}"
        );
        assert_eq!(
            author(event_of_item(&events, item, false)),
            first.id,
            "{item}"
        );
    }
    assert_eq!(author(event_of_item(&events, "t2", true)), second.id);
    assert_eq!(author(event_of_item(&events, "t2", false)), second.id);
    assert_eq!(author(event_of_item(&events, "task-1", false)), lead);
    assert_eq!(author(event_of_item(&events, "late", true)), lead);
    assert_eq!(author(event_of_item(&events, "late", false)), lead);
    for event in &events {
        match &event.body {
            // The file is the subagent's change, caused by its call.
            EventBody::FileChanged {
                session_repo_id,
                path,
                ..
            } => {
                assert_eq!(author(event), first.id);
                assert!(session_repo_id.is_some());
                assert_eq!(path, "src/x.rs");
                let call = event_of_item(&events, "e1", false);
                assert_eq!(event.parent_id.as_ref(), Some(&call.id));
            }
            EventBody::PermissionRequested { .. } | EventBody::PermissionResolved { .. } => {
                assert_eq!(author(event), first.id);
            }
            // The totals are the process's: they stay on the lead.
            EventBody::Usage { .. } => assert_eq!(author(event), lead),
            _ => {}
        }
    }
    let ends: Vec<(String, AgentStatus)> = events
        .iter()
        .filter_map(|event| match &event.body {
            EventBody::AgentStatus { status } => Some((author(event), *status)),
            _ => None,
        })
        .collect();
    assert_eq!(
        ends,
        [
            (second.id.clone(), AgentStatus::Failed),
            (first.id.clone(), AgentStatus::Done),
            (lead.clone(), AgentStatus::Idle),
        ]
    );

    let agents = manager.get(&root.id).await.unwrap().agents;
    let seen: Vec<(&str, AgentStatus, u64)> = agents
        .iter()
        .map(|agent| (agent.id.as_str(), agent.status, agent.tokens_in))
        .collect();
    assert_eq!(
        seen,
        [
            (lead.as_str(), AgentStatus::Idle, 100),
            (first.id.as_str(), AgentStatus::Done, 0),
            (second.id.as_str(), AgentStatus::Failed, 0),
        ]
    );

    // And so the graph and the timeline have them.
    let graph = manager.graph(&root.id, None).await.unwrap();
    let ids: Vec<&str> = graph.edges.iter().map(|edge| edge.id.as_str()).collect();
    assert!(ids.contains(&format!("spawned:agent:{lead}:agent:{}", first.id).as_str()));
    assert!(ids.contains(&format!("spawned:agent:{}:agent:{}", first.id, second.id).as_str()));
    assert!(ids.iter().any(|id| *id
        == format!(
            "changed:agent:{}:repo:{}",
            first.id,
            graph.nodes.last().unwrap().repo_id.as_ref().unwrap()
        )));
    let node = |id: &str| {
        graph
            .nodes
            .iter()
            .find(|node| node.id == format!("agent:{id}"))
            .unwrap()
    };
    // Named by the call that started it.
    assert_eq!(node(&first.id).label, "task-1");
    assert_eq!(
        node(&second.id).parent_id,
        Some(format!("agent:{}", first.id))
    );
    let timeline = manager.timeline(&root.id).await.unwrap();
    let lanes: Vec<&str> = timeline
        .lanes
        .iter()
        .map(|lane| lane.agent.id.as_str())
        .collect();
    assert_eq!(
        lanes,
        [lead.as_str(), first.id.as_str(), second.id.as_str()]
    );
    assert!(
        timeline
            .lanes
            .iter()
            .all(|lane| lane.spans.iter().all(|span| span.end.is_some()))
    );
    let kinds: Vec<EdgeKind> = timeline.arrows.iter().map(|arrow| arrow.kind).collect();
    assert_eq!(kinds, [EdgeKind::Spawned, EdgeKind::Spawned]);
}

#[tokio::test]
async fn subagents_still_running_end_with_their_process() {
    let mut tree = tree().await;
    let manager = tree.manager.clone();
    let started = EventBody::ItemStarted {
        item: tool("task-1", ToolKind::Task, ItemStatus::Running, &[]),
    };
    emit(&tree.root.io, RunnerOutput::Event(started)).await;
    emit(&tree.root.io, subagent("k1", None, "explorer", "task-1")).await;
    until_label(&manager, &tree.root.id, 0, "item_started").await;

    let stopping = tokio::spawn({
        let (manager, id) = (manager.clone(), tree.root.id.clone());
        async move { manager.stop(&id).await }
    });
    exit_on_stop(&mut tree.root).await;
    within(stopping).await.unwrap().unwrap();
    let agents = manager.get(&tree.root.id).await.unwrap().agents;
    assert_eq!(agents.len(), 2);
    assert_eq!(agents[1].kind, AgentKind::Subagent);
    assert_eq!(agents[1].status, AgentStatus::Stopped);
    let events = all_events(&manager, &tree.root.id).await;
    // The subagent first, then the agent whose process it lived in.
    assert_eq!(
        labels(&events)[events.len() - 3..],
        [
            "agent_status:stopped",
            "agent_status:stopped",
            "session_status:cancelled"
        ]
    );
    assert_eq!(
        events[events.len() - 3].agent_id.as_ref(),
        Some(&agents[1].id)
    );
}

/// The label the graph gives the one subagent of the session.
async fn subagent_label(store: &Store, id: &str) -> String {
    let nodes = store.graph(id, None).await.unwrap().nodes;
    let node = nodes.into_iter().find(|node| {
        node.agent
            .as_ref()
            .is_some_and(|agent| agent.kind == AgentKind::Subagent)
    });
    node.expect("a subagent").label
}

#[tokio::test]
async fn a_subagent_that_starts_after_its_call_returned_is_named_after_it() {
    let tree = tree().await;
    let (manager, id, io) = (&tree.manager, &tree.root.id, &tree.root.io);
    let call = |status| tool("quick", ToolKind::Task, status, &[]);
    let started = EventBody::ItemStarted {
        item: call(ItemStatus::Running),
    };
    emit(io, RunnerOutput::Event(started)).await;
    let completed = EventBody::ItemCompleted {
        item: call(ItemStatus::Completed),
    };
    emit(io, RunnerOutput::Event(completed)).await;
    emit(io, subagent("k1", None, "subagent", "quick")).await;
    emit(io, RunnerOutput::TurnEnded).await;
    let events = events_until(manager, id, 0, is_status(SessionStatus::Review)).await;

    let spawn = events.iter().rfind(|event| {
        matches!(&event.body, EventBody::AgentSpawned { agent } if agent.kind == AgentKind::Subagent)
    });
    assert_eq!(
        spawn.unwrap().parent_id.as_ref(),
        Some(&event_of_item(&events, "quick", true).id)
    );
    assert_eq!(subagent_label(manager.store(), id).await, "quick");
    let (_copy, rebuilt) = reindexed(tree._dir.path()).await;
    assert_eq!(subagent_label(&rebuilt, id).await, "quick");
    rebuilt.close().await;
}

#[tokio::test]
async fn a_request_the_runner_voids_closes_alone_and_can_no_longer_be_allowed() {
    let mut tree = tree_in(PermissionMode::Ask).await;
    let (manager, id) = (tree.manager.clone(), tree.root.id.clone());
    let void = |request: &str| RunnerOutput::PermissionVoid(request.to_owned());
    let io = &tree.root.io;
    emit(io, ask("gone", None)).await;
    emit(io, ask("kept", None)).await;
    emit(io, void("gone")).await;
    let closed = until_resolved(&manager, &id, 0).await;
    assert_eq!(closed.last().unwrap().body, expired_body("gone"));
    assert_eq!(status(&manager, &id).await, SessionStatus::Waiting);

    let late = manager
        .resolve_permission(&id, "gone", PermissionDecision::AllowSession, None)
        .await;
    assert!(late.is_err());
    emit(&tree.root.io, void("kept")).await;
    let seen = closed.len() as u64;
    events_until(&manager, &id, seen, is_status(SessionStatus::Running)).await;

    emit(&tree.root.io, ask("next", None)).await;
    emit(&tree.root.io, void("next")).await;
    let open = until_resolved(&manager, &id, seen + 2).await;
    assert_eq!(open.last().unwrap().body, expired_body("next"));
    assert!(tree.root.io.inputs.try_recv().is_err());
}

#[tokio::test]
async fn a_subagent_that_ends_takes_its_open_requests_with_it_and_no_others() {
    let mut tree = tree_in(PermissionMode::Ask).await;
    let (manager, id) = (tree.manager.clone(), tree.root.id.clone());
    let io = &tree.root.io;
    emit(io, subagent("s1", None, "subagent", "call")).await;
    emit(io, ask("lead", None)).await;
    emit(io, subagent_ask("p1")).await;
    let ended = |key: &str| RunnerOutput::SubagentEnded {
        key: key.to_owned(),
        ok: false,
    };
    emit(io, ended("s1")).await;
    let failed = |event: &Event| {
        matches!(
            event.body,
            EventBody::AgentStatus {
                status: AgentStatus::Failed
            }
        )
    };
    let events = events_until(&manager, &id, 0, failed).await;
    assert_eq!(events[events.len() - 2].body, expired_body("p1"));
    let subagent_id = events.last().unwrap().agent_id.clone();
    assert_eq!(events[events.len() - 2].agent_id, subagent_id);
    // The lead's own request still waits for the user.
    assert_eq!(status(&manager, &id).await, SessionStatus::Waiting);

    let seen = events.len() as u64;
    let allow = PermissionDecision::Allow;
    manager
        .resolve_permission(&id, "lead", allow, None)
        .await
        .unwrap();
    assert!(matches!(
        within(tree.root.io.inputs.recv()).await,
        Some(RunnerInput::PermissionDecision { request_id, .. }) if request_id == "lead"
    ));
    let running = events_until(&manager, &id, seen, is_status(SessionStatus::Running)).await;

    let io = &tree.root.io;
    emit(io, subagent("s1", None, "subagent", "call")).await;
    emit(io, subagent_ask("p2")).await;
    emit(io, ended("s1")).await;
    let seen = seen + running.len() as u64;
    let rest = events_until(&manager, &id, seen, is_status(SessionStatus::Running)).await;
    assert_eq!(
        labels(&rest)[labels(&rest).len() - 3..],
        [
            "permission_resolved:deny:expired",
            "agent_status:failed",
            "session_status:running"
        ]
    );
    let open = manager.store().open_permissions(Some(&id)).await.unwrap();
    assert!(open.is_empty());
}

#[tokio::test]
async fn what_an_agent_says_while_it_stops_is_kept_and_what_it_asks_then_expires() {
    let Fixture {
        manager,
        mut starts,
        dir: _dir,
    } = fixture().await;
    let id = manager
        .create_session(request("work", Some("puppet")))
        .await
        .unwrap()
        .session
        .id;
    let played = play(&mut starts).await;
    let task = tool("task-1", ToolKind::Task, ItemStatus::Running, &[]);
    emit(
        &played.io,
        RunnerOutput::Event(EventBody::ItemStarted { item: task.clone() }),
    )
    .await;
    let before = until_label(&manager, &id, 0, "item_started").await;
    let task_started = before.last().unwrap().clone();

    let stopping = tokio::spawn({
        let (manager, id) = (manager.clone(), id.clone());
        async move { manager.stop(&id).await }
    });
    let mut played = played;
    assert_eq!(
        within(played.io.inputs.recv()).await,
        Some(RunnerInput::Stop)
    );
    // The agent finishes what it was saying before it notices.
    emit(&played.io, subagent("k1", None, "explorer", "task-1")).await;
    let sub_item = EventBody::ItemStarted { item: item("s1") };
    let said = RunnerOutput::SubagentEvent {
        key: "k1".to_owned(),
        body: sub_item,
    };
    emit(&played.io, said).await;
    let ended = RunnerOutput::SubagentEnded {
        key: "k1".to_owned(),
        ok: true,
    };
    emit(&played.io, ended).await;
    emit(&played.io, ask("p1", Some("task-1"))).await;
    let window = calin_proto::LimitWindow {
        name: "five_hour".to_owned(),
        used: 0.5,
        resets_at: None,
        refused: false,
    };
    emit(&played.io, RunnerOutput::Limits(vec![window])).await;
    let native = RunnerOutput::NativeSession {
        id: "native-1".to_owned(),
        model: Some("model-2".to_owned()),
    };
    emit(&played.io, native).await;
    emit(&played.io, RunnerOutput::TurnEnded).await;
    let done = tool("task-1", ToolKind::Task, ItemStatus::Completed, &[]);
    emit(
        &played.io,
        RunnerOutput::Event(EventBody::ItemCompleted { item: done }),
    )
    .await;
    emit(&played.io, RunnerOutput::Exited(Exit::Ok)).await;
    within(stopping).await.unwrap().unwrap();

    let events = all_events(&manager, &id).await;
    let after = &events[before.len()..];
    assert_eq!(
        labels(after),
        [
            "agent_spawned",
            "item_started",
            "agent_status:done",
            "permission_requested:Bash",
            "permission_resolved:deny:expired",
            "limits",
            "agent_session",
            "item_completed",
            "agent_status:stopped",
            "session_status:cancelled",
        ]
    );
    let detail = manager.get(&id).await.unwrap();
    let (lead, sub) = (&detail.agents[0], &detail.agents[1]);
    // The subagent was started by the tool call, and its item is its own.
    assert_eq!(after[0].parent_id.as_ref(), Some(&task_started.id));
    assert_eq!(after[1].agent_id.as_ref(), Some(&sub.id));
    assert_eq!(sub.status, AgentStatus::Done);
    // Nobody will answer a request asked while stopping.
    assert_eq!(after[3].parent_id.as_ref(), Some(&task_started.id));
    assert_eq!(after[4].body, expired_body("p1"));
    assert_eq!(after[4].parent_id.as_ref(), Some(&after[3].id));
    assert_eq!(lead.native_session_id.as_deref(), Some("native-1"));
    assert_eq!(lead.model.as_deref(), Some("model-2"));
    assert_eq!(lead.status, AgentStatus::Stopped);
    assert_eq!(after[7].agent_id.as_ref(), Some(&lead.id));
}

#[tokio::test]
async fn a_child_starts_on_its_own_branch_at_the_parents_commit() {
    let mut tree = tree().await;
    let manager = tree.manager.clone();
    let root_id = tree.root.id.clone();
    let lead = tree.root.agent.agent_id.clone();
    let work = repo_path(&manager, &root_id, "api").await;
    let commit = commit(&work, "feature.txt", "feature");
    // Work the parent has not committed stays with the parent.
    write_file(&work, "scratch.txt", "not committed\n");
    let before = head(&manager, &root_id).await;

    let brief = "Document the feature.\nBe brief.";
    let (dispatched, child) = tree.dispatch_with("Write the docs", brief, None).await;
    assert_eq!(
        dispatched.repos,
        [DispatchedRepo {
            name: "api".to_owned(),
            commit: commit.clone(),
            dirty: true,
        }]
    );
    // An ordinary session, with the parent's runner and permission mode.
    let session = &dispatched.session;
    assert_eq!(session.parent_session_id.as_ref(), Some(&root_id));
    assert_eq!(session.root_session_id, root_id);
    assert_eq!(
        (session.title.as_str(), session.prompt.as_str()),
        ("Write the docs", brief)
    );
    assert_eq!(session.runner, "puppet");
    assert_eq!(session.permission_mode, PermissionMode::Autonomous);
    let listed = manager.list().await.unwrap();
    let ids: Vec<&str> = listed.iter().map(|session| session.id.as_str()).collect();
    assert_eq!(ids, [child.id.as_str(), root_id.as_str()]);

    // The brief is a message from the parent's agent to the child's.
    let parent_events = all_events(&manager, &root_id).await;
    let sent_events = sent(&parent_events);
    assert_eq!(sent_events.len(), 1);
    let (sent_event, message) = sent_events[0];
    assert_eq!(sent_event.seq, before + 1);
    assert_eq!(sent_event.agent_id.as_ref(), Some(&lead));
    assert_eq!(message.kind, MessageKind::Dispatch);
    assert_eq!(message.body, brief);
    assert_eq!(message.from_session_id, root_id);
    assert_eq!(message.from_agent_id.as_ref(), Some(&lead));
    assert_eq!(message.to_session_id, child.id);
    assert_eq!(message.to_agent_id.as_ref(), Some(&child.agent.agent_id));
    assert_eq!(message.in_reply_to, None);
    assert!(received(&parent_events).is_empty());

    let events = until_label(&manager, &child.id, 0, "agent_spawned").await;
    assert_eq!(
        labels(&events),
        [
            "session_status:queued",
            "message_received:dispatch",
            "session_status:preparing",
            "repo_attached:api",
            "session_status:running",
            "agent_spawned",
        ]
    );
    let (received_event, got) = received(&events)[0];
    assert_eq!(got, message);
    assert_eq!(received_event.parent_id.as_ref(), Some(&sent_event.id));
    assert_eq!(received_event.agent_id, None);
    // The brief is what caused the child's turn.
    assert_eq!(events[5].parent_id.as_ref(), Some(&received_event.id));
    let EventBody::AgentSpawned { agent } = &events[5].body else {
        unreachable!()
    };
    assert_eq!(agent.id, child.agent.agent_id);
    assert_eq!(agent.role, "lead");

    // What its agent is handed says where it comes from.
    assert!(
        child
            .params
            .prompt
            .starts_with("[Calin] Brief from the session that dispatched you (\"start\").")
    );
    assert!(child.params.prompt.ends_with(brief));
    let system = child.params.system_prompt.as_deref().unwrap();
    assert!(system.contains("You are a child session"));
    assert!(system.contains("\"start\""));
    assert!(system.contains("call the `report` tool"));
    assert!(!system.contains("`dispatch` starts a child session"));
    // Only an agent that may dispatch is shown the team it chooses from.
    assert!(!system.contains("## Your team"));
    let root_system = tree.root.params.system_prompt.as_deref().unwrap();
    assert!(root_system.contains("`dispatch` starts a child session"));
    assert!(!root_system.contains("You are a child session"));
    for part in [
        "## Your team",
        "- `coder`: ",
        "- `reviewer`: ",
        "Runners:\n- `mock`",
    ] {
        assert!(
            root_system.contains(part),
            "{part:?} is missing:\n{root_system}"
        );
    }
    // The team comes before the role, which the user may rewrite.
    let team_at = root_system.find("## Your team").unwrap();
    assert!(team_at < root_system.find("## Your role").unwrap_or(usize::MAX));
    assert_eq!(child.params.permission_mode, PermissionMode::Autonomous);

    // A worktree of its own, on a branch of its own, from the parent's commit.
    let root_repo = manager.get(&root_id).await.unwrap().repos.remove(0);
    let repo = manager.get(&child.id).await.unwrap().repos.remove(0);
    assert_eq!(repo.mode, RepoMode::Write);
    assert_eq!(repo.repo_id, root_repo.repo_id);
    assert_eq!(repo.base_ref.as_ref(), Some(&commit));
    assert_ne!(repo.base_ref, root_repo.base_ref);
    assert_ne!(repo.branch, root_repo.branch);
    assert_ne!(repo.path, root_repo.path);
    let branch = repo.branch.clone().unwrap();
    assert!(branch.contains("write-the-docs"), "{branch}");
    let dir = PathBuf::from(&repo.path);
    assert_eq!(child.params.cwd, dir);
    assert_eq!(git(&dir, &["rev-parse", "HEAD"]), commit);
    assert_eq!(git(&dir, &["rev-parse", "--abbrev-ref", "HEAD"]), branch);
    assert!(dir.join("feature.txt").is_file());
    assert!(!dir.join("scratch.txt").exists());
    // Measured against where it started: nothing yet.
    let changes = manager.changes(&child.id).await.unwrap();
    assert!(changes[0].files.is_empty());
    // What a child writes is an artifact of its task too, ignored folder or not, and says whose
    // it is.
    std::fs::write(dir.join(".gitignore"), ".archify/\n").unwrap();
    std::fs::create_dir_all(dir.join(".archify/graph")).unwrap();
    std::fs::write(dir.join(".archify/graph/graph.html"), "<html/>").unwrap();
    let artifacts = manager.artifacts(&root_id).await.unwrap();
    let graph: Vec<_> = artifacts
        .iter()
        .filter(|artifact| artifact.path.ends_with("graph.html"))
        .collect();
    assert_eq!(graph.len(), 1, "{artifacts:?}");
    assert_eq!(graph[0].session_id, child.id);
    assert_eq!(graph[0].session_title, "Write the docs");
    assert!(
        manager
            .artifacts(&child.id)
            .await
            .unwrap()
            .iter()
            .any(|a| a.path == graph[0].path)
    );
    std::fs::remove_file(dir.join(".gitignore")).unwrap();
    std::fs::remove_dir_all(dir.join(".archify")).unwrap();

    // The parent's own work was not touched.
    assert_eq!(git(&work, &["rev-parse", "HEAD"]), commit);
    assert!(work.join("scratch.txt").is_file());

    // A clean worktree is not called dirty.
    std::fs::remove_file(work.join("scratch.txt")).unwrap();
    let (again, _second) = tree.dispatch_with("Second", "More.", None).await;
    assert!(!again.repos[0].dirty);
}

#[tokio::test]
async fn dispatching_is_limited_and_validated() {
    let mut tree = tree().await;
    let manager = tree.manager.clone();
    let root = tree.root.agent.clone();
    let web = registered(&manager, tree.clones.path(), "web").await;
    let docs = registered(&manager, tree.clones.path(), "docs").await;
    let attached = manager.attach_repo(&tree.root.id, attach(&web, None));
    within(attached).await.unwrap();
    let attached = manager.attach_repo(&tree.root.id, attach(&docs, Some(RepoMode::Read)));
    within(attached).await.unwrap();

    let dispatch = |title: &'static str, brief: &'static str, repos: Option<Vec<&str>>| {
        let repos = repos.map(|names| names.into_iter().map(str::to_owned).collect());
        let (manager, root) = (manager.clone(), root.clone());
        async move { within(manager.agent_dispatch(&root, title, brief, repos)).await }
    };
    let refusal = |result: Result<Dispatched>| result.unwrap_err().to_string();

    // What is asked for must make sense before anything is created.
    assert!(matches!(
        dispatch(" ", "brief", None).await,
        Err(Error::Invalid(_))
    ));
    assert!(matches!(
        dispatch("two\nlines", "brief", None).await,
        Err(Error::Invalid(_))
    ));
    assert!(matches!(
        dispatch("title", " \n", None).await,
        Err(Error::Invalid(_))
    ));
    let unknown = dispatch("title", "brief", Some(vec!["api", "nope"])).await;
    assert!(matches!(unknown, Err(Error::Missing(_))));
    let said = refusal(unknown);
    assert!(said.contains("no repository named nope"), "{said}");
    assert!(said.contains("api, web and docs"), "{said}");
    let read_only = dispatch("title", "brief", Some(vec!["docs"])).await;
    assert!(matches!(read_only, Err(Error::Invalid(_))));
    assert!(refusal(read_only).contains("docs is attached to this session in read mode"));
    assert_eq!(manager.list().await.unwrap().len(), 1);
    assert!(sent(&all_events(&manager, &tree.root.id).await).is_empty());

    // A subset, every `write` repo by default, or none at all.
    let names = |dispatched: &Dispatched| -> Vec<String> {
        dispatched
            .repos
            .iter()
            .map(|repo| repo.name.clone())
            .collect()
    };
    let (only_web, first) = tree
        .dispatch_with("one", "brief", Some(&["web", "web"]))
        .await;
    assert_eq!(names(&only_web), ["web"]);
    let (both, second) = tree.dispatch_with("two", "brief", None).await;
    assert_eq!(names(&both), ["api", "web"]);
    let (none, third) = tree.dispatch_with("three", "brief", Some(&[])).await;
    assert!(none.repos.is_empty());
    assert!(third.params.cwd.ends_with("work"));
    assert!(manager.get(&third.id).await.unwrap().repos.is_empty());
    until_label(&manager, &first.id, 0, "agent_spawned").await;
    let repos = manager.get(&first.id).await.unwrap().repos;
    assert_eq!(repos.len(), 1);
    assert!(repos[0].primary && repos[0].name == "web");

    // A child without the planner role cannot dispatch.
    let nested = manager.agent_dispatch(&first.agent, "nested", "brief", None);
    let nested = within(nested).await;
    assert!(matches!(nested, Err(Error::Conflict(_))));
    assert!(refusal(nested).contains("whose role may not dispatch"));

    // Four at a time.
    let fourth = tree.dispatch("four").await;
    let fifth = dispatch("five", "brief", None).await;
    assert!(matches!(fifth, Err(Error::Conflict(_))));
    let said = refusal(fifth);
    assert!(
        said.contains("4 child sessions of this session are still running"),
        "{said}"
    );
    assert_eq!(manager.list().await.unwrap().len(), 5);
    // One of them comes to rest: there is room again.
    end_turn(&manager, &second).await;
    until_label(&manager, &second.id, 0, "session_status:review").await;
    let fifth = tree.dispatch("five").await;
    assert_eq!(manager.list().await.unwrap().len(), 6);
    drop((first, fourth, fifth));
}

#[tokio::test]
async fn a_child_reports_each_time_it_comes_to_rest_and_the_parent_takes_a_turn_on_it() {
    let mut tree = tree().await;
    let manager = tree.manager.clone();
    let root_id = tree.root.id.clone();
    let lead = tree.root.agent.agent_id.clone();
    let mut child = tree.dispatch("Write the docs").await;
    let mut root = tree.root;
    end_turn(&manager, &root).await;
    until_label(&manager, &root_id, 0, "session_status:review").await;
    let dispatch_id = sent(&all_events(&manager, &root_id).await)[0].1.id.clone();

    // The child commits its work, says what it did, and ends its turn.
    until_label(&manager, &child.id, 0, "agent_spawned").await;
    let dir = repo_path(&manager, &child.id, "api").await;
    commit(&dir, "docs.md", "docs");
    let branch = git(&dir, &["rev-parse", "--abbrev-ref", "HEAD"]);
    say(&child, "t1", "All done here.").await;
    // Only a child has somebody to report to.
    let alone = manager.agent_report(&root.agent, "to whom?").await;
    assert!(matches!(alone, Err(Error::Conflict(_))));
    assert!(matches!(
        manager.agent_report(&child.agent, "  ").await,
        Err(Error::Invalid(_))
    ));
    manager
        .agent_report(&child.agent, "Added the docs page.\nTests pass.")
        .await
        .unwrap();
    let root_before = head(&manager, &root_id).await;
    let child_before = head(&manager, &child.id).await;
    emit(&child.io, RunnerOutput::TurnEnded).await;

    let handed = input(&mut root).await;
    assert!(handed.starts_with(
        "[Calin] Report from child session \"Write the docs\" (review)\n\n\
         Added the docs page.\nTests pass.\n"
    ));
    let merge = format!(
        "- api: branch `{branch}`, 1 commit ahead of its base. Bring it in with \
         `git merge {branch}` from your worktree of api.\n"
    );
    assert!(handed.ends_with(&merge), "{handed}");

    let child_events = until_label(&manager, &child.id, child_before, "message_sent:report").await;
    // The commit was made through the shell: the turn's end finds it.
    assert_eq!(
        labels(&child_events),
        [
            "agent_status:idle",
            "file_changed:create",
            "session_status:review",
            "message_sent:report"
        ]
    );
    assert_eq!(
        child_events[1].parent_id.as_ref(),
        Some(&child_events[0].id)
    );
    assert!(matches!(
        &child_events[1].body,
        EventBody::FileChanged { path, op: FileOp::Create, .. } if path == "docs.md"
    ));
    let (sent_event, report) = sent(&child_events)[0];
    assert_eq!(sent_event.agent_id.as_ref(), Some(&child.agent.agent_id));
    assert_eq!(report.kind, MessageKind::Report);
    assert_eq!(report.body, "Added the docs page.\nTests pass.");
    assert_eq!(report.in_reply_to.as_ref(), Some(&dispatch_id));
    assert_eq!(report.from_session_id, child.id);
    assert_eq!(report.from_agent_id.as_ref(), Some(&child.agent.agent_id));
    assert_eq!(
        (&report.to_session_id, report.to_agent_id.as_ref()),
        (&root_id, Some(&lead))
    );

    // The parent was idle in review: the report starts its next turn, and
    // no user message is made up for it.
    let root_events = until_label(&manager, &root_id, root_before, "agent_status:running").await;
    assert_eq!(
        labels(&root_events),
        [
            "message_received:report",
            "session_status:running",
            "agent_status:running"
        ]
    );
    let (received_event, got) = received(&root_events)[0];
    assert_eq!(got, report);
    assert_eq!(received_event.parent_id.as_ref(), Some(&sent_event.id));
    assert_eq!(root_events[2].parent_id.as_ref(), Some(&received_event.id));
    assert_eq!(status(&manager, &root_id).await, SessionStatus::Running);
    end_turn(&manager, &root).await;

    // The child goes on, and reports again when it rests again: this time
    // with its last words, since it called no `report`.
    let root_before = head(&manager, &root_id).await;
    manager
        .send_message(&child.id, "one more thing")
        .await
        .unwrap();
    assert_eq!(input(&mut child).await, "one more thing");
    commit(&dir, "more.md", "more");
    say(&child, "t2", "Second pass done.").await;
    emit(&child.io, RunnerOutput::TurnEnded).await;
    let handed = input(&mut root).await;
    assert!(handed.starts_with(
        "[Calin] Report from child session \"Write the docs\" (review)\n\nSecond pass done.\n"
    ));
    assert!(handed.contains("2 commits ahead of its base"));
    let root_events = until_label(&manager, &root_id, root_before, "agent_status:running").await;
    let reports = received(&root_events);
    assert_eq!(reports.len(), 1);
    assert_eq!(reports[0].1.body, "Second pass done.");
    assert_ne!(reports[0].1.id, report.id);
    end_turn(&manager, &root).await;

    // The graph and the timeline tell the same story.
    let graph = manager.graph(&child.id, None).await.unwrap();
    assert_eq!(graph.root_session_id, root_id);
    let child_lead = &child.agent.agent_id;
    let edge = |id: String| {
        graph
            .edges
            .iter()
            .find(|edge| edge.id == id)
            .map(|edge| edge.count)
    };
    assert_eq!(
        edge(format!("dispatched:agent:{lead}:agent:{child_lead}")),
        Some(1)
    );
    assert_eq!(
        edge(format!("report:agent:{child_lead}:agent:{lead}")),
        Some(2)
    );
    let node = graph
        .nodes
        .iter()
        .find(|node| node.id == format!("agent:{child_lead}"));
    let node = node.unwrap();
    assert_eq!(node.parent_id, Some(format!("agent:{lead}")));
    assert_eq!(node.session_status, Some(SessionStatus::Review));
    assert_eq!(node.label, "Write the docs");
    assert_eq!(
        graph
            .nodes
            .iter()
            .filter(|node| node.repo_id.is_some())
            .count(),
        1
    );
    let timeline = manager.timeline(&root_id).await.unwrap();
    let lanes: Vec<&str> = timeline
        .lanes
        .iter()
        .map(|lane| lane.agent.id.as_str())
        .collect();
    assert_eq!(lanes, [lead.as_str(), child_lead.as_str()]);
    let kinds: Vec<EdgeKind> = timeline.arrows.iter().map(|arrow| arrow.kind).collect();
    assert_eq!(
        kinds,
        [EdgeKind::Dispatched, EdgeKind::Report, EdgeKind::Report]
    );
    // Three turns of the parent: the prompt and the two reports.
    let turns: Vec<&str> = timeline.lanes[0]
        .spans
        .iter()
        .map(|span| span.title.as_str())
        .collect();
    assert_eq!(
        turns,
        ["start", "Added the docs page.", "Second pass done."]
    );
}

#[tokio::test]
async fn a_failed_child_reports_and_a_busy_parent_gets_it_after_its_turn() {
    let mut tree = tree().await;
    let manager = tree.manager.clone();
    let root_id = tree.root.id.clone();
    let child = tree.dispatch("Risky").await;
    let mut root = tree.root;
    until_label(&manager, &child.id, 0, "agent_spawned").await;
    let root_before = head(&manager, &root_id).await;

    say(&child, "t1", "Half of it works.").await;
    let died = RunnerOutput::Exited(Exit::Error("the agent crashed".to_owned()));
    emit(&child.io, died).await;
    let child_events = until_label(&manager, &child.id, 0, "message_sent:report").await;
    assert_eq!(
        labels(&child_events)[child_events.len() - 4..],
        [
            "error:the agent crashed",
            "agent_status:failed",
            "session_status:failed",
            "message_sent:report",
        ]
    );
    let body = &sent(&child_events)[0].1.body;
    assert_eq!(
        body,
        "This child session failed: the agent crashed.\n\nBefore that, it said:\n\nHalf of it works."
    );

    // The parent is in the middle of its turn: the report is on record,
    // and waits.
    let root_events = until_label(&manager, &root_id, root_before, "message_received:report").await;
    assert_eq!(labels(&root_events), ["message_received:report"]);
    nothing_for(&mut root);
    assert_eq!(status(&manager, &root_id).await, SessionStatus::Running);

    let root_before = head(&manager, &root_id).await;
    emit(&root.io, RunnerOutput::TurnEnded).await;
    let handed = input(&mut root).await;
    assert!(handed.starts_with("[Calin] Report from child session \"Risky\" (failed)\n\n"));
    assert!(handed.contains("This child session failed: the agent crashed."));
    assert!(handed.contains("no commits ahead of its base, so there is nothing to merge"));
    // One turn ended and the next began, without the session leaving `running`.
    let root_events = until_label(&manager, &root_id, root_before, "agent_status:running").await;
    assert_eq!(
        labels(&root_events),
        ["agent_status:idle", "agent_status:running"]
    );
    let everything = all_events(&manager, &root_id).await;
    let cause = &received(&everything)[0].0.id;
    assert_eq!(root_events[1].parent_id.as_ref(), Some(cause));
}

#[tokio::test]
async fn a_report_for_a_parent_that_is_over_is_recorded_and_starts_nothing() {
    let mut tree = tree().await;
    let manager = tree.manager.clone();
    let root_id = tree.root.id.clone();
    let child = tree.dispatch("Late").await;
    until_label(&manager, &child.id, 0, "agent_spawned").await;
    // The parent's agent dies. Its child is not stopped by that.
    let died = RunnerOutput::Exited(Exit::Error("gone".to_owned()));
    emit(&tree.root.io, died).await;
    until_label(&manager, &root_id, 0, "session_status:failed").await;
    assert_eq!(status(&manager, &child.id).await, SessionStatus::Running);

    let root_before = head(&manager, &root_id).await;
    say(&child, "t1", "Finished anyway.").await;
    emit(&child.io, RunnerOutput::TurnEnded).await;
    let root_events = until_label(&manager, &root_id, root_before, "message_received:report").await;
    assert_eq!(labels(&root_events), ["message_received:report"]);
    assert_eq!(received(&root_events)[0].1.body, "Finished anyway.");
    // Nothing follows: no turn, no agent.
    tokio::time::sleep(Duration::from_millis(50)).await;
    assert_eq!(head(&manager, &root_id).await, root_before + 1);
    assert_eq!(status(&manager, &root_id).await, SessionStatus::Failed);
    assert!(tree.starts.try_recv().is_err());
}

#[tokio::test]
async fn notes_go_to_the_parent_to_a_child_and_to_the_user() {
    let mut tree = tree().await;
    let manager = tree.manager.clone();
    let root_id = tree.root.id.clone();
    let lead = tree.root.agent.clone();
    let mut child = tree.dispatch("Write the docs").await;
    let mut other = tree.dispatch("Other").await;
    let mut root = tree.root;
    until_label(&manager, &child.id, 0, "agent_spawned").await;
    until_label(&manager, &other.id, 0, "agent_spawned").await;
    let note = |from: &AgentRef, to: &str, text: &'static str| {
        let (manager, from, to) = (manager.clone(), from.clone(), to.to_owned());
        async move { within(manager.agent_send_message(&from, &to, text, false)).await }
    };

    // Down: to a child that is busy, so it waits for the child's turn to end.
    let before = head(&manager, &child.id).await;
    let down = note(&lead, &child.id, "Use tabs.\nNot spaces.").await;
    assert_eq!(down.unwrap(), NoteOutcome::Delivered);
    let got = until_label(&manager, &child.id, before, "message_received:note").await;
    let (received_event, message) = received(&got)[0];
    assert_eq!(message.kind, MessageKind::Note);
    assert_eq!(message.body, "Use tabs.\nNot spaces.");
    assert_eq!(message.from_agent_id.as_ref(), Some(&lead.agent_id));
    assert_eq!(message.to_agent_id.as_ref(), Some(&child.agent.agent_id));
    let root_events = all_events(&manager, &root_id).await;
    let (sent_event, sent_message) = *sent(&root_events).last().unwrap();
    assert_eq!(sent_message, message);
    assert_eq!(sent_event.agent_id.as_ref(), Some(&lead.agent_id));
    assert_eq!(received_event.parent_id.as_ref(), Some(&sent_event.id));
    nothing_for(&mut child);
    emit(&child.io, RunnerOutput::TurnEnded).await;
    assert_eq!(
        input(&mut child).await,
        "[Calin] Note from the session that dispatched you (\"start\")\n\nUse tabs.\nNot spaces."
    );

    // Up: from the child to the agent that dispatched it, which is busy too.
    let before = head(&manager, &root_id).await;
    let up = note(&child.agent, "parent", "Half way.").await;
    assert_eq!(up.unwrap(), NoteOutcome::Delivered);
    let got = until_label(&manager, &root_id, before, "message_received:note").await;
    let message = received(&got)[0].1;
    assert_eq!(message.from_session_id, child.id);
    assert_eq!(message.to_agent_id.as_ref(), Some(&lead.agent_id));
    nothing_for(&mut root);
    emit(&root.io, RunnerOutput::TurnEnded).await;
    assert_eq!(
        input(&mut root).await,
        format!(
            "[Calin] Note from child session \"Write the docs\" (id {})\n\nHalf way.",
            child.id
        )
    );

    // To the user: on record where the user reads, and nobody is handed anything.
    let before = head(&manager, &root_id).await;
    let shown = note(&lead, "user", "FYI: the docs are in progress.").await;
    assert_eq!(shown.unwrap(), NoteOutcome::Shown);
    let events = all_events(&manager, &root_id).await;
    let tail = &events[before as usize..];
    assert_eq!(labels(tail), ["message_sent:note", "message_received:note"]);
    let (sent_event, message) = sent(tail)[0];
    let (received_event, got) = received(tail)[0];
    assert_eq!(got, message);
    assert_eq!(
        (&message.to_session_id, &message.to_agent_id),
        (&root_id, &None)
    );
    assert_eq!(sent_event.agent_id.as_ref(), Some(&lead.agent_id));
    assert_eq!(received_event.agent_id, None);
    assert_eq!(received_event.parent_id.as_ref(), Some(&sent_event.id));
    nothing_for(&mut root);
    nothing_for(&mut child);
    // A child's note to the user is on record in the child.
    let before = head(&manager, &child.id).await;
    assert_eq!(
        note(&child.agent, "user", "hello").await.unwrap(),
        NoteOutcome::Shown
    );
    assert_eq!(head(&manager, &child.id).await, before + 2);

    // Nobody else can be written to.
    let refused = |result: Result<NoteOutcome>| match result {
        Err(Error::Missing(reason)) => reason,
        other => panic!("expected a missing recipient, got {other:?}"),
    };
    let orphan = refused(note(&lead, "parent", "hi").await);
    assert!(orphan.contains("has no parent"), "{orphan}");
    let stranger = refused(note(&lead, "01ARZ3NDEKTSV4RRFFQ69G5FAV", "hi").await);
    assert!(stranger.contains("is not `parent`, `user` or the id of a session of your team"));
    assert!(
        stranger.contains(&format!("{} (\"Write the docs\")", child.id)),
        "{stranger}"
    );
    assert!(
        stranger.contains(&format!("{} (\"Other\")", other.id)),
        "{stranger}"
    );
    // Not itself: its team is everyone else.
    let said = refused(note(&child.agent, &child.id, "hi").await);
    assert!(said.contains(&format!("{root_id} (\"start\")")), "{said}");
    assert!(
        said.contains(&format!("{} (\"Other\")", other.id)),
        "{said}"
    );
    for (to, text) in [("user", " "), (" ", "hi")] {
        assert!(matches!(
            note(&lead, to, text).await,
            Err(Error::Invalid(_))
        ));
    }

    // A note to a session that is over is recorded, and the sender is told.
    let stopping = tokio::spawn({
        let (manager, id) = (manager.clone(), other.id.clone());
        async move { manager.stop(&id).await }
    });
    exit_on_stop(&mut other).await;
    within(stopping).await.unwrap().unwrap();
    let before = head(&manager, &other.id).await;
    let unread = note(&lead, &other.id, "too late").await;
    assert_eq!(
        unread.unwrap(),
        NoteOutcome::Unread(SessionStatus::Cancelled)
    );
    until_label(&manager, &other.id, before, "message_received:note").await;
    tokio::time::sleep(Duration::from_millis(30)).await;
    assert_eq!(head(&manager, &other.id).await, before + 1);
    assert_eq!(status(&manager, &other.id).await, SessionStatus::Cancelled);
    assert!(tree.starts.try_recv().is_err());
}

fn asked(events: &[Event]) -> Vec<(&Event, &Question)> {
    events
        .iter()
        .filter_map(|event| match &event.body {
            EventBody::QuestionAsked { question } => Some((event, question)),
            _ => None,
        })
        .collect()
}

#[tokio::test]
async fn a_question_parks_the_session_until_the_user_answers() {
    let Tree {
        manager,
        root,
        _dir,
        clones: _clones,
        ..
    } = tree().await;
    let mut root = root;
    let id = root.id.clone();
    let lead = root.agent.agent_id.clone();
    assert!(matches!(
        manager.agent_ask_user(&root.agent, " ", Vec::new()).await,
        Err(Error::Invalid(_))
    ));
    let before = head(&manager, &id).await;
    let options = vec!["blue".to_owned(), " ".to_owned(), "red ".to_owned()];
    let question_id = manager
        .agent_ask_user(&root.agent, "Which color?", options)
        .await
        .unwrap();
    let events = all_events(&manager, &id).await;
    let tail = &events[before as usize..];
    assert_eq!(
        labels(tail),
        ["question_asked:Which color?", "session_status:waiting"]
    );
    let (asked_event, question) = asked(tail)[0];
    assert_eq!(question.id, question_id);
    assert_eq!(question.options, ["blue", "red"]);
    assert_eq!(asked_event.agent_id.as_ref(), Some(&lead));
    assert_eq!(
        tail[1].body,
        EventBody::SessionStatus {
            status: SessionStatus::Waiting,
            reason: Some("question".to_owned()),
        }
    );
    // One at a time.
    let second = manager
        .agent_ask_user(&root.agent, "And size?", Vec::new())
        .await;
    assert!(matches!(&second, Err(Error::Conflict(reason)) if reason.contains("already open")));

    // The agent ends its turn; the session keeps waiting instead of
    // going to review.
    end_turn(&manager, &root).await;
    assert_eq!(status(&manager, &id).await, SessionStatus::Waiting);
    assert_eq!(head(&manager, &id).await, before + 3);
    nothing_for(&mut root);

    let answer = |question: &str, text: &'static str| {
        let (manager, id, question) = (manager.clone(), id.clone(), question.to_owned());
        async move { within(manager.answer_question(&id, &question, text)).await }
    };
    assert!(matches!(
        answer(&question_id, " \n").await,
        Err(Error::Invalid(_))
    ));
    assert!(matches!(
        answer("nope", "blue").await,
        Err(Error::Missing(_))
    ));
    let unknown = manager.answer_question("01ARZ3NDEKTSV4RRFFQ69G5FAV", &question_id, "blue");
    assert!(matches!(unknown.await, Err(Error::NotFound(_))));
    assert_eq!(head(&manager, &id).await, before + 3);

    answer(&question_id, " blue ").await.unwrap();
    assert_eq!(input(&mut root).await, "[Calin] The user answered: blue");
    let tail = until_label(&manager, &id, before + 3, "agent_status:running").await;
    assert_eq!(
        labels(&tail),
        [
            "question_answered:blue:user",
            "session_status:running",
            "agent_status:running"
        ]
    );
    // The answer is the asker's event, caused by the question, and it is
    // what causes the next turn. No user message is made up for it.
    assert_eq!(tail[0].agent_id.as_ref(), Some(&lead));
    assert_eq!(tail[0].parent_id.as_ref(), Some(&asked_event.id));
    assert_eq!(tail[2].parent_id.as_ref(), Some(&tail[0].id));
    assert!(matches!(
        answer(&question_id, "red").await,
        Err(Error::Conflict(_))
    ));
    emit(&root.io, RunnerOutput::TurnEnded).await;
    until_label(&manager, &id, before, "session_status:review").await;

    // A new question can be asked once the last one is answered.
    let again = manager.agent_ask_user(&root.agent, "And size?", Vec::new());
    assert_ne!(again.await.unwrap(), question_id);
    let timeline = manager.timeline(&id).await.unwrap();
    let waits: Vec<(&str, bool)> = timeline.lanes[0]
        .spans
        .iter()
        .filter(|span| span.kind == calin_proto::SpanKind::Waiting)
        .map(|span| (span.title.as_str(), span.end.is_some()))
        .collect();
    assert_eq!(
        waits,
        [
            ("Waiting for an answer", true),
            ("Waiting for an answer", false)
        ]
    );
}

#[tokio::test]
async fn a_session_waits_while_a_request_or_a_question_is_open() {
    let Tree {
        manager,
        root,
        _dir,
        clones: _clones,
        ..
    } = tree_in(PermissionMode::Ask).await;
    let mut root = root;
    let id = root.id.clone();
    let waiting_events = |events: &[Event]| {
        let waits = |label: &&String| label.starts_with("session_status:");
        labels(events)
            .iter()
            .filter(waits)
            .cloned()
            .collect::<Vec<_>>()
    };

    // A permission request first, then a question.
    emit(&root.io, ask("p1", None)).await;
    until_label(&manager, &id, 0, "session_status:waiting").await;
    let before = head(&manager, &id).await;
    let first = manager
        .agent_ask_user(&root.agent, "One?", Vec::new())
        .await
        .unwrap();
    // Already waiting: asking does not say so again.
    assert_eq!(head(&manager, &id).await, before + 1);
    manager
        .resolve_permission(&id, "p1", PermissionDecision::Allow, None)
        .await
        .unwrap();
    assert!(matches!(
        within(root.io.inputs.recv()).await,
        Some(RunnerInput::PermissionDecision { .. })
    ));
    // The request is answered, the question is not.
    assert_eq!(status(&manager, &id).await, SessionStatus::Waiting);
    manager.answer_question(&id, &first, "yes").await.unwrap();
    assert_eq!(status(&manager, &id).await, SessionStatus::Running);
    // The agent has not ended its turn: the answer waits for that.
    nothing_for(&mut root);

    // A question first, then a permission request.
    let second = manager
        .agent_ask_user(&root.agent, "Two?", Vec::new())
        .await
        .unwrap();
    assert_eq!(status(&manager, &id).await, SessionStatus::Waiting);
    emit(&root.io, ask("p2", None)).await;
    until_label(&manager, &id, before, "permission_requested:Bash").await;
    manager.answer_question(&id, &second, "no").await.unwrap();
    assert_eq!(status(&manager, &id).await, SessionStatus::Waiting);
    manager
        .resolve_permission(&id, "p2", PermissionDecision::Deny, None)
        .await
        .unwrap();
    assert_eq!(status(&manager, &id).await, SessionStatus::Running);
    assert!(matches!(
        within(root.io.inputs.recv()).await,
        Some(RunnerInput::PermissionDecision { .. })
    ));
    let events = all_events(&manager, &id).await;
    assert_eq!(
        waiting_events(&events[2..]),
        [
            "session_status:preparing",
            "session_status:running",
            "session_status:waiting",
            "session_status:running",
            "session_status:waiting",
            "session_status:running",
        ]
    );

    // Both answers are handed over, each as a turn of its own.
    emit(&root.io, RunnerOutput::TurnEnded).await;
    assert_eq!(input(&mut root).await, "[Calin] The user answered: yes");
    emit(&root.io, RunnerOutput::TurnEnded).await;
    assert_eq!(input(&mut root).await, "[Calin] The user answered: no");
    emit(&root.io, RunnerOutput::TurnEnded).await;
    until_label(&manager, &id, before, "session_status:review").await;
}

#[tokio::test]
async fn a_question_nobody_answered_expires_when_the_session_ends() {
    // Stopped.
    let mut stopped = tree().await;
    let manager = stopped.manager.clone();
    let id = stopped.root.id.clone();
    let question = manager.agent_ask_user(&stopped.root.agent, "Well?", Vec::new());
    let question = question.await.unwrap();
    let before = head(&manager, &id).await;
    let stopping = tokio::spawn({
        let (manager, id) = (manager.clone(), id.clone());
        async move { manager.stop(&id).await }
    });
    exit_on_stop(&mut stopped.root).await;
    within(stopping).await.unwrap().unwrap();
    let events = all_events(&manager, &id).await;
    let tail = &events[before as usize..];
    assert_eq!(
        labels(tail),
        [
            "question_answered::expired",
            "agent_status:stopped",
            "session_status:cancelled"
        ]
    );
    assert_eq!(
        tail[0].body,
        EventBody::QuestionAnswered {
            question_id: question.clone(),
            answer: String::new(),
            by: DecisionSource::Expired,
        }
    );
    assert_eq!(
        tail[0].agent_id.as_ref(),
        Some(&stopped.root.agent.agent_id)
    );
    assert_eq!(
        tail[0].parent_id.as_ref(),
        Some(&events[before as usize - 2].id)
    );
    let late = manager.answer_question(&id, &question, "too late").await;
    assert!(matches!(late, Err(Error::Conflict(_))));
    assert!(
        manager
            .store()
            .open_questions(None)
            .await
            .unwrap()
            .is_empty()
    );

    // Failed.
    let failed = tree().await;
    let manager = failed.manager.clone();
    let id = failed.root.id.clone();
    let asked = manager.agent_ask_user(&failed.root.agent, "Well?", Vec::new());
    asked.await.unwrap();
    let died = RunnerOutput::Exited(Exit::Error("gone".to_owned()));
    emit(&failed.root.io, died).await;
    let events = until_label(&manager, &id, 0, "session_status:failed").await;
    assert!(labels(&events).contains(&"question_answered::expired".to_owned()));
    assert!(
        manager
            .store()
            .open_questions(None)
            .await
            .unwrap()
            .is_empty()
    );
}

#[tokio::test]
async fn a_question_outlives_its_agent_and_the_answer_starts_it_again() {
    let mut tree = tree().await;
    let manager = tree.manager.clone();
    let id = tree.root.id.clone();
    let question = manager.agent_ask_user(&tree.root.agent, "Well?", Vec::new());
    let question = question.await.unwrap();
    end_turn(&manager, &tree.root).await;
    // The agent exits while the user thinks; the session still waits.
    let before = head(&manager, &id).await;
    emit(&tree.root.io, RunnerOutput::Exited(Exit::Ok)).await;
    until_label(&manager, &id, before, "agent_status:done").await;
    tokio::time::sleep(Duration::from_millis(30)).await;
    assert_eq!(status(&manager, &id).await, SessionStatus::Waiting);
    assert_eq!(
        manager
            .store()
            .open_questions(Some(&id))
            .await
            .unwrap()
            .len(),
        1
    );

    manager
        .answer_question(&id, &question, "go on")
        .await
        .unwrap();
    let restarted = play(&mut tree.starts).await;
    assert_eq!(restarted.id, id);
    assert_eq!(restarted.agent, tree.root.agent);
    assert_eq!(restarted.params.prompt, "[Calin] The user answered: go on");
    until_label(&manager, &id, before, "session_status:running").await;
}

#[tokio::test]
async fn stopping_a_session_stops_its_running_children_first_and_interrupt_does_not() {
    let mut tree = tree().await;
    let manager = tree.manager.clone();
    let root_id = tree.root.id.clone();
    let mut busy = tree.dispatch("Busy").await;
    let mut rested = tree.dispatch("Rested").await;
    let mut root = tree.root;
    until_label(&manager, &busy.id, 0, "agent_spawned").await;
    until_label(&manager, &rested.id, 0, "agent_spawned").await;
    // One child is done and waits in review; its report waits at the parent.
    emit(&rested.io, RunnerOutput::TurnEnded).await;
    until_label(&manager, &rested.id, 0, "message_sent:report").await;
    until_label(&manager, &root_id, 0, "message_received:report").await;

    // An interrupt is for the one session.
    manager.interrupt(&root_id).await.unwrap();
    assert_eq!(
        within(root.io.inputs.recv()).await,
        Some(RunnerInput::Interrupt)
    );
    emit(&root.io, RunnerOutput::TurnEnded).await;
    // The report that waited runs at once, in a turn of its own.
    assert!(matches!(
        within(root.io.inputs.recv()).await,
        Some(RunnerInput::UserMessage(text)) if text.contains("Rested")
    ));
    emit(&root.io, RunnerOutput::TurnEnded).await;
    until_label(&manager, &root_id, 0, "session_status:review").await;
    assert_eq!(status(&manager, &busy.id).await, SessionStatus::Running);
    nothing_for(&mut busy);

    let stopping = tokio::spawn({
        let (manager, id) = (manager.clone(), root_id.clone());
        async move { manager.stop(&id).await }
    });
    // The child that is still at work is told first, then the parent.
    exit_on_stop(&mut busy).await;
    exit_on_stop(&mut root).await;
    within(stopping).await.unwrap().unwrap();
    assert_eq!(status(&manager, &busy.id).await, SessionStatus::Cancelled);
    assert_eq!(status(&manager, &root_id).await, SessionStatus::Cancelled);
    // The one that had come to rest is left as it is, for the user to read.
    assert_eq!(status(&manager, &rested.id).await, SessionStatus::Review);
    nothing_for(&mut rested);

    let cancelled = |events: &[Event]| events.last().unwrap().id.clone();
    let busy_events = all_events(&manager, &busy.id).await;
    let root_events = all_events(&manager, &root_id).await;
    assert!(cancelled(&busy_events) < cancelled(&root_events));
    // A stopped child reports nothing.
    assert!(sent(&busy_events).is_empty());
    assert_eq!(received(&root_events).len(), 1);
    // Stopping it again is refused, as for any session that is over.
    assert!(matches!(
        manager.stop(&root_id).await,
        Err(Error::Conflict(_))
    ));
}

#[tokio::test]
async fn a_child_the_user_stops_tells_its_parent_once_and_one_at_rest_says_nothing_more() {
    let mut tree = tree().await;
    let manager = tree.manager.clone();
    let root_id = tree.root.id.clone();
    let mut child = tree.dispatch("Stoppable").await;
    let rested = tree.dispatch("Rested").await;
    let mut root = tree.root;
    end_turn(&manager, &root).await;
    until_label(&manager, &root_id, 0, "session_status:review").await;
    until_label(&manager, &child.id, 0, "agent_spawned").await;
    until_label(&manager, &rested.id, 0, "agent_spawned").await;
    let dir = repo_path(&manager, &child.id, "api").await;
    commit(&dir, "half.md", "half of it");
    let branch = git(&dir, &["rev-parse", "--abbrev-ref", "HEAD"]);

    // Stopped by the user in the middle of its turn: the parent is told
    // what happened, with where the partial work is.
    let root_before = head(&manager, &root_id).await;
    let child_id = child.id.clone();
    let (stopped, ()) = tokio::join!(manager.stop(&child_id), exit_on_stop(&mut child));
    stopped.unwrap();
    let handed = input(&mut root).await;
    assert!(
        handed.starts_with(
            "[Calin] Report from child session \"Stoppable\" (cancelled)\n\n\
             This child session was stopped before it finished. It did not report.\n"
        ),
        "{handed}"
    );
    assert!(
        handed.contains(&format!(
            "- api: branch `{branch}`, 1 commit ahead of its base."
        )),
        "{handed}"
    );
    let child_events = all_events(&manager, &child_id).await;
    let labels = labels(&child_events);
    assert_eq!(
        labels[labels.len() - 2..],
        ["session_status:cancelled", "message_sent:report"]
    );
    assert_eq!(sent(&child_events).len(), 1);
    let root_events = until_label(&manager, &root_id, root_before, "agent_status:running").await;
    assert_eq!(
        super::labels(&root_events),
        [
            "message_received:report",
            "session_status:running",
            "agent_status:running"
        ]
    );
    end_turn(&manager, &root).await;

    // A child that already reported from its rest says nothing more when
    // it is stopped there.
    let mut rested = rested;
    emit(&rested.io, RunnerOutput::TurnEnded).await;
    let _ = input(&mut root).await;
    let turn = head(&manager, &root_id).await;
    end_turn(&manager, &root).await;
    until_label(&manager, &root_id, turn, "session_status:review").await;
    let root_before = head(&manager, &root_id).await;
    let rested_before = head(&manager, &rested.id).await;
    let rested_id = rested.id.clone();
    let (stopped, ()) = tokio::join!(manager.stop(&rested_id), exit_on_stop(&mut rested));
    stopped.unwrap();
    let after = all_events(&manager, &rested.id).await;
    assert_eq!(
        super::labels(&after[rested_before as usize..]),
        ["agent_status:stopped", "session_status:cancelled"]
    );
    tokio::time::sleep(Duration::from_millis(50)).await;
    assert_eq!(head(&manager, &root_id).await, root_before);
    nothing_for(&mut root);
    let everything = all_events(&manager, &root_id).await;
    assert_eq!(received(&everything).len(), 2);
}

#[tokio::test]
async fn a_child_a_restart_fails_reports_and_its_parent_gets_it_when_continued() {
    let dir = TempDir::new().unwrap();
    let (manager, mut starts) = manager_in(&dir, false).await;
    manager.set_tool_endpoint(TOOLS);
    let clones = TempDir::new().unwrap();
    let api = registered(&manager, clones.path(), "api").await;
    let mut wanted = request("start", Some("puppet"));
    wanted.repos = vec![attach(&api, None)];
    let root_id = manager.create_session(wanted).await.unwrap().session.id;
    let root = play(&mut starts).await;
    let dispatched = manager.agent_dispatch(&root.agent, "Long job", "Do it.", None);
    let child_id = within(dispatched).await.unwrap().session.id;
    let child = play(&mut starts).await;
    until_label(&manager, &child_id, 0, "agent_spawned").await;
    let branch = manager.get(&child_id).await.unwrap().repos[0]
        .branch
        .clone()
        .unwrap();
    // The parent waits in review for the report; the child is at work.
    end_turn(&manager, &root).await;
    until_label(&manager, &root_id, 0, "session_status:review").await;
    let root_before = head(&manager, &root_id).await;
    let child_before = head(&manager, &child_id).await;
    manager.store().close().await;
    drop((manager, starts, root, child));

    let (manager, mut starts) = manager_in(&dir, false).await;
    let child_events = all_events(&manager, &child_id).await;
    let tail = &child_events[child_before as usize..];
    assert_eq!(
        labels(tail),
        [
            "agent_status:failed",
            "session_status:failed",
            "message_sent:report"
        ]
    );
    let (sent_event, report) = sent(tail)[0];
    assert_eq!(sent_event.parent_id.as_ref(), Some(&tail[1].id));
    assert_eq!(
        report.body,
        "This child session failed: server restarted. It did not report."
    );
    assert_eq!(report.kind, MessageKind::Report);
    assert_eq!(report.to_session_id, root_id);
    // The parent was not cut short; the report is on record and waits.
    let root_events = all_events(&manager, &root_id).await;
    let root_tail = &root_events[root_before as usize..];
    assert_eq!(labels(root_tail), ["message_received:report"]);
    assert_eq!(received(root_tail)[0].1, report);
    assert_eq!(root_tail[0].parent_id.as_ref(), Some(&sent_event.id));
    assert_eq!(status(&manager, &root_id).await, SessionStatus::Review);
    assert!(starts.try_recv().is_err());

    // Continued, its agent is handed the report before the message, once.
    manager.send_message(&root_id, "What now?").await.unwrap();
    let mut root = play(&mut starts).await;
    let prompt = root.params.prompt.clone();
    assert!(
        prompt.starts_with(
            "[Calin] Report from child session \"Long job\" (failed)\n\n\
             This child session failed: server restarted. It did not report.\n"
        ),
        "{prompt}"
    );
    assert!(
        prompt.contains(&format!("- api: branch `{branch}`, no commits ahead")),
        "{prompt}"
    );
    assert!(prompt.ends_with("\n\nWhat now?"), "{prompt}");
    end_turn(&manager, &root).await;
    manager.send_message(&root_id, "And then?").await.unwrap();
    assert_eq!(input(&mut root).await, "And then?");
}

#[tokio::test]
async fn a_restart_expires_the_question_of_a_session_it_cut_short() {
    let dir = TempDir::new().unwrap();
    let (manager, mut starts) = manager_in(&dir, false).await;
    manager
        .create_session(request("crash", Some("puppet")))
        .await
        .unwrap();
    let root = play(&mut starts).await;
    let question = manager.agent_ask_user(&root.agent, "Well?", Vec::new());
    let question = question.await.unwrap();
    let before = head(&manager, &root.id).await;
    // The process dies while the question is on screen.
    manager.store().close().await;
    drop(manager);

    let (manager, _starts) = manager_in(&dir, false).await;
    let rest = until_label(&manager, &root.id, before, "session_status:failed").await;
    assert_eq!(
        labels(&rest),
        [
            "question_answered::expired",
            "agent_status:failed",
            "session_status:failed",
        ]
    );
    assert_eq!(rest[0].agent_id.as_ref(), Some(&root.agent.agent_id));
    assert!(
        manager
            .store()
            .open_questions(None)
            .await
            .unwrap()
            .is_empty()
    );
    let late = manager
        .answer_question(&root.id, &question, "too late")
        .await;
    assert!(matches!(late, Err(Error::Conflict(_))));
}

/// A session in review with a background `shell` row running, as the turn left it.
async fn in_review_with_a_command_running(manager: &SessionManager, starts: &mut Starts) -> Played {
    manager
        .create_session(request("background", Some("puppet")))
        .await
        .unwrap();
    let root = play(starts).await;
    let started = SubagentStart {
        key: "cmd-1".to_owned(),
        parent: None,
        role: "shell".to_owned(),
        description: "sleep 600".to_owned(),
        item_id: None,
    };
    emit(&root.io, RunnerOutput::SubagentStarted(started)).await;
    let before = head(manager, &root.id).await;
    emit(&root.io, RunnerOutput::TurnEnded).await;
    until_label(manager, &root.id, before, "session_status:review").await;
    let session = manager.get(&root.id).await.unwrap();
    assert_eq!(session.session.status, SessionStatus::Review);
    assert_eq!(session.session.attention, Some(Attention::Working));
    root
}

#[tokio::test]
async fn a_restart_ends_the_background_work_of_a_session_in_review() {
    let dir = TempDir::new().unwrap();
    let (manager, mut starts) = manager_in(&dir, false).await;
    let root = in_review_with_a_command_running(&manager, &mut starts).await;
    let before = head(&manager, &root.id).await;
    manager.store().close().await;
    drop(manager);

    let (manager, _starts) = manager_in(&dir, false).await;
    until_label(&manager, &root.id, before, "agent_status:failed").await;
    let after = manager.get(&root.id).await.unwrap();
    // Only the background row ends: the session and its lead stay as they were.
    assert_eq!(after.session.status, SessionStatus::Review);
    assert_eq!(after.session.attention, Some(Attention::Review));
    let running: Vec<&Agent> = after
        .agents
        .iter()
        .filter(|agent| agent.status == AgentStatus::Running)
        .collect();
    assert!(running.is_empty(), "{running:?}");
    let lead = after.agents.iter().find(|agent| agent.role == "lead");
    assert_eq!(lead.map(|agent| agent.status), Some(AgentStatus::Idle));
}

#[tokio::test]
async fn a_lead_that_exits_between_turns_ends_its_background_command() {
    let dir = TempDir::new().unwrap();
    let (manager, mut starts) = manager_in(&dir, false).await;
    let root = in_review_with_a_command_running(&manager, &mut starts).await;
    let after = head(&manager, &root.id).await;
    emit(&root.io, RunnerOutput::Exited(Exit::Ok)).await;
    until_label(&manager, &root.id, after, "agent_status:done").await;
    let ended = manager.get(&root.id).await.unwrap();
    assert_eq!(ended.session.attention, Some(Attention::Review));
    assert!(
        ended
            .agents
            .iter()
            .all(|agent| agent.status != AgentStatus::Running)
    );
}

#[tokio::test]
async fn retry_after_restart_gives_a_child_its_original_brief_and_reports_again() {
    restart_failed_child(None).await;
}

#[tokio::test]
async fn a_follow_up_after_a_failed_start_preserves_the_child_brief() {
    restart_failed_child(Some("Also check the timeout.")).await;
}

async fn restart_failed_child(follow_up: Option<&str>) {
    let tree = tree().await;
    let manager = &tree.manager;
    let root = &tree.root.id;
    let dispatched = manager
        .agent_dispatch_on(
            &tree.root.agent,
            "Check API",
            "Check the health endpoint.",
            None,
            ChildSpec {
                runner: Some("broken".into()),
                ..ChildSpec::default()
            },
        )
        .await
        .unwrap();
    let id = &dispatched.session.id;
    let failed = until_label(manager, id, 0, "message_sent:report").await;
    let (brief, message) = received(&failed)[0];
    let cwd = repo_path(manager, id, "api").await;
    assert!(manager.get(id).await.unwrap().agents.is_empty());
    until_label(manager, root, 0, "message_received:report").await;
    let before = head(manager, root).await;
    manager.store().close().await;

    let store = Store::open(Home::new(tree._dir.path())).await.unwrap();
    let (mut runners, _) = registry(false);
    let (starts, mut started) = mpsc::unbounded_channel();
    runners.register(Arc::new(Puppet {
        id: "broken",
        starts,
        mid_turn: false,
    }));
    let manager = SessionManager::start_with(store, runners, config())
        .await
        .unwrap();
    manager.set_tool_endpoint(TOOLS);
    let retry = ResumeRequest {
        runner: Some("broken".into()),
        model: None,
    };
    if let Some(text) = follow_up {
        manager.send_message(id, text).await.unwrap();
    } else {
        manager.resume_on(id, retry).await.unwrap();
    }
    let child = play(&mut started).await;
    assert_eq!(&child.id, id);
    assert_eq!(child.params.cwd, cwd);
    assert_eq!(Some(&child.agent.agent_id), message.to_agent_id.as_ref());
    assert!(
        child
            .params
            .prompt
            .starts_with("[Calin] Brief from the session that dispatched you (\"start\").")
    );
    if let Some(text) = follow_up {
        assert!(
            child
                .params
                .prompt
                .ends_with(&format!("Check the health endpoint.\n\n{text}"))
        );
    } else {
        assert!(child.params.prompt.ends_with("Check the health endpoint."));
        let events = until_label(&manager, id, 0, "agent_spawned").await;
        assert_eq!(events.last().unwrap().parent_id.as_ref(), Some(&brief.id));
    }
    say(&child, "result", "Healthy").await;
    end_turn(&manager, &child).await;
    let reports = until_label(&manager, root, before, "message_received:report").await;
    assert_eq!(received(&reports)[0].1.body, "Healthy");
}

#[tokio::test]
async fn a_child_can_be_dispatched_on_another_runner_and_model() {
    let mut tree = tree().await;
    let on_model = tree.manager.agent_dispatch_on(
        &tree.root.agent,
        "Same runner",
        "Do it.",
        None,
        ChildSpec {
            model: Some(" big ".into()),
            effort: Some(Effort::High),
            ..ChildSpec::default()
        },
    );
    let child = within(on_model).await.unwrap();
    assert_eq!(child.session.runner, "puppet");
    assert_eq!(child.session.model.as_deref(), Some("big"));
    assert_eq!(child.session.effort, Some(Effort::High));
    let played = play(&mut tree.starts).await;
    assert_eq!(played.params.model.as_deref(), Some("big"));
    assert_eq!(played.params.effort, Some(Effort::High));

    // Another runner: the mock runs it, on its own default unless named.
    let elsewhere = tree.manager.agent_dispatch_on(
        &tree.root.agent,
        "Other runner",
        "Review it.",
        None,
        ChildSpec {
            runner: Some("mock".into()),
            ..ChildSpec::default()
        },
    );
    let child = within(elsewhere).await.unwrap();
    assert_eq!(
        (child.session.runner.as_str(), child.session.model),
        ("mock", None)
    );
    let unknown = tree.manager.agent_dispatch_on(
        &tree.root.agent,
        "Nowhere",
        "Do it.",
        None,
        ChildSpec {
            runner: Some("acp".into()),
            ..ChildSpec::default()
        },
    );
    let refused = within(unknown).await.unwrap_err().to_string();
    assert!(refused.contains("unknown runner acp"), "{refused}");
}

#[tokio::test]
async fn a_sessions_pull_requests_hold_what_the_sessions_it_dispatched_opened() {
    let mut tree = tree().await;
    let child = tree.dispatch("Child").await;
    let manager = &tree.manager;
    let open = |session_id: String, number: u32| async move {
        let repo = manager.get(&session_id).await.unwrap().repos[0].clone();
        let pull_request = calin_proto::PullRequest {
            session_repo_id: repo.id,
            number,
            url: format!("https://github.com/acme/api/pull/{number}"),
            title: format!("Pull request {number}"),
            state: calin_proto::PullRequestState::Open,
            checks: calin_proto::CheckState::None,
            review: calin_proto::ReviewState::None,
            updated_at: 1,
        };
        let opened = EventBody::PullRequestOpened { pull_request };
        let draft = crate::store::EventDraft::new(opened);
        manager
            .inner
            .store
            .append(&session_id, draft)
            .await
            .unwrap();
    };
    open(tree.root.id.clone(), 1).await;
    open(child.id.clone(), 2).await;

    let of = |session_id: String| async move {
        let found = manager.session_pull_requests(&session_id).await.unwrap();
        found
            .iter()
            .map(|one| (one.number, one.sessions[0].session_id.clone()))
            .collect::<Vec<_>>()
    };
    assert_eq!(
        of(tree.root.id.clone()).await,
        [(1, tree.root.id.clone()), (2, child.id.clone())]
    );
    assert_eq!(of(child.id.clone()).await, [(2, child.id.clone())]);
    let unknown = manager.session_pull_requests("nobody").await.unwrap_err();
    assert!(matches!(unknown, Error::NotFound(_)), "{unknown:?}");
}

#[tokio::test]
async fn a_session_whose_child_is_still_at_work_is_not_archived() {
    let mut tree = tree().await;
    let manager = tree.manager.clone();
    let root_id = tree.root.id.clone();
    let child = tree.dispatch("Still going").await;
    until_label(&manager, &child.id, 0, "agent_spawned").await;
    let died = RunnerOutput::Exited(Exit::Error("gone".to_owned()));
    emit(&tree.root.io, died).await;
    until_label(&manager, &root_id, 0, "session_status:failed").await;
    // The root is over, its child is not: it would report into a session out of sight.
    let refused = manager.set_archived(&root_id, true).await.unwrap_err();
    assert!(matches!(refused, Error::Conflict(_)), "{refused:?}");
    emit(&child.io, RunnerOutput::TurnEnded).await;
    until_label(&manager, &child.id, 0, "session_status:review").await;
    manager.set_archived(&root_id, true).await.unwrap();
    let archived = manager.resume(&root_id).await.unwrap_err();
    assert!(matches!(archived, Error::Conflict(_)), "{archived:?}");
}

#[tokio::test]
async fn siblings_write_to_each_other_and_ask_questions() {
    let mut tree = tree().await;
    let manager = tree.manager.clone();
    let root_id = tree.root.id.clone();
    let mut a = tree.dispatch("Part A").await;
    let mut b = tree.dispatch("Part B").await;
    let mut root = tree.root;
    until_label(&manager, &a.id, 0, "agent_spawned").await;
    until_label(&manager, &b.id, 0, "agent_spawned").await;

    // A question from one sibling to the other, by id.
    let before = head(&manager, &b.id).await;
    let asked = manager.agent_send_message(&a.agent, &b.id, "Which port?", true);
    assert_eq!(within(asked).await.unwrap(), NoteOutcome::Delivered);
    let got = until_label(&manager, &b.id, before, "message_received:question").await;
    let message = received(&got)[0].1;
    assert_eq!(message.kind, MessageKind::Question);
    assert_eq!(message.to_agent_id.as_ref(), Some(&b.agent.agent_id));
    emit(&b.io, RunnerOutput::TurnEnded).await;
    assert_eq!(
        input(&mut b).await,
        format!(
            "[Calin] Question from \"Part A\" (session {}) of your team. Answer it with \
             send_message to `{}`.\n\nWhich port?",
            a.id, a.id
        )
    );
    // The answer, as a note back, and a note to the root by its id.
    let answered = manager.agent_send_message(&b.agent, &a.id, "4680.", false);
    assert_eq!(within(answered).await.unwrap(), NoteOutcome::Delivered);
    emit(&a.io, RunnerOutput::TurnEnded).await;
    assert_eq!(
        input(&mut a).await,
        format!(
            "[Calin] Note from \"Part B\" (session {}) of your team\n\n4680.",
            b.id
        )
    );
    let up = manager.agent_send_message(&a.agent, &root_id, "Done soon.", false);
    assert_eq!(within(up).await.unwrap(), NoteOutcome::Delivered);
    emit(&root.io, RunnerOutput::TurnEnded).await;
    assert!(
        input(&mut root)
            .await
            .ends_with("of your team\n\nDone soon.")
    );
    // Questions to the user go through ask_user.
    let refused = manager.agent_send_message(&a.agent, "user", "Why?", true);
    assert!(matches!(within(refused).await, Err(Error::Invalid(_))));

    // The graph has the question as its own edge, and counts per agent.
    let graph = manager.graph(&root_id, None).await.unwrap();
    let node_of = |session: &str| {
        graph
            .nodes
            .iter()
            .find(|node| node.session_id.as_deref() == Some(session))
            .unwrap()
            .clone()
    };
    let (node_a, node_b) = (node_of(&a.id), node_of(&b.id));
    let question = graph
        .edges
        .iter()
        .find(|edge| edge.kind == EdgeKind::Question)
        .expect("a question edge");
    assert_eq!((&question.from, &question.to), (&node_a.id, &node_b.id));
    assert_eq!(question.label.as_deref(), Some("Which port?"));
    // A: its brief, the question, the answer and its note to the root.
    assert_eq!(node_a.message_count, Some(4));
    assert_eq!(node_a.tool_call_count, Some(0));
    assert_eq!(node_of(&root_id).message_count, Some(3));
}

#[tokio::test]
async fn manual_todos_resume_the_lead_once_for_the_last_blocker() {
    let mut tree = tree().await;
    let manager = &tree.manager;
    let root = &mut tree.root;
    let id = root.id.clone();
    manager
        .agent_set_steps(&root.agent, checklist())
        .await
        .unwrap();
    end_turn(manager, root).await;
    manager.set_todo(&id, tick("optional")).await.unwrap();
    manager.set_todo(&id, tick("a")).await.unwrap();
    assert_eq!(
        manager.get(&id).await.unwrap().steps[0].state,
        StepState::NeedsUser
    );
    nothing_for(root);
    let (a, b) = tokio::join!(
        manager.set_todo(&id, tick("b")),
        manager.set_todo(&id, tick("b"))
    );
    a.unwrap();
    b.unwrap();
    let text = input(root).await;
    assert!(text.contains("Verify"), "{text}");
    let detail = manager.get(&id).await.unwrap();
    assert_eq!(detail.steps[0].state, StepState::Running);
    assert_eq!(detail.steps[0].finished_at, None);
    end_turn(manager, root).await;
    events_until(
        manager,
        &id,
        detail.session.head_seq,
        is_status(SessionStatus::Review),
    )
    .await;
    nothing_for(root);
    assert_eq!(
        all_events(manager, &id)
            .await
            .iter()
            .filter(|e| matches!(e.body, EventBody::TodoChanged { .. }))
            .count(),
        3
    );
}

#[tokio::test]
async fn manual_todos_checked_concurrently_on_a_running_step_do_not_start_a_turn() {
    let mut tree = tree().await;
    let manager = &tree.manager;
    let root = &mut tree.root;
    let mut steps = checklist();
    steps[0].state = StepState::Running;
    manager.agent_set_steps(&root.agent, steps).await.unwrap();
    end_turn(manager, root).await;
    let (a, b) = tokio::join!(
        manager.set_todo(&root.id, tick("a")),
        manager.set_todo(&root.id, tick("b"))
    );
    a.unwrap();
    b.unwrap();
    let detail = manager.get(&root.id).await.unwrap();
    assert_eq!(detail.session.status, SessionStatus::Review);
    assert!(
        detail.steps[0].todos[..2]
            .iter()
            .all(|item| matches!(item, calin_proto::TaskTodo::Manual { done: true, .. }))
    );
    nothing_for(root);
}

#[tokio::test]
async fn manual_todos_and_archiving_cannot_both_wake_and_hide_the_lead() {
    let mut tree = tree().await;
    let manager = &tree.manager;
    let root = &mut tree.root;
    manager
        .agent_set_steps(&root.agent, checklist())
        .await
        .unwrap();
    manager.set_todo(&root.id, tick("a")).await.unwrap();
    end_turn(manager, root).await;
    let (tick, archive) = tokio::join!(
        manager.set_todo(&root.id, tick("b")),
        manager.set_archived(&root.id, true)
    );
    let detail = manager.get(&root.id).await.unwrap();
    match (tick, archive) {
        (Ok(()), Err(Error::Conflict(_))) => {
            assert!(!detail.session.archived);
            assert_eq!(detail.session.status, SessionStatus::Running);
            assert!(input(root).await.contains("Verify"));
        }
        (Err(Error::Conflict(_)), Ok(())) => {
            assert!(detail.session.archived);
            assert_eq!(detail.steps[0].state, StepState::NeedsUser);
            nothing_for(root);
        }
        result => panic!("{result:?}"),
    }
}

fn checklist() -> Vec<Step> {
    serde_json::from_value(
        serde_json::json!([{"title":"Verify","state":"needs_user","todos":[
            {"kind":"manual","id":"a","text":"First","blocking":true},
            {"kind":"manual","id":"b","text":"Second","blocking":true},
            {"kind":"manual","id":"optional","text":"Optional","blocking":false}
        ]}]),
    )
    .unwrap()
}

fn tick(id: &str) -> calin_proto::SetTodoRequest {
    calin_proto::SetTodoRequest {
        step: "Verify".into(),
        id: id.into(),
        done: true,
    }
}

#[tokio::test]
async fn manual_todos_cannot_bypass_an_open_question_or_permission() {
    for permission in [true, false] {
        let mut tree = tree_in(PermissionMode::Ask).await;
        let manager = &tree.manager;
        let root = &mut tree.root;
        manager
            .agent_set_steps(&root.agent, checklist())
            .await
            .unwrap();
        manager.set_todo(&root.id, tick("a")).await.unwrap();
        if permission {
            emit(&root.io, ask("ask", None)).await;
            waiting_request(manager, &root.id, 0).await;
        } else {
            manager
                .agent_ask_user(&root.agent, "Which?", vec![])
                .await
                .unwrap();
        }
        let before = head(manager, &root.id).await;
        assert!(matches!(
            manager.set_todo(&root.id, tick("b")).await,
            Err(Error::Conflict(_))
        ));
        assert_eq!(head(manager, &root.id).await, before);
        nothing_for(root);
    }
}

#[tokio::test]
async fn manual_todos_cannot_restart_a_stopped_or_archived_session() {
    let mut tree = tree().await;
    let manager = &tree.manager;
    let root = &mut tree.root;
    let id = root.id.clone();
    manager
        .agent_set_steps(&root.agent, checklist())
        .await
        .unwrap();
    manager.set_todo(&id, tick("a")).await.unwrap();
    end_turn(manager, root).await;
    manager.set_archived(&id, true).await.unwrap();
    assert!(matches!(
        manager.set_todo(&id, tick("b")).await,
        Err(Error::Conflict(_))
    ));
    manager.set_archived(&id, false).await.unwrap();
    let (stopped, ()) = tokio::join!(manager.stop(&id), exit_on_stop(root));
    stopped.unwrap();
    assert!(matches!(
        manager.set_todo(&id, tick("b")).await,
        Err(Error::Conflict(_))
    ));
    assert_eq!(
        manager.get(&id).await.unwrap().session.status,
        SessionStatus::Cancelled
    );
}

pub(super) fn step(title: &str, state: StepState) -> Step {
    Step {
        title: title.to_owned(),
        state,
        detail: None,
        todos: vec![],
    }
}

#[tokio::test]
async fn the_lead_declares_steps_and_the_root_serves_them_with_their_times() {
    let mut tree = tree().await;
    let manager = tree.manager.clone();
    let lead = tree.root.agent.clone();
    let set = |steps: Vec<Step>| {
        let (manager, lead) = (manager.clone(), lead.clone());
        async move { within(manager.agent_set_steps(&lead, steps)).await }
    };
    set(vec![
        step(" Plan ", StepState::Running),
        step("Build", StepState::Pending),
    ])
    .await
    .unwrap();
    tokio::time::sleep(Duration::from_millis(5)).await;
    set(vec![
        step("Plan", StepState::Done),
        step("Build", StepState::NeedsUser),
    ])
    .await
    .unwrap();
    let steps = manager.get(&tree.root.id).await.unwrap().steps;
    let titles: Vec<(&str, StepState)> =
        steps.iter().map(|s| (s.title.as_str(), s.state)).collect();
    assert_eq!(
        titles,
        [("Plan", StepState::Done), ("Build", StepState::NeedsUser)]
    );
    assert!(
        steps[0].spent_ms.is_some_and(|spent| spent >= 5),
        "{steps:?}"
    );
    assert!(steps[1].started_at.is_some() && steps[1].spent_ms.is_none());

    // Both lists are on record in the log, which the index is rebuilt from.
    let events = all_events(&manager, &tree.root.id).await;
    assert_eq!(
        labels(&events)
            .iter()
            .filter(|l| l.starts_with("steps_set"))
            .count(),
        2
    );

    // Refused: a title twice, a blank one, and a child's lead.
    let twice = set(vec![
        step("A", StepState::Pending),
        step("A", StepState::Done),
    ])
    .await;
    assert!(matches!(twice, Err(Error::Invalid(_))));
    let blank = set(vec![step(" ", StepState::Pending)]).await;
    assert!(matches!(blank, Err(Error::Invalid(_))));
    let child = tree.dispatch("Helper").await;
    let by_child = manager.agent_set_steps(&child.agent, vec![step("X", StepState::Pending)]);
    assert!(matches!(within(by_child).await, Err(Error::Conflict(_))));
}

#[tokio::test]
async fn the_lead_names_the_task_once_and_never_over_a_title_someone_chose() {
    let mut tree = tree().await;
    let manager = tree.manager.clone();
    let lead = tree.root.agent.clone();
    let title = |id: String| {
        let manager = manager.clone();
        async move { manager.get(&id).await.unwrap().session.title }
    };
    let first_line = title(tree.root.id.clone()).await;

    // Refused: blank, two lines, more than 60 characters, and a child's lead.
    for bad in [" ", "Two\nlines", &"é".repeat(61)] {
        let named = within(manager.agent_name_task(&lead, bad)).await;
        assert!(matches!(named, Err(Error::Invalid(_))), "{bad:?}");
    }
    let child = tree.dispatch("Helper").await;
    let by_child = within(manager.agent_name_task(&child.agent, "Mine")).await;
    assert!(matches!(by_child, Err(Error::Conflict(_))));
    assert_eq!(title(tree.root.id.clone()).await, first_line);

    // The first line of the request gives way to the lead's summary.
    let named = within(manager.agent_name_task(&lead, " Export invoices as CSV ")).await;
    assert!(named.unwrap());
    assert_eq!(title(tree.root.id.clone()).await, "Export invoices as CSV");
    let events = all_events(&manager, &tree.root.id).await;
    assert!(labels(&events).contains(&"session_renamed:Export invoices as CSV".to_owned()));

    // Once: a second name changes nothing, and neither does one after the user's own.
    let again = within(manager.agent_name_task(&lead, "Another name")).await;
    assert!(!again.unwrap());
    manager.rename(&tree.root.id, "My own title").await.unwrap();
    let after_user = within(manager.agent_name_task(&lead, "Another name")).await;
    assert!(!after_user.unwrap());
    assert_eq!(title(tree.root.id.clone()).await, "My own title");
}

impl Tree {
    /// Dispatches a child of the session `parent` in `role` and takes its
    /// agent, which has started and whose first turn is still running.
    pub(super) async fn dispatch_in(
        &mut self,
        parent: &AgentRef,
        title: &str,
        role: &str,
    ) -> Played {
        let spec = ChildSpec {
            role: Some(role.to_owned()),
            ..ChildSpec::default()
        };
        let dispatched = self
            .manager
            .agent_dispatch_on(parent, title, "Do the thing.", None, spec);
        let dispatched = within(dispatched).await.unwrap();
        let child = play(&mut self.starts).await;
        assert_eq!(child.id, dispatched.session.id);
        until_label(&self.manager, &child.id, 0, "agent_spawned").await;
        child
    }

    /// The refusal of a dispatch by `parent` in `role`.
    async fn refused_in(&self, parent: &AgentRef, role: Option<&str>) -> String {
        let spec = ChildSpec {
            role: role.map(str::to_owned),
            ..ChildSpec::default()
        };
        let refused = self
            .manager
            .agent_dispatch_on(parent, "Nested", "Do it.", None, spec);
        match within(refused).await {
            Err(Error::Conflict(said)) => said,
            other => panic!("expected a refusal, got {other:?}"),
        }
    }
}

#[tokio::test]
async fn only_a_child_whose_role_may_dispatch_can() {
    let mut tree = tree().await;
    let root = tree.root.agent.clone();
    let planner = tree.dispatch_in(&root, "Plan", "planner").await;
    let coder = tree.dispatch_in(&root, "Code", "coder").await;
    let bare = tree.dispatch("No role").await;
    until_label(&tree.manager, &bare.id, 0, "agent_spawned").await;

    for agent in [&coder.agent, &bare.agent] {
        let said = tree.refused_in(agent, Some("coder")).await;
        assert!(said.contains("whose role may not dispatch"), "{said}");
        assert!(said.contains("Do the work yourself"), "{said}");
    }
    assert_eq!(tree.manager.list().await.unwrap().len(), 4);

    // The planner, the lead role, may: what it starts is a child of its own.
    let nested = tree.dispatch_in(&planner.agent, "Nested", "coder").await;
    let detail = tree.manager.get(&nested.id).await.unwrap().session;
    assert_eq!(detail.parent_session_id.as_ref(), Some(&planner.id));
    assert_eq!(detail.root_session_id, tree.root.id);

    // Any role the user allows may too, and a coder still may not.
    let roles = |coder_may: bool| {
        let mut roles = tree.manager.default_roles();
        for role in &mut roles {
            if role.name == "coder" {
                role.can_dispatch = Some(coder_may);
            }
        }
        roles
    };
    let allow = Settings {
        roles: Some(roles(true)),
        ..Settings::default()
    };
    tree.manager.update_settings(allow).await.unwrap();
    let allowed = tree.dispatch_in(&coder.agent, "Sub", "tester").await;
    let detail = tree.manager.get(&allowed.id).await.unwrap().session;
    assert_eq!(detail.parent_session_id.as_ref(), Some(&coder.id));
}

#[tokio::test]
async fn the_settings_set_how_many_children_run_at_once() {
    let mut tree = tree().await;
    let two = Settings {
        max_children: Some(2),
        ..Settings::default()
    };
    tree.manager.update_settings(two).await.unwrap();
    let root = tree.root.agent.clone();
    let first = tree.dispatch("one").await;
    let second = tree.dispatch("two").await;
    let said = tree.refused_in(&root, None).await;
    assert!(
        said.contains("2 child sessions of this session are still running"),
        "{said}"
    );
    drop((first, second));
}

#[tokio::test]
async fn a_session_three_levels_below_the_task_cannot_dispatch() {
    let mut tree = tree().await;
    let root = tree.root.agent.clone();
    let first = tree.dispatch_in(&root, "Level 1", "planner").await;
    let second = tree.dispatch_in(&first.agent, "Level 2", "planner").await;
    let third = tree.dispatch_in(&second.agent, "Level 3", "planner").await;
    assert_eq!(tree.manager.list().await.unwrap().len(), 4);

    let said = tree.refused_in(&third.agent, Some("coder")).await;
    assert!(said.contains("3 levels below the task"), "{said}");
    assert!(said.contains("Do the work yourself"), "{said}");
    assert_eq!(tree.manager.list().await.unwrap().len(), 4);
}

#[tokio::test]
async fn a_child_planner_is_told_how_to_dispatch_and_a_coder_that_it_cannot() {
    let mut tree = tree().await;
    let root = tree.root.agent.clone();
    let planner = tree.dispatch_in(&root, "Plan", "planner").await;
    let coder = tree.dispatch_in(&root, "Code", "coder").await;

    let prompt = planner.params.system_prompt.clone().unwrap();
    assert!(prompt.contains("You are a child session"), "{prompt}");
    assert!(prompt.contains("call the `report` tool"), "{prompt}");
    assert!(
        prompt.contains("`dispatch` starts a child session"),
        "{prompt}"
    );
    assert!(
        prompt.contains("`send_message` sends a note to a child"),
        "{prompt}"
    );
    assert!(!prompt.contains("cannot dispatch"), "{prompt}");

    let prompt = coder.params.system_prompt.clone().unwrap();
    assert!(
        prompt.contains("You cannot dispatch child sessions"),
        "{prompt}"
    );
    assert!(
        !prompt.contains("`dispatch` starts a child session"),
        "{prompt}"
    );
}

#[tokio::test]
async fn reports_go_up_one_level_at_a_time() {
    let mut tree = tree().await;
    let manager = tree.manager.clone();
    let root_agent = tree.root.agent.clone();
    let mut planner = tree
        .dispatch_in(&root_agent, "Plan the docs", "planner")
        .await;
    let mut coder = tree
        .dispatch_in(&planner.agent, "Write the page", "coder")
        .await;
    let mut root = tree.root;
    end_turn(&manager, &root).await;

    // The planner rests first: its report goes to the root.
    end_turn(&manager, &planner).await;
    let handed = input(&mut root).await;
    assert!(handed.starts_with("[Calin] Report from child session \"Plan the docs\" (review)"));
    end_turn(&manager, &root).await;

    // The coder's report reaches the planner and not the root.
    manager
        .agent_report(&coder.agent, "Wrote the page.")
        .await
        .unwrap();
    end_turn(&manager, &coder).await;
    let handed = input(&mut planner).await;
    assert!(
        handed.starts_with(
            "[Calin] Report from child session \"Write the page\" (review)\n\nWrote the page.\n"
        ),
        "{handed}"
    );
    nothing_for(&mut root);

    // The planner answers it, and its own report reaches the root.
    manager
        .agent_report(&planner.agent, "The page is in.")
        .await
        .unwrap();
    end_turn(&manager, &planner).await;
    let handed = input(&mut root).await;
    assert!(
        handed.starts_with(
            "[Calin] Report from child session \"Plan the docs\" (review)\n\nThe page is in.\n"
        ),
        "{handed}"
    );

    let to = |events: &[Event]| -> Vec<String> {
        received(events)
            .iter()
            .map(|(_, message)| message.from_session_id.clone())
            .collect()
    };
    assert_eq!(
        to(&all_events(&manager, &root.id).await),
        [planner.id.clone(), planner.id.clone()]
    );
    assert_eq!(
        to(&all_events(&manager, &planner.id).await),
        [root.id.clone(), coder.id.clone()]
    );
    nothing_for(&mut coder);
}

#[tokio::test]
async fn stopping_the_root_stops_every_level_deepest_first_and_nobody_reports() {
    let mut tree = tree().await;
    let manager = tree.manager.clone();
    let root_agent = tree.root.agent.clone();
    let mut planner = tree.dispatch_in(&root_agent, "Plan", "planner").await;
    let mut coder = tree.dispatch_in(&planner.agent, "Code", "coder").await;
    let mut root = tree.root;

    let stopping = tokio::spawn({
        let (manager, id) = (manager.clone(), root.id.clone());
        async move { manager.stop(&id).await }
    });
    exit_on_stop(&mut coder).await;
    exit_on_stop(&mut planner).await;
    exit_on_stop(&mut root).await;
    within(stopping).await.unwrap().unwrap();

    for id in [&coder.id, &planner.id, &root.id] {
        assert_eq!(status(&manager, id).await, SessionStatus::Cancelled);
    }
    assert!(sent(&all_events(&manager, &coder.id).await).is_empty());
    let planner_events = all_events(&manager, &planner.id).await;
    assert!(
        sent(&planner_events)
            .iter()
            .all(|(_, message)| message.kind == MessageKind::Dispatch)
    );
    assert!(received(&all_events(&manager, &root.id).await).is_empty());
}

#[tokio::test]
async fn team_options_exclude_codex_display_estimates() {
    let tree = tree().await;
    let manager = &tree.manager;
    let store = manager.store();
    let id = &tree.root.id;
    let mut agent = manager.get(id).await.unwrap().agents.remove(0);
    agent.id = "codex-lead".into();
    agent.runner = "codex".into();
    agent.model = Some("base".into());
    store
        .append(id, EventDraft::new(EventBody::AgentSpawned { agent }))
        .await
        .unwrap();
    let usage = EventBody::Usage {
        cost_usd: 0.0,
        tokens_in: 100_000,
        tokens_out: 100_000,
        cache_read: Some(0),
        cache_write: None,
    };
    store
        .append(id, EventDraft::new(usage).agent("codex-lead"))
        .await
        .unwrap();
    let catalog = br#"{"openai":{"models":{"base":{"cost":{"input":2,"output":8}}}}}"#;
    store.set_model_prices(catalog.to_vec()).await.unwrap();
    assert_eq!(manager.team(id).await.unwrap()[0].cost_usd, 1.0);
    let options = manager.agent_team_options(&tree.root.agent).await.unwrap();
    assert!(options.contains("200000 tokens, $0.00."), "{options}");
}

#[tokio::test]
async fn team_options_show_the_choices_and_what_each_session_of_the_team_spent() {
    let mut tree = tree().await;
    let child = tree.dispatch("Child work").await;
    let options = tree
        .manager
        .agent_team_options(&tree.root.agent)
        .await
        .unwrap();
    for part in [
        "## Your team",
        "Runners:\n- `mock`",
        "Spent so far:\n",
        "\"Child work\" (id ",
    ] {
        assert!(options.contains(part), "{part:?} is missing:\n{options}");
    }
    assert!(options.contains(&child.id));
}
