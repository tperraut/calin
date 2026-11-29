//! What GitHub says in dry run: made-up pull requests, checks and CI runs
//! that agree with each other and with the sample issues (`issues.rs`), plus
//! the made-up pull requests the dry run's own ships recorded. Nothing here
//! reaches a network.

use calin_proto::{
    ChangedPath, CheckState, CiCheck, CiRun, PullRequestDetail, PullRequestState, Repo,
    ReviewState, RunState, WorkComment, WorkPullRequest, WorkReview, WorkReviewState,
};

use calin_git::PullRequestItem;

use crate::store::RecordedPullRequest;

/// Where the made-up items pretend to be. `.invalid` never resolves.
pub(crate) const SAMPLE_ROOT: &str = "https://example.invalid/";
pub(crate) const SAMPLE_AUTHOR: &str = "sample-user";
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
        body: "Bumps every dependency to its newest version.",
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
    },
];

fn sample_url(repo: &Repo, what: &str, number: u64) -> String {
    format!("{SAMPLE_ROOT}{}/{what}/{number}", repo.name)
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
        updated_at: SAMPLE_TIME + i64::from(sample.number) * DAY_MS,
        url: sample_url(repo, "pull", u64::from(sample.number)),
        branch: Some(sample.branch.to_owned()),
        base: Some("main".to_owned()),
        checks: rolled_up(sample.checks),
        review: sample.review,
        sessions: Vec::new(),
    }
}

fn recorded_summary(repo: &Repo, recorded: &RecordedPullRequest) -> WorkPullRequest {
    let pull_request = &recorded.pull_request;
    WorkPullRequest {
        repo_id: repo.id.clone(),
        number: pull_request.number,
        title: pull_request.title.clone(),
        state: pull_request.state,
        author: None,
        updated_at: pull_request.updated_at,
        url: pull_request.url.clone(),
        branch: recorded.branch.clone(),
        base: Some("main".to_owned()),
        checks: pull_request.checks,
        review: pull_request.review,
        sessions: Vec::new(),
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
        return Some(PullRequestDetail {
            pull_request: recorded_summary(repo, one),
            body: "(Opened by a Calin session in dry run: nothing was pushed.)".to_owned(),
            comments: Vec::new(),
            reviews: Vec::new(),
            review_requests: Vec::new(),
            checks: Vec::new(),
            files: Vec::new(),
            additions: 0,
            deletions: 0,
        });
    }
    let sample = SAMPLES.iter().find(|sample| sample.number == number)?;
    let pull_request = summary(repo, sample);
    let at = pull_request.updated_at;
    let reviews = match sample.review {
        ReviewState::Approved => vec![WorkReview {
            author: Some("sample-reviewer".to_owned()),
            state: WorkReviewState::Approved,
            body: "Looks good.".to_owned(),
            submitted_at: Some(at),
        }],
        _ => Vec::new(),
    };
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
        checks: checks(repo, sample),
        files: vec![ChangedPath {
            path: "Cargo.lock".to_owned(),
            additions: 12,
            deletions: 9,
        }],
        additions: 12,
        deletions: 9,
        pull_request,
    })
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
