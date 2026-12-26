//! What GitHub says in dry run: made-up pull requests, checks and CI runs
//! that agree with each other and with the sample issues (`issues.rs`), plus
//! the made-up pull requests the dry run's own ships recorded. Nothing here
//! reaches a network.

use calin_proto::{
    ChangedPath, CheckState, ChoiceColor, CiCheck, CiRun, IssueChoice, IssueDetail, IssueSprint,
    IssueState, IssueStateReason, ProjectBoard, ProjectItem, ProjectStatus, PullRequestDetail,
    PullRequestDiff, PullRequestState, Repo, ReviewState, ReviewThread, RunState, WorkComment,
    WorkKind, WorkPullRequest, WorkRef, WorkReview, WorkReviewState,
};

use std::collections::{HashMap, HashSet};
use std::sync::{Mutex, MutexGuard, PoisonError};

use calin_git::{
    FailedJob, ProjectFields, PullRequestItem, issue_references, parse_pull_request_diff,
};

use crate::store::RecordedPullRequest;

/// Where the made-up items pretend to be. `.invalid` never resolves.
pub(crate) const SAMPLE_ROOT: &str = "https://example.invalid/";
pub(crate) const SAMPLE_AUTHOR: &str = "sample-user";
pub(super) const ATTACHMENT: &[u8] = br##"<?xml version="1.0"?>
<svg xmlns="http://www.w3.org/2000/svg" width="240" height="80">
<style>text { fill: white; font: 16px sans-serif }</style>
<rect width="240" height="80" fill="#304860"/>
<text x="20" y="46">Sample attachment</text></svg>"##;
const SAMPLE_OWNER: &str = "sample-org";
/// 2026-01-15T09:00:00Z, and a day apart from there: fixed, so samples never change.
pub(crate) const SAMPLE_TIME: i64 = 1_768_467_600_000;
pub(crate) const DAY_MS: i64 = 24 * 60 * 60 * 1000;

/// One made-up pull request, and what its checks say.
struct Sample {
    number: u32,
    title: &'static str,
    state: PullRequestState,
    branch: &'static str,
    review: ReviewState,
    /// Each check's name and state.
    checks: &'static [(&'static str, RunState)],
    body: &'static str,
    /// The one file it changes, with the lines added and removed.
    file: (&'static str, u32, u32),
    /// Copilot has reviewed it, with a body and two threads (`copilot_feedback`).
    copilot_reviewed: bool,
}

const SAMPLES: [Sample; 3] = [
    Sample {
        number: 5,
        title: "Sample pull request: bump the dependencies",
        state: PullRequestState::Open,
        branch: "sample/bump-dependencies",
        review: ReviewState::None,
        checks: &[
            ("ci / test", RunState::Failure),
            ("ci / lint", RunState::Success),
        ],
        // A description as people write them, so the preview shows its Markdown.
        body: "## Why\n\nBumps every dependency to its newest version.\n\n\
               ## What\n\n- [x] `Cargo.lock` regenerated\n- [x] The **breaking** change of `serde_yaml` handled\n\
               - [ ] Release notes\n\n| Crate | From | To |\n| --- | --- | --- |\n| tokio | 1.40 | 1.42 |\n\
               | axum | 0.7 | 0.8 |\n\n```sh\ncargo update && cargo test\n```\n\n\
               > Out of scope: the web dependencies.",
        file: ("Cargo.lock", 214, 187),
        copilot_reviewed: true,
    },
    Sample {
        number: 6,
        title: "Sample pull request: add a dark theme",
        state: PullRequestState::Draft,
        branch: "sample/dark-theme",
        review: ReviewState::None,
        checks: &[
            ("ci / test", RunState::InProgress),
            ("ci / lint", RunState::Success),
        ],
        body: "Follows the system setting.\n\nCloses #3",
        file: ("src/theme.css", 342, 25),
        copilot_reviewed: false,
    },
    Sample {
        number: 7,
        title: "Sample pull request: fix the README typo",
        state: PullRequestState::Merged,
        branch: "sample/readme-typo",
        review: ReviewState::Approved,
        checks: &[
            ("ci / test", RunState::Success),
            ("ci / lint", RunState::Success),
        ],
        body: "\"teh\" should read \"the\".\n\nCloses #1",
        file: ("README.md", 1, 1),
        copilot_reviewed: false,
    },
];

fn sample_url(repo: &Repo, what: &str, number: u64) -> String {
    format!("{SAMPLE_ROOT}{}/{what}/{number}", repo.name)
}

/// The made-up `owner/repo` of a repo's samples.
pub(super) fn sample_repository(repo: &Repo) -> String {
    format!("{SAMPLE_OWNER}/{}", repo.name)
}

/// The lines a pull request a dry-run ship recorded pretends to change:
/// fixed per number, so the list and the page agree.
fn recorded_lines(number: u32) -> (u32, u32) {
    (12 + number * 37 % 300, 3 + number * 11 % 60)
}

/// The combined state of a list of checks, as GitHub rolls them up.
fn rolled_up(checks: &[(&str, RunState)]) -> CheckState {
    if checks.iter().any(|(_, state)| *state == RunState::Failure) {
        CheckState::Failing
    } else if checks
        .iter()
        .any(|(_, state)| matches!(state, RunState::Queued | RunState::InProgress))
    {
        CheckState::Pending
    } else if checks.is_empty() {
        CheckState::None
    } else {
        CheckState::Passing
    }
}

fn summary(repo: &Repo, sample: &Sample) -> WorkPullRequest {
    WorkPullRequest {
        repo_id: repo.id.clone(),
        number: sample.number,
        title: sample.title.to_owned(),
        state: sample.state,
        author: Some(SAMPLE_AUTHOR.to_owned()),
        created_at: Some(SAMPLE_TIME + i64::from(sample.number) * DAY_MS - DAY_MS),
        assignees: Some(vec![SAMPLE_AUTHOR.to_owned()]),
        labels: Some(vec![
            (if sample.number.is_multiple_of(2) {
                "bug"
            } else {
                "enhancement"
            })
            .to_owned(),
        ]),
        updated_at: SAMPLE_TIME + i64::from(sample.number) * DAY_MS,
        url: sample_url(repo, "pull", u64::from(sample.number)),
        branch: Some(sample.branch.to_owned()),
        base: Some("main".to_owned()),
        head_sha: Some(head_sha(sample.number)),
        checks: rolled_up(sample.checks),
        review: sample.review,
        sessions: Vec::new(),
        repository: Some(sample_repository(repo)),
        additions: Some(sample.file.1),
        deletions: Some(sample.file.2),
        // Read from its description as a real one is: "Closes #3" names a sample issue.
        issues: Some(issue_references(
            Some(&sample_repository(repo)),
            sample.number,
            Vec::new(),
            sample.title,
            sample.body,
        ))
        .filter(|issues| !issues.is_empty()),
        unread: None,
    }
}

fn recorded_summary(repo: &Repo, recorded: &RecordedPullRequest) -> WorkPullRequest {
    let pull_request = &recorded.pull_request;
    let (additions, deletions) = recorded_lines(pull_request.number);
    WorkPullRequest {
        repo_id: repo.id.clone(),
        number: pull_request.number,
        title: pull_request.title.clone(),
        state: pull_request.state,
        author: None,
        created_at: None,
        assignees: None,
        labels: None,
        updated_at: pull_request.updated_at,
        url: pull_request.url.clone(),
        branch: recorded.branch.clone(),
        base: Some("main".to_owned()),
        // Set by the overlay when the dry run merges it: its branch's tip then.
        head_sha: None,
        checks: pull_request.checks,
        review: pull_request.review,
        sessions: Vec::new(),
        repository: Some(sample_repository(repo)),
        additions: Some(additions),
        deletions: Some(deletions),
        issues: None,
        unread: None,
    }
}

/// The repo's made-up pull requests: those the dry run's ships recorded,
/// then the samples whose numbers they did not take.
pub(crate) fn pull_requests(repo: &Repo, recorded: &[RecordedPullRequest]) -> Vec<WorkPullRequest> {
    let mut pulls: Vec<WorkPullRequest> = recorded
        .iter()
        .map(|one| recorded_summary(repo, one))
        .collect();
    for sample in &SAMPLES {
        if !pulls.iter().any(|pull| pull.number == sample.number) {
            pulls.push(summary(repo, sample));
        }
    }
    pulls
}

/// A Copilot review with a body, and its two threads: one open and one resolved. Copilot's
/// login is the one GitHub gives its reviews (`copilot-pull-request-reviewer`).
fn copilot_feedback(at: i64) -> (WorkReview, Vec<ReviewThread>) {
    const REVIEW_ID: &str = "PRR_sample_copilot";
    const AUTHOR: &str = "copilot-pull-request-reviewer";
    let comment = |body: &str| WorkComment {
        author: Some(AUTHOR.to_owned()),
        body: body.to_owned(),
        created_at: at,
        url: None,
    };
    let review = WorkReview {
        author: Some(AUTHOR.to_owned()),
        state: WorkReviewState::Commented,
        body: "## Pull request overview\n\nBumps the dependencies. **Two** things to look at:\n\n\
               - a pinned version that `cargo update` moved\n- a lockfile entry with no user"
            .to_owned(),
        submitted_at: Some(at),
        id: Some(REVIEW_ID.to_owned()),
    };
    let threads = vec![
        ReviewThread {
            path: "crates/calin-server/src/some/very/long/path/to/a/handler/that/keeps/going.rs"
                .to_owned(),
            line: Some(42),
            resolved: false,
            outdated: false,
            review_id: Some(REVIEW_ID.to_owned()),
            comments: vec![
                comment(
                    "This `unwrap` can panic when the request has no body:\n\n```rust\nlet body = request.body().unwrap();\n```",
                ),
                comment("Return a 400 instead."),
            ],
        },
        ReviewThread {
            path: "Cargo.toml".to_owned(),
            line: Some(7),
            resolved: true,
            outdated: false,
            review_id: Some(REVIEW_ID.to_owned()),
            comments: vec![comment("The version is pinned: is that on purpose?")],
        },
    ];
    (review, threads)
}

/// One of them in full. `None` when the repo has no such number.
pub(crate) fn pull_request_detail(
    repo: &Repo,
    recorded: &[RecordedPullRequest],
    number: u32,
) -> Option<PullRequestDetail> {
    if let Some(one) = recorded
        .iter()
        .find(|one| one.pull_request.number == number)
    {
        let (additions, deletions) = recorded_lines(number);
        return Some(PullRequestDetail {
            pull_request: recorded_summary(repo, one),
            body: "(Opened by a Calin session in dry run: nothing was pushed.)".to_owned(),
            comments: Vec::new(),
            reviews: Vec::new(),
            review_requests: Vec::new(),
            review_threads: Vec::new(),
            review_threads_problem: None,
            checks: Vec::new(),
            files: Vec::new(),
            additions,
            deletions,
            head_sha: Some(head_sha(number)),
            allowed_merge_methods: ALL_METHODS.to_vec(),
        });
    }
    let sample = SAMPLES.iter().find(|sample| sample.number == number)?;
    let pull_request = summary(repo, sample);
    let at = pull_request.updated_at;
    let mut reviews = match sample.review {
        ReviewState::Approved => vec![WorkReview {
            author: Some("sample-reviewer".to_owned()),
            state: WorkReviewState::Approved,
            body: "Looks good.".to_owned(),
            submitted_at: Some(at),
            id: None,
        }],
        _ => Vec::new(),
    };
    let mut review_threads = Vec::new();
    if sample.copilot_reviewed {
        let (review, threads) = copilot_feedback(at);
        reviews.push(review);
        review_threads = threads;
    }
    Some(PullRequestDetail {
        body: format!(
            "{}\n\n(A made-up pull request: Calin runs in dry run.)",
            sample.body
        ),
        comments: vec![WorkComment {
            author: Some(SAMPLE_AUTHOR.to_owned()),
            body: "Ready for a look when **CI** is green.".to_owned(),
            created_at: at,
            url: None,
        }],
        reviews,
        review_requests: if sample.state.is_open() {
            vec!["sample-reviewer".to_owned()]
        } else {
            Vec::new()
        },
        review_threads,
        review_threads_problem: None,
        checks: checks(repo, sample),
        files: vec![ChangedPath {
            path: sample.file.0.to_owned(),
            additions: sample.file.1,
            deletions: sample.file.2,
        }],
        additions: sample.file.1,
        deletions: sample.file.2,
        head_sha: Some(head_sha(number)),
        allowed_merge_methods: ALL_METHODS.to_vec(),
        pull_request,
    })
}

/// What every made-up pull request changes in its diff: a file modified (one long line, to
/// scroll), one added and one deleted, in the shape `gh pr diff` prints.
const SAMPLE_PATCH: &str = "\
diff --git a/src/greeting.rs b/src/greeting.rs
index 3f2a9c1..8b7d4e0 100644
--- a/src/greeting.rs
+++ b/src/greeting.rs
@@ -1,7 +1,8 @@
 /// Says hello.
-pub fn greet(name: &str) -> String {
-    format!(\"Hello, {name}\")
+pub fn greet(name: &str, shout: bool) -> String {
+    let text = format!(\"Hello, {name}! Welcome to the sample repository, where every pull request is made up and nothing is ever sent to GitHub.\");
+    if shout { text.to_uppercase() } else { text }
 }

 #[cfg(test)]
 mod tests {
diff --git a/docs/notes.md b/docs/notes.md
new file mode 100644
index 0000000..5d1e7a2
--- /dev/null
+++ b/docs/notes.md
@@ -0,0 +1,3 @@
+# Notes
+
+The greeting can shout now.
diff --git a/src/legacy.rs b/src/legacy.rs
deleted file mode 100644
index 9c0b1f4..0000000
--- a/src/legacy.rs
+++ /dev/null
@@ -1,2 +0,0 @@
-// Replaced by greeting.rs.
-pub fn old() {}
";

/// The diff of a made-up pull request: the same three files for each, read like a real one.
/// `None` when the repo has no such number.
pub(crate) fn pull_request_diff(
    recorded: &[RecordedPullRequest],
    number: u32,
) -> Option<PullRequestDiff> {
    let known = recorded.iter().any(|one| one.pull_request.number == number)
        || SAMPLES.iter().any(|sample| sample.number == number);
    known.then(|| parse_pull_request_diff(SAMPLE_PATCH))
}

/// A made-up pull request's head commit: a full commit id, fixed per number.
/// Dry run's made-up repos allow every merge method (GitHub work spec, section 3).
const ALL_METHODS: [calin_proto::MergeMethod; 3] = [
    calin_proto::MergeMethod::Merge,
    calin_proto::MergeMethod::Squash,
    calin_proto::MergeMethod::Rebase,
];

fn head_sha(number: u32) -> String {
    format!("{:040x}", 0xca11_0000_u64 + u64::from(number))
}

/// The id of a sample's run: fixed, so a link to it never changes.
fn run_id(number: u32) -> u64 {
    9000 + u64::from(number)
}

fn checks(repo: &Repo, sample: &Sample) -> Vec<CiCheck> {
    sample
        .checks
        .iter()
        .map(|(name, state)| CiCheck {
            name: (*name).to_owned(),
            workflow: Some("CI".to_owned()),
            state: *state,
            url: Some(sample_url(repo, "actions/runs", run_id(sample.number))),
        })
        .collect()
}

/// One run per sample pull request, its state the worst of its checks, and
/// one on `main` that passed.
pub(crate) fn runs(repo: &Repo, pulls: &[WorkPullRequest]) -> Vec<CiRun> {
    let mut runs: Vec<CiRun> = SAMPLES
        .iter()
        .filter(|sample| {
            pulls
                .iter()
                .any(|pull| pull.branch.as_deref() == Some(sample.branch))
        })
        .map(|sample| {
            let state = match rolled_up(sample.checks) {
                CheckState::Failing => RunState::Failure,
                CheckState::Pending => RunState::InProgress,
                _ => RunState::Success,
            };
            CiRun {
                repo_id: repo.id.clone(),
                id: run_id(sample.number),
                workflow: "CI".to_owned(),
                title: sample.title.to_owned(),
                branch: Some(sample.branch.to_owned()),
                sha: format!("{:07x}", run_id(sample.number)),
                event: "pull_request".to_owned(),
                state,
                url: sample_url(repo, "actions/runs", run_id(sample.number)),
                updated_at: SAMPLE_TIME + i64::from(sample.number) * DAY_MS,
                pull_request: None,
                sessions: Vec::new(),
            }
        })
        .collect();
    runs.push(CiRun {
        repo_id: repo.id.clone(),
        id: run_id(0),
        workflow: "CI".to_owned(),
        title: "Sample run on main".to_owned(),
        branch: Some("main".to_owned()),
        sha: format!("{:07x}", run_id(0)),
        event: "push".to_owned(),
        state: RunState::Success,
        url: sample_url(repo, "actions/runs", run_id(0)),
        updated_at: SAMPLE_TIME,
        pull_request: None,
        sessions: Vec::new(),
    });
    runs
}

/// The open samples, as an automation's trigger sees them.
pub(crate) fn open_items(repo: &str) -> Vec<PullRequestItem> {
    SAMPLES
        .iter()
        .filter(|sample| sample.state.is_open())
        .map(|sample| PullRequestItem {
            number: sample.number,
            title: sample.title.to_owned(),
            body: format!(
                "{}

(A made-up pull request: Calin runs in dry run.)",
                sample.body
            ),
            url: format!("{SAMPLE_ROOT}{repo}/pull/{}", sample.number),
            author: Some(SAMPLE_AUTHOR.to_owned()),
            updated_at: SAMPLE_TIME + i64::from(sample.number) * DAY_MS,
            branch: Some(sample.branch.to_owned()),
        })
        .collect()
}

/// What the user did to the made-up items in dry run, so that the samples
/// show it: comments, a draft marked ready, a merge, an issue closed or
/// reopened, reviewers asked, runs started again. Kept in memory only.
#[derive(Default)]
pub(crate) struct Overlay(Mutex<OverlayState>);

#[derive(Default)]
struct OverlayState {
    items: HashMap<(String, WorkKind, u32), Change>,
    reruns: HashSet<(String, u64)>,
    /// Project item id to the status it was moved to.
    moved: HashMap<String, String>,
    /// Items added to the project, with their URLs.
    added: Vec<(WorkRef, String)>,
}

#[derive(Clone, Default)]
pub(crate) struct Change {
    pub comments: Vec<WorkComment>,
    pub pull_state: Option<PullRequestState>,
    /// The head a dry-run merge took: the branch's tip in the clone then.
    pub head_sha: Option<String>,
    pub issue_state: Option<IssueState>,
    pub reviewers: Vec<String>,
}

impl Overlay {
    fn state(&self) -> MutexGuard<'_, OverlayState> {
        // Each critical section is one read or one change of the maps.
        self.0.lock().unwrap_or_else(PoisonError::into_inner)
    }

    pub(crate) fn change(
        &self,
        repo_id: &str,
        kind: WorkKind,
        number: u32,
        edit: impl FnOnce(&mut Change),
    ) {
        let key = (repo_id.to_owned(), kind, number);
        edit(self.state().items.entry(key).or_default());
    }

    fn get(&self, repo_id: &str, kind: WorkKind, number: u32) -> Option<Change> {
        let key = (repo_id.to_owned(), kind, number);
        self.state().items.get(&key).cloned()
    }

    pub(crate) fn rerun(&self, repo_id: &str, run_id: u64) {
        self.state().reruns.insert((repo_id.to_owned(), run_id));
    }

    pub(crate) fn on_pull(&self, pull: &mut WorkPullRequest) {
        let change = self.get(&pull.repo_id, WorkKind::PullRequest, pull.number);
        if let Some(change) = change {
            if let Some(state) = change.pull_state {
                pull.state = state;
            }
            if let Some(head) = change.head_sha {
                pull.head_sha = Some(head);
            }
        }
    }

    pub(crate) fn on_detail(&self, detail: &mut PullRequestDetail) {
        self.on_pull(&mut detail.pull_request);
        let pull = &detail.pull_request;
        if let Some(change) = self.get(&pull.repo_id, WorkKind::PullRequest, pull.number) {
            detail.comments.extend(change.comments);
            for reviewer in change.reviewers {
                if !detail.review_requests.contains(&reviewer) {
                    detail.review_requests.push(reviewer);
                }
            }
        }
    }

    pub(crate) fn on_issue(&self, repo_id: &str, detail: &mut IssueDetail) {
        if let Some(change) = self.get(repo_id, WorkKind::Issue, detail.issue.number) {
            if let Some(state) = change.issue_state {
                detail.issue.state = state;
                // Calin closes without `--reason`, which GitHub takes as completed.
                detail.issue.state_reason =
                    (state == IssueState::Closed).then_some(IssueStateReason::Completed);
            }
            detail.comments.extend(change.comments);
        }
    }

    pub(crate) fn on_run(&self, run: &mut CiRun) {
        if self.state().reruns.contains(&(run.repo_id.clone(), run.id)) {
            run.state = RunState::Queued;
        }
    }
}

/// The failed jobs of a sample run, and the end of their log.
pub(crate) fn failed_jobs(repo: &Repo, run: u64) -> Vec<FailedJob> {
    SAMPLES
        .iter()
        .filter(|sample| run_id(sample.number) == run)
        .flat_map(|sample| sample.checks.iter())
        .filter(|(_, state)| *state == RunState::Failure)
        .map(|(name, _)| FailedJob {
            name: (*name).to_owned(),
            url: Some(sample_url(repo, "actions/runs", run)),
        })
        .collect()
}

pub(crate) fn failed_log(jobs: &[FailedJob]) -> String {
    jobs.iter()
        .map(|job| {
            let name = &job.name;
            format!(
                "{name}\tRun tests\t2026-01-20T09:00:00Z test parser::tests::bumps ... FAILED\n\
                 {name}\tRun tests\t2026-01-20T09:00:01Z thread 'parser::tests::bumps' panicked: \
                 expected 2, got 3\n{name}\tRun tests\t2026-01-20T09:00:01Z error: test failed"
            )
        })
        .collect::<Vec<_>>()
        .join("\n")
}

/// The made-up status, sprint and priority of a sample issue in a dry run's project: every third issue
/// has neither, so that a sort by them shows the empty ones last.
pub(crate) fn issue_fields(number: u32) -> ProjectFields {
    let at = number % 3;
    if at == 0 {
        return ProjectFields::default();
    }
    ProjectFields {
        sprint: Some(IssueSprint {
            title: format!("Sprint {}", 24 + at),
            start_date: ["2026-12-07", "2026-12-21"][at as usize - 1].to_owned(),
        }),
        priority: Some(IssueChoice {
            name: ["High", "Low"][at as usize - 1].to_owned(),
            rank: Some(at - 1),
            color: Some([ChoiceColor::Red, ChoiceColor::Green][at as usize - 1]),
        }),
        // Of the sample board's columns, "In progress" and "In review".
        status: Some(IssueChoice {
            name: ["In progress", "In review"][at as usize - 1].to_owned(),
            rank: Some(at),
            color: Some([ChoiceColor::Yellow, ChoiceColor::Purple][at as usize - 1]),
        }),
    }
}

/// The made-up project of a dry run: four columns, and items for the first
/// available repo's sample issues and pull requests.
pub(crate) fn project(repos: &[Repo]) -> ProjectBoard {
    let statuses: Vec<ProjectStatus> = ["Todo", "In progress", "In review", "Done"]
        .iter()
        .enumerate()
        .map(|(at, name)| ProjectStatus {
            id: format!("sample-status-{at}"),
            name: (*name).to_owned(),
        })
        .collect();
    let mut items = Vec::new();
    if let Some(repo) = repos
        .iter()
        .find(|repo| repo.available && !repo.path.is_empty())
    {
        let item = |kind: WorkKind, number: u32, title: &str, status: usize| ProjectItem {
            id: format!("sample-item-{}-{number}", kind_word(kind)),
            title: title.to_owned(),
            status_id: Some(format!("sample-status-{status}")),
            kind: Some(kind),
            repository: None,
            repo_id: Some(repo.id.clone()),
            number: Some(number),
            url: Some(format!(
                "{SAMPLE_ROOT}{}/{}/{number}",
                repo.name,
                path_word(kind)
            )),
            sessions: Vec::new(),
        };
        items = vec![
            item(
                WorkKind::Issue,
                4,
                "Sample issue: the login button does nothing on small screens",
                0,
            ),
            item(
                WorkKind::Issue,
                2,
                "Sample issue: document the release steps",
                0,
            ),
            item(
                WorkKind::PullRequest,
                6,
                "Sample pull request: add a dark theme",
                1,
            ),
            item(
                WorkKind::PullRequest,
                5,
                "Sample pull request: bump the dependencies",
                2,
            ),
            item(
                WorkKind::PullRequest,
                7,
                "Sample pull request: fix the README typo",
                3,
            ),
        ];
    }
    ProjectBoard {
        title: "Sample project".to_owned(),
        url: format!("{SAMPLE_ROOT}projects/1"),
        statuses,
        items,
    }
}

fn kind_word(kind: WorkKind) -> &'static str {
    match kind {
        WorkKind::Issue => "issue",
        WorkKind::PullRequest => "pull",
    }
}

fn path_word(kind: WorkKind) -> &'static str {
    match kind {
        WorkKind::Issue => "issues",
        WorkKind::PullRequest => "pull",
    }
}

impl Overlay {
    pub(crate) fn move_item(&self, item_id: &str, status_id: &str) {
        self.state()
            .moved
            .insert(item_id.to_owned(), status_id.to_owned());
    }

    pub(crate) fn add_item(&self, item: &WorkRef, url: &str) {
        self.state().added.push((item.clone(), url.to_owned()));
    }

    pub(crate) fn on_project(&self, board: &mut ProjectBoard) {
        let state = self.state();
        for (item, url) in &state.added {
            let id = format!("sample-item-{}-{}", kind_word(item.kind), item.number);
            if board.items.iter().any(|one| one.id == id) {
                continue;
            }
            board.items.push(ProjectItem {
                id,
                title: format!("#{}", item.number),
                status_id: board.statuses.first().map(|status| status.id.clone()),
                kind: Some(item.kind),
                repository: None,
                repo_id: Some(item.repo_id.clone()),
                number: Some(item.number),
                url: Some(url.clone()),
                sessions: Vec::new(),
            });
        }
        for item in &mut board.items {
            if let Some(status) = state.moved.get(&item.id) {
                item.status_id = Some(status.clone());
            }
        }
    }
}
