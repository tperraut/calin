package proto

import (
	"fmt"
	"io"
	"log/slog"
)

// Confirmed actions: what only the web app's own page may do, with a
// single-use token (GitHub work spec, section 7).

// The header a confirmed action carries its token in.
const ConfirmHeader = "x-calin-confirm"

// The header a paired browser's page sends its key in (local mode).
const BrowserKeyHeader = "x-calin-browser-key"

// The subprotocol the server answers on both WebSockets. A browser cannot
// set a header on a handshake, so it offers this one and
// [`SOCKET_KEY_PREFIX`] followed by its key (GitHub work spec, 7.1).
const SocketProtocol = "calin"

// The prefix of the subprotocol that carries a paired browser's key.
const SocketKeyPrefix = "calin-browser-key."

// What a confirmation token is bound to: one action on one thing. The
// route of the action builds the same value from its request and refuses
// the token unless the two are equal.
//
//wire:union tag=action
//sumtype:decl
type ConfirmAction interface {
	Message
	isConfirmAction()
}

//wire:variant ConfirmAction merge
type ConfirmMerge struct {
	RepoID  string      `json:"repo_id"`
	Number  uint32      `json:"number"`
	Method  MergeMethod `json:"method"`
	HeadSHA string      `json:"head_sha"`
}

//wire:variant ConfirmAction comment
type ConfirmComment struct {
	RepoID string   `json:"repo_id"`
	Kind   WorkKind `json:"kind"`
	Number uint32   `json:"number"`
}

//wire:variant ConfirmAction issue_state
type ConfirmIssueState struct {
	RepoID string     `json:"repo_id"`
	Number uint32     `json:"number"`
	State  IssueState `json:"state"`
}

//wire:variant ConfirmAction mark_ready
type ConfirmMarkReady struct {
	RepoID string `json:"repo_id"`
	Number uint32 `json:"number"`
}

//wire:variant ConfirmAction request_review
type ConfirmRequestReview struct {
	RepoID   string `json:"repo_id"`
	Number   uint32 `json:"number"`
	Reviewer string `json:"reviewer"`
}

//wire:variant ConfirmAction rerun
type ConfirmRerun struct {
	RepoID string `json:"repo_id"`
	RunID  uint64 `json:"run_id"`
}

//wire:variant ConfirmAction project_add
type ConfirmProjectAdd struct {
	RepoID string   `json:"repo_id"`
	Kind   WorkKind `json:"kind"`
	Number uint32   `json:"number"`
}

//wire:variant ConfirmAction project_move
type ConfirmProjectMove struct {
	ItemID   string `json:"item_id"`
	StatusID string `json:"status_id"`
}

//wire:variant ConfirmAction remove_worktrees
type ConfirmRemoveWorktrees struct {
	Worktrees         []WorktreeRef `json:"worktrees"`
	DiscardUnsaved    bool          `json:"discard_unsaved"`
	DeleteAttachments bool          `json:"delete_attachments"`
}

// Removes worktrees and deletes merged session branches, exactly these,
// at these commits, and removes exactly these containers (workspace spec,
// section 2, "Cleaning up merged work").
//
//wire:variant ConfirmAction clean_up
type ConfirmCleanUp struct {
	Scope          CleanupScope             `json:"scope"`
	Items          []CleanupTarget          `json:"items"`
	DiscardUnsaved bool                     `json:"discard_unsaved"`
	Containers     []CleanupContainerTarget `json:"containers" wire:"default" ts:"optional"`
}

//wire:variant ConfirmAction delete_attachment
type ConfirmDeleteAttachment struct {
	SessionID    string `json:"session_id"`
	AttachmentID string `json:"attachment_id"`
}

// A staged upload, not sent yet.
//
//wire:variant ConfirmAction forget_attachment
type ConfirmForgetAttachment struct {
	AttachmentID string `json:"attachment_id"`
}

//wire:variant ConfirmAction save_workflow
type ConfirmSaveWorkflow struct {
	WorkflowID string `json:"workflow_id"`
	Commit     bool   `json:"commit"`
}

// Commits the home repo's `.calin/repos.yaml` alone (workspace spec, section 6).
//
//wire:variant ConfirmAction commit_home_repos braces
type ConfirmCommitHomeRepos struct{}

// Replaces the running server by this version of Calin and restarts it
// (releases and updates spec, section 5).
//
//wire:variant ConfirmAction update
type ConfirmUpdate struct {
	Version string `json:"version"`
}

// `POST /confirmations`: a token for one request of the action asked.
type Confirmation struct {
	Token string `json:"token"`

	// Unix milliseconds.
	ExpiresAt int64 `json:"expires_at"`
}

// `GET /browser`: whether this browser may ask for confirmations.
type BrowserStatus struct {
	// Public mode: the browser session is what counts, and there is no
	// pairing.
	Public bool `json:"public"`

	// Local mode: this browser holds a paired secret.
	Paired bool `json:"paired"`

	// Local mode: no browser is paired yet, so this one would pair at once.
	First bool `json:"first"`

	// The request came through a trusted private origin: until this
	// browser pairs with a code, nothing else answers it (private network
	// spec, section 4).
	PrivateOrigin bool `json:"private_origin" wire:"default"`
}

// `POST /browser/pair`.
type PairBrowserRequest struct {
	// A pairing code from a paired browser; not needed by the first one.
	Code *string `json:"code" ts:"optional"`
}

// `POST /browser/pair`, when it paired: the half of the browser's secret
// that the page keeps in its own storage and sends in the
// `x-calin-browser-key` header; the other half is an `HttpOnly` cookie.
type BrowserKey struct {
	Key string `json:"key"`
}

// `POST /browser/codes`: a code another browser types to pair.
type PairingCode struct {
	Code string `json:"code"`

	// Unix milliseconds.
	ExpiresAt int64 `json:"expires_at"`
}

// How a paired browser came to be paired.
type PairedWith string

const (

	// The first browser to open Calin: no code.
	PairedWithFirst PairedWith = "first"

	// With a code a paired browser made.
	PairedWithCode PairedWith = "code"
)

// `GET /browsers`: one paired browser (local mode). Its secret and its
// hash are never listed; `id` is what `DELETE /browsers/{id}` takes.
type PairedBrowserInfo struct {
	ID string `json:"id"`

	// `None` for a browser paired before Calin recorded how.
	PairedWith *PairedWith `json:"paired_with"`

	// Its `User-Agent` when it paired, when known.
	UserAgent *string `json:"user_agent"`

	// Unix milliseconds.
	PairedAt int64 `json:"paired_at"`

	// Unix milliseconds, to the minute; `None` when not seen since Calin
	// started recording it.
	LastSeenAt *int64 `json:"last_seen_at"`

	// The browser that asked.
	Current bool `json:"current"`
}

const redactedBrowserKey = "BrowserKey(REDACTED)"

// Format hides the key in every format verb.
func (BrowserKey) Format(f fmt.State, _ rune) {
	_, _ = io.WriteString(f, redactedBrowserKey)
}

// LogValue hides the key from log/slog, whose JSON handler does not format.
func (BrowserKey) LogValue() slog.Value {
	return slog.StringValue(redactedBrowserKey)
}
