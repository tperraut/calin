//! What the user does to GitHub from the Work page (GitHub work spec,
//! section 3). Every function here answers one explicit request of the
//! user's; nothing in Calin calls them on its own, and nothing merges
//! without the user's click and its confirmation.

use std::collections::BTreeMap;
use std::path::PathBuf;

use calin_git::{FailedJob, PullRequestStates};
use calin_proto::{
    AttachRepoRequest, COPILOT_REVIEWER, CiRun, CreateSessionRequest, IssueState,
    MAX_COMMENT_CHARS, MergeMethod, MergeRequest, PullRequestDetail, PullRequestPreset,
    PullRequestSessionRequest, PullRequestState, RepoMode, RunState, SentCi, SessionDetail,
    SessionStatus, WorkComment, WorkKind,
};

use super::SessionManager;
use super::issues::{from_github, named};
use super::samples;
use crate::clock::now_ms;
use crate::error::{Error, Result};
use crate::repos::blocking;

/// Who comments in dry run.
const DRY_RUN_AUTHOR: &str = "you";

impl SessionManager {
    /// The first of `ids` that is not archived (workspace spec, section 5): an
    /// archived session takes no message, so failing CI goes elsewhere.
    async fn newest_unarchived(&self, ids: Vec<String>) -> Option<String> {
        for id in ids {
            if self
                .get(&id)
                .await
                .is_ok_and(|detail| !detail.session.archived)
            {
                return Some(id);
            }
        }
        None
    }

    /// Comments on an issue or a pull request. `Invalid` for a blank or
    /// too long body.
    pub async fn comment(
        &self,
        repo_id: &str,
        kind: WorkKind,
        number: u32,
        body: &str,
    ) -> Result<WorkComment> {
        let body = body.trim();
        if body.is_empty() || body.chars().count() > MAX_COMMENT_CHARS {
            return Err(Error::Invalid(format!(
                "a comment has 1 to {MAX_COMMENT_CHARS} characters"
            )));
        }
        let comment = WorkComment {
            author: Some(DRY_RUN_AUTHOR.to_owned()),
            body: body.to_owned(),
            created_at: now_ms(),
            url: None,
        };
        let repo_id = &self.catalog_id(repo_id).await?;
        self.exists(repo_id, kind, number).await?;
        if self.inner.registry.dry_run() {
            let added = comment.clone();
            self.inner
                .overlay
                .change(repo_id, kind, number, |change| change.comments.push(added));
            return Ok(comment);
        }
        let text = body.to_owned();
        self.on_github(repo_id, move |github, dir| {
            github.comment(&dir, kind == WorkKind::PullRequest, number, &text)
        })
        .await?;
        Ok(WorkComment {
            author: None,
            ..comment
        })
    }

    /// Marks a draft pull request ready for review. `Conflict` when it is
    /// not a draft.
    pub async fn mark_ready(&self, repo_id: &str, number: u32) -> Result<()> {
        let repo_id = &self.catalog_id(repo_id).await?;
        let pull = self
            .pull_request_detail(repo_id, number)
            .await?
            .pull_request;
        if pull.state != PullRequestState::Draft {
            return Err(Error::Conflict(format!(
                "pull request #{number} is not a draft"
            )));
        }
        if self.inner.registry.dry_run() {
            self.inner
                .overlay
                .change(repo_id, WorkKind::PullRequest, number, |change| {
                    change.pull_state = Some(PullRequestState::Open);
                });
        } else {
            self.on_github(repo_id, move |github, dir| github.mark_ready(&dir, number))
                .await?;
        }
        self.watch_repo(repo_id, PullRequestStates::All, Some(number))
            .await;
        Ok(())
    }

    /// Asks a login, `org/team` or Copilot (`COPILOT_REVIEWER`) to review a pull request.
    pub async fn request_review(&self, repo_id: &str, number: u32, reviewer: &str) -> Result<()> {
        let reviewer = match reviewer.trim() {
            COPILOT_REVIEWER => COPILOT_REVIEWER,
            other => other.trim_start_matches('@'),
        }
        .to_owned();
        if reviewer != COPILOT_REVIEWER && !is_reviewer(&reviewer) {
            return Err(Error::Invalid(format!(
                "{reviewer:?} is not a GitHub login or org/team"
            )));
        }
        let repo_id = &self.catalog_id(repo_id).await?;
        self.exists(repo_id, WorkKind::PullRequest, number).await?;
        if self.inner.registry.dry_run() {
            self.inner
                .overlay
                .change(repo_id, WorkKind::PullRequest, number, |change| {
                    change.reviewers.push(reviewer);
                });
            return Ok(());
        }
        self.on_github(repo_id, move |github, dir| {
            github.request_review(&dir, number, &reviewer)
        })
        .await
    }

    /// Closes or reopens an issue.
    pub async fn set_issue_state(
        &self,
        repo_id: &str,
        number: u32,
        state: IssueState,
    ) -> Result<()> {
        let repo_id = &self.catalog_id(repo_id).await?;
        self.exists(repo_id, WorkKind::Issue, number).await?;
        if self.inner.registry.dry_run() {
            self.inner
                .overlay
                .change(repo_id, WorkKind::Issue, number, |change| {
                    change.issue_state = Some(state);
                });
            return Ok(());
        }
        self.on_github(repo_id, move |github, dir| {
            github.set_issue_state(&dir, number, state)
        })
        .await
    }

    /// Runs the failed jobs of a run again.
    pub async fn rerun_failed(&self, repo_id: &str, run_id: u64) -> Result<()> {
        let repo_id = &self.catalog_id(repo_id).await?;
        if self.inner.registry.dry_run() {
            self.inner.overlay.rerun(repo_id, run_id);
            return Ok(());
        }
        self.on_github(repo_id, move |github, dir| {
            github.rerun_failed(&dir, run_id)
        })
        .await
    }

    /// Merges a pull request, as the user confirmed it: `Invalid` unless the
    /// confirmation names this pull request; `Conflict` unless it is open
    /// and not a draft. The branch is kept.
    pub async fn merge(&self, repo_id: &str, number: u32, request: MergeRequest) -> Result<()> {
        if request.confirm != number {
            return Err(Error::Invalid(format!(
                "the confirmation names pull request #{}, not #{number}",
                request.confirm
            )));
        }
        let Some(head_sha) = request.head_sha.clone().filter(|sha| is_commit_sha(sha)) else {
            return Err(Error::Invalid(
                "the confirmation names no head commit, or not a commit id".to_owned(),
            ));
        };
        let repo_id = &self.catalog_id(repo_id).await?;
        let detail = self.pull_request_detail(repo_id, number).await?;
        if detail.pull_request.state != PullRequestState::Open {
            return Err(Error::Conflict(format!(
                "pull request #{number} can only be merged while it is open and not a draft"
            )));
        }
        // GitHub checks it again (`--match-head-commit`): this answers sooner.
        if detail.head_sha.as_deref() != Some(head_sha.as_str()) {
            return Err(Error::Conflict(format!(
                "pull request #{number} changed since the dialog opened: look at it again"
            )));
        }
        if self.inner.registry.dry_run() {
            // The clone stands for GitHub here: what merges is its branch's tip now.
            let head = match (
                detail.pull_request.branch.clone(),
                self.clone_path(repo_id).await,
            ) {
                (Some(branch), Some(clone)) => crate::repos::blocking(move || {
                    Ok(calin_git::branch_state(&clone, "origin", &branch, None, None)?.local_tip)
                })
                .await
                .unwrap_or(None),
                _ => None,
            };
            self.inner
                .overlay
                .change(repo_id, WorkKind::PullRequest, number, |change| {
                    change.pull_state = Some(PullRequestState::Merged);
                    change.head_sha = head;
                });
        } else {
            let method: MergeMethod = request.method;
            self.on_github(repo_id, move |github, dir| {
                github.merge(&dir, number, method, &head_sha)
            })
            .await?;
        }
        self.watch_repo(repo_id, PullRequestStates::All, Some(number))
            .await;
        Ok(())
    }

    /// Puts the failed jobs of the pull request's newest failed run, with
    /// the end of their log, in a message to a linked session: the one
    /// named, else the newest one that takes messages, else a new session
    /// started to fix it. `Conflict` when no run of its branch failed.
    pub async fn send_failing_ci(
        &self,
        repo_id: &str,
        number: u32,
        session_id: Option<String>,
    ) -> Result<SentCi> {
        let repo_id = &self.catalog_id(repo_id).await?;
        let detail = self.pull_request_detail(repo_id, number).await?;
        let runs = self.work_runs(Some(repo_id), true).await?.items;
        let failed = newest_failure(runs, number)?;
        let (jobs, log) = self.failure_of(repo_id, failed.id).await?;
        let text = failing_ci_text(&detail, &failed.workflow, &failed.url, &jobs, &log);
        let target = match session_id {
            Some(id) => Some(self.linked_session(&detail, &id)?),
            None => self.newest_unarchived(newest_open_sessions(&detail)).await,
        };
        if let Some(id) = target {
            self.send_message(&id, &text).await?;
            return Ok(SentCi {
                session_id: id,
                started: false,
                run_id: failed.id,
            });
        }
        let started = self
            .start_on_pull_request(&detail, PullRequestPreset::Fix, None, Some(text))
            .await?;
        Ok(SentCi {
            session_id: started.session.id,
            started: true,
            run_id: failed.id,
        })
    }

    /// Starts a session on the pull request's own branch, to review it or
    /// to fix it. `Conflict` for a pull request from a fork, whose branch
    /// is not the repo's.
    pub async fn session_from_pull_request(
        &self,
        repo_id: &str,
        number: u32,
        request: PullRequestSessionRequest,
    ) -> Result<SessionDetail> {
        let detail = self.pull_request_detail(repo_id, number).await?;
        self.start_on_pull_request(&detail, request.preset, request.permission_mode, None)
            .await
    }

    async fn start_on_pull_request(
        &self,
        detail: &PullRequestDetail,
        preset: PullRequestPreset,
        permission_mode: Option<calin_proto::PermissionMode>,
        extra: Option<String>,
    ) -> Result<SessionDetail> {
        let pull = &detail.pull_request;
        let Some(branch) = pull.branch.clone() else {
            return Err(Error::Conflict(format!(
                "pull request #{} comes from a fork: its branch is not one of the repo's",
                pull.number
            )));
        };
        let default = self.issue_repo(&pull.repo_id).await?.default_branch;
        if let Some(reason) = shared_branch(&branch, pull.base.as_deref(), default.as_deref()) {
            return Err(Error::Conflict(reason));
        }
        if !pull.state.is_open() {
            return Err(Error::Conflict(format!(
                "pull request #{} is merged or closed",
                pull.number
            )));
        }
        let mut prompt = preset_prompt(detail, preset);
        if let Some(extra) = extra {
            prompt = format!("{prompt}\n\n{extra}");
        }
        let request = CreateSessionRequest {
            effort: None,
            auto_resume: None,
            task_preferences: None,
            advisor: None,
            role: None,
            prompt,
            title: Some(format!(
                "{} #{}: {}",
                match preset {
                    PullRequestPreset::Review => "Review",
                    PullRequestPreset::Fix => "Fix",
                },
                pull.number,
                pull.title
            )),
            runner: None,
            model: None,
            permission_mode,
            workflow: None,
            issue: None,
            issues: Vec::new(),
            repos: vec![AttachRepoRequest {
                repo_id: pull.repo_id.clone(),
                mode: Some(RepoMode::Write),
            }],
            attachments: Vec::new(),
        };
        let branches = BTreeMap::from([(pull.repo_id.clone(), branch)]);
        let created = self.create(request, None, branches).await?;
        // The session works on the pull request's branch: it is linked to it
        // at once, as listing the repo's pull requests would.
        let item = calin_proto::WorkRef {
            repo_id: pull.repo_id.clone(),
            kind: WorkKind::PullRequest,
            number: pull.number,
        };
        if let Err(err) = self.link(&created.session.id, item).await {
            tracing::warn!(session = %created.session.id, %err, "could not link the session to its pull request");
        }
        self.get(&created.session.id).await
    }

    /// The failed jobs of a run and the end of their log.
    async fn failure_of(&self, repo_id: &str, run_id: u64) -> Result<(Vec<FailedJob>, String)> {
        if self.inner.registry.dry_run() {
            let repo = self.asked_repo(repo_id).await?;
            let jobs = samples::failed_jobs(&repo, run_id);
            let log = samples::failed_log(&jobs);
            return Ok((jobs, log));
        }
        let jobs = self
            .on_github(repo_id, move |github, dir| github.failed_jobs(&dir, run_id))
            .await?;
        let log = self
            .on_github(repo_id, move |github, dir| {
                github.failed_log_tail(&dir, run_id)
            })
            .await?;
        Ok((jobs, log))
    }

    fn linked_session(&self, detail: &PullRequestDetail, session_id: &str) -> Result<String> {
        detail
            .pull_request
            .sessions
            .iter()
            .find(|one| one.session_id == session_id)
            .map(|one| one.session_id.clone())
            .ok_or_else(|| {
                Error::Invalid(format!(
                    "session {session_id} is not linked to pull request #{}",
                    detail.pull_request.number
                ))
            })
    }

    /// `Missing` unless the repo has the item.
    async fn exists(&self, repo_id: &str, kind: WorkKind, number: u32) -> Result<()> {
        match kind {
            WorkKind::Issue => self.issue(repo_id, number).await.map(drop),
            WorkKind::PullRequest => self.pull_request_detail(repo_id, number).await.map(drop),
        }
    }

    async fn asked_repo(&self, repo_id: &str) -> Result<calin_proto::Repo> {
        self.issue_repo(repo_id).await
    }

    /// Runs one `gh` action in the repo's clone, off the runtime.
    async fn on_github<T: Send + 'static>(
        &self,
        repo_id: &str,
        act: impl FnOnce(calin_git::GitHub, PathBuf) -> calin_git::Result<T> + Send + 'static,
    ) -> Result<T> {
        let repo = self.issue_repo(repo_id).await?;
        let dir = self.github_dir(&repo).await?;
        let github = self.inner.github.clone();
        let done = blocking(move || act(github, dir).map_err(from_github)).await;
        done.map_err(|err| named(err, &repo))
    }
}

/// Why a session cannot work on `branch`: it is the base the pull request
/// goes into, or the repo's default branch, which a session never commits
/// to or pushes. `None` when it can.
fn shared_branch(branch: &str, base: Option<&str>, default: Option<&str>) -> Option<String> {
    if base == Some(branch) || default == Some(branch) {
        return Some(format!(
            "the pull request's branch is {branch}, which a session never works on: \
             it is the base or the default branch"
        ));
    }
    None
}

/// The newest failed run of pull request `number`; `Conflict` when none failed.
fn newest_failure(runs: Vec<CiRun>, number: u32) -> Result<CiRun> {
    runs.into_iter()
        .filter(|run| run.pull_request == Some(number) && run.state == RunState::Failure)
        .max_by_key(|run| run.updated_at)
        .ok_or_else(|| Error::Conflict(format!("no CI run of pull request #{number} failed")))
}

/// The sessions linked to the pull request that are not done, newest first.
fn newest_open_sessions(detail: &PullRequestDetail) -> Vec<String> {
    detail
        .pull_request
        .sessions
        .iter()
        .rev()
        .filter(|one| one.status != SessionStatus::Done)
        .map(|one| one.session_id.clone())
        .collect()
}

/// A full commit id: 40 lowercase hex digits (SHA-1) or 64 (SHA-256). It
/// goes to `gh` as an argument, so nothing else is let through.
fn is_commit_sha(text: &str) -> bool {
    matches!(text.len(), 40 | 64) && text.bytes().all(|b| matches!(b, b'0'..=b'9' | b'a'..=b'f'))
}

/// A GitHub login (letters, digits and inner hyphens, at most 39) or an
/// `org/team` slug.
fn is_reviewer(text: &str) -> bool {
    match text.split_once('/') {
        None => is_login(text),
        Some((org, team)) => is_login(org) && is_team(team),
    }
}

/// A GitHub login: letters, digits and inner hyphens, at most 39.
fn is_login(part: &str) -> bool {
    !part.is_empty()
        && part.len() <= 39
        && !part.starts_with('-')
        && !part.ends_with('-')
        && part.chars().all(|c| c.is_ascii_alphanumeric() || c == '-')
}

/// A team's slug: letters, digits, `-`, `_` and `.`, at most 100.
fn is_team(team: &str) -> bool {
    !team.is_empty()
        && team.len() <= 100
        && team
            .chars()
            .all(|c| c.is_ascii_alphanumeric() || matches!(c, '-' | '_' | '.'))
}

fn preset_prompt(detail: &PullRequestDetail, preset: PullRequestPreset) -> String {
    let pull = &detail.pull_request;
    let base = pull.base.as_deref().unwrap_or("its base branch");
    let head = format!(
        "Pull request #{}: {}\n{}\n\nYou are on its branch, `{}`.",
        pull.number,
        pull.title,
        pull.url,
        pull.branch.as_deref().unwrap_or_default()
    );
    match preset {
        PullRequestPreset::Review => format!(
            "Review this pull request. {head} Read its changes against `{base}`, run the \
             tests you can, and report what it changes, what is risky and what is missing. \
             Do not change any file."
        ),
        PullRequestPreset::Fix => {
            let failing: Vec<&str> = detail
                .checks
                .iter()
                .filter(|check| check.state == RunState::Failure)
                .map(|check| check.name.as_str())
                .collect();
            let checks = if failing.is_empty() {
                String::new()
            } else {
                format!(" These checks fail: {}.", failing.join(", "))
            };
            let changes = if detail
                .reviews
                .iter()
                .any(|review| review.state == calin_proto::WorkReviewState::ChangesRequested)
            {
                " A reviewer asked for changes; their reviews are on the pull request."
            } else {
                ""
            };
            format!(
                "Fix this pull request. {head}{checks}{changes} Make its checks pass and answer \
                 what was asked, on this branch: shipping the session updates this same pull \
                 request."
            )
        }
    }
}

/// The message that hands failing CI to an agent.
fn failing_ci_text(
    detail: &PullRequestDetail,
    workflow: &str,
    url: &str,
    jobs: &[FailedJob],
    log: &str,
) -> String {
    let pull = &detail.pull_request;
    let names: Vec<String> = jobs.iter().map(|job| format!("- {}", job.name)).collect();
    let names = if names.is_empty() {
        "- (GitHub named no failed job)".to_owned()
    } else {
        names.join("\n")
    };
    format!(
        "CI failed on pull request #{} ({}): run of {workflow}, {url}\n\nFailed jobs:\n{names}\n\n\
         The end of their log:\n```\n{}\n```\n\nFind why it fails, fix it on this branch, and \
         say what you changed.",
        pull.number,
        pull.title,
        log.replace("```", "'''")
    )
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_session_never_works_on_the_base_or_the_default_branch() {
        assert_eq!(shared_branch("fix/x", Some("main"), Some("main")), None);
        assert_eq!(shared_branch("fix/x", None, None), None);
        assert!(shared_branch("main", Some("release"), Some("main")).is_some());
        assert!(shared_branch("release", Some("release"), Some("main")).is_some());
    }

    #[test]
    fn reviewers_are_logins_or_teams() {
        for good in [
            "octocat",
            "mona-lisa",
            "a1",
            "acme/core",
            "acme/web_team.v2",
        ] {
            assert!(is_reviewer(good), "{good}");
        }
        for bad in [
            "",
            "-x",
            "x-",
            "a b",
            "a;b",
            "acme/",
            "/core",
            "--admin",
            &"x".repeat(40),
        ] {
            assert!(!is_reviewer(bad), "{bad}");
        }
    }
}
