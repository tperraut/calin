use calin_proto::{CheckState, PullRequestState, ReviewState};
use serde_json::{Value, json};

use super::super::tests::Fake;
use super::*;
use crate::testing::git;

/// The fake `gh` and a clone whose `origin` is on GitHub, where it runs.
fn fake() -> (Fake, std::path::PathBuf) {
    let fake = Fake::new();
    let repo = fake.sandbox.repo("api");
    git(
        &repo,
        &["remote", "add", "origin", "https://github.com/acme/api.git"],
    );
    (fake, repo)
}

/// A pull request as `gh pr list` gives it, the way GitHub answered for a
/// real repository on 2026-11-29 (fields Calin does not ask for left in).
/// `additions` and `deletions` are the shape `gh pr list --json` names them
/// in (gh 2.97.0); their values are made up.
fn pull(overrides: Value) -> Value {
    let mut pull = json!({
        "additions": 40,
        "deletions": 7,
        "author": {"id": "U1", "is_bot": false, "login": "octocat", "name": "Mona"},
        "baseRefName": "main",
        "headRefName": "fix/login",
        "isCrossRepository": false,
        "isDraft": false,
        "number": 12,
        "reviewDecision": "REVIEW_REQUIRED",
        "state": "OPEN",
        "statusCheckRollup": [
            {"__typename": "CheckRun", "completedAt": "2026-11-28T14:20:50Z", "conclusion": "SUCCESS",
             "detailsUrl": "https://github.com/acme/api/actions/runs/1/job/2", "name": "ci / test",
             "startedAt": "2026-11-28T14:20:44Z", "status": "COMPLETED", "workflowName": "CI"},
            {"__typename": "StatusContext", "context": "deploy/preview", "state": "PENDING",
             "targetUrl": "https://preview.example.com/12"}
        ],
        "assignees": [{"login": "hubot"}],
        "labels": [{"name": "bug"}],
        "createdAt": "2026-11-27T10:00:00Z",
        "title": "Fix the login",
        "updatedAt": "2026-11-28T14:22:25Z",
        "url": "https://github.com/acme/api/pull/12",
    });
    for (key, value) in overrides.as_object().unwrap() {
        pull[key] = value.clone();
    }
    pull
}

#[test]
fn pull_requests_are_listed_with_their_checks_review_and_branch() {
    let (fake, repo) = fake();
    let listed = json!([
        pull(
            json!({"number": 3, "updatedAt": "2026-11-20T08:00:00Z", "isDraft": true,
                    "statusCheckRollup": null, "reviewDecision": "", "author": null})
        ),
        pull(json!({})),
        pull(
            json!({"number": 4, "isCrossRepository": true, "state": "MERGED",
                    "updatedAt": "2026-11-21T08:00:00Z", "reviewDecision": "APPROVED",
                    "headRefOid": "c".repeat(40)})
        ),
    ]);
    fake.set("out-pr-list", listed.to_string());
    let items = fake
        .github()
        .list_pull_requests(&repo, PullRequestStates::All, 30)
        .unwrap();
    let order: Vec<u32> = items.iter().map(|item| item.number).collect();
    assert_eq!(order, [12, 4, 3]);
    let first = &items[0];
    assert_eq!(first.state, PullRequestState::Open);
    assert_eq!(first.checks, CheckState::Pending);
    assert_eq!(first.review, ReviewState::None);
    assert_eq!(first.author.as_deref(), Some("octocat"));
    assert_eq!(first.branch.as_deref(), Some("fix/login"));
    assert_eq!(first.base.as_deref(), Some("main"));
    assert_eq!(first.updated_at, 1_795_875_745_000);
    assert_eq!(first.created_at, Some(1_795_773_600_000));
    assert_eq!(first.assignees, Some(vec!["hubot".to_owned()]));
    assert_eq!(first.labels, Some(vec!["bug".to_owned()]));
    assert_eq!(first.repository.as_deref(), Some("acme/api"));
    assert_eq!((first.additions, first.deletions), (Some(40), Some(7)));
    // A fork's branch is not the repository's; a merged one is merged.
    assert_eq!(
        (items[1].branch.as_deref(), items[1].state),
        (None, PullRequestState::Merged)
    );
    assert_eq!(items[1].review, ReviewState::Approved);
    // The head's last commit, which a clean-up checks a merged branch against.
    assert_eq!(items[1].head_sha, Some("c".repeat(40)));
    assert_eq!(first.head_sha, None);
    assert_eq!(
        (items[2].state, items[2].checks, items[2].author.as_deref()),
        (PullRequestState::Draft, CheckState::None, None)
    );
    assert_eq!(
        fake.args("pr-list"),
        [
            "pr",
            "list",
            "--state=all",
            "--limit=30",
            "--json=number,title,state,isDraft,author,updatedAt,url,headRefName,baseRefName,\
             isCrossRepository,statusCheckRollup,reviewDecision,additions,deletions,assignees,createdAt,labels,\
             body,closingIssuesReferences,headRefOid",
        ]
    );
}

/// An issue as `gh pr list --json closingIssuesReferences` gives it (real shape, 2026-12).
fn closing(owner: &str, name: &str, number: u32) -> Value {
    json!({"id": "I_1", "number": number, "url": format!("https://github.com/{owner}/{name}/issues/{number}"),
           "repository": {"id": "R_1", "name": name, "owner": {"id": "O_1", "login": owner}}})
}

#[test]
fn a_listed_pull_request_refers_to_the_issues_github_and_its_text_name() {
    let (fake, repo) = fake();
    let listed = json!([
        // The base is not the default branch: GitHub's list is empty, the text says it.
        pull(
            json!({"number": 174, "title": "fix(ops): logout button #173", "body": "Closes #173",
                    "closingIssuesReferences": []})
        ),
        pull(
            json!({"number": 13, "title": "Fix the thing", "body": "Fixes #8",
                    "closingIssuesReferences": [closing("acme", "api", 8), closing("acme", "core", 9)]})
        ),
        pull(json!({"number": 14, "title": "Nothing to say", "body": ""})),
    ]);
    fake.set("out-pr-list", listed.to_string());
    let items = fake
        .github()
        .list_pull_requests(&repo, PullRequestStates::Open, 30)
        .unwrap();
    let issues = |number: u32| {
        let item = items.iter().find(|item| item.number == number).unwrap();
        item.issues
            .iter()
            .flatten()
            .map(|one| (one.repository.as_str(), one.number))
            .collect::<Vec<_>>()
    };
    assert_eq!(issues(174), [("acme/api", 173)]);
    assert_eq!(issues(13), [("acme/api", 8), ("acme/core", 9)]);
    assert!(
        items
            .iter()
            .find(|item| item.number == 14)
            .unwrap()
            .issues
            .is_none()
    );
}

#[test]
fn the_body_is_not_kept_on_the_listed_pull_request() {
    let (fake, repo) = fake();
    fake.set(
        "out-pr-list",
        json!([pull(json!({"body": "Closes #1 and a long text"}))]).to_string(),
    );
    let items = fake
        .github()
        .list_pull_requests(&repo, PullRequestStates::Open, 30)
        .unwrap();
    assert!(!serde_json::to_string(&items).unwrap().contains("long text"));
}

#[test]
fn a_pull_request_in_full_refers_to_issues_too_and_still_has_its_body() {
    let (fake, repo) = fake();
    let detail = pull(json!({"body": "Resolves acme/web#5", "closingIssuesReferences": []}));
    fake.set("out-pr-view", detail.to_string());
    let got = fake.github().pull_request_detail(&repo, 12).unwrap();
    assert_eq!(got.body, "Resolves acme/web#5");
    let issues = got.pull_request.issues.unwrap();
    assert_eq!(
        (issues[0].repository.as_str(), issues[0].number),
        ("acme/web", 5)
    );
}

#[test]
fn lines_an_older_gh_leaves_out_are_unknown_not_zero() {
    let (fake, repo) = fake();
    let mut bare = pull(json!({}));
    bare.as_object_mut().unwrap().remove("additions");
    bare.as_object_mut().unwrap().remove("deletions");
    fake.set("out-pr-list", json!([bare]).to_string());
    let items = fake
        .github()
        .list_pull_requests(&repo, PullRequestStates::Open, 30)
        .unwrap();
    assert_eq!((items[0].additions, items[0].deletions), (None, None));
}

#[test]
fn the_repository_is_read_from_a_pull_request_address() {
    let of = |url: &str| repository_of(url);
    assert_eq!(
        of("https://github.com/acme/api/pull/12").as_deref(),
        Some("acme/api")
    );
    assert_eq!(
        of("https://ghe.example.com/acme/web/pull/3/files").as_deref(),
        Some("acme/web")
    );
    assert_eq!(
        of("https://github.com/acme/api/issues/12").as_deref(),
        Some("acme/api")
    );
    for other in [
        "https://example.invalid/api/pull/5",
        "https://github.com/acme/api/issues/x",
        "https://github.com/acme/api/pull/x",
        "https://github.com//api/pull/1",
        "not a url",
    ] {
        assert_eq!(of(other), None, "{other}");
    }
}

#[test]
fn a_pull_request_in_full_has_each_check_review_comment_and_path() {
    let (fake, repo) = fake();
    let mut detail = pull(json!({}));
    for (key, value) in json!({
        "body": "## Why\nIt broke.",
        "comments": [{"id": "IC_1", "author": {"login": "github-actions"}, "authorAssociation": "CONTRIBUTOR",
                      "body": "Thanks!", "createdAt": "2026-11-28T14:20:53Z",
                      "url": "https://github.com/acme/api/pull/12#issuecomment-1"}],
        "reviews": [{"id": "PRR_1", "author": {"login": "reviewer"}, "state": "CHANGES_REQUESTED", "body": "Not yet",
                     "submittedAt": "2026-11-28T15:00:00Z"},
                    {"author": {"login": "bot"}, "state": "COMMENTED", "body": "", "submittedAt": ""}],
        "reviewRequests": [{"__typename": "User", "login": "babakks"}, {"__typename": "Team", "name": "core"}],
        "files": [{"path": "src/login.rs", "additions": 12, "deletions": 3, "changeType": "MODIFIED"}],
        "additions": 12,
        "deletions": 3,
    })
    .as_object()
    .unwrap()
    {
        detail[key] = value.clone();
    }
    fake.set("out-pr-view", detail.to_string());
    let got = fake.github().pull_request_detail(&repo, 12).unwrap();
    assert_eq!(got.body, "## Why\nIt broke.");
    assert_eq!(got.pull_request.checks, CheckState::Pending);
    assert_eq!(got.comments.len(), 1);
    assert_eq!(got.comments[0].author.as_deref(), Some("github-actions"));
    assert_eq!(
        got.reviews.iter().map(|r| r.state).collect::<Vec<_>>(),
        [
            WorkReviewState::ChangesRequested,
            WorkReviewState::Commented
        ]
    );
    assert_eq!(got.reviews[1].submitted_at, None);
    assert_eq!(got.reviews[0].id.as_deref(), Some("PRR_1"));
    assert_eq!(got.reviews[1].id, None);
    assert_eq!(got.review_requests, ["babakks", "core"]);
    assert_eq!(
        got.checks,
        [
            CiCheck {
                name: "ci / test".into(),
                workflow: Some("CI".into()),
                state: RunState::Success,
                url: Some("https://github.com/acme/api/actions/runs/1/job/2".into()),
            },
            CiCheck {
                name: "deploy/preview".into(),
                workflow: None,
                state: RunState::Queued,
                url: Some("https://preview.example.com/12".into()),
            },
        ]
    );
    assert_eq!(got.files[0].path, "src/login.rs");
    assert_eq!((got.additions, got.deletions), (12, 3));
    assert_eq!(
        fake.args("pr-view"),
        [
            "pr",
            "view",
            "12",
            &format!("--json={LIST_FIELDS},{DETAIL_FIELDS}")
        ]
    );

    fake.set("code-pr-view", "1");
    fake.set(
        "err-pr-view",
        "GraphQL: Could not resolve to a PullRequest with the number of 99.",
    );
    let err = fake.github().pull_request_detail(&repo, 99).unwrap_err();
    assert!(matches!(err, Error::NotFound(_)), "{err:?}");
}

#[test]
fn a_pull_requests_diff_is_read_with_gh_pr_diff_and_split_into_files() {
    let (fake, repo) = fake();
    fake.set(
        "out-pr-diff",
        "diff --git a/a.txt b/a.txt\nindex 1..2 100644\n--- a/a.txt\n+++ b/a.txt\n\
         @@ -1 +1 @@\n-x\n+y\n",
    );
    let got = fake.github().pull_request_diff(&repo, 12).unwrap();
    assert_eq!(got.files.len(), 1);
    assert_eq!(got.files[0].path, "a.txt");
    assert!(!got.truncated);
    assert_eq!(fake.args("pr-diff"), ["pr", "diff", "12", "--color=never"]);
    // No gh call but the one: the number is an argument, nothing else is asked.
    assert_eq!(fake.log(), ["pr-diff"]);
}

#[test]
fn a_diff_github_will_not_render_is_empty_and_truncated_and_a_missing_number_is_not_found() {
    let (fake, repo) = fake();
    fake.set("code-pr-diff", "1");
    fake.set(
        "err-pr-diff",
        "could not find pull request diff: HTTP 406: Sorry, the diff exceeded the maximum number of lines (20000)",
    );
    let got = fake.github().pull_request_diff(&repo, 12).unwrap();
    assert!(got.files.is_empty() && got.truncated);

    fake.set(
        "err-pr-diff",
        "GraphQL: Could not resolve to a PullRequest with the number of 99.",
    );
    let err = fake.github().pull_request_diff(&repo, 99).unwrap_err();
    assert!(matches!(err, Error::NotFound(_)), "{err:?}");

    fake.set("err-pr-diff", "HTTP 502");
    let err = fake.github().pull_request_diff(&repo, 12).unwrap_err();
    assert!(matches!(err, Error::Git { .. }), "{err:?}");
}

#[test]
fn the_merge_methods_a_repository_allows_are_read_in_calins_order() {
    let (fake, repo) = fake();
    // The shape `gh repo view --json` gives (gh 2.97.0); values made up.
    fake.set(
        "out-repo-view",
        json!({"mergeCommitAllowed": false, "rebaseMergeAllowed": true, "squashMergeAllowed": true}).to_string(),
    );
    let got = fake.github().merge_methods(&repo).unwrap();
    assert_eq!(got, [MergeMethod::Squash, MergeMethod::Rebase]);
    assert_eq!(
        fake.args("repo-view"),
        [
            "repo",
            "view",
            "--json=mergeCommitAllowed,rebaseMergeAllowed,squashMergeAllowed"
        ]
    );
    fake.set(
        "out-repo-view",
        json!({"mergeCommitAllowed": true}).to_string(),
    );
    assert_eq!(
        fake.github().merge_methods(&repo).unwrap(),
        [MergeMethod::Merge]
    );
}

#[test]
fn runs_are_listed_newest_first_with_one_state() {
    let (fake, repo) = fake();
    let run = |id: u64, status: &str, conclusion: &str, at: &str| {
        json!({"attempt": 1, "conclusion": conclusion, "createdAt": at, "databaseId": id,
               "displayTitle": "Fix the login", "event": "pull_request", "headBranch": "fix/login",
               "headSha": "aec38089", "name": "CI", "number": 7, "status": status, "updatedAt": at,
               "url": format!("https://github.com/acme/api/actions/runs/{id}"), "workflowName": "CI"})
    };
    let listed = json!([
        run(1, "completed", "failure", "2026-11-28T01:15:07Z"),
        run(2, "in_progress", "", "2026-11-29T10:00:00Z"),
        run(3, "completed", "success", "2026-11-28T09:00:00Z"),
    ]);
    fake.set("out-run-list", listed.to_string());
    let runs = fake.github().list_runs(&repo, 20).unwrap();
    let got: Vec<(u64, RunState)> = runs.iter().map(|run| (run.id, run.state)).collect();
    assert_eq!(
        got,
        [
            (2, RunState::InProgress),
            (3, RunState::Success),
            (1, RunState::Failure)
        ]
    );
    assert_eq!(runs[0].branch.as_deref(), Some("fix/login"));
    assert_eq!(runs[0].workflow, "CI");
    assert_eq!(
        fake.args("run-list"),
        ["run", "list", "--limit=20", &format!("--json={RUN_FIELDS}")]
    );
}

#[test]
fn states_read_alike_in_either_case() {
    assert_eq!(run_state("COMPLETED", Some("SUCCESS")), RunState::Success);
    assert_eq!(run_state("completed", Some("timed_out")), RunState::Failure);
    assert_eq!(
        run_state("completed", Some("cancelled")),
        RunState::Cancelled
    );
    assert_eq!(run_state("completed", Some("skipped")), RunState::Skipped);
    assert_eq!(run_state("completed", Some("neutral")), RunState::Neutral);
    assert_eq!(run_state("queued", None), RunState::Queued);
    assert_eq!(run_state("PENDING", None), RunState::Queued);
    assert_eq!(run_state("in_progress", None), RunState::InProgress);
    // Every word GitHub uses, each to its state.
    for (word, state) in [
        ("SUCCESS", RunState::Success),
        ("FAILURE", RunState::Failure),
        ("ERROR", RunState::Failure),
        ("TIMED_OUT", RunState::Failure),
        ("STARTUP_FAILURE", RunState::Failure),
        ("ACTION_REQUIRED", RunState::Failure),
        ("CANCELLED", RunState::Cancelled),
        ("SKIPPED", RunState::Skipped),
        ("NEUTRAL", RunState::Neutral),
        ("STALE", RunState::Neutral),
    ] {
        assert_eq!(run_state("COMPLETED", Some(word)), state, "{word}");
    }
    for word in ["QUEUED", "PENDING", "WAITING", "REQUESTED", "EXPECTED"] {
        assert_eq!(run_state(word, None), RunState::Queued, "{word}");
    }
    // Something GitHub adds later is not over.
    assert_eq!(
        run_state("completed", Some("new_thing")),
        RunState::InProgress
    );
}

#[test]
fn a_repository_not_on_github_is_refused_before_gh_runs() {
    let fake = Fake::new();
    let repo = fake.sandbox.repo("local");
    let err = fake
        .github()
        .list_pull_requests(&repo, PullRequestStates::Open, 5)
        .unwrap_err();
    assert!(matches!(err, Error::Conflict(_)), "{err:?}");
    assert!(fake.log().is_empty());
}

/// What `gh` 2.97.0 answered for a real private repository on 2026-11-29
/// (scrubbed: texts, names and paths replaced): a merged pull request with
/// no checks and no review, and a push run.
#[test]
fn the_shapes_github_gave_on_a_real_repository_parse() {
    let (fake, repo) = fake();
    let merged = json!({"additions": 1985, "author": {"id": "U_1", "is_bot": false, "login": "someone",
        "name": "Some One"}, "baseRefName": "main", "body": "(scrubbed)", "comments": [], "deletions": 406,
        "files": [{"path": "src/page.astro", "additions": 12, "deletions": 0, "changeType": "MODIFIED"}],
        "headRefName": "pages-copy-refresh", "isCrossRepository": false, "isDraft": false, "number": 4,
        "reviewDecision": "", "reviewRequests": [], "reviews": [], "state": "MERGED",
        "statusCheckRollup": [], "title": "(scrubbed)", "updatedAt": "2026-10-25T11:02:17Z",
        "url": "https://github.com/acme/site/pull/4"});
    fake.set("out-pr-view", merged.to_string());
    let detail = fake.github().pull_request_detail(&repo, 4).unwrap();
    let pull = &detail.pull_request;
    assert_eq!(
        (pull.state, pull.checks, pull.review),
        (
            PullRequestState::Merged,
            CheckState::None,
            ReviewState::None
        )
    );
    assert_eq!(pull.branch.as_deref(), Some("pages-copy-refresh"));
    assert!(detail.checks.is_empty() && detail.reviews.is_empty());
    fake.set("out-pr-list", json!([merged]).to_string());
    let listed = fake
        .github()
        .list_pull_requests(&repo, PullRequestStates::All, 50)
        .unwrap();
    assert_eq!(listed[0].number, 4);

    let run = json!([{"conclusion": "success", "databaseId": 40_187_201_681_u64, "displayTitle": "(scrubbed)",
        "event": "push", "headBranch": "main", "headSha": "33583f1e475d5ae570771a358981b23114ed611e",
        "status": "completed", "updatedAt": "2026-10-25T11:03:51Z",
        "url": "https://github.com/acme/site/actions/runs/40187201681", "workflowName": "deploy"}]);
    fake.set("out-run-list", run.to_string());
    let runs = fake.github().list_runs(&repo, 30).unwrap();
    assert_eq!(
        (runs[0].state, runs[0].event.as_str()),
        (RunState::Success, "push")
    );
}

/// The shape `gh api graphql` answered on 2026-12-15 for a public pull request with a Copilot
/// review (its author is `copilot-pull-request-reviewer`); the values are made up.
fn threads_answer(nodes: Value) -> String {
    json!({"data": {"repository": {"pullRequest": {"reviewThreads": {"nodes": nodes}}}}})
        .to_string()
}

#[test]
fn missing_pulls_keep_available_answers_but_propagate_rate_limits() {
    let (fake, repo) = fake();
    let merged = pull(json!({
        "state":"MERGED", "statusCheckRollup":null, "check":{"state":"SUCCESS"}
    }));
    fake.set(
        "out-api-graphql",
        json!({
            "data":{"repository":{"p12":merged, "p5":null}},
            "errors":[{"type":"NOT_FOUND"}]
        })
        .to_string(),
    );
    fake.set("code-api-graphql", "1");
    let pulls = fake
        .github()
        .pull_requests_by_number(&repo, &[5, 12])
        .unwrap();
    assert_eq!(pulls.len(), 1);
    assert_eq!(pulls[0].number, 12);
    assert_eq!(pulls[0].state, PullRequestState::Merged);
    assert_eq!(pulls[0].checks, CheckState::Passing);
    let args = fake.args("api-graphql");
    assert!(args[3].contains("p5:pullRequest(number:5)"));
    assert!(args[3].contains("p12:pullRequest(number:12)"));
    fake.set(
        "out-api-graphql",
        r#"{"data":{"repository":{}},"errors":[{"type":"RATE_LIMITED"}]}"#,
    );
    fake.set("err-api-graphql", "API rate limit exceeded");
    let error = fake
        .github()
        .pull_requests_by_number(&repo, &[5, 12])
        .unwrap_err();
    assert!(error.to_string().contains("rate limit"));
}

#[test]
fn review_threads_are_read_with_one_graphql_call_and_name_their_review() {
    let (fake, repo) = fake();
    let comment = |body: &str| {
        json!({"author": {"login": "copilot-pull-request-reviewer"}, "body": body,
               "createdAt": "2026-12-15T14:43:25Z",
               "url": "https://github.com/acme/api/pull/12#discussion_r1",
               "pullRequestReview": {"id": "PRR_kwDOA"}})
    };
    fake.set(
        "out-api-graphql",
        threads_answer(json!([
            {"isResolved": false, "isOutdated": false, "path": "pkg/cmd/lister.go", "line": 23,
             "comments": {"nodes": [comment("Cover the other triggers"),
                                    {"author": null, "body": "Done", "createdAt": "2026-12-15T15:00:00Z",
                                     "url": "http://insecure.example/x", "pullRequestReview": null}]}},
            {"isResolved": true, "isOutdated": true, "path": "README.md", "line": null,
             "comments": {"nodes": []}},
        ])),
    );
    let threads = fake.github().review_threads(&repo, 12).unwrap();
    assert_eq!(threads.len(), 2);
    let first = &threads[0];
    assert_eq!(first.path, "pkg/cmd/lister.go");
    assert_eq!(first.line, Some(23));
    assert!(!first.resolved && !first.outdated);
    assert_eq!(first.review_id.as_deref(), Some("PRR_kwDOA"));
    assert_eq!(first.comments.len(), 2);
    assert_eq!(
        first.comments[0].author.as_deref(),
        Some("copilot-pull-request-reviewer")
    );
    assert_eq!(first.comments[1].author, None);
    // Only an `https` link is kept.
    assert!(first.comments[0].url.is_some() && first.comments[1].url.is_none());
    assert!(threads[1].resolved && threads[1].outdated && threads[1].line.is_none());
    assert_eq!(threads[1].review_id, None);

    let args = fake.args("api-graphql");
    assert_eq!(&args[..3], ["api", "graphql", "-f"]);
    assert!(
        args[3].starts_with("query=query($owner: String!"),
        "{args:?}"
    );
    assert_eq!(
        &args[4..],
        [
            "-F",
            "owner={owner}",
            "-F",
            "name={repo}",
            "-F",
            "number=12"
        ]
    );
}

#[test]
fn review_threads_and_their_comments_are_capped_and_a_long_body_is_cut() {
    let (fake, repo) = fake();
    let comment = |body: String| json!({"author": {"login": "a"}, "body": body, "createdAt": "2026-12-15T14:43:25Z"});
    let long = "é".repeat(calin_proto::MAX_COMMENT_CHARS + 10);
    let many: Vec<Value> = (0..60).map(|_| comment("x".into())).collect();
    let thread = |comments: Vec<Value>| {
        json!({"isResolved": false, "isOutdated": false, "path": "a.rs", "line": 1,
               "comments": {"nodes": comments}})
    };
    let mut nodes = vec![thread(vec![comment(long)]), thread(many)];
    nodes.extend((0..120).map(|_| thread(Vec::new())));
    fake.set("out-api-graphql", threads_answer(Value::Array(nodes)));
    let threads = fake.github().review_threads(&repo, 12).unwrap();
    assert_eq!(threads.len(), 100);
    assert_eq!(
        threads[0].comments[0].body.chars().count(),
        calin_proto::MAX_COMMENT_CHARS
    );
    assert_eq!(threads[1].comments.len(), 50);
}

#[test]
fn review_threads_of_a_missing_pull_request_or_a_failed_call_are_errors() {
    let (fake, repo) = fake();
    fake.set(
        "out-api-graphql",
        json!({"data": {"repository": {"pullRequest": null}}}).to_string(),
    );
    let err = fake.github().review_threads(&repo, 99).unwrap_err();
    assert!(matches!(err, Error::NotFound(_)), "{err:?}");
    fake.set("code-api-graphql", "1");
    fake.set("err-api-graphql", "HTTP 502: Bad Gateway");
    let err = fake.github().review_threads(&repo, 12).unwrap_err();
    assert!(err.to_string().contains("502"), "{err}");
}
