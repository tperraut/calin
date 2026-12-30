package proto

import "strings"

// GitHub work: issues, pull requests and CI runs across the repos, and how
// sessions link to them. The rules are in `docs/specs/2026-11-29-github-work.md`.

// What a link points at on GitHub.
type WorkKind string

const (
	WorkKindIssue       WorkKind = "issue"
	WorkKindPullRequest WorkKind = "pull_request"
)

// How a session came to be linked to an issue or a pull request.
type LinkOrigin string

const (

	// The session was started from it.
	LinkOriginStartedFrom LinkOrigin = "started_from"

	// An agent of the session opened it.
	LinkOriginOpened LinkOrigin = "opened"

	// Its head branch is the session's branch in that repo.
	LinkOriginBranch LinkOrigin = "branch"

	// The user linked it.
	LinkOriginUser LinkOrigin = "user"

	// The session writes an impact report of it (section 6).
	LinkOriginImpact LinkOrigin = "impact"
)

// A session linked to an issue or a pull request of a repo. A session has
// at most one link per item.
type WorkLink struct {
	SessionID string     `json:"session_id"`
	RepoID    string     `json:"repo_id"`
	Kind      WorkKind   `json:"kind"`
	Number    uint32     `json:"number"`
	URL       string     `json:"url"`
	Title     string     `json:"title"`
	Origin    LinkOrigin `json:"origin"`

	// For a pull request: its head branch, when known.
	Branch *string `json:"branch"`

	// Unix milliseconds.
	LinkedAt int64 `json:"linked_at"`
}

// An issue a session is linked to by hand, in short: what a list of
// sessions shows.
type LinkedIssue struct {
	RepoID string `json:"repo_id"`
	Number uint32 `json:"number"`
	Title  string `json:"title"`
}

// Names an issue or a pull request of a repo.
type WorkRef struct {
	RepoID string   `json:"repo_id"`
	Kind   WorkKind `json:"kind"`
	Number uint32   `json:"number"`
}

// A CI run's or one check's state: GitHub's status and conclusion in one word.
type RunState string

const (
	RunStateQueued     RunState = "queued"
	RunStateInProgress RunState = "in_progress"
	RunStateSuccess    RunState = "success"
	RunStateFailure    RunState = "failure"
	RunStateCancelled  RunState = "cancelled"
	RunStateSkipped    RunState = "skipped"
	RunStateNeutral    RunState = "neutral"
)

// A session linked to an item, as a row of the Work page names it.
type LinkedSession struct {
	SessionID string        `json:"session_id"`
	Title     string        `json:"title"`
	Status    SessionStatus `json:"status"`
	Origin    LinkOrigin    `json:"origin"`
}

// An issue a pull request refers to: its repository on GitHub and its number.
type IssueReference struct {
	// `owner/name`.
	Repository string `json:"repository"`
	Number     uint32 `json:"number"`
}

// A pull request of a repo, opened by a session or not.
type WorkPullRequest struct {
	RepoID string           `json:"repo_id"`
	Number uint32           `json:"number"`
	Title  string           `json:"title"`
	State  PullRequestState `json:"state"`
	Author *string          `json:"author"`

	// Unix milliseconds; absent when GitHub did not say.
	CreatedAt *int64 `json:"created_at" ts:"optional"`

	// Logins of the people it is assigned to; absent when GitHub did not say.
	Assignees *[]string `json:"assignees" ts:"optional"`

	// Label names; absent when GitHub did not say.
	Labels    *[]string `json:"labels" ts:"optional"`
	UpdatedAt int64     `json:"updated_at"`

	// Unix milliseconds; absent unless it is merged.
	MergedAt *int64 `json:"merged_at,omitzero" ts:"optional"`
	URL      string `json:"url"`

	// The head branch, when it is the repo's own (not a fork's).
	Branch *string `json:"branch"`
	Base   *string `json:"base"`

	// The head branch's last commit as GitHub last listed it: for a merged
	// pull request, the last commit it merged. Absent when not listed.
	HeadSHA  *string         `json:"head_sha,omitzero"`
	Checks   CheckState      `json:"checks"`
	Review   ReviewState     `json:"review"`
	Sessions []LinkedSession `json:"sessions"`

	// The name of its first failing check, when the read that listed it said.
	Failing *string `json:"failing_check,omitzero" ts:"optional"`

	// `owner/repo` on GitHub, when known.
	Repository *string `json:"repository" ts:"optional"`

	// Lines added and removed, as GitHub last listed them; absent until read.
	Additions *uint32 `json:"additions" ts:"optional"`
	Deletions *uint32 `json:"deletions" ts:"optional"`

	// The issues it refers to (closing references, closing words in its body,
	// `#N` in its title); absent when there are none.
	Issues *[]IssueReference `json:"issues" ts:"optional"`

	// True for a pull request linked to a session that no list has shown
	// yet (`GET /sessions/{id}/pull-requests`): its state, checks and review
	// are not known, and the title is the link's.
	Unread *bool `json:"unread" ts:"optional"`
}

type WorkIssue struct {
	RepoID   string          `json:"repo_id"`
	Issue    Issue           `json:"issue"`
	Sessions []LinkedSession `json:"sessions"`

	// The iteration of the settings' GitHub project the issue is in; absent
	// without a project, without a value, or when it could not be read.
	Sprint *IssueSprint `json:"sprint" ts:"optional"`

	// The issue's priority in that project; absent as `sprint` is.
	Priority *IssueChoice `json:"priority" ts:"optional"`

	// The issue's status in that project (its `Status` field, the board's
	// columns); absent as `sprint` is.
	Status *IssueChoice `json:"status" ts:"optional"`
}

// An iteration of a GitHub project (its `Sprint` field).
type IssueSprint struct {
	Title string `json:"title"`

	// `YYYY-MM-DD`: what the sprints sort by.
	StartDate string `json:"start_date"`
}

// A choice of a GitHub project's single-select field (its `Priority` or `Status` field).
type IssueChoice struct {
	Name string `json:"name"`

	// Where the choice sits among the field's options, first is 0: what the
	// choices sort by. Absent when the options could not be read.
	Rank *uint32 `json:"rank" ts:"optional"`

	// The colour GitHub gives the choice. Absent when it has none or GitHub
	// sent one this enum does not know.
	Color *ChoiceColor `json:"color" ts:"optional"`
}

// The colours of a GitHub project's single-select options, by GitHub's names
// (`ProjectV2SingleSelectFieldOptionColor`).
type ChoiceColor string

const (
	ChoiceColorGray   ChoiceColor = "gray"
	ChoiceColorBlue   ChoiceColor = "blue"
	ChoiceColorGreen  ChoiceColor = "green"
	ChoiceColorYellow ChoiceColor = "yellow"
	ChoiceColorOrange ChoiceColor = "orange"
	ChoiceColorRed    ChoiceColor = "red"
	ChoiceColorPink   ChoiceColor = "pink"
	ChoiceColorPurple ChoiceColor = "purple"
)

// A GitHub Actions run of a repo.
type CiRun struct {
	RepoID   string  `json:"repo_id"`
	ID       uint64  `json:"id"`
	Workflow string  `json:"workflow"`
	Title    string  `json:"title"`
	Branch   *string `json:"branch"`
	SHA      string  `json:"sha"`

	// What started it: `push`, `pull_request`, `schedule`…
	Event     string   `json:"event"`
	State     RunState `json:"state"`
	URL       string   `json:"url"`
	UpdatedAt int64    `json:"updated_at"`

	// The pull request of its branch, when there is one.
	PullRequest *uint32 `json:"pull_request"`

	// That pull request's sessions.
	Sessions []LinkedSession `json:"sessions"`
}

// Why a repo is missing from a list.
type RepoProblem struct {
	RepoID  string `json:"repo_id"`
	Name    string `json:"name"`
	Problem string `json:"problem"`

	// When the rows still listed for the repo were read, in Unix milliseconds; absent with no rows.
	KeptAt *int64 `json:"kept_at" ts:"optional"`
}

// GitHub's hourly request budget, when it keeps Calin from asking (GitHub work spec, section 4).
// The lists then show what was read before, and say so once instead of one problem per repo.
type GithubLimit struct {
	// True when GitHub refused a read and nothing is asked until `resumes_at`; false when the
	// budget is nearly spent and what was read is kept until then, so that it does not run dry.
	Reached bool `json:"reached"`

	// When reads resume, in Unix milliseconds.
	ResumesAt int64 `json:"resumes_at"`

	// The requests left in the window, when GitHub said.
	Remaining *uint32 `json:"remaining" ts:"optional"`

	// The requests the window allows, when GitHub said.
	Limit *uint32 `json:"limit" ts:"optional"`
}

// `GET /work/pull-requests`.
type WorkPullRequests struct {
	Items    []WorkPullRequest `json:"items"`
	Problems []RepoProblem     `json:"problems"`

	// Set while GitHub's budget keeps Calin from asking.
	GithubLimit *GithubLimit `json:"github_limit" ts:"optional"`

	// The signed-in GitHub login, when known: what "mine" means.
	Viewer *string `json:"viewer" ts:"optional"`

	// When GitHub was asked, in Unix milliseconds: the oldest read of the listing, 0 when
	// nothing of it was ever read.
	UpdatedAt int64 `json:"updated_at"`

	// When the oldest read is due again, in Unix milliseconds; absent in dry run.
	NextReadAt *int64 `json:"next_read_at" ts:"optional"`
}

// Why a configured GitHub project could not be read.
type ProjectProblemKind string

const (

	// The GitHub token cannot read projects.
	ProjectProblemKindScope ProjectProblemKind = "scope"

	// No project with that owner and number answers for this GitHub login.
	ProjectProblemKindNotFound ProjectProblemKind = "not_found"

	// Any other failure.
	ProjectProblemKindUnreadable ProjectProblemKind = "unreadable"
)

// A configured project that could not be read: a muted explanation, not an error of the list.
type ProjectProblem struct {
	Kind    ProjectProblemKind `json:"kind"`
	Message string             `json:"message"`

	// What the user runs on the server's machine to fix it, when a command does.
	Command *string `json:"command" ts:"optional"`
}

// `GET /work/issues`.
type WorkIssues struct {
	Items    []WorkIssue   `json:"items"`
	Problems []RepoProblem `json:"problems"`

	// Set while GitHub's budget keeps Calin from asking.
	GithubLimit *GithubLimit `json:"github_limit" ts:"optional"`

	// The signed-in GitHub login, when known: what "mine" means.
	Viewer *string `json:"viewer" ts:"optional"`

	// True when the settings name a GitHub project and it could be read: the
	// page shows the Sprint and Priority columns only then.
	ProjectFields *bool `json:"project_fields" ts:"optional"`

	// Why the project's columns are missing, when the settings name a project
	// that could not be read. Set once for the listing, never per repo.
	ProjectProblem *ProjectProblem `json:"project_problem" ts:"optional"`
	UpdatedAt      int64           `json:"updated_at"`

	// When the oldest read is due again, in Unix milliseconds; absent in dry run.
	NextReadAt *int64 `json:"next_read_at" ts:"optional"`
}

// `GET /work/runs`.
type WorkRuns struct {
	Items    []CiRun       `json:"items"`
	Problems []RepoProblem `json:"problems"`

	// Set while GitHub's budget keeps Calin from asking.
	GithubLimit *GithubLimit `json:"github_limit" ts:"optional"`
	UpdatedAt   int64        `json:"updated_at"`
}

// A comment on an issue or a pull request. `body` is Markdown from outside.
type WorkComment struct {
	Author    *string `json:"author"`
	Body      string  `json:"body"`
	CreatedAt int64   `json:"created_at"`
	URL       *string `json:"url"`
}

type WorkReviewState string

const (
	WorkReviewStateApproved         WorkReviewState = "approved"
	WorkReviewStateChangesRequested WorkReviewState = "changes_requested"
	WorkReviewStateCommented        WorkReviewState = "commented"
	WorkReviewStateDismissed        WorkReviewState = "dismissed"
	WorkReviewStatePending          WorkReviewState = "pending"
)

type WorkReview struct {
	Author      *string         `json:"author"`
	State       WorkReviewState `json:"state"`
	Body        string          `json:"body"`
	SubmittedAt *int64          `json:"submitted_at"`

	// GitHub's id of the review: what a [`ReviewThread::review_id`] names.
	ID *string `json:"id,omitzero"`
}

// A conversation on lines of the diff, as a review left it (`internal/git`: at most
// `maxReviewThreads` threads of `maxThreadComments` comments). The comments' bodies are
// Markdown from outside.
type ReviewThread struct {
	Path string `json:"path"`

	// Absent when the line is gone from the current diff.
	Line     *uint32 `json:"line"`
	Resolved bool    `json:"resolved"`

	// The code it was written on has changed since.
	Outdated bool `json:"outdated"`

	// The review its first comment belongs to ([`WorkReview::id`]).
	ReviewID *string       `json:"review_id,omitzero"`
	Comments []WorkComment `json:"comments"`
}

// One check of a pull request's head commit.
type CiCheck struct {
	Name     string   `json:"name"`
	Workflow *string  `json:"workflow"`
	State    RunState `json:"state"`

	// Where it can be read: an `https` URL only.
	URL *string `json:"url"`
}

type ChangedPath struct {
	Path      string `json:"path"`
	Additions uint32 `json:"additions"`
	Deletions uint32 `json:"deletions"`
}

// One file of a pull request's diff, as `gh pr diff` gives it. The text is outside input: only
// ever shown as text, never used as a path.
type PullRequestFileDiff struct {
	Path string `json:"path"`

	// The previous path of a renamed file.
	OldPath *string      `json:"old_path,omitzero"`
	Status  ChangeStatus `json:"status"`
	Added   uint32       `json:"added"`
	Removed uint32       `json:"removed"`

	// No lines to show: a binary file lists without content.
	Binary bool `json:"binary"`

	// The hunks in unified form, from the first `@@` line on; empty for a binary file or a change
	// of mode only.
	Patch string `json:"patch"`
}

// `GET /repos/{id}/pull-requests/{number}/diff`: the changed files with their diffs, as far as
// the limits allow (`internal/git`: `maxPatchFiles`, `maxPatchBytes`).
type PullRequestDiff struct {
	Files []PullRequestFileDiff `json:"files"`

	// Files were left out because the diff is too large to show in full.
	Truncated bool `json:"truncated"`
}

// `GET /repos/{id}/pull-requests/{number}`.
type PullRequestDetail struct {
	PullRequest WorkPullRequest `json:"pull_request"`

	// Markdown from outside.
	Body     string        `json:"body"`
	Comments []WorkComment `json:"comments"`
	Reviews  []WorkReview  `json:"reviews"`

	// Logins and team names asked to review.
	ReviewRequests []string `json:"review_requests"`

	// The line comments of the reviews, read with the pull request (section 3). Absent from a
	// server older than it.
	ReviewThreads []ReviewThread `json:"review_threads" wire:"default" ts:"optional"`

	// Why `review_threads` is empty although there may be threads: they could not be read.
	ReviewThreadsProblem *string       `json:"review_threads_problem" ts:"optional"`
	Checks               []CiCheck     `json:"checks"`
	Files                []ChangedPath `json:"files"`
	Additions            uint32        `json:"additions"`
	Deletions            uint32        `json:"deletions"`

	// The head commit, which a merge is bound to (section 7). Absent from
	// a server older than it.
	HeadSHA *string `json:"head_sha" ts:"optional"`

	// The merge methods its repository allows, in the order merge commit,
	// squash, rebase; empty when they could not be read (section 3).
	AllowedMergeMethods []MergeMethod `json:"allowed_merge_methods" wire:"default" ts:"optional"`
}

// How a pull request is merged. Only ever by the user's explicit click.
type MergeMethod string

const (
	MergeMethodMerge  MergeMethod = "merge"
	MergeMethodSquash MergeMethod = "squash"
	MergeMethodRebase MergeMethod = "rebase"
)

// `POST /repos/{id}/pull-requests/{number}/merge`.
type MergeRequest struct {
	Method MergeMethod `json:"method"`

	// The number of the pull request the user confirmed. It must be the
	// one in the path: a merge is refused unless the confirmation names it.
	Confirm uint32 `json:"confirm"`

	// The head commit the dialog showed. Required: a merge without it is
	// refused (optional on the wire only so that an old body still parses
	// into a clear refusal).
	HeadSHA *string `json:"head_sha" ts:"optional"`
}

// A comment to post. Markdown, 1 to 65 536 characters.
type CommentRequest struct {
	Body string `json:"body"`
}

// A login, or `org/team`, to ask for a review.
type ReviewerRequest struct {
	Reviewer string `json:"reviewer"`
}

// GitHub's own limit on the text of a comment, in characters: what Calin posts and what it reads.
const MaxCommentChars = 65_536

// The `reviewer` that asks GitHub Copilot for a review: `gh pr edit --add-reviewer` takes it
// as it is, and it is no login.
const CopilotReviewer = "@copilot"

// Close or reopen an issue.
type IssueStateRequest struct {
	State IssueState `json:"state"`
}

// What a session started from a pull request is asked to do.
type PullRequestPreset string

const (

	// Read it and report; change nothing.
	PullRequestPresetReview PullRequestPreset = "review"

	// Make its checks pass and answer the changes asked for, on its branch.
	PullRequestPresetFix PullRequestPreset = "fix"
)

// `POST /repos/{id}/pull-requests/{number}/sessions`.
type PullRequestSessionRequest struct {
	Preset PullRequestPreset `json:"preset"`

	// The settings' default permission mode when absent.
	PermissionMode *PermissionMode `json:"permission_mode" ts:"optional"`
}

// `POST /repos/{id}/pull-requests/{number}/send-ci`.
type SendCiRequest struct {
	// A session linked to the pull request. The newest linked session that
	// takes messages when absent, else a new session.
	SessionID *string `json:"session_id" ts:"optional"`
}

// Where the failing CI went.
type SentCi struct {
	SessionID string `json:"session_id"`

	// True when a new session was started for it.
	Started bool `json:"started"`

	// The run whose failed jobs were sent.
	RunID uint64 `json:"run_id"`
}

// One status of a project: an option of its Status field, a column.
type ProjectStatus struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// One item of the project.
type ProjectItem struct {
	ID    string `json:"id"`
	Title string `json:"title"`

	// Its status; absent when it has none.
	StatusID *string `json:"status_id"`

	// What it is; absent for a draft note.
	Kind *WorkKind `json:"kind"`

	// `owner/name` on GitHub.
	Repository *string `json:"repository"`

	// The catalog repo it belongs to, when one has that remote.
	RepoID   *string         `json:"repo_id"`
	Number   *uint32         `json:"number"`
	URL      *string         `json:"url"`
	Sessions []LinkedSession `json:"sessions"`
}

type ProjectBoard struct {
	Title string `json:"title"`
	URL   string `json:"url"`

	// In the project's order.
	Statuses []ProjectStatus `json:"statuses"`
	Items    []ProjectItem   `json:"items"`
}

// `GET /project`. Nothing is set when the settings name no project.
type ProjectView struct {
	Configured bool `json:"configured"`

	// `owner/number`.
	Project *string       `json:"project"`
	Board   *ProjectBoard `json:"board"`

	// Why the board could not be read.
	Problem *string `json:"problem"`

	// The command that would fix it, for the user to run (Calin never does).
	Command *string `json:"command"`
}

// `POST /project/items/{item_id}/status`.
type ProjectMoveRequest struct {
	StatusID string `json:"status_id"`
}

// `POST /repos/{id}/pull-requests/{number}/impact`.
type ImpactRequest struct {
	// The settings' default permission mode when absent.
	PermissionMode *PermissionMode `json:"permission_mode" ts:"optional"`
}

// `GET /sessions/{id}/report`: the impact report a session wrote, once it has.
type ImpactReport struct {
	SessionID string `json:"session_id"`
	RepoID    string `json:"repo_id"`

	// The pull request it is about.
	Number uint32        `json:"number"`
	Status SessionStatus `json:"status"`

	// Markdown: the lead agent's last finished text. Absent until there is one.
	Markdown *string `json:"markdown"`
}

// ChoiceColorFromGithub is the colour GitHub's GraphQL names (`BLUE`), if this enum has it.
func ChoiceColorFromGithub(name string) (ChoiceColor, bool) {
	color := ChoiceColor(strings.ToLower(name))
	return color, name == strings.ToUpper(name) && color.valid()
}
