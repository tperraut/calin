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

// The pull request of one repo of a session. A session has at most one per repo.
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

// A pull request of a session in short: what a session row shows.
type PullRequestBrief struct {
	// The catalog repo it belongs to, which tells apart two pull requests
	// of one number; absent when the repo of the record is unknown.
	RepoID *string          `json:"repo_id" ts:"optional"`
	Number uint32           `json:"number"`
	State  PullRequestState `json:"state"`
	Checks CheckState       `json:"checks"`
	Review ReviewState      `json:"review"`
}

// Opens, or updates, the session's pull requests.
type ShipRequest struct {
	// Title of each pull request and of the commit Calin makes for
	// uncommitted work. The session's title when absent.
	Title *string `json:"title" ts:"optional"`

	// Markdown placed at the top of each pull request's description.
	Body *string `json:"body" ts:"optional"`

	// Open as drafts. True when absent.
	Draft *bool `json:"draft" ts:"optional"`
}

// IsOpen is true for a draft or an open pull request: not merged or closed.
func (s PullRequestState) IsOpen() bool {
	return s == PullRequestStateDraft || s == PullRequestStateOpen
}

// Brief is the pull request in short, without its catalog repo.
func (p PullRequest) Brief() PullRequestBrief {
	return PullRequestBrief{Number: p.Number, State: p.State, Checks: p.Checks, Review: p.Review}
}
