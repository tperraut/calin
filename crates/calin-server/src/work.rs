//! GitHub work: links between sessions and issues and pull requests, the
//! routes of `docs/specs/2026-11-29-github-work.md`. Thin: `calin-core` does
//! the work.

use axum::Json;
use axum::extract::{Path, State};
use axum::http::StatusCode;
use calin_core::LinkFilter;
use calin_proto::{WorkKind, WorkLink, WorkRef};
use serde::Deserialize;

use crate::AppState;
use crate::api::{ApiJson, ApiQuery, ApiResult};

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
