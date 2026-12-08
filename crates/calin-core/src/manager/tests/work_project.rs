//! The Sprint and Priority of the Work page's issues, read from the settings' GitHub project
//! with one GraphQL call per repo; and the issues of the viewer alone, listed first.

use std::path::{Path, PathBuf};

use calin_proto::{IssueState, ProjectProblemKind, Settings};
use serde_json::json;

use super::*;
use crate::testing::write_executable;

/// Answers `gh` from files beside it: `issues.json` for `issue list`, `graphql.json` for the
/// GraphQL call, and `title.json` for the one that asks for the project's title. Each fails with
/// the words of `graphql-fail` or `title-fail` when that file exists. Every call is logged.
const GH: &str = r#"#!/bin/sh
root=$(dirname "$0")
printf '%s\n' "$*" >> "$root/log"
case "$1 $2" in
"auth status") exit 0 ;;
"api user") echo octocat ;;
"issue list") cat "$root/issues.json" ;;
"project view") cat "$root/view-fail" >&2; exit 1 ;;
"api graphql")
  case "$*" in
  *archived:false*)
    # The one search for the viewer's own issues.
    cat "$root/mine.json"
    ;;
  *login=*)
    # Asking for the project's own title.
    if [ -f "$root/title-fail" ]; then cat "$root/title-fail" >&2; exit 1; fi
    cat "$root/title.json"
    ;;
  *)
    if [ -f "$root/graphql-fail" ]; then cat "$root/graphql-fail" >&2; exit 1; fi
    cat "$root/graphql.json"
    ;;
  esac
  ;;
*) echo "unexpected: $*" >&2; exit 2 ;;
esac
"#;

struct Gh {
    dir: TempDir,
}

impl Gh {
    fn new() -> Self {
        let dir = TempDir::new().unwrap();
        write_executable(&dir.path().join("gh"), GH);
        let issue = |number: u32| {
            json!({
                "number": number,
                "title": format!("Issue {number}"),
                "state": "OPEN",
                "labels": [],
                "author": {"login": "octocat"},
                "updatedAt": "2026-11-20T08:30:00Z",
                "url": format!("https://github.com/acme/api/issues/{number}"),
                "body": "",
            })
        };
        let issues = json!([issue(1), issue(2), issue(3)]);
        std::fs::write(dir.path().join("issues.json"), issues.to_string()).unwrap();
        let item = |project: u32, sprint: &str| {
            json!({"project": {"number": project, "owner": {"login": "acme"},
                               "priorityField": {"options": [{"id": "a", "name": "High"}, {"id": "b", "name": "Low"}]},
                               "statusField": {"options": [{"id": "t1", "name": "Todo"}, {"id": "t2", "name": "In review"}]}},
                   "sprint": {"title": sprint, "startDate": "2026-12-07"},
                   "priority": {"name": "Low", "optionId": "b"},
                   "status": {"name": "In review", "optionId": "t2"}})
        };
        let answer = json!({"data": {"search": {"nodes": [
            {"number": 1, "projectItems": {"nodes": [item(3, "Sprint 25")]}},
            // In another project: not ours.
            {"number": 2, "projectItems": {"nodes": [item(9, "Elsewhere")]}},
            // Unset fields, as `null` and as `{}`.
            {"number": 3, "projectItems": {"nodes": [
                {"project": {"number": 3, "owner": {"login": "acme"}}, "sprint": null, "priority": {}}]}}
        ]}}});
        std::fs::write(dir.path().join("graphql.json"), answer.to_string()).unwrap();
        let title = json!({"data": {"organization": {"projectV2": {"title": "SPRINTS"}}}});
        std::fs::write(dir.path().join("title.json"), title.to_string()).unwrap();
        let mine = json!({"data": {"search": {"pageInfo": {"hasNextPage": false}, "nodes": [{
            "number": 1, "title": "Issue 1", "state": "OPEN", "url": "https://github.com/acme/api/issues/1",
            "updatedAt": "2026-11-20T08:30:00Z", "repository": {"nameWithOwner": "acme/api"},
            "projectItems": {"nodes": [item(3, "Sprint 25")]}}]}}});
        std::fs::write(dir.path().join("mine.json"), mine.to_string()).unwrap();
        Self { dir }
    }

    fn bin(&self) -> PathBuf {
        self.dir.path().join("gh")
    }

    /// Makes the fields call (`graphql-fail`) or the title call (`title-fail`) fail with `words`.
    fn fail(&self, file: &str, words: &str) {
        std::fs::write(self.dir.path().join(file), words).unwrap();
    }

    fn calls(&self, what: &str) -> Vec<String> {
        let log = std::fs::read_to_string(self.dir.path().join("log")).unwrap_or_default();
        log.lines()
            .filter(|line| line.starts_with(what))
            .map(str::to_owned)
            .collect()
    }
}

async fn page(gh: &Gh, project: Option<&str>) -> (SessionManager, TempDir, TempDir) {
    let dir = TempDir::new().unwrap();
    let clones = TempDir::new().unwrap();
    let config = ManagerConfig {
        gh_bin: gh.bin(),
        ..config()
    };
    let (manager, _starts) = manager_with(&dir, false, config).await;
    let api = registered(&manager, clones.path(), "api").await;
    git(
        Path::new(&api.path),
        &["remote", "add", "origin", "https://github.com/acme/api.git"],
    );
    if let Some(project) = project {
        let settings = Settings {
            github_project: Some(project.to_owned()),
            ..Settings::default()
        };
        manager.update_settings(settings).await.unwrap();
    }
    (manager, dir, clones)
}

#[tokio::test]
async fn without_a_project_nothing_asks_for_its_fields() {
    let gh = Gh::new();
    let (manager, _dir, _clones) = page(&gh, None).await;
    let listed = manager
        .work_issues(None, IssueState::Open, false, false)
        .await
        .unwrap();
    assert_eq!(listed.items.len(), 3);
    assert_eq!(listed.project_fields, None);
    assert!(
        listed
            .items
            .iter()
            .all(|i| i.sprint.is_none() && i.priority.is_none())
    );
    assert!(gh.calls("api graphql").is_empty());
}

#[tokio::test]
async fn the_issues_of_the_project_carry_its_sprint_and_priority() {
    let gh = Gh::new();
    let (manager, _dir, _clones) = page(&gh, Some("acme/3")).await;
    let listed = manager
        .work_issues(None, IssueState::Open, false, false)
        .await
        .unwrap();
    assert!(listed.problems.is_empty(), "{:?}", listed.problems);
    assert_eq!(listed.project_fields, Some(true));
    let of = |number: u32| {
        listed
            .items
            .iter()
            .find(|item| item.issue.number == number)
            .unwrap()
    };
    let one = of(1);
    assert_eq!(
        one.sprint.as_ref().map(|s| s.title.as_str()),
        Some("Sprint 25")
    );
    assert_eq!(
        one.priority.as_ref().map(|p| (p.name.as_str(), p.rank)),
        Some(("Low", Some(1)))
    );
    assert_eq!(
        one.status.as_ref().map(|s| (s.name.as_str(), s.rank)),
        Some(("In review", Some(1)))
    );
    // Another project's values are not ours, and an unset field is no value.
    for number in [2, 3] {
        assert!(
            of(number).sprint.is_none() && of(number).priority.is_none(),
            "#{number}"
        );
    }
    // One call for the repo, whatever the number of issues.
    assert_eq!(gh.calls("api graphql").len(), 1);
}

#[tokio::test]
async fn a_token_without_the_project_scope_still_lists_the_issues_with_no_error() {
    let gh = Gh::new();
    gh.fail(
        "graphql-fail",
        "error: your authentication token is missing required scopes [read:project]",
    );
    let (manager, _dir, _clones) = page(&gh, Some("acme/3")).await;
    let listed = manager
        .work_issues(None, IssueState::Open, false, false)
        .await
        .unwrap();
    assert_eq!(listed.items.len(), 3);
    assert!(listed.problems.is_empty(), "{:?}", listed.problems);
    assert_eq!(listed.project_fields, None);
    assert!(
        listed
            .items
            .iter()
            .all(|i| i.sprint.is_none() && i.priority.is_none() && i.status.is_none())
    );
    // The reason is one for the listing, with the command that reading needs (not the write one).
    let problem = listed.project_problem.expect("a reason");
    assert_eq!(problem.kind, ProjectProblemKind::Scope);
    assert_eq!(
        problem.command.as_deref(),
        Some("gh auth refresh -s read:project")
    );
    // A scope that is missing is asked about again at once: nothing is remembered.
    assert!(
        gh.calls("api graphql")
            .iter()
            .all(|call| !call.contains("login="))
    );
}

#[tokio::test]
async fn other_failures_of_the_fields_call_are_unreadable_with_no_command() {
    let gh = Gh::new();
    gh.fail("graphql-fail", "gh: HTTP 502");
    let (manager, _dir, _clones) = page(&gh, Some("acme/3")).await;
    let listed = manager
        .work_issues(None, IssueState::Open, false, false)
        .await
        .unwrap();
    assert_eq!(listed.items.len(), 3);
    let problem = listed.project_problem.expect("a reason");
    assert_eq!(problem.kind, ProjectProblemKind::Unreadable);
    assert_eq!(problem.command, None);
    assert_eq!(listed.project_fields, None);
}

#[tokio::test]
async fn issues_that_are_not_in_a_project_that_exists_still_show_its_columns() {
    let gh = Gh::new();
    // Every issue is in project 9: none is in ours, which exists all the same.
    let elsewhere = json!({"data": {"search": {"nodes": [
        {"number": 1, "projectItems": {"nodes": [
            {"project": {"number": 9, "owner": {"login": "acme"}}, "status": null}]}}
    ]}}});
    std::fs::write(gh.dir.path().join("graphql.json"), elsewhere.to_string()).unwrap();
    let (manager, _dir, _clones) = page(&gh, Some("acme/3")).await;
    for _ in 0..2 {
        let listed = manager
            .work_issues(None, IssueState::Open, false, false)
            .await
            .unwrap();
        assert_eq!(listed.project_fields, Some(true));
        assert_eq!(listed.project_problem, None);
    }
    // The title was asked once: the answer is remembered.
    let asked = gh.calls("api graphql");
    assert_eq!(asked.iter().filter(|c| c.contains("login=")).count(), 1);
}

#[tokio::test]
async fn a_project_that_is_not_found_is_said_once_and_remembered() {
    let gh = Gh::new();
    let elsewhere =
        json!({"data": {"search": {"nodes": [{"number": 1, "projectItems": {"nodes": []}}]}}});
    std::fs::write(gh.dir.path().join("graphql.json"), elsewhere.to_string()).unwrap();
    gh.fail(
        "title-fail",
        "gh: Could not resolve to a ProjectV2 with the number 3.",
    );
    let (manager, _dir, _clones) = page(&gh, Some("acme/3")).await;
    let first = manager
        .work_issues(None, IssueState::Open, false, false)
        .await
        .unwrap();
    assert_eq!(first.items.len(), 3);
    assert!(first.problems.is_empty(), "{:?}", first.problems);
    assert_eq!(first.project_fields, None);
    let problem = first.project_problem.expect("a reason");
    assert_eq!(problem.kind, ProjectProblemKind::NotFound);
    assert!(problem.message.contains("`acme/3`"), "{}", problem.message);
    assert_eq!(problem.command, None);
    let titles = |gh: &Gh| {
        gh.calls("api graphql")
            .iter()
            .filter(|call| call.contains("login="))
            .count()
    };
    // As an organization, then as a user.
    assert_eq!(titles(&gh), 2);
    manager
        .work_issues(None, IssueState::Open, false, false)
        .await
        .unwrap();
    assert_eq!(titles(&gh), 2, "remembered for a few minutes");
}

#[tokio::test]
async fn the_project_page_says_why_in_the_same_words_with_the_right_command() {
    let gh = Gh::new();
    let (manager, _dir, _clones) = page(&gh, Some("acme/3")).await;
    gh.fail(
        "view-fail",
        "error: your authentication token is missing required scopes [read:project]",
    );
    let view = manager.project_view().await.unwrap();
    assert!(view.configured && view.board.is_none());
    assert_eq!(
        view.problem.as_deref(),
        Some("the GitHub token cannot read projects")
    );
    assert_eq!(
        view.command.as_deref(),
        Some("gh auth refresh -s read:project")
    );

    gh.fail(
        "view-fail",
        "gh: Could not resolve to a ProjectV2 with the number 3.",
    );
    let view = manager.project_view().await.unwrap();
    assert!(
        view.problem.is_some_and(|why| why.contains("`acme/3`")),
        "names the project"
    );
    assert_eq!(view.command, None);
}

#[tokio::test]
async fn mine_only_asks_gh_for_the_issues_assigned_to_the_viewer() {
    let gh = Gh::new();
    let (manager, _dir, _clones) = page(&gh, Some("acme/3")).await;
    let mine = manager
        .work_issues(None, IssueState::Open, true, false)
        .await
        .unwrap();
    // One search, with the fields in it: no `gh issue list`.
    assert!(gh.calls("issue list").is_empty());
    assert!(gh.calls("api graphql")[0].contains("assignee:@me"));
    assert_eq!(mine.items.len(), 1);
    assert_eq!(
        mine.items[0].sprint.as_ref().map(|s| s.title.as_str()),
        Some("Sprint 25")
    );
    manager
        .work_issues(None, IssueState::Open, false, false)
        .await
        .unwrap();
    assert!(!gh.calls("issue list")[0].contains("--assignee"));
}
