//! A repository's pull requests, CI runs and one pull request in full, for
//! the Work page (GitHub work spec, section 2). Linked sessions are not
//! GitHub's to know: the lists come back with none, and the caller adds them.

use std::collections::BTreeMap;
use std::path::Path;

use calin_proto::{
    ChangedPath, CiCheck, CiRun, IssueReference, MAX_COMMENT_CHARS, MergeMethod, PullRequestDetail,
    PullRequestDiff, ReviewThread, RunState, WorkComment, WorkPullRequest, WorkReview,
    WorkReviewState,
};
use serde::Deserialize;

use super::diff::parse_pull_request_diff;
use super::issue_references;
use super::issues::{RawAuthor, RawLabel, logins, on_github, timestamp};
use super::{GitHub, RawCheck, RawState, check_state, parse, review_state};
use crate::error::{Error, Result};

/// What a list asks of `gh` about each pull request, in its `--json` vocabulary.
const LIST_FIELDS: &str = "number,title,state,isDraft,author,updatedAt,url,headRefName,\
     baseRefName,isCrossRepository,statusCheckRollup,reviewDecision,additions,deletions,assignees,createdAt,labels,\
     body,closingIssuesReferences,headRefOid";
const SUMMARY: &str = "fragment Summary on PullRequest { number title state isDraft author { login } \
    updatedAt createdAt url headRefName baseRefName headRefOid isCrossRepository reviewDecision \
    additions deletions check:statusCheckRollup { state } }";
/// What `gh repo view` is asked for the merge methods the repository allows.
const MERGE_FIELDS: &str = "mergeCommitAllowed,rebaseMergeAllowed,squashMergeAllowed";

/// Which merge methods a repository allows, as `gh repo view` says.
#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct RawMergeMethods {
    #[serde(default)]
    merge_commit_allowed: bool,
    #[serde(default)]
    rebase_merge_allowed: bool,
    #[serde(default)]
    squash_merge_allowed: bool,
}

/// And about one pull request in full.
const DETAIL_FIELDS: &str = "comments,reviews,reviewRequests,files";
/// The review threads of a pull request. `gh` fills `{owner}` and `{repo}` from the clone.
const THREADS_QUERY: &str = "query($owner: String!, $name: String!, $number: Int!) { \
     repository(owner: $owner, name: $name) { pullRequest(number: $number) { \
     reviewThreads(first: 100) { nodes { isResolved isOutdated path line \
     comments(first: 50) { nodes { author { login } body createdAt url \
     pullRequestReview { id } } } } } } } }";
/// How many threads, and comments in a thread, are read (GitHub work spec, section 2).
const MAX_REVIEW_THREADS: usize = 100;
const MAX_THREAD_COMMENTS: usize = 50;
/// And about each CI run.
const RUN_FIELDS: &str =
    "databaseId,workflowName,displayTitle,headBranch,headSha,event,status,conclusion,url,updatedAt";
/// `gh` says this when the number names nothing in the repository.
const NO_SUCH_NUMBER: &str = "Could not resolve to";
/// What `gh pr diff` says when GitHub will not render a diff this long.
const DIFF_TOO_LARGE: &str = "exceeded the maximum number of lines";

/// Which pull requests to list.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum PullRequestStates {
    Open,
    /// Open, closed and merged, newest first.
    All,
}

impl GitHub {
    /// The pull requests of the repository `dir` is a clone of, forks'
    /// included, most recently updated first.
    pub fn list_pull_requests(
        &self,
        dir: &Path,
        states: PullRequestStates,
        limit: u32,
    ) -> Result<Vec<WorkPullRequest>> {
        let dir = on_github(dir)?;
        let state = match states {
            PullRequestStates::Open => "--state=open",
            PullRequestStates::All => "--state=all",
        };
        let (limit, json) = (
            format!("--limit={}", limit.max(1)),
            format!("--json={LIST_FIELDS}"),
        );
        let ran = self.gh(&dir, "pr list", &["pr", "list", state, &limit, &json], None)?;
        let listed: Vec<RawWorkPullRequest> = parse("pr list", &ran.stdout)?;
        let mut items = listed
            .into_iter()
            .map(|raw| raw.into_work("pr list"))
            .collect::<Result<Vec<_>>>()?;
        items.sort_by_key(|item| std::cmp::Reverse(item.updated_at));
        Ok(items)
    }

    pub fn pull_requests_by_number(
        &self,
        dir: &Path,
        numbers: &[u32],
    ) -> Result<Vec<WorkPullRequest>> {
        let dir = on_github(dir)?;
        let fields = numbers
            .iter()
            .map(|n| format!("p{n}:pullRequest(number:{n}){{...Summary}}"))
            .collect::<Vec<_>>()
            .join(" ");
        let query = format!(
            "query=query MissingPulls($owner:String!,$name:String!) {{ \
            repository(owner:$owner,name:$name) {{ {fields} }} }} {SUMMARY}"
        );
        let args = [
            "api",
            "graphql",
            "-f",
            &query,
            "-F",
            "owner={owner}",
            "-F",
            "name={repo}",
        ];
        let result = self.run(Some(&dir), &args, None);
        // gh exits nonzero even when only one alias was not found.
        if let Ok(ran) = &result
            && !ran.status.success()
            && let Ok(answer) = serde_json::from_str::<RawBatch>(&ran.stdout)
            && !answer.errors.is_empty()
            && answer.errors.iter().all(|error| error.kind == "NOT_FOUND")
        {
            return answer.pulls(numbers);
        }
        let ran = self.check_result("api graphql", result)?;
        let answer: RawBatch = parse("api graphql", &ran.stdout)?;
        answer.pulls(numbers)
    }

    /// Pull request `number` in full: body, comments, reviews, each check
    /// and the changed paths. `NotFound` when there is none.
    pub fn pull_request_detail(&self, dir: &Path, number: u32) -> Result<PullRequestDetail> {
        let dir = on_github(dir)?;
        let (reference, json) = (
            number.to_string(),
            format!("--json={LIST_FIELDS},{DETAIL_FIELDS}"),
        );
        let ran = self
            .gh(&dir, "pr view", &["pr", "view", &reference, &json], None)
            .map_err(|err| not_found(err, number))?;
        let raw: RawDetail = parse("pr view", &ran.stdout)?;
        let detail = raw.into_detail()?;
        if detail.pull_request.number != number {
            return Err(Error::NotFound(format!("pull request #{number}")));
        }
        Ok(detail)
    }

    /// The changed files of pull request `number` with their patches, from `gh pr diff`, cut at
    /// `MAX_DIFF_FILES` files and `MAX_DIFF_BYTES` of patch text. `NotFound` when there is none.
    pub fn pull_request_diff(&self, dir: &Path, number: u32) -> Result<PullRequestDiff> {
        let dir = on_github(dir)?;
        let reference = number.to_string();
        let args = ["pr", "diff", &reference, "--color=never"];
        match self.gh(&dir, "pr diff", &args, None) {
            Ok(ran) => Ok(parse_pull_request_diff(&ran.stdout)),
            // GitHub refuses to render a diff of too many lines: nothing is shown, and it says so.
            Err(Error::Git { stderr, .. }) if stderr.contains(DIFF_TOO_LARGE) => {
                Ok(PullRequestDiff {
                    files: Vec::new(),
                    truncated: true,
                })
            }
            Err(err) => Err(not_found(err, number)),
        }
    }

    /// The line comments of pull request `number`'s reviews, in one `gh api graphql` call.
    /// `NotFound` when there is no such pull request.
    pub fn review_threads(&self, dir: &Path, number: u32) -> Result<Vec<ReviewThread>> {
        let dir = on_github(dir)?;
        let query = format!("query={THREADS_QUERY}");
        let asked = format!("number={number}");
        let args = [
            "api",
            "graphql",
            "-f",
            &query,
            "-F",
            "owner={owner}",
            "-F",
            "name={repo}",
            "-F",
            &asked,
        ];
        let ran = self.gh(&dir, "api graphql", &args, None)?;
        let answer: RawThreadsAnswer = parse("api graphql", &ran.stdout)?;
        let threads = answer
            .data
            .and_then(|data| data.repository)
            .and_then(|repository| repository.pull_request)
            .ok_or_else(|| Error::NotFound(format!("pull request #{number}")))?
            .review_threads
            .nodes;
        threads
            .into_iter()
            .take(MAX_REVIEW_THREADS)
            .map(RawThread::into_thread)
            .collect()
    }

    /// The merge methods the repository `dir` is a clone of allows, in the
    /// order merge commit, squash, rebase (GitHub work spec, section 3).
    pub fn merge_methods(&self, dir: &Path) -> Result<Vec<MergeMethod>> {
        let dir = on_github(dir)?;
        let json = format!("--json={MERGE_FIELDS}");
        let ran = self.gh(&dir, "repo view", &["repo", "view", &json], None)?;
        let raw: RawMergeMethods = parse("repo view", &ran.stdout)?;
        Ok([
            (raw.merge_commit_allowed, MergeMethod::Merge),
            (raw.squash_merge_allowed, MergeMethod::Squash),
            (raw.rebase_merge_allowed, MergeMethod::Rebase),
        ]
        .into_iter()
        .filter_map(|(allowed, method)| allowed.then_some(method))
        .collect())
    }

    /// The newest CI runs of the repository `dir` is a clone of, newest first.
    pub fn list_runs(&self, dir: &Path, limit: u32) -> Result<Vec<CiRun>> {
        let dir = on_github(dir)?;
        let (limit, json) = (
            format!("--limit={}", limit.max(1)),
            format!("--json={RUN_FIELDS}"),
        );
        let ran = self.gh(&dir, "run list", &["run", "list", &limit, &json], None)?;
        let listed: Vec<RawRun> = parse("run list", &ran.stdout)?;
        let mut runs = listed
            .into_iter()
            .map(RawRun::into_run)
            .collect::<Result<Vec<_>>>()?;
        runs.sort_by_key(|run| std::cmp::Reverse(run.updated_at));
        Ok(runs)
    }
}

/// `owner/repo` of a pull request's or an issue's address
/// (`https://<host>/<owner>/<repo>/pull/<n>` or `…/issues/<n>`), or `None` for an address of
/// another shape.
pub fn repository_of(url: &str) -> Option<String> {
    let path = url.split_once("://")?.1.split_once('/')?.1;
    match path.split('/').collect::<Vec<_>>()[..] {
        [owner, repo, "pull" | "issues", number, ..]
            if !owner.is_empty() && !repo.is_empty() && number.parse::<u32>().is_ok() =>
        {
            Some(format!("{owner}/{repo}"))
        }
        _ => None,
    }
}

fn not_found(err: Error, number: u32) -> Error {
    match &err {
        Error::Git { stderr, .. } if stderr.contains(NO_SUCH_NUMBER) => {
            Error::NotFound(format!("pull request #{number}"))
        }
        _ => err,
    }
}

/// One check run or commit status in the rollup, as a check of its own.
fn ci_check(raw: RawRollupEntry) -> CiCheck {
    let state = match raw.check.state.as_deref() {
        // A commit status: `state` only.
        Some(state) if !state.is_empty() => run_state(state, None),
        _ => run_state(
            raw.check.status.as_deref().unwrap_or_default(),
            raw.check.conclusion.as_deref(),
        ),
    };
    CiCheck {
        name: raw.name.or(raw.context).unwrap_or_default(),
        workflow: raw.workflow_name.filter(|name| !name.is_empty()),
        state,
        url: raw
            .details_url
            .or(raw.target_url)
            .filter(|url| url.starts_with("https://")),
    }
}

/// GitHub's status and conclusion, in either case, as one state. A word
/// nobody knows yet is not an outcome: it reads as still in progress.
pub(crate) fn run_state(status: &str, conclusion: Option<&str>) -> RunState {
    let status = status.to_ascii_uppercase();
    let outcome = match status.as_str() {
        "COMPLETED" => conclusion.unwrap_or_default().to_ascii_uppercase(),
        other => other.to_owned(),
    };
    OUTCOMES
        .iter()
        .find(|(word, _)| *word == outcome)
        .map_or(RunState::InProgress, |(_, state)| *state)
}

/// GitHub's words for how a run or a check ended or waits, as states.
const OUTCOMES: [(&str, RunState); 15] = [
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
    ("QUEUED", RunState::Queued),
    ("PENDING", RunState::Queued),
    ("WAITING", RunState::Queued),
    ("REQUESTED", RunState::Queued),
    ("EXPECTED", RunState::Queued),
];

#[derive(Deserialize)]
struct RawBatch {
    data: RawBatchData,
    #[serde(default)]
    errors: Vec<RawBatchError>,
}

#[derive(Deserialize)]
struct RawBatchError {
    #[serde(rename = "type")]
    kind: String,
}

#[derive(Deserialize)]
struct RawBatchData {
    repository: BTreeMap<String, Option<RawWorkPullRequest>>,
}

impl RawBatch {
    fn pulls(mut self, numbers: &[u32]) -> Result<Vec<WorkPullRequest>> {
        numbers
            .iter()
            .filter_map(|number| {
                let raw = self.data.repository.remove(&format!("p{number}"))??;
                (raw.number == *number).then(|| raw.into_work("api graphql"))
            })
            .collect()
    }
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct RawWorkPullRequest {
    number: u32,
    title: String,
    state: RawState,
    is_draft: bool,
    author: Option<RawAuthor>,
    assignees: Option<Vec<RawAuthor>>,
    created_at: Option<String>,
    labels: Option<Vec<RawLabel>>,
    updated_at: String,
    url: String,
    head_ref_name: String,
    #[serde(default)]
    base_ref_name: Option<String>,
    is_cross_repository: bool,
    #[serde(default)]
    status_check_rollup: Option<Vec<RawCheck>>,
    check: Option<RawCheck>,
    #[serde(default)]
    review_decision: Option<String>,
    #[serde(default)]
    additions: Option<u32>,
    #[serde(default)]
    deletions: Option<u32>,
    /// Only parsed for the issues it names: never sent on.
    #[serde(default)]
    body: Option<String>,
    #[serde(default)]
    closing_issues_references: Option<Vec<RawClosingIssue>>,
    /// The head's last commit: what a clean-up checks a merged branch against.
    #[serde(default)]
    head_ref_oid: Option<String>,
}

/// An issue GitHub says the pull request closes.
#[derive(Deserialize)]
struct RawClosingIssue {
    number: u32,
    repository: Option<RawIssueRepository>,
}

#[derive(Deserialize)]
struct RawIssueRepository {
    name: String,
    owner: RawAuthor,
}

impl RawWorkPullRequest {
    fn into_work(self, what: &str) -> Result<WorkPullRequest> {
        let repository = repository_of(&self.url);
        let closing = self
            .closing_issues_references
            .into_iter()
            .flatten()
            .filter_map(|issue| {
                let repository = issue.repository?;
                Some(IssueReference {
                    repository: format!("{}/{}", repository.owner.login, repository.name),
                    number: issue.number,
                })
            })
            .collect();
        let issues = issue_references(
            repository.as_deref(),
            self.number,
            closing,
            &self.title,
            self.body.as_deref().unwrap_or_default(),
        );
        Ok(WorkPullRequest {
            repo_id: String::new(),
            number: self.number,
            title: self.title,
            state: self.state.with_draft(self.is_draft),
            author: self.author.map(|author| author.login),
            created_at: self.created_at.map(|at| timestamp(what, &at)).transpose()?,
            assignees: logins(self.assignees),
            labels: self
                .labels
                .map(|list| list.into_iter().map(|label| label.name).collect()),
            updated_at: timestamp(what, &self.updated_at)?,
            // A fork's branch of the same name is not one of the repository's.
            branch: Some(self.head_ref_name)
                .filter(|branch| !self.is_cross_repository && !branch.is_empty()),
            base: self.base_ref_name.filter(|base| !base.is_empty()),
            head_sha: self.head_ref_oid.filter(|sha| !sha.is_empty()),
            checks: check_state(self.status_check_rollup.iter().flatten().chain(&self.check)),
            review: review_state(self.review_decision.as_deref()),
            sessions: Vec::new(),
            repository,
            url: self.url,
            additions: self.additions,
            deletions: self.deletions,
            issues: Some(issues).filter(|issues| !issues.is_empty()),
            unread: None,
        })
    }
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct RawDetail {
    #[serde(flatten)]
    /// Its `body` is the detail's too: read once, here, and kept for both.
    summary: RawWorkPullRequest,
    #[serde(default)]
    comments: Vec<RawComment>,
    #[serde(default)]
    reviews: Vec<RawReview>,
    #[serde(default)]
    review_requests: Vec<RawReviewRequest>,
    #[serde(default)]
    files: Vec<RawFile>,
    /// The same rollup as the summary's, kept whole for each check's name.
    #[serde(default, rename = "statusCheckRollup")]
    rollup: Option<Vec<RawRollupEntry>>,
}

impl RawDetail {
    fn into_detail(mut self) -> Result<PullRequestDetail> {
        let rollup = self.rollup.take().unwrap_or_default();
        let comments = self
            .comments
            .into_iter()
            .map(|raw| raw.into_comment("pr view"))
            .collect::<Result<Vec<_>>>()?;
        let reviews = self
            .reviews
            .into_iter()
            .map(RawReview::into_review)
            .collect::<Result<Vec<_>>>()?;
        let body = self.summary.body.clone().unwrap_or_default();
        let mut pull_request = self.summary.into_work("pr view")?;
        pull_request.checks = check_state(rollup.iter().map(|entry| &entry.check));
        // The head commit, which a merge is bound to.
        let head_sha = pull_request.head_sha.clone();
        Ok(PullRequestDetail {
            additions: pull_request.additions.unwrap_or_default(),
            deletions: pull_request.deletions.unwrap_or_default(),
            pull_request,
            body,
            comments,
            reviews,
            review_requests: self
                .review_requests
                .into_iter()
                .filter_map(|request| request.login.or(request.name))
                .collect(),
            // Read with its own call (`review_threads`).
            review_threads: Vec::new(),
            review_threads_problem: None,
            checks: rollup.into_iter().map(ci_check).collect(),
            files: self
                .files
                .into_iter()
                .map(|file| ChangedPath {
                    path: file.path,
                    additions: file.additions,
                    deletions: file.deletions,
                })
                .collect(),
            head_sha,
            // Read with the repository's own call (`merge_methods`).
            allowed_merge_methods: Vec::new(),
        })
    }
}

/// An entry of the rollup with the fields that name it and lead to it.
#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct RawRollupEntry {
    #[serde(flatten)]
    check: RawCheck,
    #[serde(default)]
    name: Option<String>,
    #[serde(default)]
    context: Option<String>,
    #[serde(default)]
    workflow_name: Option<String>,
    #[serde(default)]
    details_url: Option<String>,
    #[serde(default)]
    target_url: Option<String>,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
pub(crate) struct RawComment {
    author: Option<RawAuthor>,
    #[serde(default)]
    body: String,
    created_at: String,
    #[serde(default)]
    url: Option<String>,
}

impl RawComment {
    pub(crate) fn into_comment(self, what: &str) -> Result<WorkComment> {
        Ok(WorkComment {
            author: self.author.map(|author| author.login),
            body: self.body,
            created_at: timestamp(what, &self.created_at)?,
            url: self.url.filter(|url| url.starts_with("https://")),
        })
    }
}

#[derive(Deserialize)]
struct RawThreadsAnswer {
    data: Option<RawThreadsData>,
}

#[derive(Deserialize)]
struct RawThreadsData {
    repository: Option<RawThreadsRepository>,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct RawThreadsRepository {
    pull_request: Option<RawThreadsPullRequest>,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct RawThreadsPullRequest {
    review_threads: RawNodes<RawThread>,
}

#[derive(Deserialize)]
struct RawNodes<T> {
    nodes: Vec<T>,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct RawThread {
    #[serde(default)]
    is_resolved: bool,
    #[serde(default)]
    is_outdated: bool,
    path: String,
    #[serde(default)]
    line: Option<u32>,
    comments: RawNodes<RawThreadComment>,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct RawThreadComment {
    #[serde(flatten)]
    comment: RawComment,
    #[serde(default)]
    pull_request_review: Option<RawId>,
}

#[derive(Deserialize)]
struct RawId {
    id: String,
}

impl RawThread {
    fn into_thread(self) -> Result<ReviewThread> {
        let review_id = self
            .comments
            .nodes
            .first()
            .and_then(|first| first.pull_request_review.as_ref())
            .map(|review| review.id.clone());
        let comments = self
            .comments
            .nodes
            .into_iter()
            .take(MAX_THREAD_COMMENTS)
            .map(|raw| {
                let mut comment = raw.comment.into_comment("api graphql")?;
                if let Some((end, _)) = comment.body.char_indices().nth(MAX_COMMENT_CHARS) {
                    comment.body.truncate(end);
                }
                Ok(comment)
            })
            .collect::<Result<Vec<_>>>()?;
        Ok(ReviewThread {
            path: self.path,
            line: self.line,
            resolved: self.is_resolved,
            outdated: self.is_outdated,
            review_id,
            comments,
        })
    }
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct RawReview {
    #[serde(default)]
    id: Option<String>,
    author: Option<RawAuthor>,
    #[serde(default)]
    state: String,
    #[serde(default)]
    body: String,
    #[serde(default)]
    submitted_at: Option<String>,
}

impl RawReview {
    fn into_review(self) -> Result<WorkReview> {
        let submitted_at = match self.submitted_at.as_deref() {
            Some(at) if !at.is_empty() => Some(timestamp("pr view", at)?),
            _ => None,
        };
        Ok(WorkReview {
            author: self.author.map(|author| author.login),
            state: match self.state.as_str() {
                "APPROVED" => WorkReviewState::Approved,
                "CHANGES_REQUESTED" => WorkReviewState::ChangesRequested,
                "DISMISSED" => WorkReviewState::Dismissed,
                "PENDING" => WorkReviewState::Pending,
                _ => WorkReviewState::Commented,
            },
            body: self.body,
            submitted_at,
            id: self.id.filter(|id| !id.is_empty()),
        })
    }
}

/// A user (`login`) or a team (`name`).
#[derive(Deserialize)]
struct RawReviewRequest {
    #[serde(default)]
    login: Option<String>,
    #[serde(default)]
    name: Option<String>,
}

#[derive(Deserialize)]
struct RawFile {
    path: String,
    #[serde(default)]
    additions: u32,
    #[serde(default)]
    deletions: u32,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct RawRun {
    database_id: u64,
    #[serde(default)]
    workflow_name: String,
    #[serde(default)]
    display_title: String,
    #[serde(default)]
    head_branch: String,
    #[serde(default)]
    head_sha: String,
    #[serde(default)]
    event: String,
    status: String,
    #[serde(default)]
    conclusion: Option<String>,
    url: String,
    updated_at: String,
}

impl RawRun {
    fn into_run(self) -> Result<CiRun> {
        let conclusion = self.conclusion.filter(|word| !word.is_empty());
        Ok(CiRun {
            repo_id: String::new(),
            id: self.database_id,
            workflow: self.workflow_name,
            title: self.display_title,
            branch: Some(self.head_branch).filter(|branch| !branch.is_empty()),
            sha: self.head_sha,
            event: self.event,
            state: run_state(&self.status, conclusion.as_deref()),
            url: self.url,
            updated_at: timestamp("run list", &self.updated_at)?,
            pull_request: None,
            sessions: Vec::new(),
        })
    }
}

#[cfg(test)]
mod tests;
