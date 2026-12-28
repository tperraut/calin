//! REST handlers. The route table lives in `calin-proto/src/api.rs`; the
//! handlers only translate between HTTP and `calin-core`.

use axum::extract::rejection::JsonRejection;
use axum::extract::{FromRequest, FromRequestParts, Path, Query, Request, State};
use axum::http::header::{
    CONTENT_DISPOSITION, CONTENT_LENGTH, CONTENT_SECURITY_POLICY, CONTENT_TYPE,
    X_CONTENT_TYPE_OPTIONS, X_FRAME_OPTIONS,
};
use axum::http::request::Parts;
use axum::http::{HeaderMap, HeaderValue, StatusCode};
use axum::response::{IntoResponse, Response};
use axum::{Extension, Json};
use calin_proto::{
    AnswerQuestionRequest, ApiError, AttachRepoRequest, Attachment, ConversationSnapshot,
    CreateSessionRequest, DefaultBranchRequest, FileContent, FileDiff, Graph, Health, PublicHealth,
    RegisterRepoRequest, Repo, RepoChanges, RepoSet, ResolvePermissionRequest, SendMessageRequest,
    Session, SessionDetail, SessionRepo, SetEffortRequest, SetEnabledRequest, SetModelRequest,
    SetTodoRequest, Settings, ShipRequest, Timeline, TreeEntry, WithdrawnMessage, WorkflowInfo,
    WorkflowRun, WriteFileRequest,
};
use calin_proto::{Artifact, ArtifactKind};
use calin_proto::{CleanupPlan, CleanupRequest, CleanupResult};
use calin_proto::{ConfirmAction, RemoveWorktreesRequest, RemoveWorktreesResult, WorktreeInfo};
use calin_proto::{RenameSessionRequest, ResumeRequest, TeamMember};
use calin_proto::{
    SaveWorkflowRequest, SavedWorkflow, WorkflowCheck, WorkflowCheckRequest, WorkflowSource,
};
use serde::Deserialize;
use serde::de::DeserializeOwned;

use calin_core::MAX_ATTACHMENT_BYTES;

use crate::auth::Caller;
use crate::confirm::Confirmed;
use crate::{AppState, PrivateNetwork};

/// An error response: a status and an [`ApiError`] body.
#[derive(Debug)]
pub(crate) struct ApiFailure {
    status: StatusCode,
    message: String,
}

impl ApiFailure {
    pub(crate) fn new(status: StatusCode, message: impl Into<String>) -> Self {
        Self {
            status,
            message: message.into(),
        }
    }
}

impl IntoResponse for ApiFailure {
    fn into_response(self) -> Response {
        let body = ApiError {
            error: self.message,
        };
        (self.status, Json(body)).into_response()
    }
}

impl From<calin_core::Error> for ApiFailure {
    fn from(err: calin_core::Error) -> Self {
        use calin_core::Error;
        let status = match &err {
            Error::Invalid(_) => StatusCode::BAD_REQUEST,
            Error::NotFound(_) | Error::Missing(_) => StatusCode::NOT_FOUND,
            Error::Conflict(_) => StatusCode::CONFLICT,
            Error::Closed
            | Error::InUse(_)
            | Error::Corrupt { .. }
            | Error::Git(_)
            | Error::Io(_)
            | Error::Index(_)
            | Error::Json(_) => {
                // The details are for the log, not for whoever called.
                tracing::error!(%err, "request failed");
                return Self::new(StatusCode::INTERNAL_SERVER_ERROR, "internal error");
            }
        };
        Self::new(status, err.to_string())
    }
}

pub(crate) type ApiResult<T> = Result<T, ApiFailure>;

/// `Json`, but a body that does not parse is a 400 with an [`ApiError`]
/// like every other invalid input.
pub(crate) struct ApiJson<T>(pub(crate) T);

impl<S, T> FromRequest<S> for ApiJson<T>
where
    S: Send + Sync,
    T: DeserializeOwned,
{
    type Rejection = ApiFailure;

    async fn from_request(request: Request, state: &S) -> Result<Self, Self::Rejection> {
        match Json::<T>::from_request(request, state).await {
            Ok(Json(value)) => Ok(Self(value)),
            Err(rejection) => {
                let status = match rejection {
                    JsonRejection::BytesRejection(_) => rejection.status(),
                    _ => StatusCode::BAD_REQUEST,
                };
                Err(ApiFailure::new(status, rejection.body_text()))
            }
        }
    }
}

/// `Query`, but a query string that does not parse is a 400 with an
/// [`ApiError`] like every other invalid input.
pub(crate) struct ApiQuery<T>(pub(crate) T);

impl<S, T> FromRequestParts<S> for ApiQuery<T>
where
    S: Send + Sync,
    T: DeserializeOwned,
{
    type Rejection = ApiFailure;

    async fn from_request_parts(parts: &mut Parts, state: &S) -> Result<Self, Self::Rejection> {
        match Query::<T>::from_request_parts(parts, state).await {
            Ok(Query(value)) => Ok(Self(value)),
            Err(rejection) => Err(ApiFailure::new(
                StatusCode::BAD_REQUEST,
                rejection.body_text(),
            )),
        }
    }
}

/// The `path` parameter of the file routes: relative to the repo root.
/// Absent means the root, which only `tree` accepts.
#[derive(Deserialize)]
pub(crate) struct PathQuery {
    #[serde(default)]
    path: String,
}

pub(crate) async fn health(
    State(state): State<AppState>,
    Extension(caller): Extension<Caller>,
) -> Response {
    // Sign-in is required and absent: say that, and nothing about the server.
    if matches!(caller, Caller::Anonymous) {
        return Json(PublicHealth {
            name: "calin".to_owned(),
            auth: "required".to_owned(),
        })
        .into_response();
    }
    let registry = state.manager.registry();
    Json(Health {
        name: "calin".to_owned(),
        version: env!("CARGO_PKG_VERSION").to_owned(),
        dry_run: registry.dry_run(),
        runners: registry.ids(),
        // Asked of `gh` at most once a minute, however often clients poll.
        github_problem: state.manager.github_problem().await,
        advisor_problem: registry.advisor_problem(),
        private_network: state.private.as_deref().map(PrivateNetwork::status),
    })
    .into_response()
}

pub(crate) async fn get_settings(State(state): State<AppState>) -> Json<Settings> {
    Json(state.manager.settings().await)
}

pub(crate) async fn update_settings(
    State(state): State<AppState>,
    ApiJson(body): ApiJson<serde_json::Value>,
) -> ApiResult<Json<Settings>> {
    // Every field has a default, so a list would read as settings with
    // nothing set and quietly replace the stored ones.
    if !body.is_object() {
        return Err(ApiFailure::new(
            StatusCode::BAD_REQUEST,
            "the settings must be a JSON object",
        ));
    }
    let settings: Settings = serde_json::from_value(body)
        .map_err(|err| ApiFailure::new(StatusCode::BAD_REQUEST, err.to_string()))?;
    Ok(Json(state.manager.update_settings(settings).await?))
}

pub(crate) async fn list_repos(State(state): State<AppState>) -> Json<Vec<Repo>> {
    Json(state.manager.list_repos().await)
}

pub(crate) async fn refresh_repos(State(state): State<AppState>) -> ApiResult<Json<Vec<Repo>>> {
    Ok(Json(state.manager.refresh_repos().await?))
}

pub(crate) async fn clone_repo(
    State(state): State<AppState>,
    Path(repo_id): Path<String>,
) -> ApiResult<StatusCode> {
    state.manager.clone_repo(&repo_id).await?;
    Ok(StatusCode::ACCEPTED)
}

pub(crate) async fn repo_branches(
    State(state): State<AppState>,
    Path(repo_id): Path<String>,
) -> ApiResult<Json<Vec<String>>> {
    Ok(Json(state.manager.repo_branches(&repo_id).await?))
}

pub(crate) async fn set_default_branch(
    State(state): State<AppState>,
    Path(repo_id): Path<String>,
    ApiJson(request): ApiJson<DefaultBranchRequest>,
) -> ApiResult<Json<Vec<Repo>>> {
    let repos = state.manager.set_default_branch(&repo_id, request.branch);
    Ok(Json(repos.await?))
}

pub(crate) async fn refresh_default_branch(
    State(state): State<AppState>,
    Path(repo_id): Path<String>,
) -> ApiResult<Json<Vec<Repo>>> {
    Ok(Json(state.manager.refresh_default_branch(&repo_id).await?))
}

pub(crate) async fn list_repo_sets(State(state): State<AppState>) -> Json<Vec<RepoSet>> {
    Json(state.manager.repo_sets().await)
}

pub(crate) async fn list_workflows(State(state): State<AppState>) -> Json<Vec<WorkflowInfo>> {
    Json(state.manager.workflows().await)
}

pub(crate) async fn check_workflow(
    State(state): State<AppState>,
    ApiJson(request): ApiJson<WorkflowCheckRequest>,
) -> ApiResult<Json<WorkflowCheck>> {
    Ok(Json(state.manager.check_workflow(request).await?))
}

pub(crate) async fn workflow_source(
    State(state): State<AppState>,
    Path(id): Path<String>,
) -> ApiResult<Json<WorkflowSource>> {
    Ok(Json(state.manager.workflow_source(&id).await?))
}

pub(crate) async fn save_workflow(
    State(state): State<AppState>,
    Path(id): Path<String>,
    confirmed: Confirmed,
    ApiJson(request): ApiJson<SaveWorkflowRequest>,
) -> ApiResult<Json<SavedWorkflow>> {
    confirmed.redeem(
        &state,
        &ConfirmAction::SaveWorkflow {
            workflow_id: id.clone(),
            commit: request.commit,
        },
    )?;
    Ok(Json(state.manager.save_workflow(&id, request).await?))
}

pub(crate) async fn register_repo(
    State(state): State<AppState>,
    ApiJson(request): ApiJson<RegisterRepoRequest>,
) -> ApiResult<(StatusCode, Json<Repo>)> {
    let repo = state.manager.register_repo(request).await?;
    Ok((StatusCode::CREATED, Json(repo)))
}

pub(crate) async fn remove_repo(
    State(state): State<AppState>,
    Path(repo_id): Path<String>,
) -> ApiResult<StatusCode> {
    state.manager.remove_repo(&repo_id).await?;
    Ok(StatusCode::NO_CONTENT)
}

pub(crate) async fn list_sessions(State(state): State<AppState>) -> ApiResult<Json<Vec<Session>>> {
    Ok(Json(state.manager.list().await?))
}

pub(crate) async fn create_session(
    State(state): State<AppState>,
    ApiJson(request): ApiJson<CreateSessionRequest>,
) -> ApiResult<(StatusCode, Json<SessionDetail>)> {
    let detail = state.manager.create_session(request).await?;
    Ok((StatusCode::CREATED, Json(detail)))
}

pub(crate) async fn get_session(
    State(state): State<AppState>,
    Path(session_id): Path<String>,
) -> ApiResult<Json<SessionDetail>> {
    Ok(Json(state.manager.get(&session_id).await?))
}

#[derive(Deserialize)]
pub(crate) struct ConversationQuery {
    #[serde(default)]
    full: bool,
}

pub(crate) async fn conversation(
    State(state): State<AppState>,
    Path(session_id): Path<String>,
    ApiQuery(query): ApiQuery<ConversationQuery>,
) -> ApiResult<Json<ConversationSnapshot>> {
    Ok(Json(
        state
            .manager
            .store()
            .conversation(&session_id, query.full)
            .await?,
    ))
}

pub(crate) async fn send_message(
    State(state): State<AppState>,
    Path(session_id): Path<String>,
    ApiJson(request): ApiJson<SendMessageRequest>,
) -> ApiResult<Response> {
    let offer = state
        .manager
        .send_follow_up(
            &session_id,
            &request.text,
            &request.attachments,
            request.idle,
        )
        .await?;
    Ok(match offer {
        Some(offer) => Json(offer).into_response(),
        None => StatusCode::ACCEPTED.into_response(),
    })
}

pub(crate) async fn withdraw_message(
    State(state): State<AppState>,
    Path((session_id, input_id)): Path<(String, String)>,
) -> ApiResult<Json<WithdrawnMessage>> {
    let withdrawn = state
        .manager
        .withdraw_message(&session_id, &input_id)
        .await?;
    Ok(Json(withdrawn))
}

pub(crate) async fn interrupt_session(
    State(state): State<AppState>,
    Path(session_id): Path<String>,
) -> ApiResult<StatusCode> {
    state.manager.interrupt(&session_id).await?;
    Ok(StatusCode::ACCEPTED)
}

pub(crate) async fn resume_session(
    State(state): State<AppState>,
    Path(session_id): Path<String>,
    body: axum::body::Bytes,
) -> ApiResult<StatusCode> {
    // The body is optional: none at all is the plain resume.
    let request: ResumeRequest = match body.iter().all(u8::is_ascii_whitespace) {
        true => ResumeRequest::default(),
        false => serde_json::from_slice(&body).map_err(|err| {
            ApiFailure::new(StatusCode::BAD_REQUEST, format!("invalid body: {err}"))
        })?,
    };
    state.manager.resume_on(&session_id, request).await?;
    Ok(StatusCode::ACCEPTED)
}

/// `PUT /sessions/{id}/title`.
pub(crate) async fn rename_session(
    State(state): State<AppState>,
    Path(session_id): Path<String>,
    ApiJson(request): ApiJson<RenameSessionRequest>,
) -> ApiResult<StatusCode> {
    state.manager.rename(&session_id, &request.title).await?;
    Ok(StatusCode::NO_CONTENT)
}

/// `POST /sessions/{id}/archive` (workspace spec, section 5).
pub(crate) async fn archive_session(
    State(state): State<AppState>,
    Path(session_id): Path<String>,
) -> ApiResult<StatusCode> {
    state.manager.set_archived(&session_id, true).await?;
    Ok(StatusCode::NO_CONTENT)
}

/// `GET /sessions/{id}/team`.
pub(crate) async fn session_team(
    State(state): State<AppState>,
    Path(session_id): Path<String>,
) -> ApiResult<Json<Vec<TeamMember>>> {
    Ok(Json(state.manager.team(&session_id).await?))
}

pub(crate) async fn set_todo(
    State(state): State<AppState>,
    Path(session_id): Path<String>,
    ApiJson(request): ApiJson<SetTodoRequest>,
) -> ApiResult<StatusCode> {
    state.manager.set_todo(&session_id, request).await?;
    Ok(StatusCode::NO_CONTENT)
}

pub(crate) async fn set_model(
    State(state): State<AppState>,
    Path(session_id): Path<String>,
    ApiJson(request): ApiJson<SetModelRequest>,
) -> ApiResult<StatusCode> {
    state.manager.set_model(&session_id, request.model).await?;
    Ok(StatusCode::NO_CONTENT)
}

/// `PUT /sessions/{id}/effort`.
pub(crate) async fn set_effort(
    State(state): State<AppState>,
    Path(session_id): Path<String>,
    ApiJson(request): ApiJson<SetEffortRequest>,
) -> ApiResult<StatusCode> {
    state
        .manager
        .set_effort(&session_id, request.effort)
        .await?;
    Ok(StatusCode::NO_CONTENT)
}

/// `PUT /sessions/{id}/auto-resume`.
pub(crate) async fn set_auto_resume(
    State(state): State<AppState>,
    Path(session_id): Path<String>,
    ApiJson(request): ApiJson<SetEnabledRequest>,
) -> ApiResult<StatusCode> {
    state
        .manager
        .set_auto_resume(&session_id, request.enabled)
        .await?;
    Ok(StatusCode::NO_CONTENT)
}

/// `PUT /sessions/{id}/advisor`.
pub(crate) async fn set_advisor(
    State(state): State<AppState>,
    Path(session_id): Path<String>,
    ApiJson(request): ApiJson<SetEnabledRequest>,
) -> ApiResult<StatusCode> {
    state
        .manager
        .set_advisor(&session_id, request.enabled)
        .await?;
    Ok(StatusCode::NO_CONTENT)
}

/// `POST /sessions/{id}/pin`.
pub(crate) async fn pin_session(
    State(state): State<AppState>,
    Path(session_id): Path<String>,
) -> ApiResult<StatusCode> {
    state.manager.set_pinned(&session_id, true).await?;
    Ok(StatusCode::NO_CONTENT)
}

/// `POST /sessions/{id}/unpin`.
pub(crate) async fn unpin_session(
    State(state): State<AppState>,
    Path(session_id): Path<String>,
) -> ApiResult<StatusCode> {
    state.manager.set_pinned(&session_id, false).await?;
    Ok(StatusCode::NO_CONTENT)
}

/// `POST /sessions/{id}/unarchive`.
pub(crate) async fn unarchive_session(
    State(state): State<AppState>,
    Path(session_id): Path<String>,
) -> ApiResult<StatusCode> {
    state.manager.set_archived(&session_id, false).await?;
    Ok(StatusCode::NO_CONTENT)
}

pub(crate) async fn resolve_permission(
    State(state): State<AppState>,
    Path((session_id, request_id)): Path<(String, String)>,
    ApiJson(request): ApiJson<ResolvePermissionRequest>,
) -> ApiResult<StatusCode> {
    state
        .manager
        .resolve_permission(&session_id, &request_id, request.decision, request.message)
        .await?;
    Ok(StatusCode::ACCEPTED)
}

pub(crate) async fn answer_question(
    State(state): State<AppState>,
    Path((session_id, question_id)): Path<(String, String)>,
    ApiJson(request): ApiJson<AnswerQuestionRequest>,
) -> ApiResult<StatusCode> {
    state
        .manager
        .answer(&session_id, &question_id, &request.answer, request.comment)
        .await?;
    Ok(StatusCode::ACCEPTED)
}

/// The `at` parameter of the graph route: Unix milliseconds. Absent means now.
#[derive(Deserialize)]
pub(crate) struct AtQuery {
    #[serde(default)]
    at: Option<i64>,
}

pub(crate) async fn session_graph(
    State(state): State<AppState>,
    Path(session_id): Path<String>,
    ApiQuery(query): ApiQuery<AtQuery>,
) -> ApiResult<Json<Graph>> {
    Ok(Json(state.manager.graph(&session_id, query.at).await?))
}

pub(crate) async fn session_timeline(
    State(state): State<AppState>,
    Path(session_id): Path<String>,
) -> ApiResult<Json<Timeline>> {
    Ok(Json(state.manager.timeline(&session_id).await?))
}

pub(crate) async fn session_workflow(
    State(state): State<AppState>,
    Path(session_id): Path<String>,
) -> ApiResult<Json<WorkflowRun>> {
    Ok(Json(state.manager.workflow_run(&session_id).await?))
}

pub(crate) async fn attach_repo(
    State(state): State<AppState>,
    Path(session_id): Path<String>,
    ApiJson(request): ApiJson<AttachRepoRequest>,
) -> ApiResult<(StatusCode, Json<SessionRepo>)> {
    let repo = state.manager.attach_repo(&session_id, request).await?;
    Ok((StatusCode::CREATED, Json(repo)))
}

pub(crate) async fn ship_session(
    State(state): State<AppState>,
    Path(session_id): Path<String>,
    ApiJson(body): ApiJson<serde_json::Value>,
) -> ApiResult<StatusCode> {
    // Every field is optional, so a list would read as a request that asks
    // for nothing in particular, and ship.
    if !body.is_object() {
        return Err(ApiFailure::new(
            StatusCode::BAD_REQUEST,
            "the request must be a JSON object",
        ));
    }
    let request: ShipRequest = serde_json::from_value(body)
        .map_err(|err| ApiFailure::new(StatusCode::BAD_REQUEST, err.to_string()))?;
    state.manager.ship(&session_id, request).await?;
    Ok(StatusCode::ACCEPTED)
}

pub(crate) async fn refresh_pull_requests(
    State(state): State<AppState>,
    Path(session_id): Path<String>,
) -> ApiResult<StatusCode> {
    state.manager.refresh_pull_requests(&session_id).await?;
    Ok(StatusCode::ACCEPTED)
}

#[derive(Deserialize)]
pub(crate) struct ChangesQuery {
    targets: Option<String>,
}

pub(crate) async fn session_changes(
    State(state): State<AppState>,
    Path(session_id): Path<String>,
    ApiQuery(query): ApiQuery<ChangesQuery>,
) -> ApiResult<Json<Vec<RepoChanges>>> {
    let targets = query
        .targets
        .as_deref()
        .map(serde_json::from_str)
        .transpose()
        .map_err(|_| {
            ApiFailure::new(
                StatusCode::BAD_REQUEST,
                "expected a map of session repo IDs to branch names",
            )
        })?
        .unwrap_or_default();
    Ok(Json(
        state.manager.changes_against(&session_id, targets).await?,
    ))
}

pub(crate) async fn comparison_branches(
    State(state): State<AppState>,
    Path((session_id, session_repo_id)): Path<(String, String)>,
) -> ApiResult<Json<Vec<String>>> {
    Ok(Json(
        state
            .manager
            .comparison_branches(&session_id, &session_repo_id)
            .await?,
    ))
}

#[derive(Deserialize)]
pub(crate) struct DiffQuery {
    path: String,
    target: Option<String>,
}

pub(crate) async fn file_diff(
    State(state): State<AppState>,
    Path((session_id, session_repo_id)): Path<(String, String)>,
    ApiQuery(query): ApiQuery<DiffQuery>,
) -> ApiResult<Json<FileDiff>> {
    let diff = state
        .manager
        .file_diff_against(
            &session_id,
            &session_repo_id,
            &query.path,
            query.target.as_deref(),
        )
        .await?;
    Ok(Json(diff))
}

pub(crate) async fn tree(
    State(state): State<AppState>,
    Path((session_id, session_repo_id)): Path<(String, String)>,
    ApiQuery(query): ApiQuery<PathQuery>,
) -> ApiResult<Json<Vec<TreeEntry>>> {
    let entries = state
        .manager
        .tree(&session_id, &session_repo_id, &query.path)
        .await?;
    Ok(Json(entries))
}

pub(crate) async fn read_file(
    State(state): State<AppState>,
    Path((session_id, session_repo_id)): Path<(String, String)>,
    ApiQuery(query): ApiQuery<PathQuery>,
) -> ApiResult<Json<FileContent>> {
    let content = state
        .manager
        .read_file(&session_id, &session_repo_id, &query.path)
        .await?;
    Ok(Json(content))
}

pub(crate) async fn session_artifacts(
    State(state): State<AppState>,
    Path(session_id): Path<String>,
) -> ApiResult<Json<Vec<Artifact>>> {
    Ok(Json(state.manager.artifacts(&session_id).await?))
}

/// The query of `GET /sessions/{id}/artifacts/file`: the repo (absent for the
/// session's work folder) and the path inside it.
#[derive(Deserialize)]
pub(crate) struct ArtifactQuery {
    #[serde(default)]
    repo: String,
    #[serde(default)]
    path: String,
}

/// What the agent wrote is untrusted. A page runs in a sandbox with an
/// opaque origin (no `allow-same-origin`): no cookie, no storage and no
/// access to this app or its API. Its policy lets it run its own inline
/// script and style and show data URLs, and nothing else: it cannot load
/// from or connect to any server, submit a form or navigate away.
pub(crate) const ARTIFACT_PAGE_CSP: &str = "default-src 'none'; script-src 'unsafe-inline'; \
    style-src 'unsafe-inline'; img-src data:; font-src data:; media-src data:; \
    base-uri 'none'; form-action 'none'; frame-ancestors 'self'; sandbox allow-scripts";

/// Any other artifact: shown as an image or as text, with no script at all.
/// An SVG opened on its own cannot run its scripts under this policy.
pub(crate) const ARTIFACT_CSP: &str = "default-src 'none'; style-src 'unsafe-inline'; \
    img-src data:; frame-ancestors 'self'; sandbox";

/// One artifact's bytes, with the type its extension gives and a sandbox
/// (`ARTIFACT_PAGE_CSP`). The app may frame it, and no other site.
///
/// A page opened on its own in a tab would run at this address, where it
/// could show a fake sign-in form, so a browser that says it is navigating
/// to the page itself (`Sec-Fetch-Dest: document`) is refused; the app's
/// frame says `iframe`.
pub(crate) async fn get_artifact_file(
    State(state): State<AppState>,
    Path(session_id): Path<String>,
    headers: HeaderMap,
    ApiQuery(query): ApiQuery<ArtifactQuery>,
) -> ApiResult<Response> {
    let navigating = headers
        .get("sec-fetch-dest")
        .is_some_and(|dest| dest.as_bytes() == b"document");
    if navigating && ArtifactKind::of(&query.path) == Some(ArtifactKind::Html) {
        return Ok((
            StatusCode::FORBIDDEN,
            "A page opens only inside Calin's Artifacts view.",
        )
            .into_response());
    }
    let repo = Some(query.repo.as_str()).filter(|repo| !repo.is_empty());
    let (content_type, bytes) = state
        .manager
        .artifact_file(&session_id, repo, &query.path)
        .await?;
    let policy = match ArtifactKind::of(&query.path) {
        Some(ArtifactKind::Html) => ARTIFACT_PAGE_CSP,
        _ => ARTIFACT_CSP,
    };
    let headers = [
        (CONTENT_TYPE, HeaderValue::from_static(content_type)),
        (CONTENT_DISPOSITION, HeaderValue::from_static("inline")),
        (X_CONTENT_TYPE_OPTIONS, HeaderValue::from_static("nosniff")),
        (X_FRAME_OPTIONS, HeaderValue::from_static("SAMEORIGIN")),
        (CONTENT_SECURITY_POLICY, HeaderValue::from_static(policy)),
    ];
    Ok((headers, bytes).into_response())
}

pub(crate) async fn write_file(
    State(state): State<AppState>,
    Path((session_id, session_repo_id)): Path<(String, String)>,
    ApiQuery(query): ApiQuery<PathQuery>,
    ApiJson(request): ApiJson<WriteFileRequest>,
) -> ApiResult<Json<FileContent>> {
    let content = state
        .manager
        .write_file(&session_id, &session_repo_id, &query.path, request)
        .await?;
    Ok(Json(content))
}

/// The `name` parameter of an upload: the file's name as the browser has it.
#[derive(Deserialize)]
pub(crate) struct NameQuery {
    #[serde(default)]
    name: String,
}

/// How long an upload's body may take to arrive.
const UPLOAD_READ_LIMIT: std::time::Duration = std::time::Duration::from_secs(120);

fn too_large() -> ApiFailure {
    ApiFailure::new(
        StatusCode::PAYLOAD_TOO_LARGE,
        format!(
            "a file can be at most {} MB",
            MAX_ATTACHMENT_BYTES / 1024 / 1024
        ),
    )
}

/// The body is the file itself: no multipart, so nothing but the bytes is
/// parsed. What it is comes from the bytes, never from `Content-Type`.
pub(crate) async fn upload_attachment(
    State(state): State<AppState>,
    ApiQuery(query): ApiQuery<NameQuery>,
    request: Request,
) -> ApiResult<(StatusCode, Json<Attachment>)> {
    let limit = usize::try_from(MAX_ATTACHMENT_BYTES).unwrap_or(usize::MAX);
    let declared = request
        .headers()
        .get(CONTENT_LENGTH)
        .and_then(|value| value.to_str().ok())
        .and_then(|value| value.parse::<u64>().ok());
    if declared.is_some_and(|length| length > MAX_ATTACHMENT_BYTES) {
        return Err(too_large());
    }
    // Held until the bytes are on disk: a few uploads in memory at a time, whatever comes in.
    let _turn = state.uploads.acquire().await.map_err(|_| {
        ApiFailure::new(
            StatusCode::SERVICE_UNAVAILABLE,
            "the server is stopping".to_owned(),
        )
    })?;
    // One byte over the limit is enough to know it is over. A body that trickles in
    // gives its turn back: a few slow clients must not hold every upload.
    let bytes = tokio::time::timeout(
        UPLOAD_READ_LIMIT,
        axum::body::to_bytes(request.into_body(), limit + 1),
    )
    .await
    .map_err(|_| {
        ApiFailure::new(
            StatusCode::REQUEST_TIMEOUT,
            "the upload took too long to arrive".to_owned(),
        )
    })?
    .map_err(|_| too_large())?;
    if bytes.len() > limit {
        return Err(too_large());
    }
    let attachment = state
        .manager
        .stage_attachment(query.name, Vec::from(bytes))
        .await?;
    Ok((StatusCode::CREATED, Json(attachment)))
}

pub(crate) async fn unstage_attachment(
    State(state): State<AppState>,
    Path(id): Path<String>,
    confirmed: Confirmed,
) -> ApiResult<StatusCode> {
    confirmed.redeem(
        &state,
        &ConfirmAction::ForgetAttachment {
            attachment_id: id.clone(),
        },
    )?;
    state.manager.unstage_attachment(&id).await?;
    Ok(StatusCode::NO_CONTENT)
}

pub(crate) async fn github_attachment(
    State(state): State<AppState>,
    Path(id): Path<String>,
    headers: HeaderMap,
) -> ApiResult<Response> {
    const REFUSAL: &str = "GitHub images can only be loaded from Calin";
    if headers
        .get_all("sec-fetch-site")
        .iter()
        .any(|site| site != "same-origin" && site != "none")
    {
        return Err(ApiFailure::new(StatusCode::FORBIDDEN, REFUSAL));
    }
    if headers.contains_key(axum::http::header::ORIGIN) {
        crate::confirm::from_the_app(&headers, REFUSAL)?;
    }
    let (kind, bytes) = state.manager.github_attachment(&id).await?;
    let policy = "default-src 'none'; sandbox; style-src 'unsafe-inline'; font-src data:; \
                  frame-ancestors 'none'; base-uri 'none'";
    let headers = [
        (CONTENT_TYPE, kind),
        (CONTENT_DISPOSITION, "inline"),
        (CONTENT_SECURITY_POLICY, policy),
        (
            axum::http::HeaderName::from_static("cross-origin-resource-policy"),
            "same-origin",
        ),
    ];
    Ok((headers, axum::body::Bytes::from_owner(bytes)).into_response())
}

/// Served with the type the server recognised, as a download unless it is
/// an image, and sandboxed: nothing in it can run on this origin.
pub(crate) async fn get_attachment(
    State(state): State<AppState>,
    Path((session_id, attachment_id)): Path<(String, String)>,
) -> ApiResult<Response> {
    let (attachment, bytes) = state
        .manager
        .attachment(&session_id, &attachment_id)
        .await?;
    let disposition = content_disposition(attachment.is_image(), &attachment.name);
    let content_type = HeaderValue::from_str(&attachment.content_type)
        .unwrap_or(HeaderValue::from_static("application/octet-stream"));
    let headers = [
        (CONTENT_TYPE, content_type),
        (CONTENT_DISPOSITION, disposition),
        (X_CONTENT_TYPE_OPTIONS, HeaderValue::from_static("nosniff")),
        (
            CONTENT_SECURITY_POLICY,
            HeaderValue::from_static(ATTACHMENT_CSP),
        ),
    ];
    Ok((headers, bytes).into_response())
}

/// Replaces the app's own policy on an attachment (`headers.rs` keeps it).
pub(crate) const ATTACHMENT_CSP: &str = "default-src 'none'; sandbox";

/// `inline` or `attachment`, with the name twice: plain ASCII for old
/// clients, and percent-encoded UTF-8 (RFC 6266).
fn content_disposition(inline: bool, name: &str) -> HeaderValue {
    let kind = if inline { "inline" } else { "attachment" };
    let ascii: String = name
        .chars()
        .map(|c| match c {
            ' '..='~' if c != '"' && c != '\\' => c,
            _ => '_',
        })
        .collect();
    let encoded: String = name
        .bytes()
        .map(|b| match b {
            b'A'..=b'Z' | b'a'..=b'z' | b'0'..=b'9' | b'.' | b'-' | b'_' => {
                char::from(b).to_string()
            }
            _ => format!("%{b:02X}"),
        })
        .collect();
    HeaderValue::from_str(&format!(
        "{kind}; filename=\"{ascii}\"; filename*=UTF-8''{encoded}"
    ))
    .unwrap_or(HeaderValue::from_static("attachment"))
}

pub(crate) async fn delete_attachment(
    State(state): State<AppState>,
    Path((session_id, attachment_id)): Path<(String, String)>,
    confirmed: Confirmed,
) -> ApiResult<StatusCode> {
    confirmed.redeem(
        &state,
        &ConfirmAction::DeleteAttachment {
            session_id: session_id.clone(),
            attachment_id: attachment_id.clone(),
        },
    )?;
    state
        .manager
        .delete_attachment(&session_id, &attachment_id)
        .await?;
    Ok(StatusCode::NO_CONTENT)
}

pub(crate) async fn list_worktrees(
    State(state): State<AppState>,
) -> ApiResult<Json<Vec<WorktreeInfo>>> {
    Ok(Json(state.manager.worktrees().await?))
}

pub(crate) async fn remove_worktrees(
    State(state): State<AppState>,
    confirmed: Confirmed,
    ApiJson(request): ApiJson<RemoveWorktreesRequest>,
) -> ApiResult<Json<RemoveWorktreesResult>> {
    confirmed.redeem(
        &state,
        &ConfirmAction::RemoveWorktrees {
            worktrees: request.worktrees.clone(),
            discard_unsaved: request.discard_unsaved,
            delete_attachments: request.delete_attachments,
        },
    )?;
    Ok(Json(state.manager.remove_worktrees(request).await?))
}

#[derive(Deserialize)]
pub(crate) struct CleanupQuery {
    task: Option<String>,
}

/// `GET /worktrees/cleanup?task=`: what a clean-up would do; changes nothing.
pub(crate) async fn cleanup_plan(
    State(state): State<AppState>,
    ApiQuery(query): ApiQuery<CleanupQuery>,
) -> ApiResult<Json<CleanupPlan>> {
    let task = query.task.filter(|task| !task.is_empty());
    Ok(Json(state.manager.cleanup_plan(task.as_deref()).await?))
}

/// `POST /worktrees/cleanup`: the token is bound to the whole request, so
/// the items, their commits and `discard_unsaved` are exactly the dialog's.
pub(crate) async fn clean_up(
    State(state): State<AppState>,
    confirmed: Confirmed,
    ApiJson(request): ApiJson<CleanupRequest>,
) -> ApiResult<Json<CleanupResult>> {
    confirmed.redeem(
        &state,
        &ConfirmAction::CleanUp {
            scope: request.scope.clone(),
            items: request.items.clone(),
            discard_unsaved: request.discard_unsaved,
        },
    )?;
    Ok(Json(state.manager.clean_up(request).await?))
}

pub(crate) async fn restore_worktree(
    State(state): State<AppState>,
    Path((session_id, session_repo_id)): Path<(String, String)>,
) -> ApiResult<(StatusCode, Json<SessionRepo>)> {
    let repo = state
        .manager
        .restore_worktree(&session_id, &session_repo_id)
        .await?;
    Ok((StatusCode::CREATED, Json(repo)))
}

/// The Retry of a setup that failed: answers once it ran again.
pub(crate) async fn rerun_setup(
    State(state): State<AppState>,
    Path((session_id, session_repo_id)): Path<(String, String)>,
) -> ApiResult<StatusCode> {
    state
        .manager
        .rerun_setup(&session_id, &session_repo_id)
        .await?;
    Ok(StatusCode::NO_CONTENT)
}

pub(crate) async fn stop_session(
    State(state): State<AppState>,
    Path(session_id): Path<String>,
) -> ApiResult<StatusCode> {
    state.manager.stop(&session_id).await?;
    Ok(StatusCode::ACCEPTED)
}

pub(crate) async fn method_not_allowed() -> ApiFailure {
    ApiFailure::new(
        StatusCode::METHOD_NOT_ALLOWED,
        "this route does not support that method",
    )
}
