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
    // Each argument checked against `gh project <command> --help` of gh 2.97.0:
    // `[<number>]` positional, `--owner`, `--format=json`, `-L/--limit`.
    assert_eq!(
        fake.args("project-view"),
        ["project", "view", "3", "--owner=acme", "--format=json"]
    );
    assert_eq!(
        fake.args("project-field-list"),
        [
            "project",
            "field-list",
            "3",
            "--owner=acme",
            "--format=json"
        ]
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
    assert_eq!(
        fake.log(),
        ["project-view", "project-field-list", "project-item-list"]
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
    // Reading needs the read scope only; changing a project needs the write scope.
    assert!(reason.contains(READ_SCOPE_COMMAND), "{reason}");
    assert_eq!(scope_command_in(&reason), Some(READ_SCOPE_COMMAND));

    fake.set("code-project-item-edit", "1");
    fake.set(
        "err-project-item-edit",
        "error: your authentication token is missing required scopes [project]",
    );
    let err = fake.github().move_item("P", "F", "I", "O").unwrap_err();
    let Error::Conflict(reason) = err else {
        panic!("expected a conflict, got {err:?}");
    };
    assert_eq!(scope_command_in(&reason), Some(SCOPE_COMMAND));
    assert_eq!(scope_command_in("something else"), None);
}

#[test]
fn the_title_of_a_project_is_asked_as_an_organization_then_as_a_user() {
    let fake = Fake::new();
    fake.set(
        "out-api-graphql",
        json!({"data": {"organization": {"projectV2": {"title": "SPRINTS"}}}}).to_string(),
    );
    assert_eq!(fake.github().project_title(&project()).unwrap(), "SPRINTS");
    let args = fake.args("api-graphql");
    assert!(args[3].contains("organization(login:$login)"), "{args:?}");
    assert_eq!(args[4..], ["-f", "login=acme", "-F", "number=3"]);
    assert_eq!(fake.log(), ["api-graphql"]);

    // A user's project is read from the `user` key.
    let fake = Fake::new();
    fake.set(
        "out-api-graphql",
        json!({"data": {"user": {"projectV2": {"title": "Mine"}}}}).to_string(),
    );
    assert_eq!(fake.github().project_title(&project()).unwrap(), "Mine");

    // An owner or a project that answers `null` is no project: both kinds are tried.
    let fake = Fake::new();
    fake.set(
        "out-api-graphql",
        json!({"data": {"organization": null}}).to_string(),
    );
    let err = fake.github().project_title(&project()).unwrap_err();
    assert!(matches!(err, Error::Conflict(reason) if reason.contains(NOT_FOUND_WORDS)));
    assert_eq!(fake.log(), ["api-graphql", "api-graphql"]);
}

#[test]
fn a_project_that_is_nowhere_is_a_conflict_with_githubs_words() {
    let fake = Fake::new();
    fake.set("code-api-graphql", "1");
    fake.set(
        "err-api-graphql",
        "gh: Could not resolve to a ProjectV2 with the number 3.",
    );
    let err = fake.github().project_title(&project()).unwrap_err();
    let Error::Conflict(reason) = err else {
        panic!("expected a conflict, got {err:?}");
    };
    assert!(reason.contains(NOT_FOUND_WORDS), "{reason}");
    // Both owner kinds were tried.
    assert_eq!(fake.log(), ["api-graphql", "api-graphql"]);

    // Another failure stops at the first call.
    let fake = Fake::new();
    fake.set("code-api-graphql", "1");
    fake.set("err-api-graphql", "gh: HTTP 502");
    assert!(matches!(
        fake.github().project_title(&project()),
        Err(Error::Git { .. })
    ));
    assert_eq!(fake.log(), ["api-graphql"]);
}

#[test]
fn project_one_is_a_project_and_the_status_field_is_the_one_named_so_with_options() {
    assert_eq!(
        ProjectRef::parse("acme/1").map(|project| project.number),
        Some(1)
    );
    let fake = Fake::new();
    fake.set(
        "out-project-view",
        json!({"id": "PVT_1", "number": 3, "title": "Roadmap", "url": "https://github.com/orgs/acme/projects/3"})
            .to_string(),
    );
    // Another single-select field comes first; a "Status" without options is not it.
    fake.set(
        "out-project-field-list",
        json!({"fields": [
            {"id": "PVTSSF_p", "name": "Priority", "type": "ProjectV2SingleSelectField",
             "options": [{"id": "p1", "name": "High"}]},
            {"id": "PVTF_s", "name": "Status", "type": "ProjectV2Field"},
            {"id": "PVTSSF_s", "name": "Status", "type": "ProjectV2SingleSelectField",
             "options": [{"id": "o1", "name": "Todo"}]}
        ], "totalCount": 3})
        .to_string(),
    );
    fake.set(
        "out-project-item-list",
        json!({"items": [], "totalCount": 0}).to_string(),
    );
    let read = fake.github().project(&project()).unwrap();
    assert_eq!(read.status_field.as_deref(), Some("PVTSSF_s"));
    assert_eq!(read.statuses.len(), 1);

    // A failure names the command it was.
    fake.set("code-project-view", "1");
    fake.set("err-project-view", "HTTP 502");
    let err = fake.github().project(&project()).unwrap_err();
    assert!(err.to_string().contains("project view"), "{err}");
}

fn issue_query(assignee_me: bool) -> IssueQuery {
    IssueQuery {
        state: IssueState::Open,
        search: None,
        label: None,
        assignee_me,
        limit: 50,
    }
}

/// What `gh api graphql` printed for the real project on 2026-12-07: a field that is not set is
/// `null` or `{}`, and an issue can sit in several projects.
fn fields_answer() -> serde_json::Value {
    let options = json!({"options": [
        {"id": "p1", "name": "Urgent"}, {"id": "p2", "name": "High", "color": "ORANGE"},
        {"id": "p3", "name": "Low", "color": "GREEN"}
    ]});
    let statuses = json!({"options": [
        {"id": "s1", "name": "Backlog"}, {"id": "s2", "name": "In progress", "color": "YELLOW"},
        {"id": "s3", "name": "Done"}
    ]});
    // An item whose priority is set is "In progress"; otherwise its status is as unset as it.
    let item =
        |number: u32, owner: &str, sprint: serde_json::Value, priority: serde_json::Value| {
            let status = if priority.get("name").is_some() {
                json!({"name": "In progress", "optionId": "s2"})
            } else {
                priority.clone()
            };
            json!({"project": {"number": number, "owner": {"login": owner},
                           "priorityField": options, "statusField": statuses},
               "sprint": sprint, "priority": priority, "status": status})
        };
    json!({"data": {"search": {"issueCount": 5, "nodes": [
        // Both set.
        {"number": 1, "projectItems": {"nodes": [
            item(3, "acme", json!({"title": "Sprint 25", "startDate": "2026-12-07"}),
                 json!({"name": "High", "optionId": "p2", "color": "RED"}))]}},
        // Unset as `{}` and as null.
        {"number": 2, "projectItems": {"nodes": [item(3, "acme", json!({}), json!({}))]}},
        {"number": 3, "projectItems": {"nodes": [item(3, "acme", json!(null), json!(null))]}},
        // In another project first, then ours (owner compared without regard to case).
        {"number": 4, "projectItems": {"nodes": [
            item(9, "acme", json!({"title": "Other", "startDate": "2026-01-01"}), json!({})),
            item(3, "ACME", json!({"title": "Sprint 26", "startDate": "2026-12-21"}),
                 json!({"name": "Low", "optionId": "p3"}))]}},
        // Not in our project at all (same number, another owner), and in none.
        {"number": 5, "projectItems": {"nodes": [
            item(3, "other", json!({"title": "Nope", "startDate": "2026-01-01"}), json!({}))]}},
        {"number": 6, "projectItems": {"nodes": []}},
        {}
    ]}}})
}

#[test]
fn the_sprint_and_the_priority_of_each_issue_come_from_one_graphql_call() {
    let fake = Fake::new();
    fake.set("out-api-graphql", fields_answer().to_string());
    let found = fake
        .github()
        .project_fields(&project(), "acme/api", &issue_query(true))
        .unwrap();
    let sprint = |title: &str, start: &str| {
        Some(IssueSprint {
            title: title.into(),
            start_date: start.into(),
        })
    };
    let priority = |name: &str, rank: u32, color: Option<ChoiceColor>| {
        Some(IssueChoice {
            name: name.into(),
            rank: Some(rank),
            color,
        })
    };
    assert_eq!(found[&1].sprint, sprint("Sprint 25", "2026-12-07"));
    // The value's own colour (red) wins over its option's (orange).
    assert_eq!(
        found[&1].priority,
        priority("High", 1, Some(ChoiceColor::Red))
    );
    // The status is ranked by its own field's options, not by the priority's; the value has
    // no colour, so its option's (yellow) is used.
    assert_eq!(
        found[&1].status,
        priority("In progress", 1, Some(ChoiceColor::Yellow))
    );
    assert_eq!(
        found[&4].status,
        priority("In progress", 1, Some(ChoiceColor::Yellow))
    );
    assert_eq!(found[&4].sprint, sprint("Sprint 26", "2026-12-21"));
    assert_eq!(
        found[&4].priority,
        priority("Low", 2, Some(ChoiceColor::Green))
    );
    // Unset (`{}` or null), another project's, another owner's, or none: no value.
    for number in [2, 3, 5, 6] {
        assert_eq!(
            found.get(&number).cloned().unwrap_or_default(),
            ProjectFields::default(),
            "#{number}"
        );
    }
    let args = fake.args("api-graphql");
    assert_eq!(&args[..3], ["api", "graphql", "-f"]);
    assert!(
        args[3].starts_with("query=query($q:String!)"),
        "{}",
        args[3]
    );
    assert_eq!(
        args[4..],
        [
            "-f",
            "q=repo:acme/api is:issue is:open sort:created-desc assignee:@me"
        ]
    );
    assert_eq!(fake.log(), ["api-graphql"]);

    // Everyone's issues, and the closed ones, are other words of the same search.
    let closed = IssueQuery {
        state: IssueState::Closed,
        ..issue_query(false)
    };
    std::fs::remove_file(fake.bin.with_file_name("args-api-graphql")).unwrap();
    fake.github()
        .project_fields(&project(), "acme/api", &closed)
        .unwrap();
    assert_eq!(
        fake.args("api-graphql")[5],
        "q=repo:acme/api is:issue is:closed sort:created-desc"
    );
}

#[test]
fn a_choice_whose_options_are_not_listed_has_a_name_and_no_rank() {
    let fake = Fake::new();
    let answer = json!({"data": {"search": {"nodes": [{"number": 1, "projectItems": {"nodes": [
        {"project": {"number": 3, "owner": {"login": "acme"}, "priorityField": null,
                     "statusField": {"options": [{"id": "s1", "name": "Todo"}]}},
         "sprint": null, "priority": {"name": "High", "optionId": "p2"},
         // An option that the field no longer lists, and a value with no name.
         "status": {"name": "Gone", "optionId": "s9"}},
        {"project": {"number": 3, "owner": {"login": "acme"}}, "status": {}}
    ]}}, {"number": 2, "projectItems": {"nodes": [
        {"project": {"number": 3, "owner": {"login": "acme"}}, "status": {"optionId": "s1"}}
    ]}}]}}});
    fake.set("out-api-graphql", answer.to_string());
    let found = fake
        .github()
        .project_fields(&project(), "acme/api", &issue_query(false))
        .unwrap();
    let named = |name: &str| {
        Some(IssueChoice {
            name: name.into(),
            rank: None,
            color: None,
        })
    };
    assert_eq!(found[&1].priority, named("High"));
    assert_eq!(found[&1].status, named("Gone"));
    // A value without a name is no choice.
    assert_eq!(found[&2].status, None);
}

#[test]
fn the_single_select_helper_ranks_by_option_id_and_needs_a_name() {
    let options = || {
        Some(RawFieldOptions {
            options: vec![
                RawOption {
                    id: "a".into(),
                    name: "First".into(),
                    color: Some("TEAL".into()),
                },
                RawOption {
                    id: "b".into(),
                    name: "Second".into(),
                    color: Some("PINK".into()),
                },
            ],
        })
    };
    let value = |name: Option<&str>, id: Option<&str>| {
        Some(RawChoice {
            name: name.map(Into::into),
            option_id: id.map(Into::into),
            color: None,
        })
    };
    let ranked = choice(value(Some("Second"), Some("b")), options());
    assert_eq!(
        ranked,
        Some(IssueChoice {
            name: "Second".into(),
            rank: Some(1),
            color: Some(ChoiceColor::Pink)
        })
    );
    // A colour this enum does not know, on the value and on the option, is no colour.
    let mut unknown = value(Some("First"), Some("a")).unwrap();
    unknown.color = Some("MAUVE".into());
    assert_eq!(choice(Some(unknown), options()).unwrap().color, None);
    assert_eq!(choice(value(None, Some("a")), options()), None);
    assert_eq!(choice(None, options()), None);
    assert_eq!(
        choice(value(Some("x"), None), options()).unwrap().rank,
        None
    );
}

/// The GraphQL API words a missing scope its own way, once per field asked: seen on a token with
/// `gist, read:org, repo, workflow` (2026-12-08). It is the same refusal as gh's own.
#[test]
fn a_scope_refused_by_the_graphql_api_names_the_command_too() {
    let fake = Fake::new();
    fake.set("code-api-graphql", "1");
    fake.set(
        "err-api-graphql",
        "gh: Your token has not been granted the required scopes to execute this query. The \
         'number' field requires one of the following scopes: ['read:project'], but your token \
         has only been granted the: ['gist', 'read:org', 'repo', 'workflow'] scopes. Please \
         modify your token's scopes at: https://github.com/settings/tokens.",
    );
    let err = fake
        .github()
        .project_fields(&project(), "acme/api", &issue_query(false))
        .unwrap_err();
    let Error::Conflict(reason) = err else {
        panic!("expected a conflict, got {err:?}");
    };
    assert!(reason.contains(READ_SCOPE_COMMAND), "{reason}");
    // GitHub's own text, repeated per field, is not what the user reads.
    assert!(!reason.contains("has not been granted"), "{reason}");
}

#[test]
fn project_fields_without_the_scope_are_a_conflict_that_names_the_command() {
    let fake = Fake::new();
    fake.set("code-api-graphql", "1");
    fake.set(
        "err-api-graphql",
        "error: your authentication token is missing required scopes [read:project]",
    );
    let err = fake
        .github()
        .project_fields(&project(), "acme/api", &issue_query(false))
        .unwrap_err();
    let Error::Conflict(reason) = err else {
        panic!("expected a conflict, got {err:?}");
    };
    assert!(reason.contains(READ_SCOPE_COMMAND), "{reason}");
}

/// An organisation whose project `Priority` field mirrors GitHub's issue-level field: the project
/// field has no options and no value, the issue holds the value (shape of GitHub's answer,
/// 2026-12-08). Other issue fields and issues without the field come along.
fn issue_level_answer() -> serde_json::Value {
    let field = json!({"name": "Priority", "options": [
        {"id": "i1", "name": "Urgent", "color": "PINK", "priority": 1},
        {"id": "i2", "name": "High", "color": "RED", "priority": 2},
        {"id": "i3", "name": "Low", "color": "GREEN", "priority": 3}
    ]});
    let project = json!({"number": 3, "owner": {"login": "acme"},
                         "priorityField": {"options": []}, "statusField": {"options": []}});
    let item = json!({"project": project, "sprint": null, "priority": null, "status": null});
    json!({"data": {"search": {"nodes": [
        {"number": 1, "projectItems": {"nodes": [item]},
         "issueFieldValues": {"nodes": [
            {"__typename": "IssueFieldTextValue"},
            {"__typename": "IssueFieldSingleSelectValue", "name": "Urgent", "color": "PINK",
             "optionId": "i1", "field": field}]}},
        {"number": 2, "projectItems": {"nodes": [item]},
         "issueFieldValues": {"nodes": [
            {"name": "Low", "optionId": "i3", "field": {"name": "Severity", "options": []}}]}},
        {"number": 3, "projectItems": {"nodes": [item]}, "issueFieldValues": {"nodes": []}}
    ]}}})
}

#[test]
fn the_priority_is_the_issues_own_field_when_the_project_field_has_no_options() {
    let fake = Fake::new();
    fake.set("out-api-graphql", issue_level_answer().to_string());
    let found = fake
        .github()
        .project_fields(&project(), "acme/api", &issue_query(false))
        .unwrap();
    // Urgent is first among the field's options, in the colour of the issue's value.
    assert_eq!(
        found[&1].priority,
        Some(IssueChoice {
            name: "Urgent".into(),
            rank: Some(0),
            color: Some(ChoiceColor::Pink),
        })
    );
    // A single-select issue field of another name is not the priority; none is no priority.
    assert_eq!(found[&2].priority, None);
    assert_eq!(found[&3].priority, None);
    assert!(
        fake.args("api-graphql")
            .iter()
            .any(|arg| arg.contains("issueFieldValues")),
        "the same call asks for the issue's fields"
    );
}
