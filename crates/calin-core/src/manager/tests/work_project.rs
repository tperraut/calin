//! The Sprint and Priority of the Work page's issues, read from the settings' GitHub project
//! with one GraphQL call per repo; and the issues of the viewer alone, listed first.

use std::path::{Path, PathBuf};

use calin_proto::{IssueState, Settings};
use serde_json::json;

use super::*;
use crate::testing::write_executable;

/// Answers `gh` from files beside it: `issues.json` for `issue list`, `graphql.json` for the
/// GraphQL call (which fails when `graphql-fail` exists). Every call is logged.
const GH: &str = r#"#!/bin/sh
root=$(dirname "$0")
printf '%s\n' "$*" >> "$root/log"
case "$1 $2" in
"auth status") exit 0 ;;
"api user") echo octocat ;;
"issue list") cat "$root/issues.json" ;;
"api graphql")
  if [ -f "$root/graphql-fail" ]; then
    echo "error: your authentication token is missing required scopes [read:project]" >&2
    exit 1
  fi
  cat "$root/graphql.json"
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
                               "priorityField": {"options": [{"id": "a", "name": "High"}, {"id": "b", "name": "Low"}]}},
                   "sprint": {"title": sprint, "startDate": "2026-12-07"},
                   "priority": {"name": "Low", "optionId": "b"}})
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
        Self { dir }
    }

    fn bin(&self) -> PathBuf {
        self.dir.path().join("gh")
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
        .work_issues(None, IssueState::Open, false)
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
        .work_issues(None, IssueState::Open, false)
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
    std::fs::write(gh.dir.path().join("graphql-fail"), "").unwrap();
    let (manager, _dir, _clones) = page(&gh, Some("acme/3")).await;
    let listed = manager
        .work_issues(None, IssueState::Open, false)
        .await
        .unwrap();
    assert_eq!(listed.items.len(), 3);
    assert!(listed.problems.is_empty(), "{:?}", listed.problems);
    assert_eq!(listed.project_fields, None);
    assert!(
        listed
            .items
            .iter()
            .all(|i| i.sprint.is_none() && i.priority.is_none())
    );
}

#[tokio::test]
async fn mine_only_asks_gh_for_the_issues_assigned_to_the_viewer() {
    let gh = Gh::new();
    let (manager, _dir, _clones) = page(&gh, Some("acme/3")).await;
    manager
        .work_issues(None, IssueState::Open, true)
        .await
        .unwrap();
    assert!(gh.calls("issue list")[0].contains("--assignee=@me"));
    assert!(gh.calls("api graphql")[0].contains("assignee:@me"));
    manager
        .work_issues(None, IssueState::Open, false)
        .await
        .unwrap();
    assert!(!gh.calls("issue list")[1].contains("--assignee"));
}
