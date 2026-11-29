//! GitHub work: links between sessions and issues and pull requests, the
//! routes of `docs/specs/2026-11-29-github-work.md`. Thin: `calin-core` does
//! the work.

use axum::Json;
use axum::extract::{Path, State};
use axum::http::StatusCode;
use calin_core::LinkFilter;
use calin_core::PullRequestStates;
use calin_proto::{
    IssueState, PullRequestDetail, WorkIssues, WorkKind, WorkLink, WorkPullRequests, WorkRef,
    WorkRuns,
};
use serde::Deserialize;

use crate::AppState;
use crate::api::{ApiFailure, ApiJson, ApiQuery, ApiResult};

#[derive(Deserialize)]
pub(crate) struct LinksQuery {
    #[serde(default)]
    session: Option<String>,
    #[serde(default)]
    repo: Option<String>,
    #[serde(default)]
    kind: Option<WorkKind>,
    #[serde(default)]
    number: Option<u32>,
    #[serde(default)]
    branch: Option<String>,
}

/// `GET /links?session=&repo=&kind=&number=&branch=`: the links each set
/// parameter admits, oldest first.
pub(crate) async fn list_links(
    State(state): State<AppState>,
    ApiQuery(query): ApiQuery<LinksQuery>,
) -> ApiResult<Json<Vec<WorkLink>>> {
    let filter = LinkFilter {
        session_id: query.session,
        repo_id: query.repo,
        kind: query.kind,
        number: query.number,
        branch: query.branch,
    };
    Ok(Json(state.manager.links(filter).await?))
}

/// `POST /sessions/{id}/links`: link the session to an issue or a pull request.
pub(crate) async fn link(
    State(state): State<AppState>,
    Path(session_id): Path<String>,
    ApiJson(item): ApiJson<WorkRef>,
) -> ApiResult<(StatusCode, Json<WorkLink>)> {
    let link = state.manager.link(&session_id, item).await?;
    Ok((StatusCode::CREATED, Json(link)))
}

/// `DELETE /sessions/{id}/links?repo_id=&kind=&number=`.
pub(crate) async fn unlink(
    State(state): State<AppState>,
    Path(session_id): Path<String>,
    ApiQuery(item): ApiQuery<WorkRef>,
) -> ApiResult<StatusCode> {
    state.manager.unlink(&session_id, item).await?;
    Ok(StatusCode::NO_CONTENT)
}

#[derive(Deserialize)]
pub(crate) struct WorkQuery {
    #[serde(default)]
    repo: Option<String>,
    #[serde(default)]
    state: Option<String>,
}

/// `GET /work/pull-requests?repo=&state=`: `open` (the default) or `all`.
pub(crate) async fn pull_requests(
    State(state): State<AppState>,
    ApiQuery(query): ApiQuery<WorkQuery>,
) -> ApiResult<Json<WorkPullRequests>> {
    let states = match query.state.as_deref() {
        None | Some("open") => PullRequestStates::Open,
        Some("all") => PullRequestStates::All,
        Some(other) => return Err(bad_state(other, "open or all")),
    };
    let listed = state
        .manager
        .work_pull_requests(query.repo.as_deref(), states)
        .await?;
    Ok(Json(listed))
}

/// `GET /work/issues?repo=&state=`: `open` (the default) or `closed`.
pub(crate) async fn issues(
    State(state): State<AppState>,
    ApiQuery(query): ApiQuery<WorkQuery>,
) -> ApiResult<Json<WorkIssues>> {
    let wanted = match query.state.as_deref() {
        None | Some("open") => IssueState::Open,
        Some("closed") => IssueState::Closed,
        Some(other) => return Err(bad_state(other, "open or closed")),
    };
    let listed = state
        .manager
        .work_issues(query.repo.as_deref(), wanted)
        .await?;
    Ok(Json(listed))
}

/// `GET /work/runs?repo=`.
pub(crate) async fn runs(
    State(state): State<AppState>,
    ApiQuery(query): ApiQuery<WorkQuery>,
) -> ApiResult<Json<WorkRuns>> {
    Ok(Json(state.manager.work_runs(query.repo.as_deref()).await?))
}

/// `GET /repos/{id}/pull-requests/{number}`.
pub(crate) async fn pull_request(
    State(state): State<AppState>,
    Path((repo_id, number)): Path<(String, String)>,
) -> ApiResult<Json<PullRequestDetail>> {
    let number = item_number(&number)?;
    Ok(Json(
        state.manager.pull_request_detail(&repo_id, number).await?,
    ))
}

/// A number from the path: a positive whole number, else a 400.
pub(crate) fn item_number(text: &str) -> ApiResult<u32> {
    text.parse::<u32>()
        .ok()
        .filter(|number| *number > 0)
        .ok_or_else(|| {
            ApiFailure::new(
                StatusCode::BAD_REQUEST,
                format!("the number must be a positive whole number, not {text:?}"),
            )
        })
}

fn bad_state(given: &str, allowed: &str) -> ApiFailure {
    ApiFailure::new(
        StatusCode::BAD_REQUEST,
        format!("state must be {allowed}, not {given:?}"),
    )
}
