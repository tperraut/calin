//! The request guard for `/api` and `/auth`: the Host and Origin checks of
//! the remote-access spec, section 1. In local mode they are what keeps a
//! web page the user happens to visit from driving the server; in public
//! mode sign-in comes on top (`auth.rs`) and the Origin check is what stops
//! a cross-site request that carries the session cookie.

use std::net::{Ipv4Addr, Ipv6Addr};

use axum::extract::{Request, State};
use axum::http::header::{HOST, ORIGIN, UPGRADE};
use axum::http::{HeaderMap, HeaderValue, Method, StatusCode};
use axum::middleware::Next;
use axum::response::{IntoResponse, Response};

use calin_auth::{PrivateOrigin, is_private_peer};

use crate::AppState;
use crate::api::ApiFailure;
use crate::auth::peer_ip;
use crate::confirm::paired_browser;
use crate::private::{PrivateArrival, ThroughPrivateOrigin, open_without_pairing};

pub(crate) fn is_api_path(path: &str) -> bool {
    path == "/api" || path.starts_with("/api/")
}

/// The sign-in routes a browser navigates to, and everything else under
/// their prefix: never the web app's.
pub(crate) fn is_auth_path(path: &str) -> bool {
    path == "/auth" || path.starts_with("/auth/")
}

/// The origin users type in public mode, as the guard compares it.
#[derive(Clone, Copy)]
pub(crate) struct PublicSite<'a> {
    /// `https://calin.example.com`
    pub(crate) origin: &'a str,
    /// `calin.example.com`
    pub(crate) authority: &'a str,
}

/// Every name the server answers for beside loopback: the public site, or
/// the trusted private origins (never both: the modes exclude each other).
#[derive(Clone, Copy, Default)]
pub(crate) struct Sites<'a> {
    pub(crate) public: Option<PublicSite<'a>>,
    pub(crate) private: &'a [PrivateOrigin],
}

impl<'a> Sites<'a> {
    /// The private origin whose authority `host` is, exactly (ASCII case
    /// aside): never a suffix or a pattern, so DNS rebinding stays refused.
    pub(crate) fn private_origin(&self, host: &str) -> Option<&'a PrivateOrigin> {
        self.private
            .iter()
            .find(|origin| origin.authority().eq_ignore_ascii_case(host))
    }
}

/// Which listener accepted the request.
#[derive(Clone, Copy, PartialEq, Eq, Debug)]
enum Arrival {
    Loopback,
    /// A private address of private network mode.
    Private,
}

const NO_SUCH_HOST: &str = "this server does not answer for that host";
const NOT_THIS_ORIGIN: &str = "requests from this origin are not allowed";
const NOT_THE_PRIVATE_NETWORK: &str = "this address answers the private network only";
const FORWARDED_ELSEWHERE: &str = "a forwarded request must name a private origin";

pub(crate) async fn guard(
    State(state): State<AppState>,
    mut request: Request,
    next: Next,
) -> Response {
    let arrival = match request.extensions().get::<PrivateArrival>() {
        Some(PrivateArrival) => Arrival::Private,
        None => Arrival::Loopback,
    };
    // Linux takes a packet for a local address on any interface: only the
    // tailnet and this machine may talk to a private listener (spec section 1).
    if arrival == Arrival::Private && !peer_ip(request.extensions()).is_some_and(is_private_peer) {
        return ApiFailure::new(StatusCode::FORBIDDEN, NOT_THE_PRIVATE_NETWORK).into_response();
    }
    let path = request.uri().path();
    // A private listener serves nothing, not even the app's files, to a
    // Host it was not told about.
    if !(is_api_path(path) || is_auth_path(path) || arrival == Arrival::Private) {
        return next.run(request).await;
    }
    let through = match place(request.method(), request.headers(), state.sites(), arrival) {
        Ok(through) => through,
        Err(reason) => return ApiFailure::new(StatusCode::FORBIDDEN, reason).into_response(),
    };
    if let Some(origin) = through {
        // Private network spec, section 4: nothing but pairing answers a
        // browser that is not paired, whatever the route, known or not.
        let path = request.uri().path();
        if is_api_path(path)
            && !open_without_pairing(request.method(), path)
            && let Err(refusal) = paired_browser(&state, request.headers())
        {
            return refusal.into_response();
        }
        request.extensions_mut().insert(ThroughPrivateOrigin {
            https: origin.is_https(),
        });
    }
    next.run(request).await
}

/// Places a request: through a trusted private origin (`Some`), or on
/// loopback or the public site (`None`); `Err` refuses it.
fn place<'s>(
    method: &Method,
    headers: &HeaderMap,
    sites: Sites<'s>,
    arrival: Arrival,
) -> Result<Option<&'s PrivateOrigin>, &'static str> {
    let private = single_host(headers)
        .and_then(|host| sites.private_origin(host))
        // A private listener speaks plain http: an https origin is a local
        // proxy's, which forwards to loopback.
        .filter(|origin| arrival == Arrival::Loopback || !origin.is_https());
    match (private, arrival) {
        (Some(origin), _) => {
            // Exactly that origin, scheme and port included: neither a
            // loopback page nor another private origin drives this one.
            let same = |value: &HeaderValue| value.to_str().is_ok_and(|v| v == origin.origin());
            if checks_origin(method, headers) && !headers.get_all(ORIGIN).iter().all(same) {
                return Err(NOT_THIS_ORIGIN);
            }
            Ok(Some(origin))
        }
        (None, Arrival::Private) => Err(NO_SUCH_HOST),
        // A proxy on this machine (the one an https private origin needs)
        // passes on whatever Host its client chose: a forwarded request
        // that does not name a private origin never gets local mode's rules
        // (private network spec, section 3).
        (None, Arrival::Loopback) if !sites.private.is_empty() && is_forwarded(headers) => {
            Err(FORWARDED_ELSEWHERE)
        }
        (None, Arrival::Loopback) => check(method, headers, sites.public).map(|()| None),
    }
}

/// What a reverse proxy adds to a request it passes on. One of them on a
/// request means it did not start on this machine.
pub(crate) const FORWARDING_HEADERS: [&str; 5] = [
    "forwarded",
    "x-forwarded-for",
    "x-forwarded-host",
    "x-forwarded-proto",
    "x-real-ip",
];

pub(crate) fn is_forwarded(headers: &HeaderMap) -> bool {
    FORWARDING_HEADERS
        .iter()
        .any(|name| headers.contains_key(*name))
}

fn check(
    method: &Method,
    headers: &HeaderMap,
    public: Option<PublicSite<'_>>,
) -> Result<(), &'static str> {
    let host = requested_host(headers, public)?;
    if !checks_origin(method, headers) {
        return Ok(());
    }
    for origin in headers.get_all(ORIGIN) {
        if !host.allows_origin(origin, public) {
            return Err(NOT_THIS_ORIGIN);
        }
    }
    Ok(())
}

/// The Host a request names, once it passed the host check.
struct RequestedHost<'h> {
    host: &'h str,
    loopback: bool,
}

/// DNS rebinding: a hostile page can point its own name at 127.0.0.1, but
/// the browser still sends that name as Host. So the Host must be loopback
/// or, in public mode, the public authority.
fn requested_host<'h>(
    headers: &'h HeaderMap,
    public: Option<PublicSite<'_>>,
) -> Result<RequestedHost<'h>, &'static str> {
    let host = single_host(headers);
    let loopback = host.is_some_and(is_loopback_authority);
    let to_public = host
        .zip(public)
        .is_some_and(|(host, public)| host.eq_ignore_ascii_case(public.authority));
    match host.filter(|_| loopback || to_public) {
        Some(host) => Ok(RequestedHost { host, loopback }),
        None if public.is_some() => Err(NO_SUCH_HOST),
        None => Err("this server only answers on a loopback address"),
    }
}

/// The one Host header, as text. Two Host headers are two answers to
/// "which site is this for": none.
fn single_host(headers: &HeaderMap) -> Option<&str> {
    let mut hosts = headers.get_all(HOST).iter();
    match (hosts.next(), hosts.next()) {
        (Some(host), None) => host.to_str().ok(),
        _ => None,
    }
}

/// Cross-site requests: browsers attach Origin to anything that can change
/// state and to WebSocket handshakes. Clients that are not browsers send none.
fn checks_origin(method: &Method, headers: &HeaderMap) -> bool {
    let reads_only = matches!(*method, Method::GET | Method::HEAD | Method::OPTIONS);
    !reads_only || is_websocket_upgrade(headers)
}

impl RequestedHost<'_> {
    fn allows_origin(&self, origin: &HeaderValue, public: Option<PublicSite<'_>>) -> bool {
        origin.to_str().is_ok_and(|origin| match public {
            None => origin_allowed(origin, self.host),
            // A loopback origin only for a request to loopback itself: a
            // page on http://localhost:1234 must not drive the public site.
            Some(public) => {
                origin == public.origin || (self.loopback && is_loopback_origin(origin))
            }
        })
    }
}

pub(crate) fn is_websocket_upgrade(headers: &HeaderMap) -> bool {
    headers
        .get(UPGRADE)
        .and_then(|value| value.to_str().ok())
        .is_some_and(|value| value.to_ascii_lowercase().contains("websocket"))
}

/// Same origin as the request's Host, or any loopback origin: the Vite dev
/// server runs on another loopback port.
fn origin_allowed(origin: &str, host: &str) -> bool {
    web_origin_authority(origin).is_some_and(|authority| {
        authority.eq_ignore_ascii_case(host) || is_loopback_authority(authority)
    })
}

fn is_loopback_origin(origin: &str) -> bool {
    web_origin_authority(origin).is_some_and(is_loopback_authority)
}

/// The authority of an `http` or `https` origin.
fn web_origin_authority(origin: &str) -> Option<&str> {
    // No scheme includes `null`, which sandboxed frames and local files send.
    let (scheme, authority) = origin.split_once("://")?;
    matches!(scheme, "http" | "https").then_some(authority)
}

/// True for `localhost`, `127.0.0.0/8` and `[::1]`, with or without a port.
pub(crate) fn is_loopback_authority(authority: &str) -> bool {
    let Some(host) = host_of(authority) else {
        return false;
    };
    if let Some(v6) = host.strip_prefix('[').and_then(|h| h.strip_suffix(']')) {
        return v6.parse::<Ipv6Addr>().is_ok_and(|ip| ip.is_loopback());
    }
    host.eq_ignore_ascii_case("localhost")
        || host.parse::<Ipv4Addr>().is_ok_and(|ip| ip.is_loopback())
}

/// The host of `host[:port]`, brackets of an IPv6 literal included.
/// `None` when the port is not a port.
fn host_of(authority: &str) -> Option<&str> {
    let (host, port) = if authority.starts_with('[') {
        authority.split_at(authority.find(']')? + 1)
    } else {
        authority.split_at(authority.rfind(':').unwrap_or(authority.len()))
    };
    let port_ok = match port.strip_prefix(':') {
        Some(digits) => {
            !digits.is_empty() && digits.len() <= 5 && digits.bytes().all(|b| b.is_ascii_digit())
        }
        None => port.is_empty(),
    };
    (port_ok && !host.is_empty()).then_some(host)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_api_and_the_sign_in_routes_are_told_from_the_rest() {
        for path in ["/auth", "/auth/", "/auth/login", "/auth/callback?code=x"] {
            assert!(is_auth_path(path), "{path}");
        }
        for path in ["/", "/authx", "/authorize", "/api/auth", "/x/auth"] {
            assert!(!is_auth_path(path), "{path}");
        }
        for path in ["/api", "/api/", "/api/v1/health"] {
            assert!(is_api_path(path), "{path}");
        }
        for path in ["/", "/apix", "/x/api"] {
            assert!(!is_api_path(path), "{path}");
        }
    }

    #[test]
    fn loopback_hosts_are_recognized() {
        for host in [
            "localhost",
            "LOCALHOST:4680",
            "127.0.0.1",
            "127.0.0.1:4680",
            "127.8.9.10:1",
            "[::1]",
            "[::1]:4680",
        ] {
            assert!(is_loopback_authority(host), "{host}");
        }
        for host in [
            "",
            "example.com",
            "example.com:4680",
            "localhost.example.com",
            "127.0.0.1.example.com",
            "evil@127.0.0.1",
            "192.168.1.5:4680",
            "0.0.0.0",
            "[::]",
            "[2001:db8::1]:4680",
            "::1",
            "localhost:",
            "localhost:port",
            "localhost:123456",
            "[::1]4680",
            "127.1",
        ] {
            assert!(!is_loopback_authority(host), "{host}");
        }
    }

    #[test]
    fn origins_must_match_the_host_or_be_loopback() {
        let host = "127.0.0.1:4680";
        for origin in [
            "http://127.0.0.1:4680",
            "http://localhost:5173",
            "https://localhost",
            "http://[::1]:5173",
        ] {
            assert!(origin_allowed(origin, host), "{origin}");
        }
        for origin in [
            "null",
            "",
            "https://example.com",
            "http://localhost.example.com",
            "http://127.0.0.1:4680.example.com",
            "file://localhost",
            "http://localhost:5173/path",
        ] {
            assert!(!origin_allowed(origin, host), "{origin}");
        }
        // Same origin as a host that is not loopback, for when sign-in lifts that limit.
        assert!(origin_allowed("https://calin.example", "calin.example"));
        assert!(!origin_allowed("https://other.example", "calin.example"));
    }

    const SITE: PublicSite<'static> = PublicSite {
        origin: "https://calin.example.com",
        authority: "calin.example.com",
    };

    fn headers(pairs: &[(&'static str, &'static str)]) -> HeaderMap {
        let mut headers = HeaderMap::new();
        for (name, value) in pairs {
            headers.append(*name, value.parse().unwrap());
        }
        headers
    }

    #[test]
    fn in_public_mode_the_host_is_the_public_one_or_loopback() {
        for host in [
            "calin.example.com",
            "CALIN.example.COM",
            "localhost:4680",
            "127.0.0.1:4680",
            "[::1]:4680",
        ] {
            let headers = headers(&[("host", host)]);
            assert_eq!(check(&Method::GET, &headers, Some(SITE)), Ok(()), "{host}");
        }
        for host in [
            "evil.example",
            "calin.example.com.evil.example",
            "sub.calin.example.com",
            "calin.example.com:443",
            "calin.example.com:8443",
            "calin.example.com.",
            "192.168.1.10:4680",
            "",
        ] {
            let headers = headers(&[("host", host)]);
            assert!(check(&Method::GET, &headers, Some(SITE)).is_err(), "{host}");
        }
        assert!(check(&Method::GET, &HeaderMap::new(), Some(SITE)).is_err());
    }

    #[test]
    fn two_host_or_origin_headers_are_refused_unless_all_would_pass() {
        for public in [None, Some(SITE)] {
            let two_hosts = headers(&[("host", "localhost"), ("host", "evil.example")]);
            assert!(check(&Method::GET, &two_hosts, public).is_err());
            let same_twice = headers(&[("host", "localhost"), ("host", "localhost")]);
            assert!(check(&Method::GET, &same_twice, public).is_err());
            let mixed = headers(&[
                ("host", "localhost"),
                ("origin", "http://localhost"),
                ("origin", "https://evil.example"),
            ]);
            assert!(check(&Method::POST, &mixed, public).is_err());
        }
    }

    #[test]
    fn in_public_mode_only_the_public_origin_drives_the_public_host() {
        let post = |host: &'static str, origin: &'static str| {
            check(
                &Method::POST,
                &headers(&[("host", host), ("origin", origin)]),
                Some(SITE),
            )
        };
        // (host, origin, allowed)
        for (host, origin, allowed) in [
            ("calin.example.com", "https://calin.example.com", true),
            ("localhost:4680", "https://calin.example.com", true),
            ("localhost:4680", "http://localhost:5173", true),
            ("127.0.0.1:4680", "http://127.0.0.1:4680", true),
            // A page on the user's own machine cannot drive the public site.
            ("calin.example.com", "http://localhost:5173", false),
            ("calin.example.com", "http://127.0.0.1:4680", false),
            ("calin.example.com", "http://[::1]:4680", false),
            // Same host, other scheme or port: another origin.
            ("calin.example.com", "http://calin.example.com", false),
            ("calin.example.com", "https://calin.example.com:8443", false),
            ("calin.example.com", "https://calin.example.com/", false),
            ("calin.example.com", "https://CALIN.example.com", false),
            ("calin.example.com", "https://sub.calin.example.com", false),
            ("calin.example.com", "https://evil.example", false),
            ("calin.example.com", "null", false),
            ("calin.example.com", "", false),
            ("localhost:4680", "https://evil.example", false),
            ("localhost:4680", "null", false),
        ] {
            assert_eq!(post(host, origin).is_ok(), allowed, "{host} from {origin}");
        }
        // Reads pass whatever the origin; a WebSocket handshake does not.
        let read = headers(&[
            ("host", "calin.example.com"),
            ("origin", "https://evil.example"),
        ]);
        assert_eq!(check(&Method::GET, &read, Some(SITE)), Ok(()));
        for (origin, allowed) in [
            ("https://calin.example.com", true),
            ("https://evil.example", false),
            ("http://localhost:5173", false),
        ] {
            let handshake = headers(&[
                ("host", "calin.example.com"),
                ("origin", origin),
                ("upgrade", "websocket"),
            ]);
            assert_eq!(
                check(&Method::GET, &handshake, Some(SITE)).is_ok(),
                allowed,
                "{origin}"
            );
        }
        // No Origin at all: a client that is not a browser.
        let bare = headers(&[("host", "calin.example.com")]);
        assert_eq!(check(&Method::POST, &bare, Some(SITE)), Ok(()));
    }

    #[test]
    fn each_refusal_says_why() {
        use axum::http::HeaderValue;
        const HOST: &str = "this server does not answer for that host";
        const LOOPBACK: &str = "this server only answers on a loopback address";
        const ORIGIN: &str = "requests from this origin are not allowed";
        let not_utf8 = |name: &'static str, local: bool| {
            let mut headers = HeaderMap::new();
            if local {
                headers.append("host", HeaderValue::from_static("localhost"));
            }
            headers.append(
                name,
                HeaderValue::from_bytes(b"http://\xfflocalhost").unwrap(),
            );
            headers
        };
        // (method, headers, public, refusal)
        let cases = [
            (Method::GET, HeaderMap::new(), None, Err(LOOPBACK)),
            (Method::GET, HeaderMap::new(), Some(SITE), Err(HOST)),
            (
                Method::GET,
                headers(&[("host", "evil.example")]),
                None,
                Err(LOOPBACK),
            ),
            (
                Method::GET,
                headers(&[("host", "calin.example.com")]),
                None,
                Err(LOOPBACK),
            ),
            (
                Method::GET,
                headers(&[("host", "evil.example")]),
                Some(SITE),
                Err(HOST),
            ),
            (
                Method::GET,
                headers(&[("host", "localhost"), ("host", "localhost")]),
                None,
                Err(LOOPBACK),
            ),
            (
                Method::GET,
                headers(&[("host", "localhost"), ("host", "localhost")]),
                Some(SITE),
                Err(HOST),
            ),
            (Method::GET, not_utf8("host", false), None, Err(LOOPBACK)),
            (Method::GET, not_utf8("host", false), Some(SITE), Err(HOST)),
            // Local mode: a foreign origin, on a write and on a handshake.
            (
                Method::POST,
                headers(&[
                    ("host", "localhost:4680"),
                    ("origin", "https://evil.example"),
                ]),
                None,
                Err(ORIGIN),
            ),
            (
                Method::GET,
                headers(&[
                    ("host", "localhost:4680"),
                    ("origin", "https://evil.example"),
                    ("upgrade", "WebSocket"),
                ]),
                None,
                Err(ORIGIN),
            ),
            (Method::POST, not_utf8("origin", true), None, Err(ORIGIN)),
            (
                Method::POST,
                not_utf8("origin", true),
                Some(SITE),
                Err(ORIGIN),
            ),
            (
                Method::POST,
                headers(&[
                    ("host", "calin.example.com"),
                    ("origin", "https://evil.example"),
                ]),
                Some(SITE),
                Err(ORIGIN),
            ),
            // Every method but GET, HEAD and OPTIONS checks the origin.
            (
                Method::DELETE,
                headers(&[("host", "localhost"), ("origin", "https://evil.example")]),
                None,
                Err(ORIGIN),
            ),
            (
                Method::PATCH,
                headers(&[("host", "localhost"), ("origin", "https://evil.example")]),
                None,
                Err(ORIGIN),
            ),
            (
                Method::HEAD,
                headers(&[("host", "localhost"), ("origin", "https://evil.example")]),
                None,
                Ok(()),
            ),
            (
                Method::OPTIONS,
                headers(&[("host", "localhost"), ("origin", "https://evil.example")]),
                None,
                Ok(()),
            ),
            (
                Method::POST,
                headers(&[("host", "localhost"), ("origin", "http://localhost:5173")]),
                None,
                Ok(()),
            ),
        ];
        for (method, headers, public, refusal) in cases {
            assert_eq!(
                check(&method, &headers, public),
                refusal,
                "{method} {headers:?} public={}",
                public.is_some()
            );
        }
    }
}
