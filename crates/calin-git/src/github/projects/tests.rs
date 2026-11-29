use calin_proto::WorkKind;
use serde_json::json;

use super::super::tests::Fake;
use super::*;

fn project() -> ProjectRef {
    ProjectRef {
        owner: "acme".into(),
        number: 3,
    }
}

#[test]
fn a_project_is_named_by_owner_and_number_or_by_its_url() {
    assert_eq!(ProjectRef::parse("acme/3"), Some(project()));
    assert_eq!(
        ProjectRef::parse("https://github.com/orgs/acme/projects/3/"),
        Some(project())
    );
    assert_eq!(
        ProjectRef::parse("https://github.com/users/acme/projects/3"),
        Some(project())
    );
    for bad in [
        "",
        "acme",
        "acme/0",
        "acme/x",
        "-x/3",
        "a b/3",
        "https://github.com/acme/3/x",
    ] {
        assert_eq!(ProjectRef::parse(bad), None, "{bad}");
    }
}

#[test]
fn the_board_is_read_with_its_status_options_and_items() {
    let fake = Fake::new();
    fake.set(
        "out-project-view",
        json!({"id": "PVT_1", "number": 3, "title": "Roadmap", "url": "https://github.com/orgs/acme/projects/3"})
            .to_string(),
    );
    fake.set(
        "out-project-field-list",
        json!({"fields": [
            {"id": "PVTF_t", "name": "Title", "type": "ProjectV2Field"},
            {"id": "PVTSSF_s", "name": "Status", "type": "ProjectV2SingleSelectField",
             "options": [{"id": "o1", "name": "Todo"}, {"id": "o2", "name": "In review"}, {"id": "o3", "name": "Done"}]}
        ], "totalCount": 2})
        .to_string(),
    );
    fake.set(
        "out-project-item-list",
        json!({"items": [
            {"id": "PVTI_1", "title": "Login fails", "status": "In review",
             "content": {"type": "Issue", "number": 12, "repository": "acme/api", "title": "Login fails",
                         "url": "https://github.com/acme/api/issues/12"}},
            {"id": "PVTI_2", "title": "A note", "content": {"type": "DraftIssue", "title": "A note"}}
        ], "totalCount": 2})
        .to_string(),
    );
    let read = fake.github().project(&project()).unwrap();
    assert_eq!(
        (read.id.as_str(), read.title.as_str()),
        ("PVT_1", "Roadmap")
    );
    assert_eq!(read.status_field.as_deref(), Some("PVTSSF_s"));
    assert_eq!(read.statuses.len(), 3);
    let first = &read.items[0];
    assert_eq!(first.status_id.as_deref(), Some("o2"));
    assert_eq!(
        (first.kind, first.number),
        (Some(WorkKind::Issue), Some(12))
    );
    assert_eq!(first.repository.as_deref(), Some("acme/api"));
    assert_eq!(
        (read.items[1].kind, read.items[1].status_id.clone()),
        (None, None)
    );
    assert_eq!(
        fake.args("project-item-list"),
        [
            "project",
            "item-list",
            "3",
            "--owner=acme",
            "--limit=200",
            "--format=json"
        ]
    );
}

#[test]
fn moving_and_adding_are_one_command_each() {
    let fake = Fake::new();
    let github = fake.github();
    github
        .move_item("PVT_1", "PVTSSF_s", "PVTI_1", "o3")
        .unwrap();
    assert_eq!(
        fake.args("project-item-edit"),
        [
            "project",
            "item-edit",
            "--id=PVTI_1",
            "--project-id=PVT_1",
            "--field-id=PVTSSF_s",
            "--single-select-option-id=o3"
        ]
    );
    github
        .add_item(&project(), "https://github.com/acme/api/issues/12")
        .unwrap();
    assert_eq!(
        fake.args("project-item-add"),
        [
            "project",
            "item-add",
            "3",
            "--owner=acme",
            "--url=https://github.com/acme/api/issues/12",
            "--format=json"
        ]
    );
}

#[test]
fn a_token_without_the_project_scope_says_which_command_adds_it() {
    let fake = Fake::new();
    fake.set("code-project-view", "1");
    // What gh 2.97.0 printed for `gh project list` on the owner's token, 2026-11-29.
    fake.set(
        "err-project-view",
        "error: your authentication token is missing required scopes [read:project]\n\
         To request it, run:  gh auth refresh -s read:project",
    );
    let err = fake.github().project(&project()).unwrap_err();
    let Error::Conflict(reason) = err else {
        panic!("expected a conflict, got {err:?}");
    };
    assert!(reason.contains(MISSING_SCOPE), "{reason}");
    assert!(reason.contains(SCOPE_COMMAND), "{reason}");
}
