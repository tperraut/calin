//! The advisor option of a task: handed to the runner as a runner-neutral
//! fact, for the lead of a root session only, and read at each start.

use super::orchestration::{all_events, tree};
use super::*;

#[tokio::test]
async fn a_task_starts_without_the_advisor_unless_it_asks_for_it() {
    let mut f = fixture().await;
    let created = f
        .manager
        .create_session(request("go", Some("puppet")))
        .await
        .unwrap();
    assert_eq!(created.session.advisor, None);
    let (off, _io) = within(f.starts.recv()).await.unwrap();
    assert!(!off.advisor);

    let mut wanted = request("again", Some("puppet"));
    wanted.advisor = Some(true);
    let created = f.manager.create_session(wanted).await.unwrap();
    assert_eq!(created.session.advisor, Some(true));
    let (on, _io) = within(f.starts.recv()).await.unwrap();
    assert!(on.advisor);
}

#[tokio::test]
async fn a_change_applies_at_the_next_start_and_never_restarts_a_running_agent() {
    let mut f = fixture().await;
    let created = f
        .manager
        .create_session(request("go", Some("puppet")))
        .await
        .unwrap();
    let id = created.session.id;
    let (first, mut io) = within(f.starts.recv()).await.unwrap();
    assert!(!first.advisor);
    emit(&io, RunnerOutput::TurnEnded).await;
    let events = events_until(&f.manager, &id, 0, is_status(SessionStatus::Review)).await;

    f.manager.set_advisor(&id, true).await.unwrap();
    // The same again records nothing.
    f.manager.set_advisor(&id, true).await.unwrap();
    let detail = f.manager.get(&id).await.unwrap();
    assert_eq!(detail.session.advisor, Some(true));
    assert_eq!(detail.session.head_seq, events.len() as u64 + 1);
    // The running agent is left alone: nothing was sent to it.
    assert!(
        io.inputs.try_recv().is_err(),
        "the agent was handed something"
    );

    // Once it has exited, the next start has the advisor.
    emit(&io, RunnerOutput::Exited(Exit::Ok)).await;
    // The exit is on record before the message: else the message could reach the old agent.
    let seen = detail.session.head_seq;
    let done = |event: &Event| {
        matches!(
            event.body,
            EventBody::AgentStatus {
                status: AgentStatus::Done
            }
        )
    };
    events_until(&f.manager, &id, seen, done).await;
    f.manager.send_message(&id, "more").await.unwrap();
    let (second, _io) = within(f.starts.recv()).await.unwrap();
    assert!(second.advisor);
    assert_eq!(second.prompt, "more");
}

#[tokio::test]
async fn a_child_session_never_has_the_advisor_whatever_its_task_says() {
    let mut tree = tree().await;
    let root = tree.root.id.clone();
    assert!(!tree.root.params.advisor);
    tree.manager.set_advisor(&root, true).await.unwrap();
    let (child, started) = tree.dispatch_with("one", "Do one.", None).await;
    assert!(!started.params.advisor);
    assert_eq!(child.session.advisor, None);

    // The option is the task's: a child session refuses a change.
    let refused = tree.manager.set_advisor(&child.session.id, true).await;
    assert!(matches!(refused, Err(Error::Conflict(_))), "{refused:?}");
    assert!(matches!(
        tree.manager.set_advisor("missing", true).await,
        Err(Error::NotFound(_))
    ));
}

#[tokio::test]
async fn the_change_is_one_event_and_a_session_written_before_it_reads_as_off() {
    let f = fixture().await;
    let created = f
        .manager
        .create_session(request("old", None))
        .await
        .unwrap();
    let json = serde_json::to_value(&created.session).unwrap();
    assert!(json.get("advisor").is_none(), "{json}");
    let parsed: Session = serde_json::from_value(json).unwrap();
    assert_eq!(parsed.advisor, None);

    let id = created.session.id;
    events_until(&f.manager, &id, 0, is_status(SessionStatus::Review)).await;
    f.manager.set_advisor(&id, true).await.unwrap();
    f.manager.set_advisor(&id, false).await.unwrap();
    let changes: Vec<String> = labels(&all_events(&f.manager, &id).await)
        .into_iter()
        .filter(|label| label.starts_with("advisor_changed"))
        .collect();
    assert_eq!(changes, ["advisor_changed:true", "advisor_changed:false"]);
}
