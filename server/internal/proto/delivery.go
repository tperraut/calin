package proto

type PullRequestState string

const (
	PullRequestStateDraft  PullRequestState = "draft"
	PullRequestStateOpen   PullRequestState = "open"
	PullRequestStateMerged PullRequestState = "merged"
	PullRequestStateClosed PullRequestState = "closed"
)

// The combined result of a pull request's checks.
type CheckState string

const (

	// The repo runs no checks, or none has been reported yet.
	CheckStateNone    CheckState = "none"
	CheckStatePending CheckState = "pending"
	CheckStatePassing CheckState = "passing"
	CheckStateFailing CheckState = "failing"
)

type ReviewState string

const (
	ReviewStateNone             ReviewState = "none"
	ReviewStateApproved         ReviewState = "approved"
	ReviewStateChangesRequested ReviewState = "changes_requested"
)

// A pull request linked to a session, under the session repo it belongs to.
type PullRequest struct {
	SessionRepoID string           `json:"session_repo_id"`
	Number        uint32           `json:"number"`
	URL           string           `json:"url"`
	Title         string           `json:"title"`
	State         PullRequestState `json:"state"`
	Checks        CheckState       `json:"checks"`
	Review        ReviewState      `json:"review"`

	// Unix time in milliseconds of the last change Calin observed.
	UpdatedAt int64 `json:"updated_at"`
}

// IsOpen is true for a draft or an open pull request: not merged or closed.
func (s PullRequestState) IsOpen() bool {
	return s == PullRequestStateDraft || s == PullRequestStateOpen
}
