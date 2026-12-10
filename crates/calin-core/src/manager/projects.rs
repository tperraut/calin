//! One GitHub project for the home repo, optional (GitHub work spec,
//! section 5). With none in the settings nothing here runs and the web app
//! shows nothing of it. In dry run a made-up board answers.

use std::collections::HashMap;

use std::time::Instant;

use calin_git::{NOT_FOUND_WORDS, ProjectRef, scope_command_in};
use calin_proto::{
    ProjectBoard, ProjectItem, ProjectProblem, ProjectProblemKind, ProjectStatus, ProjectView,
    PullRequestState, Repo, WorkKind, WorkRef,
};

use super::issues::from_github;
use super::samples;
use super::{PROJECT_CHECK_TTL, SessionManager};
use crate::error::{Error, Result};
use crate::repos::blocking;

/// What asking for a project's title answered, and for which project and when.
pub(super) struct ProjectCheck {
    project: ProjectRef,
    at: Instant,
    answer: std::result::Result<String, ProjectProblem>,
}

/// Why a project call failed, from the words of the `Conflict` it came back as, in words for the
/// user. The command is there when one fixes it.
pub(super) fn project_problem(project: &ProjectRef, reason: &str) -> ProjectProblem {
    let named = format!("{}/{}", project.owner, project.number);
    if let Some(command) = scope_command_in(reason) {
        return ProjectProblem {
            kind: ProjectProblemKind::Scope,
            message: "the GitHub token cannot read projects".to_owned(),
            command: Some(command.to_owned()),
        };
    }
    if reason.contains(NOT_FOUND_WORDS) {
        return ProjectProblem {
            kind: ProjectProblemKind::NotFound,
            message: format!("the project `{named}` was not found with this GitHub login"),
            command: None,
        };
    }
    // GitHub can repeat one refusal for every field asked: the user reads its start, no more.
    let said: String = reason.chars().take(REASON_CHARS).collect();
    let cut = if said.len() < reason.len() { "…" } else { "" };
    ProjectProblem {
        kind: ProjectProblemKind::Unreadable,
        message: format!("GitHub could not be asked about the project `{named}`: {said}{cut}"),
        command: None,
    }
}

/// How much of a failure Calin does not recognise is shown.
const REASON_CHARS: usize = 240;

impl SessionManager {
    /// The title of `project`, or why it cannot be read: one cheap call, remembered for a few
    /// minutes when the answer is final (a title, or no such project). A missing scope or a
    /// failure is asked again at once, so that fixing it shows on the next list.
    pub(super) async fn project_title(
        &self,
        project: &ProjectRef,
    ) -> std::result::Result<String, ProjectProblem> {
        let mut last = self.inner.project_check.lock().await;
        if let Some(check) = &*last
            && check.project == *project
            && check.at.elapsed() < PROJECT_CHECK_TTL
        {
            return check.answer.clone();
        }
        let (github, asked) = (self.inner.github.clone(), project.clone());
        let answer = match blocking(move || github.project_title(&asked).map_err(from_github)).await
        {
            Ok(title) => Ok(title),
            Err(Error::Conflict(reason)) => Err(project_problem(project, &reason)),
            Err(err) => Err(project_problem(project, &err.to_string())),
        };
        let final_answer = match &answer {
            Ok(_) => true,
            Err(problem) => problem.kind == ProjectProblemKind::NotFound,
        };
        *last = final_answer.then(|| ProjectCheck {
            project: project.clone(),
            at: Instant::now(),
            answer: answer.clone(),
        });
        answer
    }

    /// The project the settings name, if they name one.
    pub(super) async fn project_ref(&self) -> Result<Option<ProjectRef>> {
        let Some(named) = self.inner.settings.get().await.github_project else {
            return Ok(None);
        };
        ProjectRef::parse(&named)
            .map(Some)
            .ok_or_else(|| Error::Invalid(format!("{named:?} names no GitHub project")))
    }

    /// The project's board, or why it cannot be read. `configured` is false,
    /// and nothing else is set, when the settings name no project.
    pub async fn project_view(&self) -> Result<ProjectView> {
        let Some(project) = self.project_ref().await? else {
            return Ok(ProjectView::default());
        };
        let named = format!("{}/{}", project.owner, project.number);
        match self.read_board(&project).await {
            Ok(board) => Ok(ProjectView {
                configured: true,
                project: Some(named),
                board: Some(board),
                ..ProjectView::default()
            }),
            Err(Error::Conflict(reason)) => {
                let ProjectProblem {
                    message, command, ..
                } = project_problem(&project, &reason);
                Ok(ProjectView {
                    configured: true,
                    project: Some(named),
                    problem: Some(message),
                    command,
                    ..ProjectView::default()
                })
            }
            Err(err) => Err(err),
        }
    }

    /// Moves an item to another status. `Missing` for an unknown item or
    /// status; `Conflict` without a project or with GitHub unable to answer.
    pub async fn move_project_item(&self, item_id: &str, status_id: &str) -> Result<()> {
        let project = self.configured_project().await?;
        let board = self.read_board(&project).await?;
        if !board.items.iter().any(|item| item.id == item_id) {
            return Err(Error::Missing(format!("the project has no item {item_id}")));
        }
        if !board.statuses.iter().any(|status| status.id == status_id) {
            return Err(Error::Missing(format!(
                "the project has no status {status_id}"
            )));
        }
        if self.inner.registry.dry_run() {
            self.inner.overlay.move_item(item_id, status_id);
            return Ok(());
        }
        let (github, item, status) = (
            self.inner.github.clone(),
            item_id.to_owned(),
            status_id.to_owned(),
        );
        let ids = blocking(move || github.project(&project).map_err(from_github)).await?;
        let field = ids
            .status_field
            .ok_or_else(|| Error::Conflict("the project has no Status field".to_owned()))?;
        let github = self.inner.github.clone();
        blocking(move || {
            github
                .move_item(&ids.id, &field, &item, &status)
                .map_err(from_github)
        })
        .await
    }

    /// Adds an issue or a pull request of the catalog to the project.
    pub async fn add_to_project(&self, item: WorkRef) -> Result<()> {
        let project = self.configured_project().await?;
        let url = match item.kind {
            WorkKind::Issue => self.issue(&item.repo_id, item.number).await?.issue.url,
            WorkKind::PullRequest => {
                self.pull_request_detail(&item.repo_id, item.number)
                    .await?
                    .pull_request
                    .url
            }
        };
        if self.inner.registry.dry_run() {
            self.inner.overlay.add_item(&item, &url);
            return Ok(());
        }
        let github = self.inner.github.clone();
        blocking(move || github.add_item(&project, &url).map_err(from_github)).await
    }

    /// With the setting on, moves the items of pull requests sessions opened:
    /// to a review status while open, to a done status once merged. Called by
    /// the watcher; never in dry run.
    pub(crate) async fn project_auto_move(&self) {
        if !self
            .inner
            .settings
            .get()
            .await
            .project_auto_move
            .unwrap_or(false)
        {
            return;
        }
        let Ok(Some(project)) = self.project_ref().await else {
            return;
        };
        let board = match self.read_board(&project).await {
            Ok(board) => board,
            Err(err) => {
                tracing::debug!(%err, "could not read the project to move its items");
                return;
            }
        };
        for item in &board.items {
            let Some(state) = self.linked_pull_request_state(item).await else {
                continue;
            };
            let Some(target) = auto_status(&board.statuses, item.status_id.as_deref(), state)
            else {
                continue;
            };
            if let Err(err) = self.move_project_item(&item.id, &target).await {
                tracing::warn!(item = %item.id, %err, "could not move the project item");
            }
        }
    }

    /// The state of the pull request a session opened, for an item that is
    /// that pull request.
    async fn linked_pull_request_state(&self, item: &ProjectItem) -> Option<PullRequestState> {
        let (repo_id, number) = (item.repo_id.as_deref()?, item.number?);
        if item.kind != Some(WorkKind::PullRequest) {
            return None;
        }
        let recorded = self
            .inner
            .store
            .recorded_pull_requests(repo_id)
            .await
            .ok()?;
        recorded
            .iter()
            .find(|one| one.pull_request.number == number)
            .map(|one| one.pull_request.state)
    }

    async fn configured_project(&self) -> Result<ProjectRef> {
        self.project_ref()
            .await?
            .ok_or_else(|| Error::Conflict("no GitHub project is set in the settings".to_owned()))
    }

    /// The board with each item's catalog repo and sessions.
    async fn read_board(&self, project: &ProjectRef) -> Result<ProjectBoard> {
        let repos = self.inner.repos.list().await;
        let mut board = if self.inner.registry.dry_run() {
            let mut board = samples::project(&repos);
            self.inner.overlay.on_project(&mut board);
            board
        } else {
            let github = self.inner.github.clone();
            let project = project.clone();
            let read = blocking(move || github.project(&project).map_err(from_github)).await?;
            ProjectBoard {
                title: read.title,
                url: read.url,
                statuses: read.statuses,
                items: read.items,
            }
        };
        let slugs: HashMap<String, String> = repos
            .iter()
            .filter_map(|repo| Some((repo_slug(repo)?, repo.id.clone())))
            .collect();
        for item in &mut board.items {
            if item.repo_id.is_none() {
                item.repo_id = item
                    .repository
                    .as_ref()
                    .and_then(|slug| slugs.get(&slug.to_ascii_lowercase()).cloned());
            }
            if let (Some(repo_id), Some(kind), Some(number)) =
                (item.repo_id.clone(), item.kind, item.number)
            {
                let sessions = self.sessions_by_item(&repo_id).await?;
                item.sessions = sessions.get(&(kind, number)).cloned().unwrap_or_default();
            }
        }
        Ok(board)
    }
}

/// `owner/name` of a repo's GitHub remote, lowercase.
pub(super) fn repo_slug(repo: &Repo) -> Option<String> {
    let url = repo.remote_url.as_deref().or(repo.url.as_deref())?;
    let path = url
        .trim()
        .trim_end_matches('/')
        .trim_end_matches(".git")
        .rsplit([':', '/'])
        .take(2)
        .collect::<Vec<_>>();
    let [name, owner] = path.as_slice() else {
        return None;
    };
    Some(format!("{owner}/{name}").to_ascii_lowercase())
}

/// Where an item should go: a status named like "done" once its pull
/// request is merged, one named like "review" (else "progress") while it is
/// open. `None` when it is there already or the project has no such status.
pub(crate) fn auto_status(
    statuses: &[ProjectStatus],
    current: Option<&str>,
    state: PullRequestState,
) -> Option<String> {
    let named = |words: &[&str]| {
        words.iter().find_map(|word| {
            statuses
                .iter()
                .find(|status| status.name.to_lowercase().contains(word))
        })
    };
    let target = match state {
        PullRequestState::Merged => named(&["done", "merged", "shipped"]),
        PullRequestState::Open | PullRequestState::Draft => named(&["review", "progress"]),
        PullRequestState::Closed => None,
    }?;
    (current != Some(target.id.as_str())).then(|| target.id.clone())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_failure_calin_does_not_know_is_said_in_a_few_words_not_in_all_of_githubs() {
        let project = ProjectRef {
            owner: "acme".to_owned(),
            number: 1,
        };
        let long = format!(
            "gh: the first sentence. {}",
            "The same thing again. ".repeat(40)
        );
        let problem = project_problem(&project, &long);
        assert_eq!(problem.kind, ProjectProblemKind::Unreadable);
        assert!(
            problem.message.contains("the first sentence"),
            "{}",
            problem.message
        );
        assert!(problem.message.chars().count() < 320, "{}", problem.message);
        assert!(problem.message.ends_with('…'), "{}", problem.message);
    }

    fn statuses() -> Vec<ProjectStatus> {
        ["Todo", "In progress", "In review", "Done"]
            .iter()
            .enumerate()
            .map(|(i, name)| ProjectStatus {
                id: format!("o{i}"),
                name: (*name).to_owned(),
            })
            .collect()
    }

    #[test]
    fn an_open_pull_request_goes_to_review_and_a_merged_one_to_done_once() {
        let all = statuses();
        assert_eq!(
            auto_status(&all, Some("o0"), PullRequestState::Open).as_deref(),
            Some("o2")
        );
        assert_eq!(auto_status(&all, Some("o2"), PullRequestState::Draft), None);
        assert_eq!(
            auto_status(&all, None, PullRequestState::Merged).as_deref(),
            Some("o3")
        );
        assert_eq!(
            auto_status(&all, Some("o3"), PullRequestState::Merged),
            None
        );
        assert_eq!(
            auto_status(&all, Some("o0"), PullRequestState::Closed),
            None
        );
        // Without a review column, in progress will do.
        let fewer: Vec<ProjectStatus> = all.into_iter().filter(|s| s.name != "In review").collect();
        assert_eq!(
            auto_status(&fewer, Some("o0"), PullRequestState::Open).as_deref(),
            Some("o1")
        );
    }

    #[test]
    fn a_repo_is_matched_by_its_remote() {
        let repo = |url: &str| Repo {
            id: "r".into(),
            name: "cocon".into(),
            path: "/x".into(),
            default_branch: None,
            remote_url: Some(url.into()),
            available: true,
            declared: false,
            home: false,
            url: None,
            setup: None,
            checks: Vec::new(),
            clean: None,
            cloning: false,
            problem: None,
        };
        for url in [
            "git@github.com:Terapoint/cocon.git",
            "https://github.com/terapoint/cocon",
            "https://github.com/terapoint/cocon.git/",
        ] {
            assert_eq!(
                repo_slug(&repo(url)).as_deref(),
                Some("terapoint/cocon"),
                "{url}"
            );
        }
    }
}
