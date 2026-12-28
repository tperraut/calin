package proto

// Signing in to Google Cloud with the server's `gcloud` command.

// `GET /gcloud`: whether `gcloud` is installed and signed in on the
// server's machine, and the sign-in the web app started, if any.
type GcloudStatus struct {
	// The `gcloud` command can be started.
	Installed bool `json:"installed"`

	// The active account, as `gcloud auth list` names it.
	Account *string `json:"account"`

	// There is an active account and `gcloud` can get a token for it. False
	// for a session that expired and needs a new sign-in.
	SignedIn bool `json:"signed_in"`

	// The sign-in in progress, or the last one that failed.
	Login *GcloudLogin `json:"login"`
}

// A `gcloud auth login` that Calin started.
type GcloudLogin struct {
	State GcloudLoginState `json:"state"`

	// The Google page to sign in on, once `gcloud` has printed it.
	URL *string `json:"url"`

	// The sign-in ends with a code the user copies from Google's page
	// (`POST /gcloud/login/code`): it was started with `remote`.
	NeedsCode bool `json:"needs_code"`

	// Why it failed; only for `failed`.
	Problem *string `json:"problem"`
}

type GcloudLoginState string

const (

	// `gcloud` runs and waits for the user.
	GcloudLoginStateWaiting GcloudLoginState = "waiting"
	GcloudLoginStateFailed  GcloudLoginState = "failed"
)

// `POST /gcloud/login`.
type StartGcloudLoginRequest struct {
	// The browser is not on the server's machine: `gcloud` is started with
	// `--no-launch-browser`, and the user brings back a code.
	Remote bool `json:"remote"`
}

// `POST /gcloud/login/code`.
type GcloudLoginCodeRequest struct {
	// The verification code from Google's page.
	Code string `json:"code"`
}
