//! Files sent with a message (workspace spec, section 1): from staging into
//! the session's folder, onto the event, to the agent as paths it may read
//! and never write, and deleted one by one.

use calin_agents::{PermissionAsk, ToolAccess};
use calin_proto::Attachment;

use super::*;

pub(super) const PNG: &[u8] = b"\x89PNG\r\n\x1a\n\0\0\0\rIHDR";

fn ids(attachments: &[&Attachment]) -> Vec<String> {
    attachments.iter().map(|one| one.id.clone()).collect()
}

fn user_attachments(events: &[Event]) -> Vec<Vec<Attachment>> {
    events
        .iter()
        .filter_map(|event| match &event.body {
            EventBody::UserMessage { attachments, .. } => Some(attachments.clone()),
            _ => None,
        })
        .collect()
}

fn read_ask(id: &str, path: &Path, write: bool) -> RunnerOutput {
    RunnerOutput::PermissionRequest(PermissionAsk {
        request: PermissionRequest {
            id: id.to_owned(),
            tool_name: "Read".to_owned(),
            tool_kind: ToolKind::Read,
            title: path.display().to_string(),
            input: serde_json::json!({ "file_path": path }),
            item_id: None,
            asks_user: None,
        },
        access: ToolAccess::Files {
            paths: vec![path.to_path_buf()],
            write,
        },
        subagent: None,
    })
}

#[tokio::test]
async fn files_sent_with_the_prompt_reach_the_agent_as_paths_it_may_only_read() {
    let Fixture {
        manager,
        mut starts,
        dir,
    } = fixture().await;
    let shot = manager
        .stage_attachment("../shot.png".to_owned(), PNG.to_vec())
        .await
        .unwrap();
    assert_eq!(shot.name, "shot.png");
    let mut wanted = request_in(PermissionMode::Ask, "look at this", Some("puppet"));
    wanted.attachments = ids(&[&shot]);
    let id = manager.create_session(wanted).await.unwrap().session.id;
    let (params, io) = within(starts.recv()).await.unwrap();

    // The prompt names the file where it now is: in the session, not in staging.
    let path = dir
        .path()
        .join("sessions")
        .join(&id)
        .join("attachments")
        .join(&shot.id)
        .join("shot.png");
    assert!(
        params.prompt.starts_with("look at this\n\n[Calin]"),
        "{}",
        params.prompt
    );
    assert!(
        params
            .prompt
            .contains(&format!("{} (image/png", path.display())),
        "{}",
        params.prompt
    );
    assert_eq!(std::fs::read(&path).unwrap(), PNG);
    assert!(!dir.path().join("uploads").join(&shot.id).exists());
    let events = events_until(&manager, &id, 0, |event| {
        matches!(event.body, EventBody::UserMessage { .. })
    })
    .await;
    assert_eq!(user_attachments(&events), vec![vec![shot.clone()]]);
    // The transcript keeps the prompt as written.
    assert!(events.iter().any(|event| matches!(
        &event.body,
        EventBody::UserMessage { text, .. } if text == "look at this"
    )));

    // Even in `ask`, reading it needs nobody; writing it is refused.
    emit(&io, read_ask("r1", &path, false)).await;
    let mut io = io;
    let RunnerInput::PermissionDecision { decision, .. } = within(io.inputs.recv()).await.unwrap()
    else {
        panic!("expected a decision");
    };
    assert_eq!(decision, PermissionDecision::Allow);
    emit(&io, read_ask("w1", &path, true)).await;
    let RunnerInput::PermissionDecision {
        decision, message, ..
    } = within(io.inputs.recv()).await.unwrap()
    else {
        panic!("expected a decision");
    };
    assert_eq!(decision, PermissionDecision::Deny);
    assert!(message.unwrap().contains("read-only"));

    // A staged file is sent once.
    let mut again = request_in(PermissionMode::Ask, "again", Some("puppet"));
    again.attachments = ids(&[&shot]);
    assert!(matches!(
        manager.create_session(again).await,
        Err(Error::Invalid(_))
    ));
}

#[tokio::test]
async fn a_message_may_be_only_files_and_each_can_be_deleted_afterwards() {
    let Fixture {
        manager,
        mut starts,
        dir: _dir,
    } = fixture().await;
    let id = manager
        .create_session(request("start", Some("puppet")))
        .await
        .unwrap()
        .session
        .id;
    let (_params, mut io) = within(starts.recv()).await.unwrap();
    emit(&io, RunnerOutput::TurnEnded).await;
    events_until(&manager, &id, 0, is_status(SessionStatus::Review)).await;

    assert!(matches!(
        manager.send_message_with(&id, "  ", &[]).await,
        Err(Error::Invalid(_))
    ));
    let unknown = vec!["01J00000000000000000000000".to_owned()];
    assert!(matches!(
        manager.send_message_with(&id, "x", &unknown).await,
        Err(Error::Invalid(_))
    ));
    let log = manager
        .stage_attachment("build.log".to_owned(), b"error: boom\n".to_vec())
        .await
        .unwrap();
    assert_eq!(log.content_type, "text/plain; charset=utf-8");
    let before = manager.get(&id).await.unwrap().session.head_seq;
    manager
        .send_message_with(&id, "", &ids(&[&log]))
        .await
        .unwrap();
    let RunnerInput::UserMessage(text) = within(io.inputs.recv()).await.unwrap() else {
        panic!("expected the message");
    };
    assert!(text.starts_with("[Calin] The user attached"), "{text}");
    assert!(text.contains("build.log (text/plain"), "{text}");

    let (served, bytes) = manager.attachment(&id, &log.id).await.unwrap();
    assert_eq!((served, bytes), (log.clone(), b"error: boom\n".to_vec()));
    assert_eq!(manager.attachments(&id).await.unwrap(), vec![log.clone()]);

    manager.delete_attachment(&id, &log.id).await.unwrap();
    let events = events_until(&manager, &id, before, |event| {
        matches!(event.body, EventBody::AttachmentsDeleted { .. })
    })
    .await;
    assert!(matches!(
        &events.last().unwrap().body,
        EventBody::AttachmentsDeleted { attachment_ids } if attachment_ids == &vec![log.id.clone()]
    ));
    assert!(matches!(
        manager.attachment(&id, &log.id).await,
        Err(Error::Missing(_))
    ));
    assert!(manager.attachments(&id).await.unwrap().is_empty());
    assert!(matches!(
        manager.delete_attachment(&id, &log.id).await,
        Err(Error::Missing(_))
    ));
    assert!(matches!(
        manager.attachment("nope", &log.id).await,
        Err(Error::NotFound(_))
    ));
}

#[tokio::test]
async fn a_message_taken_back_gives_its_text_as_typed_and_its_files_staged_again() {
    let mut f = fixture().await;
    let (id, mut io) = super::live_input::writing_turn(&mut f).await;
    let shot = f
        .manager
        .stage_attachment("shot.png".to_owned(), PNG.to_vec())
        .await
        .unwrap();
    f.manager
        .send_message_with(&id, "look at this", &ids(&[&shot]))
        .await
        .unwrap();
    let events = f.manager.store().subscribe(&id, 0).await.unwrap().backlog;
    let message = events
        .iter()
        .rfind(|event| matches!(event.body, EventBody::UserMessage { .. }))
        .unwrap()
        .id
        .clone();

    let back = f.manager.withdraw_message(&id, &message).await.unwrap();
    // Not what the agent would have been handed, which names the file's path.
    assert_eq!(back.text, "look at this");
    assert_eq!(back.attachments, vec![shot.clone()]);
    assert!(f.manager.attachments(&id).await.unwrap().is_empty());
    // Staged again: the next message carries it.
    f.manager
        .send_message_with(&id, "look at this, edited", &ids(&[&shot]))
        .await
        .unwrap();
    emit(&io, super::live_input::call_started("t1")).await;
    let RunnerInput::UserMessage(text) = within(io.inputs.recv()).await.unwrap() else {
        panic!("expected the message");
    };
    assert!(text.starts_with("look at this, edited"), "{text}");
    assert!(text.contains("shot.png"), "{text}");
    assert_eq!(f.manager.attachments(&id).await.unwrap(), vec![shot]);
}
