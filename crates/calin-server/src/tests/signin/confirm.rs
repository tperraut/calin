//! Confirmed actions (GitHub work spec, section 7): who gets a confirmation
//! token, and that every confirmed route refuses anything but its own.

use calin_proto::{BrowserStatus, Confirmation, PairingCode};

use super::*;

fn action() -> Value {
    json!({ "action": "forget_attachment", "attachment_id": "nope" })
}

const FORGET: &str = "/api/v1/attachments/nope";

/// `path` of the table with numbers where it takes numbers, `x` elsewhere.
fn filled(path: &str) -> String {
    concrete(&path.replace("{number}", "1").replace("{run_id}", "1"))
}

/// A body each confirmed route accepts, so that only the token decides.
fn body_for(path: &str) -> Option<Value> {
    let body = match path {
        "/workflows/{id}" => json!({ "yaml": "version: 1\n", "commit": false }),
        "/worktrees/remove" => json!({ "worktrees": [] }),
        "/project/items" => json!({ "repo_id": "x", "kind": "issue", "number": 1 }),
        "/project/items/{item_id}/status" => json!({ "status_id": "y" }),
        "/repos/{id}/issues/{number}/comments" | "/repos/{id}/pull-requests/{number}/comments" => {
            json!({ "body": "hi" })
        }
        "/repos/{id}/issues/{number}/state" => json!({ "state": "closed" }),
        "/repos/{id}/pull-requests/{number}/reviewers" => json!({ "reviewer": "octocat" }),
        "/repos/{id}/pull-requests/{number}/merge" => {
            json!({ "method": "squash", "confirm": 1, "head_sha": "a".repeat(40) })
        }
        _ => return None,
    };
    Some(body)
}

#[tokio::test]
async fn every_confirmed_route_refuses_no_token_and_a_token_for_anything_else() {
    let dir = TempDir::new().unwrap();
    let app = router(state(&dir, true).await);
    let page = Page::pair(&app).await;
    let mut walked = 0;
    for route in api_routes()
        .into_iter()
        .filter(|route| route.access == Access::Confirmed)
    {
        let path = filled(route.path);
        let body = body_for(route.path);
        let what = format!("{} {path}", route.method);
        // No token, even from the paired page with its origin.
        let builder = page.request(route.method.clone(), &path);
        let request = match &body {
            Some(body) => builder
                .header(CONTENT_TYPE, "application/json")
                .body(Body::from(body.to_string())),
            None => builder.body(Body::empty()),
        };
        call(&app, request.unwrap())
            .await
            .assert_error(StatusCode::FORBIDDEN);
        // A token of this page, for another action.
        let token = page.token(action()).await;
        let reply = page
            .send_with(route.method.clone(), &path, &token, body.clone())
            .await;
        assert_eq!(
            reply.status,
            StatusCode::FORBIDDEN,
            "{what}: {}",
            reply.text()
        );
        // A token that is not one.
        let reply = page
            .send_with(route.method.clone(), &path, &"A".repeat(43), body)
            .await;
        assert_eq!(
            reply.status,
            StatusCode::FORBIDDEN,
            "{what}: {}",
            reply.text()
        );
        walked += 1;
    }
    assert_eq!(walked, 14);
}

/// The routes that make an agent act (GitHub work spec, section 7.1).
pub(super) const PAIRED_ROUTES: [(&str, &str); 25] = [
    ("POST", "/browser/codes"),
    ("GET", "/folders"),
    ("POST", "/home/preview"),
    ("POST", "/home/init"),
    ("POST", "/home/scan"),
    ("POST", "/home/repos"),
    ("POST", "/sessions/{id}/archive"),
    ("POST", "/sessions/{id}/unarchive"),
    ("GET", "/ws"),
    ("GET", "/sessions/{id}/terminals/ws"),
    ("POST", "/sessions"),
    ("POST", "/sessions/{id}/messages"),
    ("POST", "/sessions/{id}/permissions/{request_id}"),
    ("POST", "/sessions/{id}/questions/{question_id}"),
    ("POST", "/sessions/{id}/resume"),
    ("PUT", "/sessions/{id}/effort"),
    ("PUT", "/sessions/{id}/title"),
    ("PUT", "/settings"),
    ("POST", "/sessions/{id}/ship"),
    ("POST", "/automations"),
    ("PUT", "/automations/{id}"),
    ("POST", "/automations/{id}/run"),
    ("POST", "/repos/{id}/pull-requests/{number}/sessions"),
    ("POST", "/repos/{id}/pull-requests/{number}/send-ci"),
    ("POST", "/repos/{id}/pull-requests/{number}/impact"),
];

#[tokio::test]
async fn in_local_mode_a_route_that_makes_an_agent_act_needs_both_halves_of_a_paired_browser() {
    let dir = TempDir::new().unwrap();
    let app = router(state(&dir, true).await);
    let page = Page::pair(&app).await;
    let origin = format!("http://{LOCAL}");
    let not_paired = "this browser is not paired";
    let mut walked = 0;
    for route in api_routes()
        .into_iter()
        .filter(|route| route.access == Access::Paired)
    {
        let path = filled(route.path);
        let what = format!("{} {path}", route.method);
        // A script, with the app's origin, half the secret, or both halves
        // from another page: refused before the handler reads the body.
        for headers in [
            vec![("origin", origin.clone())],
            vec![("cookie", page.cookie.clone())],
            vec![(calin_proto::BROWSER_KEY_HEADER, page.key.clone())],
            vec![
                ("cookie", page.cookie.clone()),
                (calin_proto::BROWSER_KEY_HEADER, "A".repeat(43)),
            ],
        ] {
            let mut builder = request(route.method.clone(), &path);
            for (name, value) in &headers {
                builder = builder.header(*name, value);
            }
            let reply = call(&app, as_stranger(builder.body(Body::empty()).unwrap())).await;
            reply.assert_error(StatusCode::FORBIDDEN);
            assert!(
                reply.text().contains(not_paired),
                "{what}: {}",
                reply.text()
            );
        }
        // The paired page, with no token and nothing confirmed, reaches the
        // handler: whatever it answers, it is not the pairing refusal.
        let reply = call(
            &app,
            page.request(route.method.clone(), &path)
                .header(CONTENT_TYPE, "application/json")
                .body(Body::from("{}"))
                .unwrap(),
        )
        .await;
        assert!(
            !reply.text().contains(not_paired),
            "{what}: {}",
            reply.text()
        );
        assert_ne!(reply.status, StatusCode::FORBIDDEN, "{what}");
        walked += 1;
    }
    assert_eq!(walked, PAIRED_ROUTES.len());

    // The whole flow of a session, as the paired page drives it: started,
    // asked, answered, with no confirmation anywhere.
    let started = call(
        &app,
        page.request(Method::POST, "/api/v1/sessions")
            .header(CONTENT_TYPE, "application/json")
            .body(Body::from(
                json!({ "prompt": "go", "permission_mode": "autonomous" }).to_string(),
            ))
            .unwrap(),
    )
    .await;
    assert_eq!(started.status, StatusCode::CREATED, "{}", started.text());
}

#[tokio::test]
async fn a_file_of_paired_browsers_that_cannot_be_read_refuses_the_routes_that_make_an_agent_act() {
    let dir = TempDir::new().unwrap();
    let file = dir.path().join(BROWSERS_FILE);
    std::fs::write(&file, "not json").unwrap();
    let (browsers, _) = PairedBrowsers::open(file, Arc::new(calin_auth::SystemClock));
    let app = router(state_with_browsers(&dir, Arc::new(browsers)).await);
    let reply = post(
        &app,
        "/api/v1/sessions",
        json!({ "prompt": "go", "permission_mode": "autonomous" }),
    )
    .await;
    reply.assert_error(StatusCode::FORBIDDEN);
}

#[tokio::test]
async fn in_local_mode_only_a_paired_browser_gets_a_confirmation() {
    let dir = TempDir::new().unwrap();
    let app = router(state_with_browsers(&dir, no_paired_browser()).await);
    let origin = format!("http://{LOCAL}");
    let send = |path: &'static str, headers: Vec<(&'static str, String)>, body: Option<Value>| {
        let app = app.clone();
        async move {
            let method = if body.is_some() || path != "/api/v1/browser" {
                Method::POST
            } else {
                Method::GET
            };
            let mut request = request(method, path);
            for (name, value) in headers {
                request = request.header(name, value);
            }
            let body = match body {
                Some(body) => Body::from(body.to_string()),
                None => Body::empty(),
            };
            call(
                &app,
                request
                    .header(CONTENT_TYPE, "application/json")
                    .body(body)
                    .unwrap(),
            )
            .await
        }
    };
    let status = |headers: Vec<(&'static str, String)>| {
        let send = &send;
        async move {
            send("/api/v1/browser", headers, None)
                .await
                .json::<BrowserStatus>()
        }
    };
    let fresh = status(vec![]).await;
    assert_eq!(
        fresh,
        BrowserStatus {
            public: false,
            paired: false,
            first: true
        }
    );

    // A script, with or without the app's origin, before any pairing.
    let ask = |headers| send("/api/v1/confirmations", headers, Some(action()));
    ask(vec![]).await.assert_error(StatusCode::FORBIDDEN);
    ask(vec![("origin", origin.clone())])
        .await
        .assert_error(StatusCode::FORBIDDEN);
    // Pairing needs the app's own origin: none, or a page on another port of
    // this machine, is refused, and nothing pairs.
    for headers in [
        vec![],
        vec![("origin", "http://127.0.0.1:5000".to_owned())],
        vec![("origin", "http://localhost:4680".to_owned())],
    ] {
        let refused = send("/api/v1/browser/pair", headers, Some(json!({}))).await;
        refused.assert_error(StatusCode::FORBIDDEN);
        assert!(refused.set_cookie_free());
    }
    assert!(status(vec![]).await.first);

    let page = Page::pair_first(&app).await;
    let cookie = || ("cookie", page.cookie.clone());
    let key = || (calin_proto::BROWSER_KEY_HEADER, page.key.clone());
    assert!(page.cookie.starts_with("calin_browser="), "{}", page.cookie);
    let paired = status(vec![cookie(), key()]).await;
    assert!(paired.paired && !paired.first);
    assert!(!status(vec![]).await.paired);
    // Half the secret is not the browser: the cookie alone is what a server
    // on another port of this host could be sent; the key alone, a script.
    assert!(!status(vec![cookie()]).await.paired);
    assert!(!status(vec![key()]).await.paired);
    for headers in [
        vec![cookie(), ("origin", origin.clone())],
        vec![key(), ("origin", origin.clone())],
        // Both halves, but from a page on another port.
        vec![
            cookie(),
            key(),
            ("origin", "http://127.0.0.1:5000".to_owned()),
        ],
        // Both halves, no origin: not the web app.
        vec![cookie(), key()],
    ] {
        ask(headers).await.assert_error(StatusCode::FORBIDDEN);
    }
    let token: Confirmation = ask(vec![cookie(), key(), ("origin", origin.clone())])
        .await
        .json();
    // The token works for this browser only.
    let stranger = request(Method::DELETE, FORGET)
        .header(ORIGIN, &origin)
        .header(calin_proto::CONFIRM_HEADER, &token.token)
        .body(Body::empty())
        .unwrap();
    call(&app, stranger)
        .await
        .assert_error(StatusCode::FORBIDDEN);
    // The page's own use passes, and the route answers for itself; once.
    page.send_with(Method::DELETE, FORGET, &token.token, None)
        .await
        .assert_error(StatusCode::NOT_FOUND);
    page.send_with(Method::DELETE, FORGET, &token.token, None)
        .await
        .assert_error(StatusCode::FORBIDDEN);

    // A second browser: not without a code from the first.
    let pair = |code: Option<&str>| {
        let body = code.map_or(json!({}), |code| json!({ "code": code }));
        send(
            "/api/v1/browser/pair",
            vec![("origin", origin.clone())],
            Some(body),
        )
    };
    let refused = pair(None).await;
    refused.assert_error(StatusCode::FORBIDDEN);
    assert!(refused.set_cookie_free());
    pair(Some("ABCD2345"))
        .await
        .assert_error(StatusCode::FORBIDDEN);
    // Only the paired page gets a code, from the app's own origin.
    let codes = |headers| send("/api/v1/browser/codes", headers, None);
    for headers in [
        vec![("origin", origin.clone())],
        vec![cookie(), ("origin", origin.clone())],
        vec![
            cookie(),
            key(),
            ("origin", "http://127.0.0.1:5000".to_owned()),
        ],
    ] {
        codes(headers).await.assert_error(StatusCode::FORBIDDEN);
    }
    let code: PairingCode = codes(vec![cookie(), key(), ("origin", origin.clone())])
        .await
        .json();
    let paired_second = pair(Some(&code.code)).await;
    let set = set_cookie(&paired_second, "calin_browser").unwrap();
    assert!(
        set.ends_with("; Path=/api; Max-Age=34560000; HttpOnly; SameSite=Strict"),
        "{set}"
    );
    let other = Page::from_pairing(&app, &paired_second);
    assert_ne!(other.cookie, page.cookie);
    assert_ne!(other.key, page.key);
    // A token of one paired browser is not the other's.
    let token = page.token(action()).await;
    other
        .send_with(Method::DELETE, FORGET, &token, None)
        .await
        .assert_error(StatusCode::FORBIDDEN);
    other
        .confirmed(Method::DELETE, FORGET, action(), None)
        .await
        .assert_error(StatusCode::NOT_FOUND);
    // Asking again from a paired browser changes nothing.
    let again = send(
        "/api/v1/browser/pair",
        vec![
            ("cookie", other.cookie.clone()),
            (calin_proto::BROWSER_KEY_HEADER, other.key.clone()),
            ("origin", origin.clone()),
        ],
        Some(json!({})),
    )
    .await;
    assert_eq!(again.status, StatusCode::NO_CONTENT);
    assert!(again.set_cookie_free());
}

#[tokio::test]
async fn an_unreadable_file_of_paired_browsers_pairs_nobody() {
    let dir = TempDir::new().unwrap();
    let file = dir.path().join(BROWSERS_FILE);
    std::fs::write(&file, "not json").unwrap();
    let (browsers, loaded) = PairedBrowsers::open(file.clone(), Arc::new(calin_auth::SystemClock));
    assert_eq!(loaded, calin_auth::BrowsersLoaded::Corrupt);
    let app = router(state_with_browsers(&dir, Arc::new(browsers)).await);
    let pair = json_post("/api/v1/browser/pair")
        .header(ORIGIN, format!("http://{LOCAL}"))
        .body(Body::from("{}"))
        .unwrap();
    let refused = call(&app, pair).await;
    refused.assert_error(StatusCode::CONFLICT);
    assert!(
        refused.text().contains("browsers.json"),
        "{}",
        refused.text()
    );
    assert!(refused.set_cookie_free());
    assert_eq!(std::fs::read_to_string(&file).unwrap(), "not json");
}

#[tokio::test]
async fn in_public_mode_a_browser_session_confirms_and_a_device_token_never_does() {
    let public = public_mode(ALICE).await;
    let mut browser = Browser::signed_in(&public.app, &public.provider).await;
    let token = browser.create_token("cli").await.token;

    let status: BrowserStatus = browser.get("/api/v1/browser").await.json();
    assert_eq!(
        status,
        BrowserStatus {
            public: true,
            paired: false,
            first: false
        }
    );
    // Nothing to pair in public mode.
    for path in ["/api/v1/browser/pair", "/api/v1/browser/codes"] {
        browser
            .post(path, json!({}))
            .await
            .assert_error(StatusCode::CONFLICT);
    }

    // A device token is refused, with or without an origin.
    let bearer = format!("Bearer {token}");
    for headers in [
        vec![("host", PUBLIC_HOST), ("authorization", bearer.as_str())],
        vec![
            ("host", PUBLIC_HOST),
            ("authorization", bearer.as_str()),
            ("origin", PUBLIC_URL),
        ],
    ] {
        let mut request = Request::builder()
            .method(Method::POST)
            .uri("/api/v1/confirmations")
            .header(CONTENT_TYPE, "application/json");
        for (name, value) in headers {
            request = request.header(name, value);
        }
        call(
            &public.app,
            request.body(Body::from(action().to_string())).unwrap(),
        )
        .await
        .assert_error(StatusCode::FORBIDDEN);
    }

    // The browser session gets one, and it works once, for it only.
    let issued: Confirmation = browser.post("/api/v1/confirmations", action()).await.json();
    let mut other = Browser::signed_in(&public.app, &public.provider).await;
    let with_header = |browser: &mut Browser, confirm: &str| {
        browser.extra = vec![header(calin_proto::CONFIRM_HEADER, confirm)];
    };
    with_header(&mut other, &issued.token);
    other
        .delete(FORGET)
        .await
        .assert_error(StatusCode::FORBIDDEN);
    let issued: Confirmation = browser.post("/api/v1/confirmations", action()).await.json();
    // The device token with a session's confirmation: still not.
    let by_token = Request::builder()
        .method(Method::DELETE)
        .uri(FORGET)
        .header("host", PUBLIC_HOST)
        .header("authorization", &bearer)
        .header(calin_proto::CONFIRM_HEADER, &issued.token)
        .body(Body::empty())
        .unwrap();
    call(&public.app, by_token)
        .await
        .assert_error(StatusCode::FORBIDDEN);
    let issued: Confirmation = browser.post("/api/v1/confirmations", action()).await.json();
    with_header(&mut browser, &issued.token);
    browser
        .delete(FORGET)
        .await
        .assert_error(StatusCode::NOT_FOUND);
    // Used up.
    browser
        .delete(FORGET)
        .await
        .assert_error(StatusCode::FORBIDDEN);
}
