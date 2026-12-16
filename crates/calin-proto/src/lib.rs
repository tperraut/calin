//! Wire types shared by the Calin server and the web app.
//!
//! This crate is the single source of truth for everything that crosses the
//! network: REST bodies, WebSocket frames and session events. The TypeScript
//! twins in `packages/client/src/gen/` are generated from these definitions by
//! `make gen` and must never be edited by hand.
//!
//! Rules:
//! - Every type derives `Serialize`, `Deserialize` and `TS`.
//! - Enums are tagged (`type`, `kind` or `op`) and use `snake_case` names.
//! - A new field on an existing type is `Option` or has a serde default, so
//!   older event logs keep parsing.

mod api;
mod artifact;
mod attachment;
mod auth;
mod confirm;
mod delivery;
mod event;
mod gcloud;
mod graph;
mod home;
mod model;
mod permission;
mod push;
mod repo;
mod runners;
mod settings;
mod terminal;
mod usage;
mod work;
mod workflow;
mod worktree;
mod ws;

pub use api::*;
pub use artifact::*;
pub use attachment::*;
pub use auth::*;
pub use confirm::*;
pub use delivery::*;
pub use event::*;
pub use gcloud::*;
pub use graph::*;
pub use home::*;
pub use model::*;
pub use permission::*;
pub use push::*;
pub use repo::*;
pub use runners::*;
pub use settings::*;
pub use terminal::*;
pub use usage::*;
pub use work::*;
pub use workflow::*;
pub use worktree::*;
pub use ws::*;

/// Topic carrying [`ServerMsg::SessionUpserted`] for every session and
/// [`ServerMsg::WorkChanged`] for every repo.
pub const TOPIC_SESSIONS: &str = "sessions";

/// Topic carrying the events of one session.
pub fn session_topic(session_id: &str) -> String {
    format!("session:{session_id}")
}

/// Session id of a `session:<id>` topic, if it is one.
pub fn parse_session_topic(topic: &str) -> Option<&str> {
    topic.strip_prefix("session:").filter(|id| !id.is_empty())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn session_topics_round_trip() {
        let topic = session_topic("abc");
        assert_eq!(topic, "session:abc");
        assert_eq!(parse_session_topic(&topic), Some("abc"));
        assert_eq!(parse_session_topic(TOPIC_SESSIONS), None);
        assert_eq!(parse_session_topic("session:"), None);
    }

    #[test]
    fn a_request_from_an_old_client_has_no_issue_list_and_a_new_one_may_send_both() {
        let old: CreateSessionRequest =
            serde_json::from_str(r#"{"prompt":"go","issue":{"repo_id":"r","number":4}}"#).unwrap();
        assert!(old.issues.is_empty());
        assert_eq!(old.issue.as_ref().map(|issue| issue.number), Some(4));
        let new: CreateSessionRequest = serde_json::from_str(
            r#"{"prompt":"go","issues":[{"repo_id":"r","number":4},{"repo_id":"r","number":5}]}"#,
        )
        .unwrap();
        assert!(new.issue.is_none());
        let numbers: Vec<u32> = new.issues.iter().map(|issue| issue.number).collect();
        assert_eq!(numbers, [4, 5]);
    }

    #[test]
    fn compaction_records_without_a_context_still_round_trip() {
        let body = serde_json::json!({"type":"compaction","action":"suggested"});
        let parsed: EventBody = serde_json::from_value(body.clone()).unwrap();
        assert_eq!(serde_json::to_value(parsed).unwrap(), body);
    }

    #[test]
    fn event_body_is_tagged_snake_case() {
        let body = EventBody::ItemDelta {
            item_id: "i1".into(),
            delta: ItemDelta::Text { text: "hi".into() },
        };
        let json = serde_json::to_value(&body).unwrap();
        assert_eq!(json["type"], "item_delta");
        assert_eq!(json["delta"]["kind"], "text");
        let back: EventBody = serde_json::from_value(json).unwrap();
        assert_eq!(back, body);
    }

    #[test]
    fn client_messages_parse_from_the_documented_shape() {
        let msg: ClientMsg =
            serde_json::from_str(r#"{"op":"subscribe","topic":"session:s1","after_seq":4}"#)
                .unwrap();
        assert_eq!(
            msg,
            ClientMsg::Subscribe {
                topic: "session:s1".into(),
                after_seq: Some(4)
            }
        );
        let msg: ClientMsg =
            serde_json::from_str(r#"{"op":"subscribe","topic":"sessions"}"#).unwrap();
        assert_eq!(
            msg,
            ClientMsg::Subscribe {
                topic: "sessions".into(),
                after_seq: None
            }
        );
    }
}
