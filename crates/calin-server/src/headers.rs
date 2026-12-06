//! The headers every response carries, in both modes: what a browser may
//! load and where from, and what may be cached.

use axum::extract::{Request, State};
use axum::http::HeaderValue;
use axum::http::header::{
    CACHE_CONTROL, CONTENT_SECURITY_POLICY, HOST, REFERRER_POLICY, STRICT_TRANSPORT_SECURITY,
    X_CONTENT_TYPE_OPTIONS, X_FRAME_OPTIONS,
};
use axum::middleware::Next;
use axum::response::Response;

use crate::AppState;
use crate::guard::{Sites, is_api_path, is_auth_path, is_loopback_authority};

/// What the web app really loads, and nothing else. Checked against the
/// built app (`apps/app/dist`): it references no other origin, has no
/// inline script, and uses neither `eval` nor workers from `blob:`.
///
/// - `script-src 'self'`: the bundles under `/assets`.
/// - `style-src 'self' 'unsafe-inline'`: the stylesheets, plus the `style`
///   attributes the app sets (state colours, the graph's positions) and the
///   `<style>` elements the terminal (xterm) and the editor (CodeMirror)
///   create at run time.
/// - `img-src` and `font-src` with `data:`: the bundler inlines small files
///   as `data:` URLs (the fonts are self-hosted under `/assets`), and the
///   editor's own CSS holds one. No `blob:`: the app previews no picked file.
/// - `connect-src 'self'` and the page's own WebSocket origin (added per
///   request): the REST API and the two sockets. Not every browser reads
///   `'self'` as covering `ws:`.
/// - `manifest-src` and `worker-src 'self'`: the installable app of the
///   remote-access spec, section 6, and the `/sw.js` that retires the old
///   app's service worker.
/// - `frame-src 'self'`: the Artifacts view frames an agent's page, served by
///   this server with a sandbox of its own (`api::ARTIFACT_PAGE_CSP`).
/// - `form-action 'self'`: no form posts to the provider.
const CSP_BEFORE_SOCKET: &str = "default-src 'none'; script-src 'self'; \
    style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self' data:; \
    connect-src 'self'";
const CSP_AFTER_SOCKET: &str = "; manifest-src 'self'; worker-src 'self'; frame-src 'self'; \
    frame-ancestors 'none'; base-uri 'self'; form-action 'self'";
/// The policy when the request's Host is not one the server knows.
const CSP_WITHOUT_SOCKET: &str = "default-src 'none'; script-src 'self'; \
    style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self' data:; \
    connect-src 'self'; manifest-src 'self'; worker-src 'self'; frame-src 'self'; \
    frame-ancestors 'none'; base-uri 'self'; form-action 'self'";

/// One year, as the remote-access spec asks. Only the host itself: its
/// sibling subdomains are not Calin's to decide for.
const HSTS: &str = "max-age=31536000";

/// The WebSocket origin of the page a request for `host` serves, or nothing
/// when `host` is not a name this server answers to. Only such a name is
/// ever written into the policy: the Host header is the client's to choose.
fn socket_source(host: Option<&str>, sites: Sites<'_>) -> Option<String> {
    let host = host?;
    // The policy syntax has no IPv6 literal; `'self'` has to do for `[::1]`.
    if host.starts_with('[') {
        return None;
    }
    if let Some(private) = sites.private_origin(host) {
        let scheme = if private.is_https() { "wss" } else { "ws" };
        return Some(format!("{scheme}://{}", private.authority()));
    }
    if let Some(public) = sites.public
        && host.eq_ignore_ascii_case(public.authority)
    {
        let scheme = if public.origin.starts_with("https://") {
            "wss"
        } else {
            "ws"
        };
        return Some(format!("{scheme}://{}", public.authority));
    }
    is_loopback_authority(host).then(|| format!("ws://{}", host.to_ascii_lowercase()))
}

fn content_security_policy(host: Option<&str>, sites: Sites<'_>) -> HeaderValue {
    socket_source(host, sites)
        .and_then(|source| {
            HeaderValue::from_str(&format!("{CSP_BEFORE_SOCKET} {source}{CSP_AFTER_SOCKET}")).ok()
        })
        .unwrap_or(HeaderValue::from_static(CSP_WITHOUT_SOCKET))
}

pub(crate) async fn security_headers(
    State(state): State<AppState>,
    request: Request,
    next: Next,
) -> Response {
    let sites = state.sites();
    let host = request
        .headers()
        .get(HOST)
        .and_then(|value| value.to_str().ok());
    let policy = content_security_policy(host, sites);
    let path = request.uri().path();
    // Answers of the API and of sign-in are about one caller at one moment.
    let private = is_api_path(path) || is_auth_path(path);

    let mut response = next.run(request).await;
    let headers = response.headers_mut();
    headers.insert(X_CONTENT_TYPE_OPTIONS, HeaderValue::from_static("nosniff"));
    headers.insert(REFERRER_POLICY, HeaderValue::from_static("same-origin"));
    // An artifact is framed by the app (`api::get_artifact_file`); everything else never is.
    headers
        .entry(X_FRAME_OPTIONS)
        .or_insert(HeaderValue::from_static("DENY"));
    // An attachment brings a stricter policy of its own (`api::get_attachment`).
    headers.entry(CONTENT_SECURITY_POLICY).or_insert(policy);
    // Never in private network mode (its spec, section 5).
    if sites.public.is_some() {
        headers.insert(STRICT_TRANSPORT_SECURITY, HeaderValue::from_static(HSTS));
    }
    if private {
        headers.insert(CACHE_CONTROL, HeaderValue::from_static("no-store"));
    }
    response
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::guard::PublicSite;

    const SITE: PublicSite<'static> = PublicSite {
        origin: "https://calin.example.com",
        authority: "calin.example.com",
    };

    fn on(public: Option<PublicSite<'_>>) -> Sites<'_> {
        Sites {
            public,
            private: &[],
        }
    }

    #[test]
    fn through_a_private_origin_the_socket_source_is_that_origin() {
        let config = calin_auth::PrivateConfig::from_urls(
            "http://100.64.0.5:4680,http://Calin.Tail.example:4680,https://calin.tail.example,\
             http://[fd7a:115c:a1e0::5]:4680",
        )
        .unwrap();
        let sites = Sites {
            public: None,
            private: config.origins(),
        };
        for (host, expected) in [
            ("100.64.0.5:4680", Some("ws://100.64.0.5:4680")),
            (
                "CALIN.tail.example:4680",
                Some("ws://calin.tail.example:4680"),
            ),
            ("calin.tail.example", Some("wss://calin.tail.example")),
            ("[fd7a:115c:a1e0::5]:4680", None),
            ("127.0.0.1:4680", Some("ws://127.0.0.1:4680")),
            ("100.64.0.5:4681", None),
            ("100.64.0.6:4680", None),
            ("evil.tail.example:4680", None),
            ("100.64.0.5:4680 https://evil.example", None),
        ] {
            assert_eq!(
                socket_source(Some(host), sites).as_deref(),
                expected,
                "{host}"
            );
        }
    }

    #[test]
    fn the_two_spellings_of_the_policy_differ_only_by_the_socket_source() {
        assert_eq!(
            format!("{CSP_BEFORE_SOCKET}{CSP_AFTER_SOCKET}"),
            CSP_WITHOUT_SOCKET
        );
    }

    #[test]
    fn the_socket_source_is_the_pages_own_origin_and_never_what_a_client_made_up() {
        // (host, public mode, expected)
        for (host, public, expected) in [
            ("127.0.0.1:4680", None, Some("ws://127.0.0.1:4680")),
            ("LOCALHOST:4680", None, Some("ws://localhost:4680")),
            ("localhost", None, Some("ws://localhost")),
            ("[::1]:4680", None, None),
            ("calin.example.com", None, None),
            ("evil.example", None, None),
            ("x; script-src *", None, None),
            ("localhost:1 https://evil.example", None, None),
            (
                "calin.example.com",
                Some(SITE),
                Some("wss://calin.example.com"),
            ),
            (
                "Calin.Example.com",
                Some(SITE),
                Some("wss://calin.example.com"),
            ),
            ("127.0.0.1:4680", Some(SITE), Some("ws://127.0.0.1:4680")),
            ("evil.example", Some(SITE), None),
            ("calin.example.com; script-src *", Some(SITE), None),
        ] {
            assert_eq!(
                socket_source(Some(host), on(public)).as_deref(),
                expected,
                "{host}"
            );
        }
        assert_eq!(socket_source(None, on(Some(SITE))), None);
        // The development switch: a public origin over plain http.
        let dev = PublicSite {
            origin: "http://localhost:4680",
            authority: "localhost:4680",
        };
        assert_eq!(
            socket_source(Some("localhost:4680"), on(Some(dev))).as_deref(),
            Some("ws://localhost:4680")
        );
    }

    #[test]
    fn the_policy_names_every_directive_once() {
        let policy = content_security_policy(Some("calin.example.com"), on(Some(SITE)));
        assert_eq!(
            policy.to_str().unwrap(),
            "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; \
             img-src 'self' data:; font-src 'self' data:; \
             connect-src 'self' wss://calin.example.com; manifest-src 'self'; \
             worker-src 'self'; frame-src 'self'; frame-ancestors 'none'; base-uri 'self'; \
             form-action 'self'"
        );
        let unknown = content_security_policy(Some("evil.example"), on(Some(SITE)));
        assert_eq!(unknown.to_str().unwrap(), CSP_WITHOUT_SOCKET);
    }
}
