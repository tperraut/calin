use serde_json::{Value, json};

use super::super::tests::Fake;
use super::*;

fn project() -> ProjectRef {
    ProjectRef {
        owner: "acme".to_owned(),
        number: 3,
    }
}

fn node(number: u32, repository: &str, items: Value) -> Value {
    json!({
        "number": number,
        "title": format!("Issue {number}"),
        "state": "OPEN",
        "stateReason": null,
        "url": format!("https://github.com/{repository}/issues/{number}"),
        "createdAt": "2026-11-19T08:30:00Z",
        "updatedAt": "2026-11-20T08:30:00Z",
        "author": {"login": "octocat"},
        "labels": {"nodes": [{"name": "bug"}]},
        "assignees": {"nodes": [{"login": "hubot"}]},
        "repository": {"nameWithOwner": repository},
        "projectItems": items,
    })
}

fn in_project(sprint: &str) -> Value {
    json!({"nodes": [{
        "project": {"number": 3, "owner": {"login": "acme"},
                    "priorityField": {"options": [{"id": "a", "name": "High"}]},
                    "statusField": {"options": [{"id": "t", "name": "Todo"}]}},
        "sprint": {"title": sprint, "startDate": "2026-12-07"},
        "priority": {"name": "High", "optionId": "a"},
        "status": null
    }]})
}

fn answer(nodes: Vec<Value>, more: bool) -> String {
    json!({"data": {"search": {"pageInfo": {"hasNextPage": more}, "nodes": nodes}}}).to_string()
}

#[test]
fn the_issues_of_every_repo_come_in_one_call_with_their_project_fields() {
    let fake = Fake::new();
    fake.set(
        "out-api-graphql",
        answer(
            vec![
                node(1, "acme/api", in_project("Sprint 25")),
                node(2, "acme/web", json!({"nodes": []})),
                json!({}),
            ],
            false,
        ),
    );
    let mine = fake
        .github()
        .my_issues(IssueState::Open, Some(&project()))
        .unwrap();
    assert!(mine.complete);
    assert_eq!(mine.issues.len(), 2, "a node that is no issue is dropped");
    let first = &mine.issues[0];
    assert_eq!(first.repository, "acme/api");
    assert_eq!(first.issue.title, "Issue 1");
    assert_eq!(first.issue.labels, ["bug"]);
    assert_eq!(first.issue.assignees, Some(vec!["hubot".to_owned()]));
    assert_eq!(first.issue.author.as_deref(), Some("octocat"));
    assert!(first.issue.created_at.is_some());
    let fields = first.fields.as_ref().expect("in the project");
    assert_eq!(fields.sprint.as_ref().unwrap().title, "Sprint 25");
    assert_eq!(fields.priority.as_ref().unwrap().name, "High");
    assert_eq!(mine.issues[1].fields, None, "not in the project");
    // One call: the search for the viewer's open issues, with the project fields in its query.
    assert_eq!(fake.log(), ["api-graphql"]);
    let args = fake.args("api-graphql");
    assert!(
        args.contains(&"q=is:issue is:open assignee:@me archived:false sort:created-desc".into())
    );
    let query = args.iter().find(|a| a.starts_with("query=")).unwrap();
    assert!(query.contains("projectItems") && query.contains("repository{nameWithOwner}"));
}

#[test]
fn without_a_project_the_query_leaves_the_fields_out() {
    let fake = Fake::new();
    fake.set(
        "out-api-graphql",
        answer(vec![node(1, "acme/api", Value::Null)], false),
    );
    let mine = fake.github().my_issues(IssueState::Closed, None).unwrap();
    assert_eq!(mine.issues[0].fields, None);
    let args = fake.args("api-graphql");
    assert!(
        args.iter()
            .any(|a| a.contains("assignee:@me") && a.contains("is:closed"))
    );
    assert!(
        !args
            .iter()
            .any(|a| a.starts_with("query=") && a.contains("projectItems"))
    );
}

#[test]
fn more_than_one_page_is_not_complete() {
    let fake = Fake::new();
    fake.set(
        "out-api-graphql",
        answer(vec![node(1, "acme/api", Value::Null)], true),
    );
    assert!(
        !fake
            .github()
            .my_issues(IssueState::Open, None)
            .unwrap()
            .complete
    );
}

#[test]
fn a_token_without_the_scope_is_a_conflict_the_caller_can_retry_without_the_project() {
    let fake = Fake::new();
    fake.set("code-api-graphql", "1");
    fake.set(
        "err-api-graphql",
        "error: your authentication token has not been granted the required scopes [read:project]",
    );
    let err = fake
        .github()
        .my_issues(IssueState::Open, Some(&project()))
        .unwrap_err();
    assert!(
        matches!(&err, crate::error::Error::Conflict(reason) if reason.contains(MISSING_SCOPE_WORDS)),
        "{err}"
    );
}

const MISSING_SCOPE_WORDS: &str = super::super::projects::MISSING_SCOPE;

#[test]
fn the_repository_a_remote_names_is_read_in_every_form_of_url() {
    use super::super::issues::repository_of_remote as of;
    for url in [
        "https://github.com/acme/api.git",
        "https://github.com/acme/api",
        "https://github.com/acme/api/",
        "git@github.com:acme/api.git",
        "ssh://git@github.com/acme/api.git",
    ] {
        assert_eq!(of(url).as_deref(), Some("acme/api"), "{url}");
    }
    assert_eq!(of("https://github.com/acme"), None);
    assert_eq!(of("/srv/git/acme"), None);
}

#[test]
fn the_issue_level_priority_reaches_the_issues_of_the_viewer() {
    let fake = Fake::new();
    let mut issue = node(1, "acme/api", in_project("Sprint 25"));
    issue["projectItems"]["nodes"][0]["priority"] = Value::Null;
    issue["projectItems"]["nodes"][0]["project"]["priorityField"] = json!({"options": []});
    issue["issueFieldValues"] = json!({"nodes": [{
        "name": "Urgent", "color": "PINK", "optionId": "i1",
        "field": {"name": "Priority", "options": [
            {"id": "i1", "name": "Urgent", "color": "PINK"}, {"id": "i2", "name": "Low"}]}}]});
    fake.set("out-api-graphql", answer(vec![issue], false));
    let mine = fake
        .github()
        .my_issues(IssueState::Open, Some(&project()))
        .unwrap();
    let priority = mine.issues[0].fields.as_ref().unwrap().priority.clone();
    assert_eq!(priority.as_ref().map(|p| p.name.as_str()), Some("Urgent"));
    assert_eq!(priority.and_then(|p| p.rank), Some(0));
    assert!(
        fake.args("api-graphql")
            .iter()
            .any(|arg| arg.contains("issueFieldValues"))
    );
}
