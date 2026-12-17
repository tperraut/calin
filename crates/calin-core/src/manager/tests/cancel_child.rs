//! A lead cancelling a child it dispatched (`cancel_child`), and the task's
//! steps that cannot all be done while a session of the team is at work.

use calin_proto::{Step, StepState};

use super::orchestration::{
    all_events, end_turn, exit_on_stop, head, input, nothing_for, play, received, sent, status,
    tree, until_label,
};
use super::*;
use crate::manager::NoteOutcome;
use crate::tokens::AgentRef;

fn steps(states: &[(&str, StepState)]) -> Vec<Step> {
    states
        .iter()
        .map(|(title, state)| Step {
            title: (*title).to_owned(),
            state: *state,
            detail: None,
        })
        .collect()
}

fn all_done() -> Vec<Step> {
    steps(&[("Plan", StepState::Done), ("Ship", StepState::Done)])
}

#[tokio::test]
async fn a_lead_cancels_its_busy_child_which_reports_once_and_never_starts_again() {
    let mut tree = tree().await;
    let manager = tree.manager.clone();
    let mut child = tree.dispatch("Busy").await;
    let root = &mut tree.root;
    until_label(&manager, &child.id, 0, "agent_spawned").await;
    let queued = manager.agent_send_message(&root.agent, &child.id, "Also do this.", false);
    assert_eq!(within(queued).await.unwrap(), NoteOutcome::Delivered);
    until_label(&manager, &child.id, 0, "message_received:note").await;

    // The lead is in its own turn, the child in the middle of its turn.
    let child_id = child.id.clone();
    let (cancelled, ()) = tokio::join!(
        manager.agent_cancel_child(&root.agent, &child_id),
        exit_on_stop(&mut child)
    );
    cancelled.unwrap();
    assert_eq!(status(&manager, &child.id).await, SessionStatus::Cancelled);
    emit(&root.io, RunnerOutput::TurnEnded).await;
    let handed = input(root).await;
    assert!(
        handed.starts_with("[Calin] Report from child session \"Busy\" (cancelled)"),
        "{handed}"
    );
    assert_eq!(sent(&all_events(&manager, &child.id).await).len(), 1);

    // The note that waited was dropped, and a later one starts nothing.
    let later = manager.agent_send_message(&root.agent, &child.id, "Still there?", false);
    assert_eq!(
        within(later).await.unwrap(),
        NoteOutcome::Unread(SessionStatus::Cancelled)
    );
    tokio::time::sleep(Duration::from_millis(50)).await;
    assert_eq!(status(&manager, &child.id).await, SessionStatus::Cancelled);
    nothing_for(&mut child);
    assert!(tree.starts.try_recv().is_err(), "an agent started again");

    let again = within(manager.agent_cancel_child(&tree.root.agent, &child.id)).await;
    assert!(matches!(again, Err(Error::Conflict(_))), "{again:?}");
    let done = manager.agent_set_steps(&tree.root.agent, all_done());
    within(done).await.unwrap();
}

#[tokio::test]
async fn only_the_agent_that_dispatched_a_child_may_cancel_it() {
    let mut tree = tree().await;
    let manager = tree.manager.clone();
    let root_agent = tree.root.agent.clone();
    let root_id = tree.root.id.clone();
    let planner = tree.dispatch_in(&root_agent, "Plan", "planner").await;
    let coder = tree.dispatch_in(&planner.agent, "Code", "coder").await;
    let sibling = tree.dispatch_in(&root_agent, "Other", "coder").await;
    let elsewhere = request_in(PermissionMode::Autonomous, "elsewhere", Some("puppet"));
    manager.create_session(elsewhere).await.unwrap();
    let stranger = play(&mut tree.starts).await;
    let stale = AgentRef {
        session_id: root_id.clone(),
        agent_id: "01STALEAGENT".to_owned(),
    };

    let cases = [
        (&root_agent, root_id.as_str(), "its own session"),
        (&planner.agent, root_id.as_str(), "its parent"),
        (&coder.agent, planner.id.as_str(), "its parent"),
        (&planner.agent, sibling.id.as_str(), "a sibling"),
        (&root_agent, coder.id.as_str(), "a grandchild"),
        (&stranger.agent, planner.id.as_str(), "another task's child"),
        (
            &stale,
            planner.id.as_str(),
            "an agent that did not dispatch it",
        ),
    ];
    for (agent, target, what) in cases {
        let refused = within(manager.agent_cancel_child(agent, target)).await;
        let refused = refused.expect_err(what);
        assert!(refused.is_refusal(), "{what}: {refused:?}");
    }
    let grandchild = within(manager.agent_cancel_child(&root_agent, &coder.id)).await;
    let grandchild = grandchild.unwrap_err().to_string();
    assert!(
        grandchild.contains(&format!("\"Plan\" (session {})", planner.id)),
        "{grandchild}"
    );

    // An id that is no child of the agent's lists the ones it may cancel.
    let unknown = within(manager.agent_cancel_child(&root_agent, "01NOSUCHSESSION")).await;
    let unknown = unknown.unwrap_err();
    assert!(matches!(unknown, Error::Missing(_)), "{unknown:?}");
    let unknown = unknown.to_string();
    for listed in [
        format!("{} (\"Plan\", running)", planner.id),
        format!("{} (\"Other\", running)", sibling.id),
    ] {
        assert!(unknown.contains(&listed), "{unknown}");
    }
    assert!(!unknown.contains(&coder.id), "{unknown}");

    for id in [&root_id, &planner.id, &coder.id, &sibling.id, &stranger.id] {
        assert_eq!(status(&manager, id).await, SessionStatus::Running, "{id}");
    }
}

#[tokio::test]
async fn a_child_that_already_finished_is_not_cancelled() {
    let mut tree = tree().await;
    let manager = tree.manager.clone();
    let mut child = tree.dispatch("Quick").await;
    until_label(&manager, &child.id, 0, "agent_spawned").await;
    end_turn(&manager, &child).await;
    until_label(&manager, &child.id, 0, "session_status:review").await;

    let refused = within(manager.agent_cancel_child(&tree.root.agent, &child.id)).await;
    let refused = refused.unwrap_err();
    assert!(matches!(refused, Error::Conflict(_)), "{refused:?}");
    assert!(refused.to_string().contains("review"), "{refused}");
    assert_eq!(status(&manager, &child.id).await, SessionStatus::Review);
    nothing_for(&mut child);
}

#[tokio::test]
async fn cancelling_a_child_cancels_its_children_at_work_and_only_it_reports() {
    let mut tree = tree().await;
    let manager = tree.manager.clone();
    let root_agent = tree.root.agent.clone();
    let root_id = tree.root.id.clone();
    let mut planner = tree.dispatch_in(&root_agent, "Plan", "planner").await;
    let mut first = tree.dispatch_in(&planner.agent, "First", "coder").await;
    let mut second = tree.dispatch_in(&planner.agent, "Second", "coder").await;

    // A child planner cancels a child of its own.
    let first_id = first.id.clone();
    let (cancelled, ()) = tokio::join!(
        manager.agent_cancel_child(&planner.agent, &first_id),
        exit_on_stop(&mut first)
    );
    cancelled.unwrap();
    assert_eq!(status(&manager, &first.id).await, SessionStatus::Cancelled);
    until_label(&manager, &planner.id, 0, "message_received:report").await;

    // Its parent cancels it: the planner first, then what it still has at work.
    let cancelling = tokio::spawn({
        let (manager, agent, id) = (manager.clone(), root_agent.clone(), planner.id.clone());
        async move { manager.agent_cancel_child(&agent, &id).await }
    });
    exit_on_stop(&mut planner).await;
    exit_on_stop(&mut second).await;
    within(cancelling).await.unwrap().unwrap();
    for id in [&planner.id, &second.id] {
        assert_eq!(status(&manager, id).await, SessionStatus::Cancelled, "{id}");
    }
    assert!(sent(&all_events(&manager, &second.id).await).is_empty());
    let planner_reports = |events: &[Event]| {
        received(events)
            .iter()
            .filter(|(_, message)| message.from_session_id == planner.id)
            .count()
    };
    assert_eq!(planner_reports(&all_events(&manager, &root_id).await), 1);
    let done = manager.agent_set_steps(&root_agent, all_done());
    within(done).await.unwrap();
}

#[tokio::test]
async fn the_lead_cannot_mark_every_step_done_while_a_session_of_its_team_is_at_work() {
    let mut tree = tree().await;
    let manager = tree.manager.clone();
    let root_agent = tree.root.agent.clone();
    let mut planner = tree.dispatch_in(&root_agent, "Plan", "planner").await;
    let coder = tree.dispatch_in(&planner.agent, "Code", "coder").await;
    // The planner rests while its own child works on.
    end_turn(&manager, &planner).await;
    until_label(&manager, &planner.id, 0, "session_status:review").await;

    let refused = within(manager.agent_set_steps(&root_agent, all_done())).await;
    let refused = refused.unwrap_err();
    assert!(matches!(refused, Error::Conflict(_)), "{refused:?}");
    let refused = refused.to_string();
    assert!(
        refused.contains(&format!("{} (\"Code\", running", coder.id)),
        "{refused}"
    );
    assert!(!refused.contains(&planner.id), "{refused}");
    assert!(manager.get(&tree.root.id).await.unwrap().steps.is_empty());
    let unfinished = steps(&[("Plan", StepState::Done), ("Ship", StepState::Running)]);
    within(manager.agent_set_steps(&root_agent, unfinished))
        .await
        .unwrap();

    // Once the coder rests and the planner has taken its report, the task can be done.
    end_turn(&manager, &coder).await;
    let _ = input(&mut planner).await;
    let turn = head(&manager, &planner.id).await;
    end_turn(&manager, &planner).await;
    until_label(&manager, &planner.id, turn, "session_status:review").await;
    within(manager.agent_set_steps(&root_agent, all_done()))
        .await
        .unwrap();
}
