package proto

// Finding and applying a new version of Calin itself (releases and updates
// spec, sections 4 and 5).

// `GET /update`, `POST /update/check` and [`ServerUpdateChanged`].
type UpdateStatus struct {
	// The version that runs: `1.2.3`, or `dev` for a build that is not a release.
	Version string `json:"version"`

	// This server looks for new versions: false for a `dev` build and in dry run.
	Checks bool `json:"checks"`

	// Unix milliseconds of the end of the last check; absent until one ran
	// since the server started.
	CheckedAt *int64 `json:"checked_at"`

	// Why the last check failed. What an earlier check found is kept.
	CheckError *string `json:"check_error"`

	Available *AvailableUpdate `json:"available"`

	// Root sessions a restart stops: queued, at work or waiting for the user, themselves or through
	// a child session or background work.
	RunningTasks uint32 `json:"running_tasks"`

	// Where the update being applied stands; absent when none is.
	Phase *UpdatePhase `json:"phase"`

	// How the last update failed, until another one starts.
	Failure *UpdateFailure `json:"failure"`
}

type AvailableUpdate struct {
	Version string `json:"version"`

	// The release's Markdown, from GitHub: text not to be trusted.
	Notes string `json:"notes"`

	// The release's page.
	URL string `json:"url"`

	// Present when this server cannot replace its own binary.
	Manual *ManualUpdate `json:"manual"`
}

// How to install an update by hand.
type ManualUpdate struct {
	// Why Calin cannot do it, in a sentence.
	Reason string `json:"reason"`

	// Shell commands to run in this order, in one shell, on the server's machine.
	Commands []string `json:"commands"`
}

type UpdatePhase string

const (
	UpdatePhaseDownloading UpdatePhase = "downloading"

	// The new binary is compared with the release, tried, and put in place.
	UpdatePhaseInstalling UpdatePhase = "installing"

	// The server stops and the new version starts.
	UpdatePhaseRestarting UpdatePhase = "restarting"
)

type UpdateFailure struct {
	// The version that was to be installed.
	Version string `json:"version"`
	Message string `json:"message"`

	// The new version was started and ended before it listened, so the
	// previous one is back. Otherwise nothing was changed.
	WentBack bool `json:"went_back"`
}

// `POST /update`.
type ApplyUpdateRequest struct {
	// The version the dialog named.
	Version string `json:"version"`
}
