//! What the Work page costs GitHub (GitHub work spec, section 4): reads are kept, the viewer's
//! issues are one search, repos are asked a few at a time, and a rate limit stops every read.

use std::sync::Arc;
use std::sync::atomic::{AtomicUsize, Ordering};

use crate::clock::now_ms;
use calin_proto::{IssueState, ProjectProblemKind, Settings};
use serde_json::{Value, json};

use super::*;
use crate::manager::work::{Asked, GITHUB_PARALLEL};
use crate::store::{Feed, Live};
use crate::testing::write_executable;
use calin_git::PullRequestStates;

const MINUTE: Duration = Duration::from_secs(60);

/// Answers `gh` from files beside it, and logs each call as `repo|arguments` (the repo is the
/// folder `gh` runs in). `issues-<repo>.json` and `mine-<repo>.json` answer `issue list`,
/// `mine.json` the one search for the viewer's issues, `my-pulls.json` the viewer's newest pull
/// requests (held back while `wait` is there), `missing.json` the pull requests asked by number, `rate_limit.json` the free budget call.
/// `prs.json` answers `pr list`; `limit` makes every list fail with its words; `fail-<repo>` fails that repo's issue list;
/// `scope-fail` refuses a search that asks for project fields.
const GH: &str = r#"#!/bin/sh
root=$(dirname "$0")
repo=$(basename "$PWD")
printf '%s|%s\n' "$repo" "$*" >> "$root/log"
limited() { if [ -f "$root/limit" ]; then cat "$root/limit" >&2; exit 1; fi; }
case "$1 $2" in
"auth status") exit 0 ;;
"api user") echo octocat ;;
"api --include") limited; cat "$root/attachment" ;;
"api rate_limit") if [ -f "$root/rate-fail" ]; then exit 1; fi; cat "$root/rate_limit.json" ;;
"issue list")
  limited
  if [ -f "$root/fail-$repo" ]; then cat "$root/fail-$repo" >&2; exit 1; fi
  case "$*" in *--assignee*) f="mine-$repo.json" ;; *) f="issues-$repo.json" ;; esac
  if [ -f "$root/$f" ]; then cat "$root/$f"; else echo '[]'; fi ;;
"pr list")
  limited
  if [ -f "$root/prs.json" ]; then cat "$root/prs.json"; else echo '[]'; fi ;;
"pr view") limited; cat "$root/pr-$3.json" ;;
"pr ready") cp "$root/ready.json" "$root/pr-$3.json" ;;
"run list") limited; echo '[]' ;;
"api graphql")
  limited
  case "$*" in
  *MissingPulls*) cat "$root/missing.json" ;;
  *pullRequests*)
    while [ -e "$root/wait" ]; do sleep 0.02; done
    cat "$root/my-pulls.json" ;;
  *archived:false*)
    case "$*" in
    *projectItems*) if [ -f "$root/scope-fail" ]; then cat "$root/scope-fail" >&2; exit 1; fi ;;
    esac
    cat "$root/mine.json" ;;
  *login=*) echo '{"data":{"organization":{"projectV2":{"title":"SPRINTS"}}}}' ;;
  *) echo '{"data":{"search":{"nodes":[]}}}' ;;
  esac ;;
*) echo "unexpected: $*" >&2; exit 2 ;;
esac
"#;

pub(super) struct Gh {
    dir: TempDir,
}

impl Gh {
    pub(super) fn config(&self) -> ManagerConfig {
        ManagerConfig {
            gh_bin: self.dir.path().join("gh"),
            ..config()
        }
    }

    pub(super) fn new() -> Self {
        let dir = TempDir::new().unwrap();
        write_executable(&dir.path().join("gh"), GH);
        let gh = Self { dir };
        gh.set("mine.json", &mine(&[], false));
        gh.set("rate_limit.json", &rate(4000, 3_600).to_string());
        gh
    }

    pub(super) fn set(&self, file: &str, content: &str) {
        std::fs::write(self.dir.path().join(file), content).unwrap();
    }

    fn image(&self, kind: &str, bytes: &[u8]) {
        let header = format!("HTTP/2.0 200 OK\r\nContent-Type: {kind}\r\n\r\n");
        std::fs::write(
            self.dir.path().join("attachment"),
            [header.as_bytes(), bytes].concat(),
        )
        .unwrap();
    }

    pub(super) fn clear(&self, file: &str) {
        let _ = std::fs::remove_file(self.dir.path().join(file));
    }

    /// The calls whose arguments start with `what`, as `repo|arguments`.
    pub(super) fn calls(&self, what: &str) -> Vec<String> {
        let log = std::fs::read_to_string(self.dir.path().join("log")).unwrap_or_default();
        log.lines()
            .filter(|line| {
                line.split_once('|')
                    .is_some_and(|(_, args)| args.starts_with(what))
            })
            .map(str::to_owned)
            .collect()
    }

    /// Every call that asks GitHub for something that costs budget.
    fn spent(&self) -> usize {
        [
            "issue list",
            "pr list",
            "pr view",
            "run list",
            "api graphql",
        ]
        .iter()
        .map(|what| self.calls(what).len())
        .sum()
    }
}

fn gh_issue(repository: &str, number: u32) -> Value {
    json!({
        "number": number,
        "title": format!("Issue {number}"),
        "state": "OPEN",
        "labels": [],
        "author": {"login": "octocat"},
        "updatedAt": "2026-11-20T08:30:00Z",
        "url": format!("https://github.com/{repository}/issues/{number}"),
        "body": "",
    })
}

/// What `gh api rate_limit` says when `remaining` of 5,000 GraphQL points are left and the
/// window resets in `reset_in` seconds.
fn rate(remaining: u32, reset_in: i64) -> Value {
    let reset = now_ms() / 1000 + reset_in;
    json!({"resources": {
        "core": {"limit": 5000, "used": 0, "remaining": 5000, "reset": reset},
        "graphql": {"limit": 5000, "used": 5000 - remaining, "remaining": remaining, "reset": reset},
    }})
}

/// The search for the viewer's issues: `(repository, number)` of each, in the project 3 of acme.
fn mine(found: &[(&str, u32)], more: bool) -> String {
    let nodes: Vec<Value> = found
        .iter()
        .map(|(repository, number)| {
            json!({
                "number": number,
                "title": format!("Issue {number}"),
                "state": "OPEN",
                "stateReason": null,
                "url": format!("https://github.com/{repository}/issues/{number}"),
                "createdAt": "2026-11-19T08:30:00Z",
                "updatedAt": "2026-11-20T08:30:00Z",
                "author": {"login": "octocat"},
                "labels": {"nodes": []},
                "assignees": {"nodes": [{"login": "octocat"}]},
                "repository": {"nameWithOwner": repository},
                "projectItems": {"nodes": [{
                    "project": {"number": 3, "owner": {"login": "acme"}},
                    "sprint": {"title": "Sprint 25", "startDate": "2026-12-07"},
                    "priority": null, "status": null
                }]},
            })
        })
        .collect();
    json!({"data": {"search": {"pageInfo": {"hasNextPage": more}, "nodes": nodes}}}).to_string()
}

/// A manager whose repos `names` are all on GitHub, under acme.
async fn page(gh: &Gh, names: &[&str], settings: Settings) -> (SessionManager, TempDir, TempDir) {
    let dir = TempDir::new().unwrap();
    let clones = TempDir::new().unwrap();
    let (manager, _starts) = manager_with(&dir, false, gh.config()).await;
    for name in names {
        let repo = registered(&manager, clones.path(), name).await;
        git(
            Path::new(&repo.path),
            &[
                "remote",
                "add",
                "origin",
                &format!("https://github.com/acme/{name}.git"),
            ],
        );
    }
    manager.update_settings(settings).await.unwrap();
    (manager, dir, clones)
}

fn project(number: u32) -> Settings {
    Settings {
        github_project: Some(format!("acme/{number}")),
        ..Settings::default()
    }
}

#[tokio::test]
async fn github_attachment_reads_keep_binary_bytes_and_share_one_download() {
    let gh = Gh::new();
    let (manager, _home, _repos) = page(&gh, &[], Settings::default()).await;
    let id = "ab12cdef-1234-4321-9012-abcdef123456";
    let png = b"\x89PNG\r\n\x1a\n\x00\xff\r\n\r\n";
    gh.image("image/png", png);

    let uppercase = id.to_uppercase();
    let (first, second) = tokio::join!(
        manager.github_attachment(id),
        manager.github_attachment(&uppercase),
    );
    for (kind, body) in [first.unwrap(), second.unwrap()] {
        assert_eq!(kind, "image/png");
        assert_eq!(&*body, png);
    }
    let calls = gh.calls("api --include");
    assert_eq!(calls.len(), 1);
    assert!(calls[0].ends_with(&format!(
        "|api --include https://github.com/user-attachments/assets/{id}"
    )));
}

#[tokio::test]
async fn github_attachments_do_not_queue_behind_list_reads() {
    let gh = Gh::new();
    let (manager, _home, _repos) = page(&gh, &[], Settings::default()).await;
    let _all = manager
        .inner
        .github_slots
        .acquire_many(GITHUB_PARALLEL as u32)
        .await
        .unwrap();
    gh.image("image/svg+xml", b"<svg/>");
    let image = manager.github_attachment("ab12cdef-1234-4321-9012-abcdef123456");
    tokio::time::timeout(Duration::from_secs(2), image)
        .await
        .unwrap()
        .unwrap();
}

#[tokio::test]
async fn github_attachment_recognises_only_image_bytes_and_keeps_svg_styles() {
    let gh = Gh::new();
    let (manager, _home, _repos) = page(&gh, &[], Settings::default()).await;
    let id = "ab12cdef-1234-4321-9012-abcdef123456";
    let svg = br#"<?xml version="1.0"?>
<svg xmlns="http://www.w3.org/2000/svg"><style>@font-face{src:url(data:font/woff2;base64,AA==)}</style></svg>"#;
    for (kind, bytes) in [
        ("image/svg+xml", svg.as_slice()),
        ("image/svg+xml", b"<svg/>"),
        ("image/svg+xml", b"<!--diagram-->\n<!DOCTYPE svg>\n<svg/>"),
        ("image/svg+xml", b"<!DOCTYPE svg>\n<!--diagram--><svg/>"),
        ("image/gif", b"GIF89a..."),
        ("image/jpeg", b"\xff\xd8\xff\x00"),
        ("image/webp", b"RIFF\x00\x00\x00\x00WEBP"),
    ] {
        gh.image(&format!("{kind}; charset=utf-8"), bytes);
        let (actual, body) = manager.github_attachment(id).await.unwrap();
        assert_eq!(actual, kind);
        assert_eq!(&*body, bytes);
    }
}

#[tokio::test]
async fn github_attachment_rejects_bad_responses_without_disclosing_them() {
    let gh = Gh::new();
    let (manager, _home, _repos) = page(&gh, &[], Settings::default()).await;
    let id = "ab12cdef-1234-4321-9012-abcdef123456";
    for bad in [
        "HTTP/2.0 302 Found\r\nLocation: https://secret.invalid\r\n\r\nGIF89a",
        "HTTP/1.1 200 OK\r\nContent-Type: image/svg+xml\r\n\r\n<html><svg></svg></html>",
        "HTTP/1.1 200 OK\r\nContent-Type: image/svg+xml\r\n\r\n<svgx/>",
        "HTTP/1.1 200 OK\r\nContent-Type: image/svg+xml\r\n\r\n<!DOCTYPE svg [ ]><svg/>",
        "HTTP/1.1 200 OK\r\nContent-Type: image/svg+xml\r\n\r\n<!DOCTYPE svgx><svg/>",
        "HTTP/2.0 200 OK\r\nContent-Type: image/png\r\n\r\n%PDF-1.0",
        "GIF89a",
    ] {
        gh.set("attachment", bad);
        assert!(matches!(
            manager.github_attachment(id).await,
            Err(Error::Missing(_))
        ));
    }
    gh.set("limit", "signed URL https://secret.invalid");
    let err = manager.github_attachment(id).await.unwrap_err();
    assert!(!err.to_string().contains("secret"));
}

async fn open_issues(manager: &SessionManager, mine: bool, fresh: bool) -> calin_proto::WorkIssues {
    manager
        .work_issues(None, IssueState::Open, mine, fresh)
        .await
        .unwrap()
}

#[tokio::test]
async fn issues_are_kept_for_the_interval_and_read_again_after_it_or_when_forced() {
    let gh = Gh::new();
    gh.set(
        "issues-api.json",
        &json!([gh_issue("acme/api", 1)]).to_string(),
    );
    let (manager, _dir, _clones) = page(&gh, &["api", "web"], Settings::default()).await;
    let first = open_issues(&manager, false, false).await;
    assert_eq!(first.items.len(), 1);
    assert_eq!(gh.calls("issue list").len(), 2, "one read per repo");
    let again = open_issues(&manager, false, false).await;
    assert_eq!(again.items, first.items);
    assert_eq!(gh.calls("issue list").len(), 2, "kept: GitHub is not asked");
    // The default is five minutes.
    manager.inner.board.age(4 * MINUTE);
    open_issues(&manager, false, false).await;
    assert_eq!(gh.calls("issue list").len(), 2);
    manager.inner.board.age(2 * MINUTE);
    open_issues(&manager, false, false).await;
    assert_eq!(
        gh.calls("issue list").len(),
        4,
        "read again after the interval"
    );
    open_issues(&manager, false, true).await;
    assert_eq!(gh.calls("issue list").len(), 6, "fresh forces");
    // Another list of the same repo is another read.
    manager
        .work_issues(None, IssueState::Closed, false, false)
        .await
        .unwrap();
    assert_eq!(gh.calls("issue list").len(), 8);
}

#[tokio::test]
async fn the_floor_keeps_what_was_read_when_the_setting_turns_the_watcher_off() {
    let gh = Gh::new();
    let off = Settings {
        github_refresh_minutes: Some(0),
        ..Settings::default()
    };
    let (manager, _dir, _clones) = page(&gh, &["api", "web"], off).await;
    for _ in 0..3 {
        open_issues(&manager, false, false).await;
        manager
            .work_pull_requests(None, PullRequestStates::Open, false)
            .await
            .unwrap();
    }
    assert_eq!(gh.calls("issue list").len(), 2);
    assert_eq!(gh.calls("pr list").len(), 2);
    manager.inner.board.age(MINUTE);
    open_issues(&manager, false, false).await;
    assert_eq!(
        gh.calls("issue list").len(),
        2,
        "under the floor of two minutes"
    );
    manager.inner.board.age(2 * MINUTE);
    open_issues(&manager, false, false).await;
    assert_eq!(gh.calls("issue list").len(), 4);
    assert_eq!(
        manager.keep_for().await,
        crate::manager::watch::WORK_KEEP_FLOOR
    );
}

#[tokio::test]
async fn the_viewers_issues_of_every_repo_are_one_search_kept_per_repo() {
    let gh = Gh::new();
    gh.set(
        "mine.json",
        &mine(
            &[
                ("acme/api", 1),
                ("acme/web", 2),
                ("Acme/Api", 4),
                ("acme/elsewhere", 3),
            ],
            false,
        ),
    );
    let (manager, _dir, _clones) = page(&gh, &["api", "web", "empty"], project(3)).await;
    let listed = open_issues(&manager, true, false).await;
    assert!(listed.problems.is_empty(), "{:?}", listed.problems);
    let mut numbers: Vec<(String, u32)> = listed
        .items
        .iter()
        .map(|item| (item.repo_id.clone(), item.issue.number))
        .collect();
    numbers.sort();
    // Filtered to the registered repos (an issue of acme/elsewhere is nobody's here); the
    // repository's name is not case sensitive.
    assert_eq!(numbers.len(), 3, "{numbers:?}");
    assert!(listed.items.iter().all(|item| item.issue.number != 3));
    assert_eq!(listed.project_fields, Some(true));
    let one = listed
        .items
        .iter()
        .find(|item| item.issue.number == 1)
        .unwrap();
    assert_eq!(
        one.sprint.as_ref().map(|s| s.title.as_str()),
        Some("Sprint 25")
    );
    // One call, with the project's fields in it, and no `gh issue list`.
    assert_eq!(gh.calls("issue list").len(), 0);
    let searches = gh.calls("api graphql");
    assert_eq!(searches.len(), 1, "{searches:?}");
    assert!(searches[0].contains("assignee:@me") && searches[0].contains("projectItems"));
    // Kept like every other read.
    open_issues(&manager, true, false).await;
    assert_eq!(gh.spent(), 1);
    // Everyone's issues are another list: one read of each repo, the one with none included.
    open_issues(&manager, false, false).await;
    assert_eq!(gh.calls("issue list").len(), 3);
}

#[tokio::test]
async fn more_issues_than_one_search_returns_are_read_repo_by_repo() {
    let gh = Gh::new();
    gh.set("mine.json", &mine(&[("acme/api", 1)], true));
    gh.set(
        "mine-web.json",
        &json!([gh_issue("acme/web", 7)]).to_string(),
    );
    let (manager, _dir, _clones) = page(&gh, &["api", "web"], Settings::default()).await;
    let listed = open_issues(&manager, true, false).await;
    assert_eq!(listed.items.len(), 1);
    assert_eq!(listed.items[0].issue.number, 7);
    let per_repo = gh.calls("issue list");
    assert_eq!(per_repo.len(), 2);
    assert!(per_repo.iter().all(|call| call.contains("--assignee=@me")));
}

#[tokio::test]
async fn a_search_the_project_scope_refuses_is_asked_again_without_the_project() {
    let gh = Gh::new();
    gh.set("mine.json", &mine(&[("acme/api", 1)], false));
    gh.set(
        "scope-fail",
        "error: your authentication token has not been granted the required scopes [read:project]",
    );
    let (manager, _dir, _clones) = page(&gh, &["api"], project(3)).await;
    let listed = open_issues(&manager, true, false).await;
    assert_eq!(listed.items.len(), 1, "the issues still show");
    assert!(listed.problems.is_empty(), "{:?}", listed.problems);
    assert_eq!(
        listed.project_problem.map(|problem| problem.kind),
        Some(ProjectProblemKind::Scope)
    );
    assert_eq!(listed.project_fields, None);
    assert_eq!(gh.calls("api graphql").len(), 2, "with, then without");
}

#[tokio::test]
async fn at_most_the_cap_of_repos_are_asked_at_once() {
    let gh = Gh::new();
    let names: Vec<String> = (0..12).map(|n| format!("repo{n}")).collect();
    let names: Vec<&str> = names.iter().map(String::as_str).collect();
    let (manager, _dir, _clones) = page(&gh, &names, Settings::default()).await;
    let asked: Vec<Asked> = manager
        .inner
        .repos
        .list()
        .await
        .into_iter()
        .map(|repo| Asked {
            dir: PathBuf::from(&repo.path),
            repository: None,
            repo,
        })
        .collect();
    assert_eq!(asked.len(), 12);
    let (now, most) = (Arc::new(AtomicUsize::new(0)), Arc::new(AtomicUsize::new(0)));
    let answers = manager
        .each_repo(asked, {
            let (now, most) = (now.clone(), most.clone());
            move |_, _| {
                let (now, most) = (now.clone(), most.clone());
                async move {
                    let running = now.fetch_add(1, Ordering::SeqCst) + 1;
                    most.fetch_max(running, Ordering::SeqCst);
                    tokio::time::sleep(Duration::from_millis(20)).await;
                    now.fetch_sub(1, Ordering::SeqCst);
                    Ok(())
                }
            }
        })
        .await;
    assert_eq!(answers.len(), 12);
    assert!(answers.iter().all(|(_, answer)| answer.is_ok()));
    assert_eq!(most.load(Ordering::SeqCst), GITHUB_PARALLEL);
}

#[tokio::test]
async fn a_rate_limit_stops_every_read_and_answers_from_what_was_kept() {
    let gh = Gh::new();
    gh.set(
        "issues-api.json",
        &json!([gh_issue("acme/api", 1), gh_issue("acme/api", 2)]).to_string(),
    );
    let (manager, _dir, _clones) = page(&gh, &["api", "web"], Settings::default()).await;
    let kept = open_issues(&manager, false, false).await;
    assert_eq!(kept.items.len(), 2);
    assert_eq!(kept.github_limit, None);
    // The first list looked at the budget, which was fine.
    let budget_looks = gh.calls("api rate_limit").len();

    gh.set(
        "limit",
        "GraphQL: API rate limit already exceeded for user ID 1.",
    );
    gh.set("rate_limit.json", &rate(0, 3_600).to_string());
    // Forced, so GitHub is asked, and says so: the answer is what was kept, with one limit.
    let limited = open_issues(&manager, false, true).await;
    assert_eq!(limited.items, kept.items);
    let limit = limited.github_limit.expect("the limit is said");
    assert!(limit.reached);
    assert_eq!(limit.remaining, Some(0));
    assert_eq!(limit.limit, Some(5000));
    // It resumes when the window resets, a few seconds after.
    let wait = limit.resumes_at - now_ms();
    assert!((3_600_000..3_620_000).contains(&wait), "{wait}");
    assert_eq!(
        gh.calls("api rate_limit").len(),
        budget_looks + 1,
        "the window is read once for the limit"
    );

    // Now nothing is asked, whatever the list or `fresh`, even with GitHub answering again.
    gh.clear("limit");
    let spent = gh.spent();
    let again = open_issues(&manager, false, true).await;
    assert_eq!(again.items, kept.items);
    assert!(again.github_limit.is_some_and(|limit| limit.reached));
    let pulls = manager
        .work_pull_requests(None, PullRequestStates::Open, true)
        .await
        .unwrap();
    assert!(
        pulls.items.is_empty() && pulls.problems.is_empty(),
        "{:?}",
        pulls.problems
    );
    assert!(pulls.github_limit.is_some_and(|limit| limit.reached));
    let runs = manager.work_runs(None, true).await.unwrap();
    assert!(runs.problems.is_empty() && runs.github_limit.is_some());
    let mine = open_issues(&manager, true, true).await;
    assert!(mine.problems.is_empty() && mine.github_limit.is_some());
    assert!(
        manager
            .github_attachment("ab12cdef-1234-4321-9012-abcdef123456")
            .await
            .is_err()
    );
    assert!(gh.calls("api --include").is_empty());
    assert_eq!(gh.spent(), spent, "no read while the limit stands");
    assert_eq!(gh.calls("api rate_limit").len(), budget_looks + 1);

    // After the reset reads go on, in a new window.
    gh.set("rate_limit.json", &rate(4900, 3_600).to_string());
    manager.inner.board.age(Duration::from_secs(3_700));
    let resumed = open_issues(&manager, false, false).await;
    assert_eq!(resumed.github_limit, None);
    assert!(gh.spent() > spent);
}

#[tokio::test]
async fn a_limit_whose_window_cannot_be_read_pauses_for_a_fixed_time() {
    let gh = Gh::new();
    gh.set("limit", "You have exceeded a secondary rate limit.");
    gh.set("rate-fail", "");
    let (manager, _dir, _clones) = page(&gh, &["api", "web"], Settings::default()).await;
    let listed = manager
        .work_pull_requests(None, PullRequestStates::Open, false)
        .await
        .unwrap();
    let limit = listed.github_limit.expect("said once");
    assert!(limit.reached && limit.remaining.is_none());
    assert!(listed.problems.is_empty(), "{:?}", listed.problems);
    let wait = limit.resumes_at - now_ms();
    assert!((14 * 60_000..=15 * 60_000).contains(&wait), "{wait}");
}

#[tokio::test]
async fn a_low_budget_keeps_what_was_read_until_the_window_resets() {
    let gh = Gh::new();
    // 100 of 5,000 left: under the reserve of a tenth.
    gh.set("rate_limit.json", &rate(100, 1_800).to_string());
    let (manager, _dir, _clones) = page(&gh, &["api", "web"], Settings::default()).await;
    let first = open_issues(&manager, false, false).await;
    let shown = first.github_limit.expect("the budget is said");
    assert!(!shown.reached);
    assert_eq!(shown.remaining, Some(100));
    assert_eq!(gh.calls("api rate_limit").len(), 1);
    assert_eq!(gh.calls("issue list").len(), 2);
    // Looked at once a minute at most, even when reads are forced.
    open_issues(&manager, false, true).await;
    assert_eq!(gh.calls("issue list").len(), 4);
    assert_eq!(gh.calls("api rate_limit").len(), 1);
    // Past the interval, what was read is still kept: the window is far from over.
    manager.inner.board.age(8 * MINUTE);
    let kept = open_issues(&manager, false, false).await;
    assert_eq!(gh.calls("issue list").len(), 4, "stretched to the reset");
    assert!(kept.github_limit.is_some_and(|limit| !limit.reached));
    // Once the window has reset, reads are as before.
    gh.set("rate_limit.json", &rate(4900, 3_600).to_string());
    manager.inner.board.age(Duration::from_secs(1_800));
    let after = open_issues(&manager, false, false).await;
    assert_eq!(gh.calls("issue list").len(), 6);
    assert_eq!(after.github_limit, None);
    assert_eq!(gh.calls("api rate_limit").len(), 2);
}

#[tokio::test]
async fn a_repo_that_fails_is_named_once_and_the_others_still_list() {
    let gh = Gh::new();
    gh.set(
        "issues-api.json",
        &json!([gh_issue("acme/api", 1)]).to_string(),
    );
    gh.set("fail-web", "HTTP 502: Bad Gateway");
    let (manager, _dir, _clones) = page(&gh, &["api", "web"], Settings::default()).await;
    let listed = open_issues(&manager, false, false).await;
    assert_eq!(listed.items.len(), 1);
    assert_eq!(listed.problems.len(), 1);
    let problem = &listed.problems[0];
    assert_eq!(problem.name, "web");
    assert!(!problem.problem.starts_with("web: "), "{}", problem.problem);
    assert!(problem.problem.contains("502"), "{}", problem.problem);
    assert_eq!(listed.github_limit, None);
}

#[tokio::test]
async fn dry_run_asks_nobody_and_has_no_limit() {
    let dir = TempDir::new().unwrap();
    let clones = TempDir::new().unwrap();
    let (manager, _starts) = manager_in(&dir, true).await;
    registered(&manager, clones.path(), "api").await;
    let issues = open_issues(&manager, true, false).await;
    assert!(!issues.items.is_empty());
    assert_eq!(issues.github_limit, None);
    let pulls = manager
        .work_pull_requests(None, PullRequestStates::Open, false)
        .await
        .unwrap();
    assert_eq!(pulls.github_limit, None);
    assert_eq!(
        manager.work_runs(None, false).await.unwrap().github_limit,
        None
    );
}

/// The owner's case, with 35 repos: the issues page opened on Mine, left open for ten minutes
/// with the app asking every 30 s, then switched to All. Before this change every ask read every
/// repo again, Mine and All alike, and the first load asked for both: 35 + 35 + 20 × 35 = 770
/// `gh issue list` calls, each repo's project fields not counted. Now it is 3 searches, then 35 reads when All is chosen.
#[tokio::test]
async fn ten_minutes_on_the_issues_page_of_35_repos_cost_three_calls_then_one_per_repo() {
    let gh = Gh::new();
    let names: Vec<String> = (0..35).map(|n| format!("repo{n}")).collect();
    let names: Vec<&str> = names.iter().map(String::as_str).collect();
    gh.set(
        "mine.json",
        &mine(&[("acme/repo0", 1), ("acme/repo34", 2)], false),
    );
    let (manager, _dir, _clones) = page(&gh, &names, Settings::default()).await;
    open_issues(&manager, true, false).await;
    for _ in 0..20 {
        manager.inner.board.age(Duration::from_secs(30));
        let listed = open_issues(&manager, true, false).await;
        assert_eq!(listed.items.len(), 2);
    }
    // The first read and the two after the interval: one search each.
    assert_eq!(gh.calls("api graphql").len(), 3);
    assert_eq!(gh.calls("issue list").len(), 0);
    assert_eq!(gh.spent(), 3);
    open_issues(&manager, false, false).await;
    assert_eq!(gh.calls("issue list").len(), 35, "All: one read per repo");
    assert_eq!(gh.spent(), 38);
}

#[test]
fn a_process_that_cannot_start_is_this_machines_failure_not_githubs() {
    let err = crate::manager::issues::from_github(calin_git::Error::Io {
        context: "running `git config --get remote.origin.url`".to_owned(),
        source: std::io::Error::from_raw_os_error(24),
    });
    let said = err.to_string();
    assert!(matches!(err, crate::error::Error::Git(_)));
    assert!(said.contains("Too many open files"), "{said}");
    assert!(!said.contains("GitHub could not be asked"), "{said}");
}

/// What `gh pr list` says of pull request `number`, in `state` (`OPEN`, `MERGED`, `CLOSED`).
fn gh_pull(number: u32, state: &str) -> Value {
    json!({
        "number": number,
        "title": format!("Pull {number}"),
        "state": state,
        "isDraft": false,
        "author": {"login": "octocat"},
        "updatedAt": "2026-11-20T08:30:00Z",
        "url": format!("https://github.com/acme/api/pull/{number}"),
        "headRefName": format!("branch-{number}"),
        "isCrossRepository": false,
    })
}

#[tokio::test]
async fn simultaneous_panel_reads_share_one_repo_snapshot() {
    let gh = Gh::new();
    gh.set("prs.json", &json!([gh_pull(7, "OPEN")]).to_string());
    let (manager, _dir, _clones) = page(&gh, &["api"], Settings::default()).await;
    let list = || manager.work_pull_requests(None, PullRequestStates::Open, false);
    let (left, right) = tokio::join!(list(), list());
    assert_eq!(left.unwrap().items[0].number, 7);
    assert_eq!(right.unwrap().items[0].number, 7);
    assert_eq!(gh.calls("pr list").len(), 1);
}

#[tokio::test]
async fn linked_pulls_outside_fifty_share_a_read_and_keep_the_last_confirmed_state() {
    use calin_proto::{PullRequestState, WorkKind, WorkRef};
    let gh = Gh::new();
    let (manager, _dir, _clones) = page(&gh, &["api"], Settings::default()).await;
    let repo = manager.list_repos().await.remove(0).id;
    let id = manager
        .create_session(request("Review", None))
        .await
        .unwrap()
        .session
        .id;
    for number in [1, 2] {
        gh.set(
            &format!("pr-{number}.json"),
            &gh_pull(number, "OPEN").to_string(),
        );
        manager
            .link(
                &id,
                WorkRef {
                    repo_id: repo.clone(),
                    kind: WorkKind::PullRequest,
                    number,
                },
            )
            .await
            .unwrap();
    }
    let fifty: Vec<_> = (3..=52).map(|n| gh_pull(n, "OPEN")).collect();
    gh.set("prs.json", &json!(fifty).to_string());
    let list = |fresh| manager.work_pull_requests(Some(&repo), PullRequestStates::All, fresh);
    gh.clear("pr-1.json");
    gh.set(
        "missing.json",
        &json!({"data":{"repository":{
            "p1": null, "p2": gh_pull(2, "MERGED")
        }}})
        .to_string(),
    );
    assert_eq!(list(true).await.unwrap().items.len(), 50);
    assert_eq!(gh.calls("api graphql").len(), 1);
    assert_eq!(gh.calls("pr view").len(), 2);
    assert_eq!(list(false).await.unwrap().items.len(), 50);
    assert_eq!(gh.calls("api graphql").len(), 1);
    let pulls = manager.session_pull_requests(&id).await.unwrap();
    assert_eq!(
        pulls.iter().find(|p| p.number == 1).unwrap().unread,
        Some(true)
    );
    assert_eq!(
        pulls.iter().find(|p| p.number == 2).unwrap().state,
        PullRequestState::Merged
    );
    list(true).await.unwrap();
    assert_eq!(gh.calls("pr view").len(), 3);
    let lists = gh.calls("pr list").len();
    manager.inner.board.age(6 * MINUTE);
    manager.watch_work().await;
    assert_eq!(gh.calls("pr list").len(), lists + 1);
    assert_eq!(gh.calls("pr view").len(), 4);
    gh.set("rate_limit.json", &rate(100, 3600).to_string());
    manager.inner.board.age(2 * MINUTE);
    open_issues(&manager, false, true).await;
    list(true).await.unwrap();
    assert_eq!(gh.calls("pr view").len(), 4);
    manager.inner.board.age(Duration::from_secs(3700));
    gh.set("pr-1.json", &gh_pull(1, "CLOSED").to_string());
    manager.pull_request_detail(&repo, 1).await.unwrap();
    list(true).await.unwrap();
    assert_eq!(gh.calls("pr view").len(), 5);
    assert!(
        manager
            .session_pull_requests(&id)
            .await
            .unwrap()
            .iter()
            .all(|pull| !pull.state.is_open())
    );
}

#[tokio::test]
async fn ready_outside_the_list_updates_work_even_without_a_session() {
    let gh = Gh::new();
    let (manager, _dir, _clones) = page(&gh, &["api"], Settings::default()).await;
    let repo = manager.list_repos().await.remove(0).id;
    let mut draft = gh_pull(5, "OPEN");
    draft["isDraft"] = json!(true);
    gh.set("prs.json", &json!([draft]).to_string());
    gh.set("pr-5.json", &draft.to_string());
    gh.set("ready.json", &gh_pull(5, "OPEN").to_string());
    let open = || manager.work_pull_requests(Some(&repo), PullRequestStates::Open, false);
    assert_eq!(
        open().await.unwrap().items[0].state,
        PullRequestState::Draft
    );
    gh.set("prs.json", "[]");
    manager.mark_ready(&repo, 5).await.unwrap();
    assert_eq!(open().await.unwrap().items[0].state, PullRequestState::Open);
    assert_eq!(gh.calls("pr view").len(), 2);
}

#[tokio::test]
async fn a_detail_changes_both_work_lists_without_renewing_or_reopening_a_merge() {
    use calin_proto::PullRequestState;
    let gh = Gh::new();
    let (manager, _dir, _clones) = page(&gh, &["api"], Settings::default()).await;
    let repo = manager.list_repos().await.remove(0).id;
    let list = |states| manager.work_pull_requests(Some(&repo), states, false);
    gh.set("prs.json", &json!([gh_pull(5, "OPEN")]).to_string());
    list(PullRequestStates::Open).await.unwrap();
    list(PullRequestStates::All).await.unwrap();
    manager.inner.board.age(4 * MINUTE);
    gh.set("pr-5.json", &gh_pull(5, "MERGED").to_string());
    manager.pull_request_detail(&repo, 5).await.unwrap();
    assert!(
        list(PullRequestStates::Open)
            .await
            .unwrap()
            .items
            .is_empty()
    );
    assert_eq!(
        list(PullRequestStates::All).await.unwrap().items[0].state,
        PullRequestState::Merged
    );
    assert_eq!(gh.calls("pr list").len(), 2);
    manager.inner.board.age(2 * MINUTE);
    assert_eq!(
        list(PullRequestStates::All).await.unwrap().items[0].state,
        PullRequestState::Merged
    );
    assert_eq!(gh.calls("pr list").len(), 3);
}

async fn heard(feed: &mut Live<Feed>) -> Vec<Feed> {
    let mut heard = Vec::new();
    while let Ok(Ok(item)) = tokio::time::timeout(Duration::from_millis(300), feed.recv()).await {
        heard.push(item);
    }
    heard
}

#[tokio::test]
async fn preview_and_watch_resolve_an_agents_archived_link_outside_the_list() {
    let tree = super::created::archived_with_agent_pull().await;
    let id = &tree.root.id;
    let gh = Gh::new();
    let fifty: Vec<_> = (13..=62).map(|n| gh_pull(n, "OPEN")).collect();
    gh.set("prs.json", &json!(fifty).to_string());
    let (manager, _starts) = manager_with(&tree._dir, false, gh.config()).await;
    let repo = manager.list_repos().await.remove(0).id;
    let before = manager.get(id).await.unwrap();
    assert!(before.session.archived && before.pull_requests.is_empty());
    let card = async || manager.session_pull_requests(id).await.unwrap().remove(0);
    assert_eq!(card().await.unread, Some(true));
    within(async {
        while gh.calls("pr view 12 ").is_empty() {
            tokio::time::sleep(Duration::from_millis(10)).await;
        }
    })
    .await;
    assert_eq!(gh.calls("pr view 12 ").len(), 1);
    assert_eq!(card().await.unread, Some(true));
    let (_, mut feed) = manager.store().subscribe_sessions().await.unwrap();
    let changed = [Feed::WorkChanged {
        repo_id: repo.clone(),
    }];
    gh.set("pr-12.json", &gh_pull(12, "OPEN").to_string());
    manager.pull_request_page(&repo, 12).await.unwrap();
    assert_eq!(heard(&mut feed).await, changed);
    let open = card().await;
    assert_eq!((open.unread, open.state), (None, PullRequestState::Open));
    gh.set("pr-12.json", &gh_pull(12, "MERGED").to_string());
    manager
        .watch_repo(&repo, PullRequestStates::All, None)
        .await;
    assert_eq!(heard(&mut feed).await, changed);
    let merged = card().await;
    assert_eq!(
        (merged.unread, merged.state),
        (None, PullRequestState::Merged)
    );
    assert_eq!(merged.sessions[0].origin, LinkOrigin::Opened);
    assert!(!manager.linked_repos().await.unwrap().contains(&repo));
    manager.pull_request_page(&repo, 12).await.unwrap();
    assert_eq!(heard(&mut feed).await, []);
    assert_eq!(
        manager.get(id).await.unwrap().session.head_seq,
        before.session.head_seq
    );
}

#[tokio::test]
async fn the_sessions_feed_says_when_a_read_of_a_repos_pull_requests_found_a_change() {
    let gh = Gh::new();
    gh.set("prs.json", &json!([gh_pull(5, "OPEN")]).to_string());
    let (manager, _dir, _clones) = page(&gh, &["api"], Settings::default()).await;
    let repo = manager.list_repos().await.remove(0).id;
    let (_, mut feed) = manager.store().subscribe_sessions().await.unwrap();
    let read = || manager.work_pull_requests_fresh(&repo, PullRequestStates::All, None);
    let changed = vec![Feed::WorkChanged {
        repo_id: repo.clone(),
    }];

    read().await.unwrap();
    assert_eq!(heard(&mut feed).await, changed, "the first read");
    read().await.unwrap();
    assert_eq!(heard(&mut feed).await, [], "the same list again");
    gh.set("prs.json", &json!([gh_pull(5, "MERGED")]).to_string());
    read().await.unwrap();
    assert_eq!(heard(&mut feed).await, changed, "a merge");
    gh.set(
        "prs.json",
        &json!([gh_pull(6, "OPEN"), gh_pull(5, "MERGED")]).to_string(),
    );
    read().await.unwrap();
    assert_eq!(heard(&mut feed).await, changed, "another pull request");
}
