//! Signing in to Google Cloud with the server's `gcloud` command.

use serde::{Deserialize, Serialize};
use ts_rs::TS;

/// `GET /gcloud`: whether `gcloud` is installed and signed in on the
/// server's machine, and the sign-in the web app started, if any.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct GcloudStatus {
    /// The `gcloud` command can be started.
    pub installed: bool,
    /// The active account, as `gcloud auth list` names it.
    pub account: Option<String>,
    /// There is an active account and `gcloud` can get a token for it. False
    /// for a session that expired and needs a new sign-in.
    pub signed_in: bool,
    /// The sign-in in progress, or the last one that failed.
    pub login: Option<GcloudLogin>,
}

/// A `gcloud auth login` that Calin started.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct GcloudLogin {
    pub state: GcloudLoginState,
    /// The Google page to sign in on, once `gcloud` has printed it.
    pub url: Option<String>,
    /// The sign-in ends with a code the user copies from Google's page
    /// (`POST /gcloud/login/code`): it was started with `remote`.
    pub needs_code: bool,
    /// Why it failed; only for `failed`.
    pub problem: Option<String>,
}

#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum GcloudLoginState {
    /// `gcloud` runs and waits for the user.
    Waiting,
    Failed,
}

/// `POST /gcloud/login`.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct StartGcloudLoginRequest {
    /// The browser is not on the server's machine: `gcloud` is started with
    /// `--no-launch-browser`, and the user brings back a code.
    pub remote: bool,
}

/// `POST /gcloud/login/code`.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct GcloudLoginCodeRequest {
    /// The verification code from Google's page.
    pub code: String,
}
