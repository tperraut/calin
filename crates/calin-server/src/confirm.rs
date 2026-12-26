//! Confirmed actions over HTTP (GitHub work spec, section 7): the token the
//! web app's page asks for before an action an agent must not take by
//! itself, and, in local mode, the pairing of the browsers that may ask.
//! Every decision about a secret is `calin-auth`'s; this module carries
//! header values to it and its answers back. Nothing here logs a token.

use std::sync::Arc;

use axum::extract::{FromRequestParts, Path, Request, State};
use axum::http::header::{COOKIE, HOST, ORIGIN, SEC_WEBSOCKET_PROTOCOL, SET_COOKIE, USER_AGENT};
use axum::http::request::Parts;
use axum::http::{HeaderMap, HeaderValue, StatusCode};
use axum::middleware::Next;
use axum::response::{IntoResponse, Response};
use axum::{Extension, Json};
use calin_auth::{
    BROWSER_KEY_HEADER, BrowserSecret, Confirmations, Credential, Holder, PairedBrowsers,
    PairedWith, Refusal, SystemClock,
};
use calin_proto::{
    BrowserKey, BrowserStatus, CONFIRM_HEADER, ConfirmAction, Confirmation, PairBrowserRequest,
    PairedBrowserInfo, PairingCode, SOCKET_KEY_PREFIX,
};
use tokio::sync::watch;

use crate::AppState;
use crate::account::millis;
use crate::api::{ApiFailure, ApiJson, ApiResult};
use crate::auth::{Caller, client_of, header_values};
use crate::guard::is_websocket_upgrade;
use crate::private::ThroughPrivateOrigin;

/// What the server keeps for confirmed actions.
#[derive(Clone)]
pub(crate) struct Confirming {
    tokens: Arc<Confirmations>,
    browsers: Arc<PairedBrowsers>,
    /// Bumped when a paired browser is revoked, so that the sockets it
    /// opened look again (see `auth::close_with_credential`).
    revoked: Arc<watch::Sender<u64>>,
}

impl Confirming {
    /// In memory: what tests and a server without a data directory get.
    pub(crate) fn in_memory() -> Self {
        Self::with_browsers(Arc::new(PairedBrowsers::in_memory(Arc::new(SystemClock))))
    }

    pub(crate) fn with_browsers(browsers: Arc<PairedBrowsers>) -> Self {
        Self {
            tokens: Arc::new(Confirmations::new(Arc::new(SystemClock))),
            browsers,
            revoked: Arc::new(watch::Sender::new(0)),
        }
    }

    /// Whether `holder` is still paired: what an open socket of a paired
    /// browser checks.
    pub(crate) fn still_paired(&self, holder: &Holder) -> bool {
        self.browsers.still_paired(holder)
    }

    /// Changes each time a paired browser is revoked.
    pub(crate) fn revocations(&self) -> watch::Receiver<u64> {
        self.revoked.subscribe()
    }

    /// Writes the "last seen" times the file is behind on. For shutdown.
    pub(crate) async fn flush(&self) {
        let browsers = self.browsers.clone();
        match tokio::task::spawn_blocking(move || browsers.flush()).await {
            Ok(Ok(())) => {}
            Ok(Err(error)) => {
                tracing::error!(%error, "could not write the paired browsers on shutdown");
            }
            Err(_) => tracing::error!("writing the paired browsers on shutdown panicked"),
        }
    }
}

/// The paired browser a request came from, as [`require_paired_browser`]
/// found it (local mode): the sockets end with its pairing.
#[derive(Clone)]
pub(crate) struct PairedBy(pub(crate) Holder);

fn forbidden(message: &str) -> ApiFailure {
    ApiFailure::new(StatusCode::FORBIDDEN, message)
}

fn internal_error() -> ApiFailure {
    ApiFailure::new(StatusCode::INTERNAL_SERVER_ERROR, "internal error")
}

fn browser_secret(headers: &HeaderMap) -> Option<BrowserSecret> {
    let key = headers
        .get(BROWSER_KEY_HEADER)
        .and_then(|value| value.to_str().ok())
        .or_else(|| socket_key(headers));
    BrowserSecret::from_request(header_values(headers, COOKIE), key)
}

/// A WebSocket handshake's key: one of its subprotocols, as a browser can
/// set no header there (GitHub work spec, 7.1). A script cannot set a
/// `Sec-` header on a page's request, so this is the page's own.
fn socket_key(headers: &HeaderMap) -> Option<&str> {
    if !is_websocket_upgrade(headers) {
        return None;
    }
    header_values(headers, SEC_WEBSOCKET_PROTOCOL)
        .into_iter()
        .flat_map(|value| value.split(','))
        .find_map(|protocol| protocol.trim().strip_prefix(SOCKET_KEY_PREFIX))
}

/// The routes that hand out a token, a code or a pairing answer only the web
/// app's own origin: an `Origin` whose authority is exactly the `Host`. The
/// guard lets any loopback origin through (the dev server); a page on another
/// port of this machine must not get these.
pub(crate) fn from_the_app(headers: &HeaderMap, refusal: &str) -> ApiResult<()> {
    let host = headers.get(HOST).and_then(|value| value.to_str().ok());
    let origin = headers.get(ORIGIN).and_then(|value| value.to_str().ok());
    let same = origin
        .and_then(|origin| origin.split_once("://"))
        .filter(|(scheme, _)| matches!(*scheme, "http" | "https"))
        .zip(host)
        .is_some_and(|((_, authority), host)| authority.eq_ignore_ascii_case(host));
    if same {
        Ok(())
    } else {
        Err(forbidden(refusal))
    }
}

/// The browser a request comes from, when it may confirm actions: a browser
/// session in public mode, a paired browser in local mode.
fn holder(state: &AppState, caller: Option<&Caller>, headers: &HeaderMap) -> ApiResult<Holder> {
    match caller {
        Some(Caller::SignedIn(who)) => match &who.credential {
            Credential::Session { id } => Ok(Holder::session(id)),
            Credential::DeviceToken { .. } => Err(forbidden(
                "a device token cannot confirm this action: it is taken from the web app only",
            )),
        },
        Some(Caller::Local) => paired_browser(state, headers),
        Some(Caller::Anonymous) | None => Err(forbidden("sign-in is required")),
    }
}

/// Local mode: the paired browser a request comes from, by both halves of
/// its secret.
pub(crate) fn paired_browser(state: &AppState, headers: &HeaderMap) -> ApiResult<Holder> {
    state
        .confirming
        .browsers
        .holder(browser_secret(headers).as_ref())
        .ok_or_else(|| refused(Refusal::NotPaired))
}

/// The lock on a route that makes an agent act (GitHub work spec, section
/// 7.1): in local mode only a paired browser gets through, with no token
/// and nothing to click; in public mode signing in is enough.
pub(crate) async fn require_paired_browser(
    State(state): State<AppState>,
    mut request: Request,
    next: Next,
) -> Response {
    if matches!(request.extensions().get::<Caller>(), Some(Caller::Local)) {
        match paired_browser(&state, request.headers()) {
            Ok(holder) => {
                request.extensions_mut().insert(PairedBy(holder));
            }
            Err(refusal) => return refusal.into_response(),
        }
    }
    next.run(request).await
}

/// `POST /confirmations`: a single-use token for `action`, to the web app's
/// page only.
pub(crate) async fn confirm(
    State(state): State<AppState>,
    parts: Parts,
    ApiJson(action): ApiJson<ConfirmAction>,
) -> ApiResult<(StatusCode, Json<Confirmation>)> {
    // A browser always sends one; it must be the app's own origin.
    from_the_app(
        &parts.headers,
        "a confirmation is only given to the web app",
    )?;
    let holder = holder(&state, parts.extensions.get::<Caller>(), &parts.headers)?;
    let issued = state
        .confirming
        .tokens
        .issue(holder, bound_to(&action))
        .map_err(refused)?;
    let expires_at = millis(issued.expires_at);
    Ok((
        StatusCode::CREATED,
        Json(Confirmation {
            token: issued.token,
            expires_at,
        }),
    ))
}

/// The text a token is bound to: the action, as JSON. Built the same way
/// when it is issued and when it is used, so equal actions give equal text.
fn bound_to(action: &ConfirmAction) -> String {
    // Serializing a value of plain fields cannot fail; an empty text would
    // only ever match another failure, and none occurs.
    serde_json::to_string(action).unwrap_or_default()
}

fn refused(refusal: Refusal) -> ApiFailure {
    let (status, message) = refusal_answer(refusal);
    match status {
        StatusCode::INTERNAL_SERVER_ERROR => {
            tracing::error!(%refusal, "a confirmation could not be made");
        }
        _ if matches!(
            refusal,
            Refusal::Unknown | Refusal::OtherHolder | Refusal::OtherAction
        ) =>
        {
            tracing::warn!(%refusal, "a confirmed action was refused");
        }
        _ => {}
    }
    ApiFailure::new(status, message)
}

/// What a client is told of a refusal: less than the log says.
fn refusal_answer(refusal: Refusal) -> (StatusCode, &'static str) {
    let forbidden = |message| (StatusCode::FORBIDDEN, message);
    match refusal {
        Refusal::Random(_) | Refusal::NotSaved => {
            (StatusCode::INTERNAL_SERVER_ERROR, "internal error")
        }
        Refusal::Missing => forbidden("this action needs a confirmation from the web app"),
        Refusal::Expired => forbidden("the confirmation expired: click again"),
        Refusal::Unknown | Refusal::OtherHolder | Refusal::OtherAction => {
            forbidden("this confirmation is not valid for this action")
        }
        Refusal::NotPaired => {
            forbidden("this browser is not paired with Calin: pair it in Settings, This browser")
        }
        Refusal::AlreadyPaired => {
            forbidden("another browser is paired: enter a pairing code from it")
        }
        Refusal::CodeRequired => forbidden(
            "this browser pairs with a code: make one in Settings, This browser, \
             in a browser that is paired already",
        ),
        Refusal::WrongCode => forbidden("the pairing code is wrong or expired"),
        Refusal::TooManyBrowsers => forbidden("too many browsers are paired"),
        Refusal::UnknownBrowser => (StatusCode::NOT_FOUND, "no such paired browser"),
        Refusal::LastBrowser => (
            StatusCode::CONFLICT,
            "this is the only paired browser: pair another one before you revoke it",
        ),
        Refusal::Locked => (
            StatusCode::CONFLICT,
            "the file of paired browsers (browsers.json) could not be read: \
             fix it, or delete it with the server stopped, then start the server",
        ),
    }
}

/// The confirmation a request of a confirmed action carries, and who sent
/// it. Every handler of a confirmed route takes one and redeems it against
/// the action it is about to take.
pub(crate) struct Confirmed {
    token: Option<String>,
    holder: ApiResult<Holder>,
}

impl FromRequestParts<AppState> for Confirmed {
    type Rejection = ApiFailure;

    async fn from_request_parts(parts: &mut Parts, state: &AppState) -> ApiResult<Self> {
        let token = parts
            .headers
            .get(CONFIRM_HEADER)
            .and_then(|value| value.to_str().ok())
            .map(str::to_owned);
        let holder = holder(state, parts.extensions.get::<Caller>(), &parts.headers);
        Ok(Self { token, holder })
    }
}

impl Confirmed {
    /// Uses up the token; `Ok` only when it was issued to this browser for
    /// exactly `action`.
    pub(crate) fn redeem(self, state: &AppState, action: &ConfirmAction) -> ApiResult<()> {
        let holder = self.holder?;
        state
            .confirming
            .tokens
            .redeem(self.token.as_deref(), &holder, &bound_to(action))
            .map_err(refused)
    }
}

/// The second lock on every confirmed route: a request without a token
/// ends here, before its handler reads a byte of its body.
pub(crate) async fn require_confirmation(request: Request, next: Next) -> Response {
    if request.headers().contains_key(CONFIRM_HEADER) {
        next.run(request).await
    } else {
        refused(Refusal::Missing).into_response()
    }
}

/// `GET /browser`. Through a private origin no browser is ever the first
/// (private network spec, section 4).
pub(crate) async fn browser_status(
    State(state): State<AppState>,
    through: Option<Extension<ThroughPrivateOrigin>>,
    headers: HeaderMap,
) -> Json<BrowserStatus> {
    let browsers = &state.confirming.browsers;
    let public = state.sign_in.is_some();
    let private_origin = through.is_some();
    Json(BrowserStatus {
        public,
        paired: !public && browsers.holder(browser_secret(&headers).as_ref()).is_some(),
        first: !public && !private_origin && browsers.none_paired(),
        private_origin,
    })
}

/// Through a private origin, a pairing attempt counts against its client
/// address (private network spec, section 6); `None` elsewhere.
fn pairing_attempt<'a>(
    state: &'a AppState,
    parts: &Parts,
) -> ApiResult<Option<calin_auth::Attempt<'a>>> {
    let Some(network) = state.private.as_deref() else {
        return Ok(None);
    };
    if parts.extensions.get::<ThroughPrivateOrigin>().is_none() {
        return Ok(None);
    }
    // `X-Forwarded-For` counts only from a loopback peer: a local proxy.
    let Some(client) = client_of(parts) else {
        tracing::error!("a request arrived without its peer address");
        return Err(internal_error());
    };
    network.pair_attempts.begin(client).map(Some).map_err(|_| {
        tracing::warn!("pairing attempts from one address are over the limit");
        ApiFailure::new(
            StatusCode::TOO_MANY_REQUESTS,
            "too many pairing attempts from this address: try again in a few minutes",
        )
    })
}

fn local_only(state: &AppState) -> ApiResult<()> {
    if state.sign_in.is_some() {
        return Err(ApiFailure::new(
            StatusCode::CONFLICT,
            "in public mode the browser session is what confirms: there is nothing to pair",
        ));
    }
    Ok(())
}

/// `POST /browser/pair`: the first browser, or one with a code.
pub(crate) async fn pair_browser(
    State(state): State<AppState>,
    parts: Parts,
    ApiJson(request): ApiJson<PairBrowserRequest>,
) -> ApiResult<Response> {
    let headers = &parts.headers;
    local_only(&state)?;
    from_the_app(headers, "a browser is only paired from the web app")?;
    let browsers = state.confirming.browsers.clone();
    if browsers.holder(browser_secret(headers).as_ref()).is_some() {
        return Ok(StatusCode::NO_CONTENT.into_response());
    }
    let through = parts.extensions.get::<ThroughPrivateOrigin>().copied();
    // Counted until it succeeds: a refusal below leaves it a failure.
    let attempt = pairing_attempt(&state, &parts)?;
    // Kept so the list of paired browsers can tell this one from the others.
    let user_agent = headers
        .get(USER_AGENT)
        .and_then(|value| value.to_str().ok())
        .map(str::to_owned);
    // Writes the file of paired browsers.
    let secret = tokio::task::spawn_blocking(move || {
        let (code, agent) = (request.code.as_deref(), user_agent.as_deref());
        // Only loopback may be the first browser (private network spec, section 4).
        match through {
            Some(_) => browsers.pair_with_code(code, agent),
            None => browsers.pair(code, agent),
        }
    })
    .await
    .map_err(|_| internal_error())?
    .map_err(refused)?;
    if let Some(attempt) = attempt {
        attempt.succeeded();
    }
    let set_cookie = match through {
        Some(ThroughPrivateOrigin { https: true }) => secret.set_secure_cookie(),
        _ => secret.set_cookie(),
    };
    let mut cookie = HeaderValue::from_str(&set_cookie).map_err(|_| internal_error())?;
    cookie.set_sensitive(true);
    tracing::info!("a browser was paired");
    // The key in the body: a page of another origin cannot read it.
    let key = BrowserKey {
        key: secret.key().to_owned(),
    };
    let mut response = (StatusCode::CREATED, Json(key)).into_response();
    response.headers_mut().append(SET_COOKIE, cookie);
    Ok(response)
}

/// `POST /browser/codes`: a code for another browser, from a paired one.
pub(crate) async fn pairing_code(
    State(state): State<AppState>,
    headers: HeaderMap,
) -> ApiResult<(StatusCode, Json<PairingCode>)> {
    local_only(&state)?;
    from_the_app(&headers, "a pairing code is only given to the web app")?;
    let issued = state
        .confirming
        .browsers
        .new_code(browser_secret(&headers).as_ref())
        .map_err(refused)?;
    let expires_at = millis(issued.expires_at);
    Ok((
        StatusCode::CREATED,
        Json(PairingCode {
            code: issued.code,
            expires_at,
        }),
    ))
}

/// The paired browser asking, which `require_paired_browser` found in local
/// mode before the handler runs.
fn asking(paired: Option<Extension<PairedBy>>) -> ApiResult<PairedBy> {
    paired
        .map(|Extension(paired)| paired)
        .ok_or_else(|| refused(Refusal::NotPaired))
}

/// `GET /browsers`: the paired browsers, the asking one first (section 7.2).
pub(crate) async fn list_browsers(
    State(state): State<AppState>,
    paired: Option<Extension<PairedBy>>,
) -> ApiResult<Json<Vec<PairedBrowserInfo>>> {
    local_only(&state)?;
    let paired = asking(paired)?;
    let listed = state.confirming.browsers.list(Some(&paired.0));
    Ok(Json(
        listed
            .into_iter()
            .map(|browser| PairedBrowserInfo {
                id: browser.id,
                paired_with: browser.paired_with.map(|how| match how {
                    PairedWith::First => calin_proto::PairedWith::First,
                    PairedWith::Code => calin_proto::PairedWith::Code,
                }),
                user_agent: browser.user_agent,
                paired_at: millis(browser.paired_at),
                last_seen_at: browser.last_seen.map(millis),
                current: browser.current,
            })
            .collect(),
    ))
}

/// `DELETE /browsers/{id}`: unpairs a browser, this one included; never the
/// last one (section 7.2). Its secret, its open sockets and the pairing codes
/// it made end at once.
pub(crate) async fn revoke_browser(
    State(state): State<AppState>,
    paired: Option<Extension<PairedBy>>,
    headers: HeaderMap,
    Path(id): Path<String>,
) -> ApiResult<Response> {
    local_only(&state)?;
    let paired = asking(paired)?;
    from_the_app(&headers, "a browser is only revoked from the web app")?;
    let browsers = state.confirming.browsers.clone();
    // Writes the file of paired browsers.
    let revoked = tokio::task::spawn_blocking(move || browsers.revoke(&id, Some(&paired.0)))
        .await
        .map_err(|_| internal_error())?;
    if matches!(revoked, Ok(_) | Err(Refusal::NotSaved)) {
        state
            .confirming
            .revoked
            .send_modify(|count| *count = count.wrapping_add(1));
        tracing::info!("a paired browser was revoked");
    }
    let itself = match revoked {
        Ok(itself) => itself,
        // Revoked in memory: the browser is refused now, but a restart
        // could bring it back, and the caller must not think otherwise.
        Err(Refusal::NotSaved) => {
            tracing::error!("a revoked browser is not out of browsers.json yet");
            return Err(ApiFailure::new(
                StatusCode::INTERNAL_SERVER_ERROR,
                "revoked, but browsers.json could not be written: \
                 a restart of the server could bring it back",
            ));
        }
        Err(refusal) => return Err(refused(refusal)),
    };
    let mut response = StatusCode::NO_CONTENT.into_response();
    if itself {
        // The cookie half is of no use any more: the browser drops it.
        response.headers_mut().append(
            SET_COOKIE,
            HeaderValue::from_static(BrowserSecret::clear_cookie()),
        );
    }
    Ok(response)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_client_is_told_one_word_for_every_token_that_does_not_fit() {
        let not_valid = refusal_answer(Refusal::Unknown);
        assert_eq!(not_valid.0, StatusCode::FORBIDDEN);
        // Which check failed is the log's to know.
        for refusal in [Refusal::OtherHolder, Refusal::OtherAction] {
            assert_eq!(refusal_answer(refusal), not_valid);
        }
        for refusal in [
            Refusal::Missing,
            Refusal::Expired,
            Refusal::NotPaired,
            Refusal::AlreadyPaired,
            Refusal::WrongCode,
            Refusal::TooManyBrowsers,
        ] {
            assert_eq!(
                refusal_answer(refusal).0,
                StatusCode::FORBIDDEN,
                "{refusal}"
            );
        }
        assert_eq!(
            refusal_answer(Refusal::UnknownBrowser).0,
            StatusCode::NOT_FOUND
        );
        assert_eq!(refusal_answer(Refusal::LastBrowser).0, StatusCode::CONFLICT);
        assert_eq!(refusal_answer(Refusal::Locked).0, StatusCode::CONFLICT);
        assert!(refusal_answer(Refusal::Locked).1.contains("browsers.json"));
        assert_eq!(
            refusal_answer(Refusal::NotSaved),
            (StatusCode::INTERNAL_SERVER_ERROR, "internal error")
        );
    }
}
