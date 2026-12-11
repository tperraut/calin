//! GitHub work: links between sessions and issues and pull requests, the
//! routes of `docs/specs/2026-11-29-github-work.md`. Thin: `calin-core` does
//! the work.

use axum::Json;
use axum::extract::{Path, State};
use axum::http::StatusCode;
use calin_core::LinkFilter;
use calin_core::PullRequestStates;
use calin_proto::{
    CommentRequest, ConfirmAction, ImpactReport, ImpactRequest, IssueState, IssueStateRequest,
    MergeRequest, ProjectMoveRequest, ProjectView, PullRequestDetail, PullRequestDiff,
    PullRequestSessionRequest, ReviewerRequest, SendCiRequest, SentCi, SessionDetail, WorkComment,
    WorkIssues, WorkKind, WorkLink, WorkPullRequest, WorkPullRequests, WorkRef, WorkRuns,
};
use serde::Deserialize;

use crate::AppState;
use crate::api::{ApiFailure, ApiJson, ApiQuery, ApiResult};
use crate::confirm::Confirmed;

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

/// `GET /sessions/{id}/pull-requests`: what the session and those it
/// dispatched opened, each once, for the card of its row.
pub(crate) async fn session_pull_requests(
    State(state): State<AppState>,
    Path(session_id): Path<String>,
) -> ApiResult<Json<Vec<WorkPullRequest>>> {
    Ok(Json(
        state.manager.session_pull_requests(&session_id).await?,
    ))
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
    /// `assignee=me`: only what is assigned to the signed-in user (issues).
    #[serde(default)]
    assignee: Option<String>,
    /// `fresh=true` reads GitHub again instead of what the server kept.
    #[serde(default)]
    fresh: bool,
}

/// `GET /work/pull-requests?repo=&state=&fresh=`: `open` (the default) or `all`.
pub(crate) async fn pull_requests(
    State(state): State<AppState>,
    ApiQuery(query): ApiQuery<WorkQuery>,
) -> ApiResult<Json<WorkPullRequests>> {
    let states = match query.state.as_deref() {
        None | Some("open") => PullRequestStates::Open,
        Some("all") => PullRequestStates::All,
        Some(other) => return Err(bad_param("state", other, "open or all")),
    };
    let listed = state
        .manager
        .work_pull_requests(query.repo.as_deref(), states, query.fresh)
        .await?;
    Ok(Json(listed))
}

/// `GET /work/issues?repo=&state=&assignee=&fresh=`: `open` (the default) or `closed`; `me` for the
/// issues assigned to the signed-in user.
pub(crate) async fn issues(
    State(state): State<AppState>,
    ApiQuery(query): ApiQuery<WorkQuery>,
) -> ApiResult<Json<WorkIssues>> {
    let wanted = match query.state.as_deref() {
        None | Some("open") => IssueState::Open,
        Some("closed") => IssueState::Closed,
        Some(other) => return Err(bad_param("state", other, "open or closed")),
    };
    let assignee_me = match query.assignee.as_deref() {
        None => false,
        Some("me") => true,
        Some(other) => return Err(bad_param("assignee", other, "me")),
    };
    let listed = state
        .manager
        .work_issues(query.repo.as_deref(), wanted, assignee_me, query.fresh)
        .await?;
    Ok(Json(listed))
}

/// `GET /work/runs?repo=&fresh=`.
pub(crate) async fn runs(
    State(state): State<AppState>,
    ApiQuery(query): ApiQuery<WorkQuery>,
) -> ApiResult<Json<WorkRuns>> {
    let listed = state
        .manager
        .work_runs(query.repo.as_deref(), query.fresh)
        .await?;
    Ok(Json(listed))
}

/// `GET /repos/{id}/pull-requests/{number}`.
pub(crate) async fn pull_request(
    State(state): State<AppState>,
    Path((repo_id, number)): Path<(String, String)>,
) -> ApiResult<Json<PullRequestDetail>> {
    let number = item_number(&number)?;
    Ok(Json(
        state.manager.pull_request_page(&repo_id, number).await?,
    ))
}

/// `GET /repos/{id}/pull-requests/{number}/diff`: read only, like the page it belongs to.
pub(crate) async fn pull_request_diff(
    State(state): State<AppState>,
    Path((repo_id, number)): Path<(String, String)>,
) -> ApiResult<Json<PullRequestDiff>> {
    let number = item_number(&number)?;
    Ok(Json(
        state.manager.pull_request_diff(&repo_id, number).await?,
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

fn bad_param(name: &str, given: &str, allowed: &str) -> ApiFailure {
    ApiFailure::new(
        StatusCode::BAD_REQUEST,
        format!("{name} must be {allowed}, not {given:?}"),
    )
}

/// `POST /repos/{id}/issues/{number}/comments`: confirmed.
pub(crate) async fn comment_issue(
    State(state): State<AppState>,
    Path((repo_id, number)): Path<(String, String)>,
    confirmed: Confirmed,
    ApiJson(request): ApiJson<CommentRequest>,
) -> ApiResult<(StatusCode, Json<WorkComment>)> {
    comment(state, repo_id, WorkKind::Issue, &number, confirmed, request).await
}

/// `POST /repos/{id}/pull-requests/{number}/comments`: confirmed.
pub(crate) async fn comment_pull_request(
    State(state): State<AppState>,
    Path((repo_id, number)): Path<(String, String)>,
    confirmed: Confirmed,
    ApiJson(request): ApiJson<CommentRequest>,
) -> ApiResult<(StatusCode, Json<WorkComment>)> {
    comment(
        state,
        repo_id,
        WorkKind::PullRequest,
        &number,
        confirmed,
        request,
    )
    .await
}

async fn comment(
    state: AppState,
    repo_id: String,
    kind: WorkKind,
    number: &str,
    confirmed: Confirmed,
    request: CommentRequest,
) -> ApiResult<(StatusCode, Json<WorkComment>)> {
    let number = item_number(number)?;
    confirmed.redeem(
        &state,
        &ConfirmAction::Comment {
            repo_id: repo_id.clone(),
            kind,
            number,
        },
    )?;
    let comment = state
        .manager
        .comment(&repo_id, kind, number, &request.body)
        .await?;
    Ok((StatusCode::CREATED, Json(comment)))
}

/// `POST /repos/{id}/issues/{number}/state`: confirmed.
pub(crate) async fn issue_state(
    State(state): State<AppState>,
    Path((repo_id, number)): Path<(String, String)>,
    confirmed: Confirmed,
    ApiJson(request): ApiJson<IssueStateRequest>,
) -> ApiResult<StatusCode> {
    let number = item_number(&number)?;
    confirmed.redeem(
        &state,
        &ConfirmAction::IssueState {
            repo_id: repo_id.clone(),
            number,
            state: request.state,
        },
    )?;
    state
        .manager
        .set_issue_state(&repo_id, number, request.state)
        .await?;
    Ok(StatusCode::NO_CONTENT)
}

/// `POST /repos/{id}/pull-requests/{number}/ready`: confirmed.
pub(crate) async fn mark_ready(
    State(state): State<AppState>,
    Path((repo_id, number)): Path<(String, String)>,
    confirmed: Confirmed,
) -> ApiResult<StatusCode> {
    let number = item_number(&number)?;
    confirmed.redeem(
        &state,
        &ConfirmAction::MarkReady {
            repo_id: repo_id.clone(),
            number,
        },
    )?;
    state.manager.mark_ready(&repo_id, number).await?;
    Ok(StatusCode::NO_CONTENT)
}

/// `POST /repos/{id}/pull-requests/{number}/reviewers`: confirmed.
pub(crate) async fn request_review(
    State(state): State<AppState>,
    Path((repo_id, number)): Path<(String, String)>,
    confirmed: Confirmed,
    ApiJson(request): ApiJson<ReviewerRequest>,
) -> ApiResult<StatusCode> {
    let number = item_number(&number)?;
    confirmed.redeem(
        &state,
        &ConfirmAction::RequestReview {
            repo_id: repo_id.clone(),
            number,
            reviewer: request.reviewer.clone(),
        },
    )?;
    state
        .manager
        .request_review(&repo_id, number, &request.reviewer)
        .await?;
    Ok(StatusCode::NO_CONTENT)
}

/// `POST /repos/{id}/pull-requests/{number}/merge`: only from the web app's
/// confirmation dialog, whose token is bound to the pull request, the method
/// and the head commit it showed (section 7).
pub(crate) async fn merge(
    State(state): State<AppState>,
    Path((repo_id, number)): Path<(String, String)>,
    confirmed: Confirmed,
    ApiJson(request): ApiJson<MergeRequest>,
) -> ApiResult<StatusCode> {
    let number = item_number(&number)?;
    let head_sha = request.head_sha.clone().ok_or_else(|| {
        ApiFailure::new(
            StatusCode::BAD_REQUEST,
            "a merge names the head commit the dialog showed",
        )
    })?;
    confirmed.redeem(
        &state,
        &ConfirmAction::Merge {
            repo_id: repo_id.clone(),
            number,
            method: request.method,
            head_sha,
        },
    )?;
    state.manager.merge(&repo_id, number, request).await?;
    Ok(StatusCode::NO_CONTENT)
}

/// `POST /repos/{id}/runs/{run_id}/rerun`: the failed jobs again; confirmed.
pub(crate) async fn rerun(
    State(state): State<AppState>,
    Path((repo_id, run_id)): Path<(String, String)>,
    confirmed: Confirmed,
) -> ApiResult<StatusCode> {
    let run_id = run_id
        .parse::<u64>()
        .ok()
        .filter(|id| *id > 0)
        .ok_or_else(|| {
            ApiFailure::new(
                StatusCode::BAD_REQUEST,
                format!("the run id must be a positive whole number, not {run_id:?}"),
            )
        })?;
    confirmed.redeem(
        &state,
        &ConfirmAction::Rerun {
            repo_id: repo_id.clone(),
            run_id,
        },
    )?;
    state.manager.rerun_failed(&repo_id, run_id).await?;
    Ok(StatusCode::ACCEPTED)
}

/// `POST /repos/{id}/pull-requests/{number}/send-ci`.
pub(crate) async fn send_ci(
    State(state): State<AppState>,
    Path((repo_id, number)): Path<(String, String)>,
    ApiJson(request): ApiJson<SendCiRequest>,
) -> ApiResult<Json<SentCi>> {
    let number = item_number(&number)?;
    let sent = state
        .manager
        .send_failing_ci(&repo_id, number, request.session_id)
        .await?;
    Ok(Json(sent))
}

/// `POST /repos/{id}/pull-requests/{number}/sessions`.
pub(crate) async fn pull_request_session(
    State(state): State<AppState>,
    Path((repo_id, number)): Path<(String, String)>,
    ApiJson(request): ApiJson<PullRequestSessionRequest>,
) -> ApiResult<(StatusCode, Json<SessionDetail>)> {
    let number = item_number(&number)?;
    let detail = state
        .manager
        .session_from_pull_request(&repo_id, number, request)
        .await?;
    Ok((StatusCode::CREATED, Json(detail)))
}

/// `GET /project`: the home repo's GitHub project, when the settings name one.
pub(crate) async fn project(State(state): State<AppState>) -> ApiResult<Json<ProjectView>> {
    Ok(Json(state.manager.project_view().await?))
}

/// `POST /project/items`: add an issue or a pull request of the catalog; confirmed.
pub(crate) async fn add_to_project(
    State(state): State<AppState>,
    confirmed: Confirmed,
    ApiJson(item): ApiJson<WorkRef>,
) -> ApiResult<StatusCode> {
    confirmed.redeem(
        &state,
        &ConfirmAction::ProjectAdd {
            repo_id: item.repo_id.clone(),
            kind: item.kind,
            number: item.number,
        },
    )?;
    state.manager.add_to_project(item).await?;
    Ok(StatusCode::NO_CONTENT)
}

/// `POST /project/items/{item_id}/status`: confirmed.
pub(crate) async fn move_project_item(
    State(state): State<AppState>,
    Path(item_id): Path<String>,
    confirmed: Confirmed,
    ApiJson(request): ApiJson<ProjectMoveRequest>,
) -> ApiResult<StatusCode> {
    confirmed.redeem(
        &state,
        &ConfirmAction::ProjectMove {
            item_id: item_id.clone(),
            status_id: request.status_id.clone(),
        },
    )?;
    state
        .manager
        .move_project_item(&item_id, &request.status_id)
        .await?;
    Ok(StatusCode::NO_CONTENT)
}

/// `POST /repos/{id}/pull-requests/{number}/impact`: start an impact report.
pub(crate) async fn start_impact(
    State(state): State<AppState>,
    Path((repo_id, number)): Path<(String, String)>,
    ApiJson(request): ApiJson<ImpactRequest>,
) -> ApiResult<(StatusCode, Json<SessionDetail>)> {
    let number = item_number(&number)?;
    let detail = state
        .manager
        .start_impact_report(&repo_id, number, request.permission_mode)
        .await?;
    Ok((StatusCode::CREATED, Json(detail)))
}

/// `GET /sessions/{id}/report`: the impact report the session wrote.
pub(crate) async fn impact_report(
    State(state): State<AppState>,
    Path(session_id): Path<String>,
) -> ApiResult<Json<ImpactReport>> {
    Ok(Json(state.manager.impact_report(&session_id).await?))
}
