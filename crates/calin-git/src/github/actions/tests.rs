use calin_proto::{IssueState, MergeMethod};
use serde_json::json;

use super::super::tests::Fake;
use super::*;
use crate::error::Error;
use crate::testing::git;

fn fake() -> (Fake, std::path::PathBuf) {
    let fake = Fake::new();
    let repo = fake.sandbox.repo("api");
    git(
        &repo,
        &["remote", "add", "origin", "https://github.com/acme/api.git"],
    );
    (fake, repo)
}

// The golden argument lists below were checked against `gh <command> --help` of
// the installed gh 2.97.0 (2026-11-29): `pr comment`, `issue comment`
// (`-F/--body-file`, `-` for standard input), `pr ready`, `pr edit
// --add-reviewer` (a login, or `org/team`), `issue close|reopen`, `run rerun
// --failed`, `pr merge --merge|--squash|--rebase --match-head-commit SHA`.
// No real write was made; what GitHub answers to them is not verified.
#[test]
fn each_action_is_the_one_gh_command_with_nothing_more() {
    let (fake, repo) = fake();
    let github = fake.github();
    github
        .comment(&repo, true, 7, "Looks \"good\"\n- `x`")
        .unwrap();
    assert_eq!(
        fake.args("pr-comment"),
        ["pr", "comment", "7", "--body-file=-"]
    );
    assert_eq!(fake.read("stdin-pr-comment"), "Looks \"good\"\n- `x`");
    github.comment(&repo, false, 4, "Thanks").unwrap();
    assert_eq!(
        fake.args("issue-comment"),
        ["issue", "comment", "4", "--body-file=-"]
    );

    github.mark_ready(&repo, 7).unwrap();
    assert_eq!(fake.args("pr-ready"), ["pr", "ready", "7"]);
    github.request_review(&repo, 7, "-octocat").unwrap();
    // `--flag=value`: a login that starts with a hyphen stays a login.
    assert_eq!(
        fake.args("pr-edit"),
        ["pr", "edit", "7", "--add-reviewer=-octocat"]
    );
    github
        .request_review(&repo, 7, calin_proto::COPILOT_REVIEWER)
        .unwrap();
    // `gh` 2.97.0 (`pr edit --help`): "Use "@copilot" to request review from Copilot."
    assert_eq!(
        fake.args("pr-edit")[4..],
        ["pr", "edit", "7", "--add-reviewer=@copilot"]
    );
    github
        .set_issue_state(&repo, 4, IssueState::Closed)
        .unwrap();
    github.set_issue_state(&repo, 4, IssueState::Open).unwrap();
    assert_eq!(fake.args("issue-close"), ["issue", "close", "4"]);
    assert_eq!(fake.args("issue-reopen"), ["issue", "reopen", "4"]);
    github.rerun_failed(&repo, 46_092_121_856).unwrap();
    assert_eq!(
        fake.args("run-rerun"),
        ["run", "rerun", "46092121856", "--failed"]
    );
}

#[test]
fn a_merge_keeps_the_branch_never_forces_and_names_its_head() {
    const SHA: &str = "0123456789abcdef0123456789abcdef01234567";
    let (fake, repo) = fake();
    for (method, flag) in [
        (MergeMethod::Merge, "--merge"),
        (MergeMethod::Squash, "--squash"),
        (MergeMethod::Rebase, "--rebase"),
    ] {
        std::fs::remove_file(fake.bin.with_file_name("args-pr-merge")).ok();
        fake.github().merge(&repo, 7, method, SHA).unwrap();
        let args = fake.args("pr-merge");
        let head = format!("--match-head-commit={SHA}");
        assert_eq!(args, ["pr", "merge", "7", flag, head.as_str()]);
        for never in ["--delete-branch", "-d", "--admin", "--auto"] {
            assert!(!args.iter().any(|arg| arg == never), "{args:?}");
        }
    }
    fake.set("code-pr-merge", "1");
    fake.set(
        "err-pr-merge",
        "Pull request is not mergeable: the base branch policy prohibits the merge",
    );
    let err = fake
        .github()
        .merge(&repo, 7, MergeMethod::Squash, SHA)
        .unwrap_err();
    assert!(err.to_string().contains("not mergeable"), "{err}");
}

#[test]
fn the_failed_jobs_and_the_end_of_their_log_are_read() {
    let (fake, repo) = fake();
    // As GitHub answered for a real run on 2026-11-29, trimmed.
    let jobs = json!({"jobs": [
        {"completedAt": "2026-11-28T01:15:07Z", "conclusion": "failure", "databaseId": 140_815_203_377_u64,
         "name": "no-response / noResponse", "startedAt": "2026-11-28T01:14:50Z", "status": "completed",
         "steps": [], "url": "https://github.com/acme/api/actions/runs/1/job/2"},
        {"conclusion": "skipped", "name": "stale", "status": "completed", "url": "https://x"},
        {"conclusion": "", "name": "queued one", "status": "queued", "url": null}
    ]});
    fake.set("out-run-view", jobs.to_string());
    let failed = fake.github().failed_jobs(&repo, 1).unwrap();
    assert_eq!(
        failed,
        [FailedJob {
            name: "no-response / noResponse".into(),
            url: Some("https://github.com/acme/api/actions/runs/1/job/2".into()),
        }]
    );
    assert_eq!(fake.args("run-view"), ["run", "view", "1", "--json=jobs"]);

    let log: String = (1..=200)
        .map(|n| format!("no-response / noResponse\tRun\t2026-11-28T01:15:07Z line {n}\n"))
        .collect();
    fake.set("out-run-view", &log);
    let tail_text = fake.github().failed_log_tail(&repo, 1).unwrap();
    assert!(tail_text.ends_with("line 200"), "{tail_text}");
    assert!(tail_text.lines().count() <= LOG_TAIL_LINES);
    assert!(!tail_text.contains("line 120\n"));
}

#[test]
fn a_tail_is_cut_at_a_character() {
    assert_eq!(tail("a\nb\nc", 2, 100), "b\nc");
    assert_eq!(tail("ééé", 5, 3), "é");
    assert_eq!(tail("", 5, 3), "");
}

#[test]
fn nothing_is_run_for_a_repository_not_on_github() {
    let fake = Fake::new();
    let repo = fake.sandbox.repo("local");
    let err = fake.github().mark_ready(&repo, 1).unwrap_err();
    assert!(matches!(err, Error::Conflict(_)), "{err:?}");
    assert!(fake.log().is_empty());
}
