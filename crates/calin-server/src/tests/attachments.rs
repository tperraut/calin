//! The attachment routes (workspace spec, section 1): uploads are checked
//! from their bytes, files are served with headers that keep them inert, and
//! the limits answer with the statuses the contract names.

use axum::http::header::{CONTENT_DISPOSITION, CONTENT_SECURITY_POLICY, X_CONTENT_TYPE_OPTIONS};
use calin_proto::Attachment;

use super::*;

const PNG: &[u8] = b"\x89PNG\r\n\x1a\n\0\0\0\rIHDR";

async fn upload(app: &Router, name: &str, bytes: &[u8], claimed: &str) -> Reply {
    let path = format!("/api/v1/attachments?name={name}");
    let request = request(Method::POST, &path)
        .header(CONTENT_TYPE, claimed)
        .body(Body::from(bytes.to_vec()))
        .unwrap();
    call(app, request).await
}

async fn staged(app: &Router, name: &str, bytes: &[u8]) -> Attachment {
    let reply = upload(app, name, bytes, "application/octet-stream").await;
    assert_eq!(reply.status, StatusCode::CREATED, "{}", reply.text());
    reply.json()
}

fn header<'r>(reply: &'r Reply, name: &axum::http::HeaderName) -> &'r str {
    reply.headers[name].to_str().unwrap()
}

#[tokio::test]
async fn uploads_are_judged_by_their_bytes_and_served_inert() {
    let dir = TempDir::new().unwrap();
    let app = router(state(&dir, true).await);

    // A page claiming to be an image is text, and is served as a download.
    let page = staged(&app, "..%2Fevil.svg", b"<svg onload=alert(1)>").await;
    assert_eq!(page.name, "evil.svg");
    assert_eq!(page.content_type, "text/plain; charset=utf-8");
    let shot = staged(&app, "shot%20one.png", PNG).await;
    assert_eq!(shot.content_type, "image/png");
    upload(&app, "a.bin", b"\x7fELF\x02\x01\0\0", "image/png")
        .await
        .assert_error(StatusCode::BAD_REQUEST);
    upload(&app, "empty.txt", b"", "text/plain")
        .await
        .assert_error(StatusCode::BAD_REQUEST);

    let detail = create_with(
        &app,
        json!({
            "prompt": "look",
            "permission_mode": "autonomous",
            "attachments": [page.id, shot.id],
        }),
    )
    .await;
    let id = detail.session.id;
    let base = format!("/api/v1/sessions/{id}/attachments");

    let image = get(&app, &format!("{base}/{}", shot.id)).await;
    assert_eq!(image.status, StatusCode::OK);
    assert_eq!(image.body, PNG);
    assert_eq!(image.content_type(), "image/png");
    assert_eq!(
        header(&image, &CONTENT_DISPOSITION),
        "inline; filename=\"shot one.png\"; filename*=UTF-8''shot%20one.png"
    );
    assert_eq!(header(&image, &X_CONTENT_TYPE_OPTIONS), "nosniff");
    assert_eq!(
        header(&image, &CONTENT_SECURITY_POLICY),
        "default-src 'none'; sandbox"
    );
    assert_eq!(
        image
            .headers
            .get_all(CONTENT_SECURITY_POLICY)
            .iter()
            .count(),
        1
    );

    let svg = get(&app, &format!("{base}/{}", page.id)).await;
    assert_eq!(svg.content_type(), "text/plain; charset=utf-8");
    assert!(header(&svg, &CONTENT_DISPOSITION).starts_with("attachment; "));
    assert_eq!(
        header(&svg, &CONTENT_SECURITY_POLICY),
        "default-src 'none'; sandbox"
    );

    // Ids that are not ULIDs, files of another session, unknown sessions.
    get(&app, &format!("{base}/..%2F..%2Fcalin.db"))
        .await
        .assert_error(StatusCode::NOT_FOUND);
    get(&app, &format!("{base}/{UNKNOWN_SESSION}"))
        .await
        .assert_error(StatusCode::NOT_FOUND);
    let other = create(&app, "other").await.session.id;
    get(
        &app,
        &format!("/api/v1/sessions/{other}/attachments/{}", shot.id),
    )
    .await
    .assert_error(StatusCode::NOT_FOUND);
    get(
        &app,
        &format!("/api/v1/sessions/{UNKNOWN_SESSION}/attachments/{}", shot.id),
    )
    .await
    .assert_error(StatusCode::NOT_FOUND);

    // Deleted one by one, only with the web app's confirmation; the second
    // time it is gone.
    let one = format!("{base}/{}", shot.id);
    delete(&app, &one).await.assert_error(StatusCode::FORBIDDEN);
    let page = Page::pair(&app).await;
    let action = json!({
        "action": "delete_attachment", "session_id": id, "attachment_id": shot.id,
    });
    let deleted = page
        .confirmed(Method::DELETE, &one, action.clone(), None)
        .await;
    assert_eq!(deleted.status, StatusCode::NO_CONTENT, "{}", deleted.text());
    get(&app, &one).await.assert_error(StatusCode::NOT_FOUND);
    page.confirmed(Method::DELETE, &one, action, None)
        .await
        .assert_error(StatusCode::NOT_FOUND);
}

#[tokio::test]
async fn the_limits_and_staged_uploads() {
    let dir = TempDir::new().unwrap();
    let app = router(state(&dir, true).await);

    let big = vec![b'a'; usize::try_from(calin_core::MAX_ATTACHMENT_BYTES).unwrap() + 1];
    upload(&app, "big.txt", &big, "text/plain")
        .await
        .assert_error(StatusCode::PAYLOAD_TOO_LARGE);

    // A staged upload can be forgotten, once, with the web app's confirmation.
    let note = staged(&app, "note.txt", b"hello").await;
    let path = format!("/api/v1/attachments/{}", note.id);
    delete(&app, &path)
        .await
        .assert_error(StatusCode::FORBIDDEN);
    let page = Page::pair(&app).await;
    let action = json!({ "action": "forget_attachment", "attachment_id": note.id });
    let forgot = page
        .confirmed(Method::DELETE, &path, action.clone(), None)
        .await;
    assert_eq!(forgot.status, StatusCode::NO_CONTENT, "{}", forgot.text());
    page.confirmed(Method::DELETE, &path, action, None)
        .await
        .assert_error(StatusCode::NOT_FOUND);

    // Naming it afterwards, or anything unknown, is a 400.
    let session = create(&app, "start").await.session.id;
    wait_for(&app, &session, SessionStatus::Review).await;
    let messages = format!("/api/v1/sessions/{session}/messages");
    post(
        &app,
        &messages,
        json!({ "text": "x", "attachments": [note.id] }),
    )
    .await
    .assert_error(StatusCode::BAD_REQUEST);
    post(&app, &messages, json!({ "text": "", "attachments": [] }))
        .await
        .assert_error(StatusCode::BAD_REQUEST);
    let fresh = staged(&app, "note.txt", b"hello").await;
    let sent = post(
        &app,
        &messages,
        json!({ "text": "", "attachments": [fresh.id] }),
    )
    .await;
    assert_eq!(sent.status, StatusCode::ACCEPTED, "{}", sent.text());
    let mut eleven = Vec::new();
    for i in 0..11 {
        eleven.push(staged(&app, &format!("{i}.txt"), b"x").await.id);
    }
    post(
        &app,
        &messages,
        json!({ "text": "many", "attachments": eleven }),
    )
    .await
    .assert_error(StatusCode::BAD_REQUEST);
}
