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
        "/worktrees/cleanup" => json!({ "scope": { "scope": "unused" }, "items": [] }),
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
    assert_eq!(walked, 15);
}

/// The routes that make an agent act (GitHub work spec, section 7.1).
pub(super) const PAIRED_ROUTES: [(&str, &str); 44] = [
    ("GET", "/github/attachments/{id}"),
    ("POST", "/gcloud/login"),
    ("POST", "/gcloud/login/code"),
    ("DELETE", "/gcloud/login"),
    ("POST", "/browser/codes"),
    ("GET", "/browsers"),
    ("DELETE", "/browsers/{id}"),
    ("GET", "/folders"),
    ("POST", "/home/preview"),
    ("POST", "/home/init"),
    ("POST", "/home/scan"),
    ("POST", "/home/repos"),
    ("POST", "/home/pull"),
    ("PUT", "/repos/{id}/commands"),
    ("PUT", "/repos/{id}/default-branch"),
    ("POST", "/repos/{id}/default-branch/refresh"),
    ("POST", "/repo-proposals/{id}/accept"),
    ("DELETE", "/repo-proposals/{id}"),
    ("POST", "/sessions/{id}/archive"),
    ("POST", "/sessions/{id}/unarchive"),
    ("GET", "/ws"),
    ("GET", "/sessions/{id}/terminals/ws"),
    ("GET", "/terminals/ws"),
    ("POST", "/sessions"),
    ("GET", "/sessions/{id}/conversation"),
    ("POST", "/sessions/{id}/messages"),
    ("POST", "/sessions/{id}/inputs/{input_id}/withdraw"),
    ("POST", "/sessions/{id}/permissions/{request_id}"),
    ("POST", "/sessions/{id}/questions/{question_id}"),
    ("POST", "/sessions/{id}/resume"),
    ("PUT", "/sessions/{id}/model"),
    ("PUT", "/sessions/{id}/todo"),
    ("PUT", "/sessions/{id}/effort"),
    ("PUT", "/sessions/{id}/auto-resume"),
    ("PUT", "/sessions/{id}/advisor"),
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
            first: true,
            private_origin: false,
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
            first: false,
            private_origin: false,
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

impl Page {
    async fn browsers(&self) -> Reply {
        call(
            &self.app,
            self.request(Method::GET, "/api/v1/browsers")
                .body(Body::empty())
                .unwrap(),
        )
        .await
    }

    async fn listed(&self) -> Vec<calin_proto::PairedBrowserInfo> {
        let reply = self.browsers().await;
        assert_eq!(reply.status, StatusCode::OK, "{}", reply.text());
        reply.json()
    }

    /// The id the list gives this page's own browser.
    async fn own_id(&self) -> String {
        let listed = self.listed().await;
        assert!(listed[0].current, "the asking browser comes first");
        listed[0].id.clone()
    }

    async fn revoke(&self, id: &str) -> Reply {
        call(
            &self.app,
            self.request(Method::DELETE, &format!("/api/v1/browsers/{id}"))
                .body(Body::empty())
                .unwrap(),
        )
        .await
    }

    /// Pairs another browser with a code this page makes, as `user_agent`.
    async fn pair_another(&self, user_agent: &str) -> Page {
        let reply = call(
            &self.app,
            self.request(Method::POST, "/api/v1/browser/codes")
                .body(Body::empty())
                .unwrap(),
        )
        .await;
        let code: PairingCode = reply.json();
        let request = json_post("/api/v1/browser/pair")
            .header(ORIGIN, format!("http://{LOCAL}"))
            .header(axum::http::header::USER_AGENT, user_agent)
            .body(Body::from(json!({ "code": code.code }).to_string()))
            .unwrap();
        Page::from_pairing(&self.app, &call(&self.app, as_stranger(request)).await)
    }

    /// Whether the server takes this page for a paired browser.
    async fn is_paired(&self) -> bool {
        let reply = call(
            &self.app,
            self.request(Method::GET, "/api/v1/browser")
                .body(Body::empty())
                .unwrap(),
        )
        .await;
        reply.json::<BrowserStatus>().paired
    }
}

#[tokio::test]
async fn a_paired_browser_lists_the_others_and_revokes_one_which_is_refused_at_once() {
    use calin_proto::PairedWith;
    let dir = TempDir::new().unwrap();
    let app = router(state_with_browsers(&dir, no_paired_browser()).await);
    let first = Page::pair_first(&app).await;
    let second = first
        .pair_another("Mozilla/5.0 (X11; Linux x86_64) Firefox/140.0")
        .await;

    let reply = first.browsers().await;
    // Ids, dates and user agents: never a secret or a hash.
    for secret in [&first.cookie, &first.key, &second.cookie, &second.key] {
        let value = secret.split('=').next_back().unwrap();
        assert!(!reply.text().contains(value), "{}", reply.text());
    }
    assert!(!reply.text().contains("hash"), "{}", reply.text());
    let listed: Vec<calin_proto::PairedBrowserInfo> = reply.json();
    assert_eq!(listed.len(), 2);
    assert!(listed[0].current && !listed[1].current);
    assert_eq!(listed[0].paired_with, Some(PairedWith::First));
    assert_eq!(listed[1].paired_with, Some(PairedWith::Code));
    assert_eq!(
        listed[1].user_agent.as_deref(),
        Some("Mozilla/5.0 (X11; Linux x86_64) Firefox/140.0")
    );
    assert!(listed[1].last_seen_at.is_some());
    assert!(listed.iter().all(|one| one.paired_at > 1_700_000_000_000));
    // The second sees itself first.
    let second_id = second.own_id().await;
    assert_eq!(second_id, listed[1].id);

    // Revoking needs the app's own origin, as pairing does.
    for origin in [None, Some("http://127.0.0.1:5000")] {
        let mut builder = request(Method::DELETE, &format!("/api/v1/browsers/{second_id}"))
            .header(COOKIE, &first.cookie)
            .header(calin_proto::BROWSER_KEY_HEADER, &first.key);
        if let Some(origin) = origin {
            builder = builder.header(ORIGIN, origin);
        }
        call(&app, builder.body(Body::empty()).unwrap())
            .await
            .assert_error(StatusCode::FORBIDDEN);
    }
    assert!(second.is_paired().await);
    // Another browser's revocation: no cookie of the asking one is touched.
    let revoked = first.revoke(&second_id).await;
    assert_eq!(revoked.status, StatusCode::NO_CONTENT, "{}", revoked.text());
    assert!(revoked.set_cookie_free());

    // The second is nobody now: it reads the status, but acts on nothing.
    assert!(!second.is_paired().await);
    let refused_reply = second.browsers().await;
    refused_reply.assert_error(StatusCode::FORBIDDEN);
    assert!(refused_reply.text().contains("not paired"));
    call(
        &app,
        second
            .request(Method::POST, "/api/v1/browser/codes")
            .body(Body::empty())
            .unwrap(),
    )
    .await
    .assert_error(StatusCode::FORBIDDEN);
    second
        .ask(action())
        .await
        .assert_error(StatusCode::FORBIDDEN);
    // Once only, and nothing that is not there.
    first
        .revoke(&second_id)
        .await
        .assert_error(StatusCode::NOT_FOUND);
    first
        .revoke("nope")
        .await
        .assert_error(StatusCode::NOT_FOUND);
    assert_eq!(first.listed().await.len(), 1);
}

#[tokio::test]
async fn a_browser_revokes_itself_and_the_last_one_cannot_go() {
    let dir = TempDir::new().unwrap();
    let file = dir.path().join(BROWSERS_FILE);
    let (browsers, _) = PairedBrowsers::open(file.clone(), Arc::new(calin_auth::SystemClock));
    let app = router(state_with_browsers(&dir, Arc::new(browsers)).await);
    let first = Page::pair_first(&app).await;
    let second = first.pair_another("second").await;

    // Revoking itself: the cookie half is cleared, and the browser is nobody.
    let own = second.own_id().await;
    let revoked = second.revoke(&own).await;
    assert_eq!(revoked.status, StatusCode::NO_CONTENT, "{}", revoked.text());
    let cleared = set_cookie(&revoked, "calin_browser").unwrap();
    assert_eq!(cleared, calin_auth::BrowserSecret::clear_cookie());
    assert!(!second.is_paired().await);

    // The only browser left stays, whoever asks: no browser that opens Calin
    // later may pair with no code (GitHub work spec, section 7.2).
    let last = first.own_id().await;
    let refused_reply = first.revoke(&last).await;
    refused_reply.assert_error(StatusCode::CONFLICT);
    assert!(
        refused_reply.text().contains("only paired browser"),
        "{}",
        refused_reply.text()
    );
    assert!(first.is_paired().await);
    let fresh = request(Method::GET, "/api/v1/browser")
        .body(Body::empty())
        .unwrap();
    assert!(
        !call(&app, as_stranger(fresh))
            .await
            .json::<BrowserStatus>()
            .first
    );
    // And it holds across a restart: the file has the first only.
    let text = std::fs::read_to_string(&file).unwrap();
    assert!(text.contains(&last) && !text.contains(&own), "{text}");
}

#[tokio::test]
async fn in_public_mode_there_are_no_paired_browsers_to_list_or_revoke() {
    let public = public_mode(ALICE).await;
    let mut browser = Browser::signed_in(&public.app, &public.provider).await;
    browser
        .get("/api/v1/browsers")
        .await
        .assert_error(StatusCode::CONFLICT);
    browser
        .delete("/api/v1/browsers/x")
        .await
        .assert_error(StatusCode::CONFLICT);
}

#[cfg(unix)]
#[tokio::test(flavor = "multi_thread", worker_threads = 2)]
async fn the_sockets_of_a_revoked_browser_close_and_do_not_open_again() {
    let dir = TempDir::new().unwrap();
    let running = start(&dir).await;
    let app = router(running.state.clone());
    let first = Page::pair(&app).await;
    let second = first.pair_another("second").await;
    let session_id = new_session(&running.state, "sockets").await;
    in_review(&running.state, &session_id).await;
    let protocols = format!("{SOCKET_PROTOCOL}, {SOCKET_KEY_PREFIX}{}", second.key);
    let as_second = [
        ("cookie", second.cookie.as_str()),
        ("sec-websocket-protocol", protocols.as_str()),
    ];
    let paths = ["/api/v1/ws".to_owned(), terminal_path(&session_id)];
    let mut open = Vec::new();
    for path in &paths {
        open.push(handshake(running.addr, path, &as_second).await.unwrap());
    }
    // The first browser's socket, which must stay.
    let mut firsts = connect(running.addr).await;

    let revoked = first.revoke(&second.own_id().await).await;
    assert_eq!(revoked.status, StatusCode::NO_CONTENT, "{}", revoked.text());
    for client in &mut open {
        closed_by_the_server(client).await;
    }
    for path in &paths {
        let status = refused(handshake(running.addr, path, &as_second).await);
        assert_eq!(status, StatusCode::FORBIDDEN, "{path}");
    }
    send(&mut firsts, &ClientMsg::Ping).await;
    assert_eq!(next(&mut firsts).await, ServerMsg::Pong);
}
