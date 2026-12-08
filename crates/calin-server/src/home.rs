//! Setting up the home repo and adding repos from the web app (workspace
//! spec, section 6). Thin: the work is `calin-core`'s `home_init`, which
//! `calin home init` runs too.

use axum::Json;
use axum::extract::State;
use calin_proto::{
    AddReposRequest, AddedRepos, ConfirmAction, FolderListing, FolderRequest, FolderScan,
    HomeCommit, HomePull, HomeSetup, HomeSetupPlan, HomeStatus,
};
use serde::Deserialize;

use crate::AppState;
use crate::api::{ApiJson, ApiQuery, ApiResult};
use crate::confirm::Confirmed;

#[derive(Deserialize)]
pub(crate) struct FolderQuery {
    /// Absolute; the user's home when absent.
    path: Option<String>,
    #[serde(default)]
    hidden: bool,
}

pub(crate) async fn list_folders(
    State(state): State<AppState>,
    ApiQuery(query): ApiQuery<FolderQuery>,
) -> ApiResult<Json<FolderListing>> {
    let path = query.path.filter(|path| !path.is_empty());
    Ok(Json(state.manager.list_folders(path, query.hidden).await?))
}

pub(crate) async fn preview(
    State(state): State<AppState>,
    ApiJson(request): ApiJson<FolderRequest>,
) -> ApiResult<Json<HomeSetupPlan>> {
    Ok(Json(state.manager.preview_home(&request.path).await?))
}

pub(crate) async fn set_up(
    State(state): State<AppState>,
    ApiJson(request): ApiJson<FolderRequest>,
) -> ApiResult<Json<HomeSetup>> {
    Ok(Json(state.manager.set_up_home(&request.path).await?))
}

pub(crate) async fn scan(
    State(state): State<AppState>,
    ApiJson(request): ApiJson<FolderRequest>,
) -> ApiResult<Json<FolderScan>> {
    Ok(Json(state.manager.scan_folder(&request.path).await?))
}

pub(crate) async fn add_repos(
    State(state): State<AppState>,
    ApiJson(request): ApiJson<AddReposRequest>,
) -> ApiResult<Json<AddedRepos>> {
    Ok(Json(state.manager.add_repos(request).await?))
}

pub(crate) async fn status(State(state): State<AppState>) -> ApiResult<Json<HomeStatus>> {
    Ok(Json(state.manager.home_status().await?))
}

pub(crate) async fn pull_status(State(state): State<AppState>) -> Json<HomePull> {
    Json(state.manager.home_pull_status().await)
}

pub(crate) async fn pull_now(State(state): State<AppState>) -> ApiResult<Json<HomePull>> {
    Ok(Json(state.manager.pull_home_now().await?))
}

pub(crate) async fn commit(
    State(state): State<AppState>,
    confirmed: Confirmed,
) -> ApiResult<Json<HomeCommit>> {
    confirmed.redeem(&state, &ConfirmAction::CommitHomeRepos {})?;
    Ok(Json(state.manager.commit_home_repos().await?))
}
