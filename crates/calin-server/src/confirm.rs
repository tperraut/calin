//! Confirmed actions over HTTP (GitHub work spec, section 7): the token the
//! web app's page asks for before an action an agent must not take by
//! itself, and, in local mode, the pairing of the browsers that may ask.
//! Every decision about a secret is `calin-auth`'s; this module carries
//! header values to it and its answers back. Nothing here logs a token.

use std::sync::Arc;

use axum::Json;
use axum::extract::{FromRequestParts, Request, State};
use axum::http::header::{COOKIE, HOST, ORIGIN, SEC_WEBSOCKET_PROTOCOL, SET_COOKIE};
use axum::http::request::Parts;
use axum::http::{HeaderMap, HeaderValue, StatusCode};
use axum::middleware::Next;
use axum::response::{IntoResponse, Response};
use calin_auth::{
    BROWSER_KEY_HEADER, BrowserSecret, Confirmations, Credential, Holder, PairedBrowsers, Refusal,
    SystemClock,
};
use calin_proto::{
    BrowserKey, BrowserStatus, CONFIRM_HEADER, ConfirmAction, Confirmation, PairBrowserRequest,
    PairingCode, SOCKET_KEY_PREFIX,
};

use crate::AppState;
use crate::api::{ApiFailure, ApiJson, ApiResult};
use crate::auth::{Caller, header_values};
use crate::guard::is_websocket_upgrade;

/// What the server keeps for confirmed actions.
#[derive(Clone)]
pub(crate) struct Confirming {
    tokens: Arc<Confirmations>,
    browsers: Arc<PairedBrowsers>,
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
        }
    }
}

fn forbidden(message: &str) -> ApiFailure {
    ApiFailure::new(StatusCode::FORBIDDEN, message)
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
fn from_the_app(headers: &HeaderMap, refusal: &str) -> ApiResult<()> {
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
fn paired_browser(state: &AppState, headers: &HeaderMap) -> ApiResult<Holder> {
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
    request: Request,
    next: Next,
) -> Response {
    if matches!(request.extensions().get::<Caller>(), Some(Caller::Local))
        && let Err(refusal) = paired_browser(&state, request.headers())
    {
        return refusal.into_response();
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
    let expires_at = i64::try_from(issued.expires_at.saturating_mul(1000)).unwrap_or(i64::MAX);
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
        Refusal::WrongCode => forbidden("the pairing code is wrong or expired"),
        Refusal::TooManyBrowsers => forbidden("too many browsers are paired"),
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

/// `GET /browser`.
pub(crate) async fn browser_status(
    State(state): State<AppState>,
    headers: HeaderMap,
) -> Json<BrowserStatus> {
    let browsers = &state.confirming.browsers;
    let public = state.sign_in.is_some();
    Json(BrowserStatus {
        public,
        paired: !public && browsers.holder(browser_secret(&headers).as_ref()).is_some(),
        first: !public && browsers.none_paired(),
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
    headers: HeaderMap,
    ApiJson(request): ApiJson<PairBrowserRequest>,
) -> ApiResult<Response> {
    local_only(&state)?;
    from_the_app(&headers, "a browser is only paired from the web app")?;
    let browsers = state.confirming.browsers.clone();
    if browsers.holder(browser_secret(&headers).as_ref()).is_some() {
        return Ok(StatusCode::NO_CONTENT.into_response());
    }
    // Writes the file of paired browsers.
    let secret = tokio::task::spawn_blocking(move || browsers.pair(request.code.as_deref()))
        .await
        .map_err(|_| ApiFailure::new(StatusCode::INTERNAL_SERVER_ERROR, "internal error"))?
        .map_err(refused)?;
    let mut cookie = HeaderValue::from_str(&secret.set_cookie())
        .map_err(|_| ApiFailure::new(StatusCode::INTERNAL_SERVER_ERROR, "internal error"))?;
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
    let expires_at = i64::try_from(issued.expires_at.saturating_mul(1000)).unwrap_or(i64::MAX);
    Ok((
        StatusCode::CREATED,
        Json(PairingCode {
            code: issued.code,
            expires_at,
        }),
    ))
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
        assert_eq!(refusal_answer(Refusal::Locked).0, StatusCode::CONFLICT);
        assert!(refusal_answer(Refusal::Locked).1.contains("browsers.json"));
        assert_eq!(
            refusal_answer(Refusal::NotSaved),
            (StatusCode::INTERNAL_SERVER_ERROR, "internal error")
        );
    }
}
