//! What the user can do to GitHub from the Work page (GitHub work spec,
//! section 3). Each call is one explicit click of the user's; nothing here
//! is run on Calin's own initiative. Merging never deletes the branch.

use std::path::Path;

use calin_proto::{IssueState, MergeMethod};
use serde::Deserialize;

use super::issues::on_github;
use super::{GitHub, parse};
use crate::error::Result;

/// The most of a failed job's log that is kept: its end, where the error is.
pub const LOG_TAIL_LINES: usize = 80;
pub const LOG_TAIL_BYTES: usize = 12_000;

/// A failed job of a CI run, with the end of its log.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct FailedJob {
    pub name: String,
    pub url: Option<String>,
}

impl GitHub {
    /// Comments on issue or pull request `number`, the body on standard input.
    pub fn comment(&self, dir: &Path, pull_request: bool, number: u32, body: &str) -> Result<()> {
        let dir = on_github(dir)?;
        let (command, what) = noun(pull_request);
        let number = number.to_string();
        let args = [command, "comment", &number, "--body-file=-"];
        self.gh(&dir, &format!("{what} comment"), &args, Some(body))?;
        Ok(())
    }

    /// Marks draft pull request `number` ready for review.
    pub fn mark_ready(&self, dir: &Path, number: u32) -> Result<()> {
        let dir = on_github(dir)?;
        let number = number.to_string();
        self.gh(&dir, "pr ready", &["pr", "ready", &number], None)?;
        Ok(())
    }

    /// Asks `reviewer` (a login, or `org/team`) to review pull request `number`.
    pub fn request_review(&self, dir: &Path, number: u32, reviewer: &str) -> Result<()> {
        let dir = on_github(dir)?;
        let (number, reviewer) = (number.to_string(), format!("--add-reviewer={reviewer}"));
        self.gh(&dir, "pr edit", &["pr", "edit", &number, &reviewer], None)?;
        Ok(())
    }

    /// Closes or reopens issue `number`.
    pub fn set_issue_state(&self, dir: &Path, number: u32, state: IssueState) -> Result<()> {
        let dir = on_github(dir)?;
        let verb = match state {
            IssueState::Open => "reopen",
            IssueState::Closed => "close",
        };
        let number = number.to_string();
        self.gh(
            &dir,
            &format!("issue {verb}"),
            &["issue", verb, &number],
            None,
        )?;
        Ok(())
    }

    /// Runs the failed jobs of run `run_id` again.
    pub fn rerun_failed(&self, dir: &Path, run_id: u64) -> Result<()> {
        let dir = on_github(dir)?;
        let id = run_id.to_string();
        self.gh(&dir, "run rerun", &["run", "rerun", &id, "--failed"], None)?;
        Ok(())
    }

    /// Merges pull request `number` with `method`, only while its head is
    /// still `head_sha` (GitHub checks it). The head branch is kept: no
    /// `--delete-branch`, no `--admin`, no `--auto`.
    pub fn merge(
        &self,
        dir: &Path,
        number: u32,
        method: MergeMethod,
        head_sha: &str,
    ) -> Result<()> {
        let dir = on_github(dir)?;
        let flag = match method {
            MergeMethod::Merge => "--merge",
            MergeMethod::Squash => "--squash",
            MergeMethod::Rebase => "--rebase",
        };
        let (number, head) = (
            number.to_string(),
            format!("--match-head-commit={head_sha}"),
        );
        self.gh(
            &dir,
            "pr merge",
            &["pr", "merge", &number, flag, &head],
            None,
        )?;
        Ok(())
    }

    /// The jobs of run `run_id` that failed.
    pub fn failed_jobs(&self, dir: &Path, run_id: u64) -> Result<Vec<FailedJob>> {
        let dir = on_github(dir)?;
        let id = run_id.to_string();
        let ran = self.gh(&dir, "run view", &["run", "view", &id, "--json=jobs"], None)?;
        let viewed: RawJobs = parse("run view", &ran.stdout)?;
        Ok(viewed
            .jobs
            .into_iter()
            .filter(|job| {
                matches!(
                    super::work::run_state(&job.status, job.conclusion.as_deref()),
                    calin_proto::RunState::Failure
                )
            })
            .map(|job| FailedJob {
                name: job.name,
                url: job.url.filter(|url| url.starts_with("https://")),
            })
            .collect())
    }

    /// The end of the logs of the failed jobs of run `run_id`: at most
    /// [`LOG_TAIL_LINES`] lines and [`LOG_TAIL_BYTES`] bytes.
    pub fn failed_log_tail(&self, dir: &Path, run_id: u64) -> Result<String> {
        let dir = on_github(dir)?;
        let id = run_id.to_string();
        let ran = self.gh(
            &dir,
            "run view",
            &["run", "view", &id, "--log-failed"],
            None,
        )?;
        Ok(tail(&ran.stdout, LOG_TAIL_LINES, LOG_TAIL_BYTES))
    }
}

/// `gh`'s command and the noun for errors.
fn noun(pull_request: bool) -> (&'static str, &'static str) {
    if pull_request {
        ("pr", "pr")
    } else {
        ("issue", "issue")
    }
}

/// The last `lines` lines of `text`, cut further to its last `bytes` bytes
/// at a character boundary.
pub fn tail(text: &str, lines: usize, bytes: usize) -> String {
    let kept: Vec<&str> = text.lines().rev().take(lines).collect();
    let joined = kept.into_iter().rev().collect::<Vec<_>>().join("\n");
    if joined.len() <= bytes {
        return joined;
    }
    let mut start = joined.len() - bytes;
    while !joined.is_char_boundary(start) {
        start += 1;
    }
    joined[start..].to_owned()
}

#[derive(Deserialize)]
struct RawJobs {
    #[serde(default)]
    jobs: Vec<RawJob>,
}

#[derive(Deserialize)]
struct RawJob {
    name: String,
    #[serde(default)]
    status: String,
    #[serde(default)]
    conclusion: Option<String>,
    #[serde(default)]
    url: Option<String>,
}

#[cfg(test)]
mod tests;
