//! Private network mode (`docs/specs/2026-12-05-private-network.md`):
//! through a trusted private origin only a paired browser gets anything, the
//! first browser never pairs there, and the private listener answers only
//! the hosts it was told.

use std::net::IpAddr;
use std::sync::Arc;

use axum::http::header::SET_COOKIE;
use calin_auth::{PrivateConfig, SystemClock};
use calin_proto::{BrowserStatus, PairingCode, PrivateListener};
use tokio::io::{AsyncReadExt, AsyncWriteExt};

use super::signin::concrete;
use super::*;
use crate::private::PrivateArrival;

/// A tailnet address and its MagicDNS name, an https name a local proxy
/// would serve, and the loopback stand-in the browser tests use.
const URLS: &str = "http://100.64.0.5:4680,http://calin.tail.example:4680,\
                    https://secure.tail.example,http://[::1]:4680";
const PRIVATE: &str = "100.64.0.5:4680";
const PRIVATE_ORIGIN: &str = "http://100.64.0.5:4680";
const NOT_PAIRED: &str = "this browser is not paired";

fn network(urls: &str) -> Arc<PrivateNetwork> {
    let config = PrivateConfig::from_urls(urls).unwrap();
    Arc::new(PrivateNetwork::new(config, Arc::new(SystemClock)))
}

fn tailnet_peer(last: u8) -> ConnectInfo<SocketAddr> {
    ConnectInfo(SocketAddr::new(
        IpAddr::V4(std::net::Ipv4Addr::new(100, 64, 0, last)),
        41_000,
    ))
}

/// How a request reaches the server through a private origin.
#[derive(Clone, Copy, Debug)]
enum Way {
    /// On the private listener, from a phone on the tailnet.
    Listener,
    /// On loopback, with the loopback stand-in's Host (a local proxy, or a
    /// process that picked that Host).
    LoopbackStandIn,
}

/// A request through a private origin, with that origin's `Origin`, as a
/// browser there sends it.
fn through(way: Way, method: Method, path: &str) -> axum::http::request::Builder {
    let builder = Request::builder().method(method).uri(path);
    match way {
        Way::Listener => builder
            .header(HOST, PRIVATE)
            .header(ORIGIN, PRIVATE_ORIGIN)
            .extension(PrivateArrival)
            .extension(tailnet_peer(7)),
        Way::LoopbackStandIn => builder
            .header(HOST, "[::1]:4680")
            .header(ORIGIN, "http://[::1]:4680"),
    }
}

fn json_body(builder: axum::http::request::Builder, body: &str) -> Request<Body> {
    builder
        .header(CONTENT_TYPE, "application/json")
        .body(Body::from(body.to_owned()))
        .unwrap()
}

#[tokio::test]
async fn through_a_private_origin_every_route_refuses_a_browser_that_is_not_paired() {
    let dir = TempDir::new().unwrap();
    let app = router(state(&dir, true).await.with_private_network(network(URLS)));
    for way in [Way::Listener, Way::LoopbackStandIn] {
        let mut walked = 0;
        // The whole route list, so that a route added later is walked too,
        // and paths no route has.
        let paths: Vec<(Method, String)> = api_routes()
            .into_iter()
            .map(|route| (route.method, concrete(route.path)))
            .chain([
                (Method::GET, "/api/v1/nope".to_owned()),
                (Method::GET, "/api/v1".to_owned()),
                (Method::GET, "/api/v1/browser/../sessions".to_owned()),
                (Method::DELETE, "/api/v1/browser".to_owned()),
            ])
            .collect();
        for (method, path) in paths {
            let what = format!("{way:?} {method} {path}");
            let reply = call(
                &app,
                as_stranger(json_body(through(way, method.clone(), &path), "{}")),
            )
            .await;
            match (method.as_str(), path.as_str()) {
                ("GET", "/api/v1/browser") => {
                    assert_eq!(reply.status, StatusCode::OK, "{what}");
                    let status: BrowserStatus = reply.json();
                    assert!(
                        status.private_origin && !status.paired && !status.first,
                        "{what}"
                    );
                }
                ("POST", "/api/v1/browser/pair") => {
                    reply.assert_error(StatusCode::FORBIDDEN);
                    assert!(
                        reply.text().contains("pairs with a code"),
                        "{what}: {}",
                        reply.text()
                    );
                }
                _ => {
                    reply.assert_error(StatusCode::FORBIDDEN);
                    assert!(
                        reply.text().contains(NOT_PAIRED),
                        "{what}: {}",
                        reply.text()
                    );
                }
            }
            walked += 1;
        }
        assert_eq!(walked, api_routes().len() + 4);
    }
    // The app's files hold no data: they load, so the pairing screen can.
    let page = call(
        &app,
        as_stranger(
            through(Way::Listener, Method::GET, "/")
                .body(Body::empty())
                .unwrap(),
        ),
    )
    .await;
    assert_eq!(page.status, StatusCode::OK);
}

#[tokio::test]
async fn through_a_private_origin_a_paired_browser_reaches_every_route() {
    let dir = TempDir::new().unwrap();
    let app = router(state(&dir, true).await.with_private_network(network(URLS)));
    // `call` adds the test's paired browser, paired on loopback: one secret
    // whatever the host, as for a browser whose cookie and key came along.
    for route in api_routes() {
        let path = concrete(route.path);
        let what = format!("{} {path}", route.method);
        let reply = call(
            &app,
            json_body(through(Way::Listener, route.method.clone(), &path), "{}"),
        )
        .await;
        assert!(
            !reply.text().contains(NOT_PAIRED),
            "{what}: {}",
            reply.text()
        );
    }
    let sessions = get_through(&app, "/api/v1/sessions").await;
    assert_eq!(sessions.status, StatusCode::OK, "{}", sessions.text());
    // Health tells the app the origins, for its pairing links.
    let health: Health = get_through(&app, "/api/v1/health").await.json();
    let private = health.private_network.expect("private network mode");
    assert_eq!(private.origins.len(), 4);
    assert_eq!(private.origins[0], PRIVATE_ORIGIN);
    assert_eq!(
        private.listeners[0],
        PrivateListener {
            address: PRIVATE.to_owned(),
            // Nothing bound in a test without a socket.
            listening: false
        }
    );
}

async fn get_through(app: &Router, path: &str) -> Reply {
    call(
        app,
        through(Way::Listener, Method::GET, path)
            .body(Body::empty())
            .unwrap(),
    )
    .await
}

#[tokio::test]
async fn the_first_browser_pairs_only_on_loopback_and_the_others_with_its_code() {
    let dir = TempDir::new().unwrap();
    let app = router(
        state_with_browsers(&dir, no_paired_browser())
            .await
            .with_private_network(network(URLS)),
    );
    // Nothing is paired, and still the phone does not pair without a code.
    let status: BrowserStatus = get_through(&app, "/api/v1/browser").await.json();
    assert!(!status.first && status.private_origin);
    for way in [Way::Listener, Way::LoopbackStandIn] {
        let reply = call(
            &app,
            json_body(through(way, Method::POST, "/api/v1/browser/pair"), "{}"),
        )
        .await;
        reply.assert_error(StatusCode::FORBIDDEN);
        assert!(reply.text().contains("pairs with a code"), "{way:?}");
    }
    // On loopback it is the first, as before.
    let status: BrowserStatus = get(&app, "/api/v1/browser").await.json();
    assert!(status.first && !status.private_origin);
    let first = Page::pair_first(&app).await;
    let code: PairingCode = call(
        &app,
        first
            .request(Method::POST, "/api/v1/browser/codes")
            .body(Body::empty())
            .unwrap(),
    )
    .await
    .json();
    // The phone pairs with that code, over plain http: no `Secure` cookie.
    let paired = call(
        &app,
        json_body(
            through(Way::Listener, Method::POST, "/api/v1/browser/pair"),
            &json!({ "code": code.code }).to_string(),
        ),
    )
    .await;
    assert_eq!(paired.status, StatusCode::CREATED, "{}", paired.text());
    let cookie = paired.headers[SET_COOKIE].to_str().unwrap();
    assert!(
        cookie.contains("HttpOnly; SameSite=Strict") && !cookie.contains("Secure"),
        "{cookie}"
    );
    let phone = Page::from_pairing(&app, &paired);
    let sessions = call(
        &app,
        through(Way::Listener, Method::GET, "/api/v1/sessions")
            .header(COOKIE, &phone.cookie)
            .header(BROWSER_KEY, &phone.key)
            .body(Body::empty())
            .unwrap(),
    )
    .await;
    assert_eq!(sessions.status, StatusCode::OK, "{}", sessions.text());

    // Through an https origin (a local TLS proxy), the cookie is `Secure`.
    let code: PairingCode = call(
        &app,
        first
            .request(Method::POST, "/api/v1/browser/codes")
            .body(Body::empty())
            .unwrap(),
    )
    .await
    .json();
    let secure = call(
        &app,
        json_body(
            Request::builder()
                .method(Method::POST)
                .uri("/api/v1/browser/pair")
                .header(HOST, "secure.tail.example")
                .header(ORIGIN, "https://secure.tail.example"),
            &json!({ "code": code.code }).to_string(),
        ),
    )
    .await;
    assert_eq!(secure.status, StatusCode::CREATED, "{}", secure.text());
    let cookie = secure.headers[SET_COOKIE].to_str().unwrap();
    assert!(cookie.ends_with("; Secure"), "{cookie}");
}

#[tokio::test]
async fn the_private_listener_answers_only_the_hosts_and_origins_it_was_told() {
    let dir = TempDir::new().unwrap();
    let app = router(state(&dir, true).await.with_private_network(network(URLS)));
    let on_listener = |method: Method, path: &str, host: &str, origin: Option<&str>| {
        let mut builder = Request::builder()
            .method(method)
            .uri(path)
            .header(HOST, host)
            .extension(PrivateArrival)
            .extension(tailnet_peer(7));
        if let Some(origin) = origin {
            builder = builder.header(ORIGIN, origin);
        }
        builder.body(Body::empty()).unwrap()
    };
    // (method, path, host, origin, refusal or None)
    let refused_host = Some("this server does not answer for that host");
    let refused_origin = Some("requests from this origin are not allowed");
    for (method, path, host, origin, refusal) in [
        // Loopback names, other tailnet names, rebinding: never on this listener,
        // not even for the app's files.
        (Method::GET, "/api/v1/sessions", LOCAL, None, refused_host),
        (Method::GET, "/", LOCAL, None, refused_host),
        (Method::GET, "/", "localhost:4680", None, refused_host),
        (Method::GET, "/", "evil.example", None, refused_host),
        (
            Method::GET,
            "/",
            "calin.tail.example.evil.example:4680",
            None,
            refused_host,
        ),
        (Method::GET, "/", "100.64.0.5:4681", None, refused_host),
        (Method::GET, "/", "100.64.0.5", None, refused_host),
        // An https origin is a local proxy's: never served in plain text here.
        (Method::GET, "/", "secure.tail.example", None, refused_host),
        // The private origin itself, ASCII case aside, and its name.
        (Method::GET, "/", PRIVATE, None, None),
        (Method::GET, "/", "CALIN.tail.example:4680", None, None),
        (
            Method::GET,
            "/api/v1/sessions",
            PRIVATE,
            Some("https://evil.example"),
            None,
        ),
        // A write or a handshake from any origin but exactly this one.
        (
            Method::POST,
            "/api/v1/sessions",
            PRIVATE,
            Some("https://evil.example"),
            refused_origin,
        ),
        (
            Method::POST,
            "/api/v1/sessions",
            PRIVATE,
            Some("http://127.0.0.1:4680"),
            refused_origin,
        ),
        (
            Method::POST,
            "/api/v1/sessions",
            PRIVATE,
            Some("http://localhost:5173"),
            refused_origin,
        ),
        (
            Method::POST,
            "/api/v1/sessions",
            PRIVATE,
            Some("http://calin.tail.example:4680"),
            refused_origin,
        ),
        (
            Method::POST,
            "/api/v1/sessions",
            PRIVATE,
            Some("https://100.64.0.5:4680"),
            refused_origin,
        ),
        (
            Method::POST,
            "/api/v1/sessions",
            PRIVATE,
            Some("null"),
            refused_origin,
        ),
    ] {
        let what = format!("{method} {path} Host {host} Origin {origin:?}");
        let reply = call(&app, on_listener(method, path, host, origin)).await;
        match refusal {
            Some(reason) => {
                reply.assert_error(StatusCode::FORBIDDEN);
                assert!(reply.text().contains(reason), "{what}: {}", reply.text());
            }
            None => assert!(
                !reply.text().contains("does not answer") && !reply.text().contains("this origin"),
                "{what}: {}",
                reply.text()
            ),
        }
    }
    // Through the private origin the page's socket source is that origin.
    let reply = call(&app, on_listener(Method::GET, "/", PRIVATE, None)).await;
    let policy = reply.headers[axum::http::header::CONTENT_SECURITY_POLICY]
        .to_str()
        .unwrap();
    assert!(
        policy.contains("connect-src 'self' ws://100.64.0.5:4680;"),
        "{policy}"
    );
    assert!(
        !reply
            .headers
            .contains_key(axum::http::header::STRICT_TRANSPORT_SECURITY)
    );
    // Loopback is unchanged.
    let local = get(&app, "/api/v1/sessions").await;
    assert_eq!(local.status, StatusCode::OK);
    let stranger = call(
        &app,
        as_stranger(
            request(Method::GET, "/api/v1/sessions")
                .body(Body::empty())
                .unwrap(),
        ),
    )
    .await;
    assert_eq!(
        stranger.status,
        StatusCode::OK,
        "local mode reads stay open on loopback"
    );
}

#[tokio::test]
async fn wrong_codes_through_a_private_origin_are_limited_per_address() {
    let dir = TempDir::new().unwrap();
    let app = router(
        state_with_browsers(&dir, no_paired_browser())
            .await
            .with_private_network(network(URLS)),
    );
    Page::pair_first(&app).await;
    let try_code = |peer: u8| {
        let request = json_body(
            Request::builder()
                .method(Method::POST)
                .uri("/api/v1/browser/pair")
                .header(HOST, PRIVATE)
                .header(ORIGIN, PRIVATE_ORIGIN)
                .extension(PrivateArrival)
                .extension(tailnet_peer(peer)),
            r#"{"code":"WRONGWRO"}"#,
        );
        call(&app, request)
    };
    for _ in 0..10 {
        try_code(7).await.assert_error(StatusCode::FORBIDDEN);
    }
    let limited = try_code(7).await;
    limited.assert_error(StatusCode::TOO_MANY_REQUESTS);
    // Another device is not held back by this one.
    try_code(8).await.assert_error(StatusCode::FORBIDDEN);
    // Loopback is not counted.
    for _ in 0..12 {
        let reply = post(&app, "/api/v1/browser/pair", json!({ "code": "WRONGWRO" })).await;
        assert_ne!(reply.status, StatusCode::TOO_MANY_REQUESTS);
    }
}

#[tokio::test]
async fn the_tool_endpoint_never_answers_through_a_private_origin() {
    let agent = catalog::agent().await;
    let app = router(agent.state.clone().with_private_network(network(URLS)));
    let ping = || Body::from(json!({ "jsonrpc": "2.0", "id": 1, "method": "ping" }).to_string());
    let tool = |host: &str, arrival: bool| {
        let mut builder = Request::builder()
            .method(Method::POST)
            .uri(&agent.endpoint)
            .header(HOST, host)
            .header(CONTENT_TYPE, "application/json")
            .extension(ConnectInfo(PEER));
        if arrival {
            builder = builder.extension(PrivateArrival);
        }
        builder.body(ping()).unwrap()
    };
    // From loopback, straight: it answers.
    assert_eq!(call(&app, tool(LOCAL, false)).await.status, StatusCode::OK);
    // The loopback stand-in is a loopback peer and a loopback Host, and
    // still never the tool endpoint; neither is the private listener.
    for (host, arrival) in [("[::1]:4680", false), ("[::1]:4680", true), (LOCAL, true)] {
        let reply = call(&app, tool(host, arrival)).await;
        assert!(
            matches!(reply.status, StatusCode::NOT_FOUND | StatusCode::FORBIDDEN),
            "{host} {arrival}: {} {}",
            reply.status,
            reply.text()
        );
        assert_ne!(reply.status, StatusCode::OK);
    }
}

/// A port free on `[::1]`, the loopback stand-in for a tailnet address: every
/// Linux and macOS has it, while macOS has no `127.0.0.2` until aliased.
async fn free_stand_in_port() -> u16 {
    let probe = tokio::net::TcpListener::bind("[::1]:0").await.unwrap();
    probe.local_addr().unwrap().port()
}

/// The status line of a plain HTTP request to `addr` naming `host`.
async fn status_line(addr: SocketAddr, host: &str) -> String {
    let mut stream = TcpStream::connect(addr).await.unwrap();
    let request = format!("GET / HTTP/1.1\r\nHost: {host}\r\nConnection: close\r\n\r\n");
    stream.write_all(request.as_bytes()).await.unwrap();
    let mut answer = Vec::new();
    stream.read_to_end(&mut answer).await.unwrap();
    String::from_utf8_lossy(&answer)
        .lines()
        .next()
        .unwrap_or_default()
        .to_owned()
}

#[tokio::test(flavor = "multi_thread", worker_threads = 2)]
async fn a_real_private_listener_serves_paired_sockets_and_only_its_hosts() {
    let dir = TempDir::new().unwrap();
    let port = free_stand_in_port().await;
    let origin = format!("http://[::1]:{port}");
    let state = state(&dir, true)
        .await
        .with_private_network(network(&origin));
    let server = Server::bind("127.0.0.1:0".parse().unwrap(), state.clone())
        .await
        .unwrap();
    let local = server.local_addr().unwrap();
    let (stop, stopped) = tokio::sync::oneshot::channel::<()>();
    let served = tokio::spawn(server.run(async move {
        let _ = stopped.await;
    }));
    let private: SocketAddr = format!("[::1]:{port}").parse().unwrap();

    // Health says it listens once it does.
    let app = router(state.clone());
    let health: Health = get(&app, "/api/v1/health").await.json();
    assert!(health.private_network.unwrap().listeners[0].listening);

    // Its own host only.
    assert!(
        status_line(private, &format!("[::1]:{port}"))
            .await
            .contains("200")
    );
    assert!(
        status_line(private, &local.to_string())
            .await
            .contains("403")
    );
    assert!(status_line(private, "localhost").await.contains("403"));

    let url = format!("ws://[::1]:{port}/api/v1/ws");
    let handshake = |origin: &str, paired: bool| {
        let mut request = if paired {
            paired_socket(&url)
        } else {
            url.as_str().into_client_request().unwrap()
        };
        request
            .headers_mut()
            .insert(ORIGIN, origin.parse().unwrap());
        tokio_tungstenite::connect_async(request)
    };
    let refused = |result: Result<_, tokio_tungstenite::tungstenite::Error>| match result {
        Err(tokio_tungstenite::tungstenite::Error::Http(response)) => response.status(),
        Ok(_) => panic!("the handshake was accepted"),
        Err(other) => panic!("expected a refused handshake, got {other:?}"),
    };
    // Not paired, or from another origin: refused.
    assert_eq!(
        refused(handshake(&origin, false).await),
        StatusCode::FORBIDDEN
    );
    assert_eq!(
        refused(handshake(&format!("http://{local}"), true).await),
        StatusCode::FORBIDDEN
    );
    assert_eq!(
        refused(handshake("http://localhost:5173", true).await),
        StatusCode::FORBIDDEN
    );
    // The paired page of this origin: accepted.
    let (mut client, _) = handshake(&origin, true).await.unwrap();
    send(&mut client, &ClientMsg::Ping).await;
    assert_eq!(next(&mut client).await, ServerMsg::Pong);
    // The terminal socket too: refused unpaired.
    for path in ["/sessions/x/terminals/ws", "/terminals/ws"] {
        let terminal = format!("ws://[::1]:{port}/api/v1{path}");
        let mut request = terminal.as_str().into_client_request().unwrap();
        request
            .headers_mut()
            .insert(ORIGIN, origin.parse().unwrap());
        assert_eq!(
            refused(tokio_tungstenite::connect_async(request).await),
            StatusCode::FORBIDDEN,
            "{path}"
        );
    }

    stop.send(()).unwrap();
    tokio::time::timeout(TIMEOUT, served)
        .await
        .unwrap()
        .unwrap()
        .unwrap();
}

#[tokio::test]
async fn the_private_listener_answers_only_peers_on_the_tailnet_or_this_machine() {
    let dir = TempDir::new().unwrap();
    let app = router(state(&dir, true).await.with_private_network(network(URLS)));
    let from = |peer: &str, path: &str| {
        Request::builder()
            .uri(path)
            .header(HOST, PRIVATE)
            .extension(PrivateArrival)
            .extension(ConnectInfo(SocketAddr::new(peer.parse().unwrap(), 41_000)))
            .body(Body::empty())
            .unwrap()
    };
    // A LAN neighbour that routes the tailnet address to this machine.
    for peer in ["192.168.50.2", "10.0.0.3", "203.0.113.9", "fd00::1"] {
        for path in ["/", "/api/v1/browser"] {
            let reply = call(&app, as_stranger(from(peer, path))).await;
            reply.assert_error(StatusCode::FORBIDDEN);
            assert!(
                reply.text().contains("private network only"),
                "{peer} {path}"
            );
        }
    }
    for peer in [
        "100.64.0.7",
        "fd7a:115c:a1e0::7",
        "127.0.0.1",
        "::ffff:100.64.0.7",
    ] {
        let reply = call(&app, as_stranger(from(peer, "/api/v1/browser"))).await;
        assert_eq!(reply.status, StatusCode::OK, "{peer}: {}", reply.text());
    }
}

#[tokio::test]
async fn a_forwarded_request_on_loopback_never_gets_local_rules_in_this_mode() {
    let dir = TempDir::new().unwrap();
    // A fresh home, where local rules would pair the first browser silently.
    let app = router(
        state_with_browsers(&dir, no_paired_browser())
            .await
            .with_private_network(network(URLS)),
    );
    for name in crate::guard::FORWARDING_HEADERS {
        for (method, path) in [
            (Method::GET, "/api/v1/sessions"),
            (Method::GET, "/api/v1/settings"),
            (Method::POST, "/api/v1/browser/pair"),
        ] {
            let request = json_body(
                request(method.clone(), path)
                    .header(ORIGIN, format!("http://{LOCAL}"))
                    .header(name, "100.64.0.9"),
                "{}",
            );
            let reply = call(&app, request).await;
            reply.assert_error(StatusCode::FORBIDDEN);
            assert!(
                reply.text().contains("must name a private origin"),
                "{name} {method} {path}: {}",
                reply.text()
            );
        }
    }
    // Forwarded with a private origin's Host: that origin's rules.
    let reply = call(
        &app,
        json_body(
            Request::builder()
                .method(Method::POST)
                .uri("/api/v1/browser/pair")
                .header(HOST, "secure.tail.example")
                .header(ORIGIN, "https://secure.tail.example")
                .header("x-forwarded-for", "100.64.0.9"),
            "{}",
        ),
    )
    .await;
    assert!(
        reply.text().contains("pairs with a code"),
        "{}",
        reply.text()
    );
    // Not forwarded: local mode as before.
    assert_eq!(get(&app, "/api/v1/sessions").await.status, StatusCode::OK);
    // Without private network mode a forwarded loopback request is unchanged.
    let dir = TempDir::new().unwrap();
    let local = router(state(&dir, true).await);
    let forwarded = call(
        &local,
        request(Method::GET, "/api/v1/sessions")
            .header("x-forwarded-for", "192.0.2.1")
            .body(Body::empty())
            .unwrap(),
    )
    .await;
    assert_eq!(forwarded.status, StatusCode::OK);
}

#[tokio::test]
async fn tailnet_ipv6_devices_are_limited_one_by_one() {
    let dir = TempDir::new().unwrap();
    let app = router(
        state_with_browsers(&dir, no_paired_browser())
            .await
            .with_private_network(network("http://[fd7a:115c:a1e0::5]:4680")),
    );
    Page::pair_first(&app).await;
    let try_code = |peer: &str| {
        let request = json_body(
            Request::builder()
                .method(Method::POST)
                .uri("/api/v1/browser/pair")
                .header(HOST, "[fd7a:115c:a1e0::5]:4680")
                .header(ORIGIN, "http://[fd7a:115c:a1e0::5]:4680")
                .extension(PrivateArrival)
                .extension(ConnectInfo(SocketAddr::new(peer.parse().unwrap(), 41_000))),
            r#"{"code":"WRONGWRO"}"#,
        );
        call(&app, request)
    };
    for _ in 0..10 {
        try_code("fd7a:115c:a1e0::7")
            .await
            .assert_error(StatusCode::FORBIDDEN);
    }
    try_code("fd7a:115c:a1e0::7")
        .await
        .assert_error(StatusCode::TOO_MANY_REQUESTS);
    try_code("fd7a:115c:a1e0::8")
        .await
        .assert_error(StatusCode::FORBIDDEN);
}
