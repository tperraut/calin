//! Google Cloud sign-in over HTTP, against a stand-in `gcloud` whose answers
//! come from marker files that sit next to it.

use calin_proto::{GcloudLoginState, GcloudStatus};

use super::*;

const TOKEN: &str = "ya29.SECRET-TOKEN";
const URL: &str = "https://accounts.google.com/o/oauth2/auth?fake=1";

/// What the stand-in does, by marker file: `account` is signed in, `expired`
/// refuses a token, `fail` makes a login fail, `hang` makes it wait for
/// ever. A login creates `account`, and logs each start in `started`.
#[cfg(unix)]
fn fake_gcloud(dir: &Path) -> PathBuf {
    use std::os::unix::fs::PermissionsExt;
    let script = format!(
        r#"#!/bin/sh
dir=$(dirname "$0")
case "$1 $2" in
  "--version "*) echo "Google Cloud SDK 1.0"; exit 0;;
  "auth list") [ -f "$dir/account" ] && echo "dev@example.com"; exit 0;;
  "auth print-access-token")
    [ -f "$dir/account" ] && [ ! -f "$dir/expired" ] || exit 1
    echo "{TOKEN}"; exit 0;;
  "auth login")
    echo started >> "$dir/started"
    printf 'Go to the following link:\n\n    {URL}\n\n' >&2
    if [ -f "$dir/hang" ]; then echo $$ > "$dir/pid"; exec sleep 30; fi
    if [ -f "$dir/fail" ]; then echo "ERROR: (gcloud.auth.login) it broke {URL}" >&2; echo "ERROR: (gcloud.auth.login) it broke" >&2; exit 1; fi
    if [ "$3" = "--no-launch-browser" ]; then
      read -r code
      if [ "$code" != "4/good" ]; then echo "ERROR: bad code" >&2; exit 1; fi
    else
      sleep 0.3
    fi
    touch "$dir/account"; exit 0;;
esac
exit 2
"#
    );
    let bin = dir.join("gcloud");
    std::fs::write(&bin, script).unwrap();
    std::fs::set_permissions(&bin, std::fs::Permissions::from_mode(0o755)).unwrap();
    bin
}

struct Fake {
    dir: TempDir,
    app: Router,
}

impl Fake {
    /// `markers` are created next to the stand-in before the server starts.
    async fn new(markers: &[&str]) -> Self {
        let dir = TempDir::new().unwrap();
        let bin = fake_gcloud(dir.path());
        for marker in markers {
            std::fs::write(dir.path().join(marker), "").unwrap();
        }
        let home = TempDir::new().unwrap();
        let state = state(&home, true).await.with_gcloud_bin(bin);
        Self {
            dir,
            app: router(state),
        }
    }

    fn marker(&self, name: &str) -> PathBuf {
        self.dir.path().join(name)
    }

    async fn status(&self) -> GcloudStatus {
        get(&self.app, "/api/v1/gcloud").await.json()
    }

    async fn login(&self, remote: bool) -> Reply {
        post(
            &self.app,
            "/api/v1/gcloud/login",
            json!({ "remote": remote }),
        )
        .await
    }

    /// Polls until `done` holds of the status.
    async fn until(&self, done: impl Fn(&GcloudStatus) -> bool) -> GcloudStatus {
        tokio::time::timeout(TIMEOUT, async {
            loop {
                let status = self.status().await;
                if done(&status) {
                    return status;
                }
                tokio::time::sleep(Duration::from_millis(20)).await;
            }
        })
        .await
        .expect("the status never became what the test waits for")
    }
}

#[tokio::test]
async fn a_machine_without_gcloud_says_so_and_cannot_sign_in() {
    let home = TempDir::new().unwrap();
    let state = state(&home, true)
        .await
        .with_gcloud_bin("/nonexistent/calin/gcloud");
    let app = router(state);
    let reply = get(&app, "/api/v1/gcloud").await;
    assert_eq!(reply.status, StatusCode::OK, "{}", reply.text());
    assert_eq!(
        reply.json::<GcloudStatus>(),
        GcloudStatus {
            installed: false,
            account: None,
            signed_in: false,
            login: None
        }
    );
    post(&app, "/api/v1/gcloud/login", json!({ "remote": false }))
        .await
        .assert_error(StatusCode::CONFLICT);
}

#[cfg(unix)]
#[tokio::test]
async fn gcloud_is_signed_out_signed_in_or_expired_and_the_token_is_never_sent() {
    let signed_out = Fake::new(&[]).await;
    assert_eq!(
        signed_out.status().await,
        GcloudStatus {
            installed: true,
            account: None,
            signed_in: false,
            login: None
        }
    );

    // An account whose token is refused needs a new sign-in.
    let expired = Fake::new(&["account", "expired"]).await;
    let reply = get(&expired.app, "/api/v1/gcloud").await;
    assert!(!reply.text().contains(TOKEN));
    assert_eq!(
        reply.json::<GcloudStatus>(),
        GcloudStatus {
            installed: true,
            account: Some("dev@example.com".to_owned()),
            signed_in: false,
            login: None
        }
    );

    let signed_in = Fake::new(&["account"]).await;
    let reply = get(&signed_in.app, "/api/v1/gcloud").await;
    assert!(!reply.text().contains(TOKEN));
    assert_eq!(
        reply.json::<GcloudStatus>(),
        GcloudStatus {
            installed: true,
            account: Some("dev@example.com".to_owned()),
            signed_in: true,
            login: None
        }
    );
}

#[cfg(unix)]
#[tokio::test]
async fn a_local_login_shows_its_link_then_ends_signed_in() {
    let fake = Fake::new(&[]).await;
    assert!(!fake.status().await.signed_in);

    let reply = fake.login(false).await;
    assert_eq!(reply.status, StatusCode::OK, "{}", reply.text());
    assert!(!reply.text().contains(TOKEN));
    let waiting = fake
        .until(|status| status.login.as_ref().is_some_and(|l| l.url.is_some()))
        .await;
    let login = waiting.login.unwrap();
    assert_eq!(login.state, GcloudLoginState::Waiting);
    assert_eq!(login.url.as_deref(), Some(URL));
    assert!(!login.needs_code);

    // A second start while one waits keeps it: gcloud runs once.
    fake.login(false).await;
    let done = fake.until(|status| status.login.is_none()).await;
    assert!(done.signed_in, "{done:?}");
    assert_eq!(done.account.as_deref(), Some("dev@example.com"));
    let started = std::fs::read_to_string(fake.marker("started")).unwrap();
    assert_eq!(started.lines().count(), 1);
}

#[cfg(unix)]
#[tokio::test]
async fn a_remote_login_takes_the_code_and_refuses_a_bad_one() {
    let fake = Fake::new(&[]).await;
    // No sign-in waits yet.
    post(
        &fake.app,
        "/api/v1/gcloud/login/code",
        json!({ "code": "4/good" }),
    )
    .await
    .assert_error(StatusCode::CONFLICT);

    fake.login(true).await;
    let waiting = fake
        .until(|status| status.login.as_ref().is_some_and(|l| l.url.is_some()))
        .await;
    let login = waiting.login.unwrap();
    assert_eq!(login.url.as_deref(), Some(URL));
    assert!(login.needs_code);

    for code in [
        "",
        "   ",
        "two words",
        "line\nbreak",
        "tab\tinside",
        "\u{7}bell",
        &"x".repeat(513),
    ] {
        post(
            &fake.app,
            "/api/v1/gcloud/login/code",
            json!({ "code": code }),
        )
        .await
        .assert_error(StatusCode::BAD_REQUEST);
    }
    assert!(fake.status().await.login.is_some(), "still waiting");

    let reply = post(
        &fake.app,
        "/api/v1/gcloud/login/code",
        json!({ "code": " 4/good " }),
    )
    .await;
    assert_eq!(reply.status, StatusCode::OK, "{}", reply.text());
    let done = fake.until(|status| status.login.is_none()).await;
    assert!(done.signed_in, "{done:?}");
}

#[cfg(unix)]
#[tokio::test]
async fn a_code_is_refused_when_the_login_needs_none() {
    let fake = Fake::new(&["hang"]).await;
    fake.login(false).await;
    fake.until(|status| status.login.is_some()).await;
    post(
        &fake.app,
        "/api/v1/gcloud/login/code",
        json!({ "code": "4/good" }),
    )
    .await
    .assert_error(StatusCode::CONFLICT);
    delete(&fake.app, "/api/v1/gcloud/login").await;
}

#[cfg(unix)]
#[tokio::test]
async fn a_failed_login_says_why_without_its_link_until_it_is_cleared() {
    let fake = Fake::new(&["fail"]).await;
    fake.login(false).await;
    let failed = fake
        .until(|status| {
            status
                .login
                .as_ref()
                .is_some_and(|login| login.state == GcloudLoginState::Failed)
        })
        .await;
    let login = failed.login.unwrap();
    assert_eq!(
        login.problem.as_deref(),
        Some("ERROR: (gcloud.auth.login) it broke")
    );
    assert_eq!(login.url, None);
    assert!(!failed.signed_in);

    let cleared: GcloudStatus = delete(&fake.app, "/api/v1/gcloud/login").await.json();
    assert_eq!(cleared.login, None);
    assert_eq!(fake.status().await.login, None);
}

#[cfg(unix)]
#[tokio::test]
async fn a_wrong_code_fails_the_login() {
    let fake = Fake::new(&[]).await;
    fake.login(true).await;
    fake.until(|status| status.login.as_ref().is_some_and(|l| l.url.is_some()))
        .await;
    post(
        &fake.app,
        "/api/v1/gcloud/login/code",
        json!({ "code": "4/wrong" }),
    )
    .await;
    let failed = fake
        .until(|status| {
            status
                .login
                .as_ref()
                .is_some_and(|l| l.state == GcloudLoginState::Failed)
        })
        .await;
    assert_eq!(
        failed.login.unwrap().problem.as_deref(),
        Some("ERROR: bad code")
    );
}

#[cfg(unix)]
#[tokio::test]
async fn cancelling_stops_the_waiting_login() {
    let fake = Fake::new(&["hang"]).await;
    fake.login(false).await;
    fake.until(|status| status.login.is_some()).await;
    let pid: u32 = tokio::time::timeout(TIMEOUT, async {
        loop {
            if let Ok(text) = std::fs::read_to_string(fake.marker("pid"))
                && let Ok(pid) = text.trim().parse()
            {
                return pid;
            }
            tokio::time::sleep(Duration::from_millis(20)).await;
        }
    })
    .await
    .expect("the stand-in never started");

    let reply = delete(&fake.app, "/api/v1/gcloud/login").await;
    assert_eq!(reply.status, StatusCode::OK, "{}", reply.text());
    assert_eq!(reply.json::<GcloudStatus>().login, None);
    tokio::time::timeout(TIMEOUT, async {
        while calin_testkit::alive(pid) {
            tokio::time::sleep(Duration::from_millis(20)).await;
        }
    })
    .await
    .expect("gcloud still runs");
}

#[cfg(unix)]
#[tokio::test]
async fn a_stranger_cannot_start_a_login() {
    let fake = Fake::new(&[]).await;
    let start = json_post("/api/v1/gcloud/login")
        .body(Body::from(json!({ "remote": false }).to_string()))
        .unwrap();
    let reply = call(&fake.app, as_stranger(start)).await;
    reply.assert_error(StatusCode::FORBIDDEN);
    assert!(!fake.marker("started").exists());
}
