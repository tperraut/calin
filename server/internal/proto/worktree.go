package proto

// A worktree Calin created for a session, as the clean-up page lists it
// (workspace spec, section 2).
type WorktreeInfo struct {
	SessionID     string        `json:"session_id"`
	SessionTitle  string        `json:"session_title"`
	SessionStatus SessionStatus `json:"session_status"`

	// When the session last changed, Unix milliseconds.
	LastActivity  int64  `json:"last_activity"`
	SessionRepoID string `json:"session_repo_id"`

	// The registry repo's id.
	RepoID   string `json:"repo_id"`
	RepoName string `json:"repo_name"`
	Branch   string `json:"branch"`
	Path     string `json:"path"`

	// Bytes on disk as last measured; absent while unknown: listing never
	// waits for a walk of the files (workspace spec, section 2).
	SizeBytes *uint64 `json:"size_bytes"`

	// Paths with staged, unstaged or untracked changes.
	Uncommitted uint32 `json:"uncommitted"`

	// Commits of the branch that no remote branch has.
	Unpushed uint32 `json:"unpushed"`

	// The branch has its own branch on `origin`: without a pull request,
	// what makes a worktree safe to delete (workspace spec, section 2).
	Upstream bool `json:"upstream" wire:"default"`

	// The pull requests of this repo the session is linked to, their state as
	// last read.
	PullRequests []PullRequest `json:"pull_requests"`
}

// One worktree, by its session and its session repo.
type WorktreeRef struct {
	SessionID     string `json:"session_id"`
	SessionRepoID string `json:"session_repo_id"`
}

type RemoveWorktreesRequest struct {
	Worktrees []WorktreeRef `json:"worktrees"`

	// Remove worktrees with uncommitted paths or unpushed commits too.
	DiscardUnsaved bool `json:"discard_unsaved" wire:"default" ts:"optional"`

	// Also delete every attachment of the sessions whose worktrees go.
	DeleteAttachments bool `json:"delete_attachments" wire:"default" ts:"optional"`
}

// A worktree that was not removed, and why.
type WorktreeRefusal struct {
	Worktree WorktreeRef `json:"worktree"`
	Reason   string      `json:"reason"`
}

type RemoveWorktreesResult struct {
	Removed []WorktreeRef     `json:"removed"`
	Refused []WorktreeRefusal `json:"refused"`
}

// What a clean-up of merged work covers (workspace spec, section 2,
// "Cleaning up merged work").
//
//wire:union tag=scope
//sumtype:decl
type CleanupScope interface {
	Message
	isCleanupScope()
}

// One task's whole tree: what archiving it offers.
//
//wire:variant CleanupScope task
type CleanupScopeTask struct {
	SessionID string `json:"session_id"`
}

// Everything no active task uses: Settings → Worktrees.
//
//wire:variant CleanupScope unused
type CleanupScopeUnused struct{}

// Why a branch may be deleted.
//
//wire:union tag=kind
//sumtype:decl
type CleanupMerged interface {
	Message
	isCleanupMerged()
}

// Its pull request is merged on GitHub.
//
//wire:variant CleanupMerged pull_request
type CleanupMergedPullRequest struct {
	Number uint32 `json:"number"`
}

// Its tip is in the branch its changes are measured against.
//
//wire:variant CleanupMerged target
type CleanupMergedTarget struct {
	Target string `json:"target"`
}

// A child session's branch, in its parent's merged branch.
//
//wire:variant CleanupMerged parent
type CleanupMergedParent struct{}

// No commit of its own and no pull request: nothing was delivered.
//
//wire:variant CleanupMerged empty
type CleanupMergedEmpty struct{}

// One repo of one session a clean-up would touch.
type CleanupItem struct {
	SessionID     string `json:"session_id"`
	SessionTitle  string `json:"session_title"`
	SessionRepoID string `json:"session_repo_id"`

	// The registry repo's id.
	RepoID   string `json:"repo_id"`
	RepoName string `json:"repo_name"`
	Branch   string `json:"branch"`

	// The worktree is on disk and goes.
	Worktree bool `json:"worktree"`

	// Why the branch goes; absent when it stays.
	Merged CleanupMerged `json:"merged,omitzero"`

	// Why the branch stays, when it does and still exists.
	BranchKept *string `json:"branch_kept,omitzero"`

	// The commit the branch is at in the clone; the one deleted.
	LocalTip *string `json:"local_tip,omitzero"`

	// The commit `origin/<branch>` was at when last fetched or pushed;
	// present only when that branch is deleted on `origin` too.
	RemoteTip *string `json:"remote_tip,omitzero"`

	// Why the branch on `origin` stays though the local one goes.
	RemoteKept *string `json:"remote_kept,omitzero"`

	// Paths with uncommitted changes in the worktree, which would be lost.
	Uncommitted uint32 `json:"uncommitted"`

	// Commits no remote and no branch that stays has, which would be lost.
	UnsavedCommits uint32 `json:"unsaved_commits"`

	// Ignored paths in the worktree (a `.env`, a build folder), deleted with it.
	Ignored uint32 `json:"ignored" wire:"default"`

	// The branch the worktree is on when it is not the session's: one an
	// agent made itself. Never deleted; said so the user knows it remains.
	OtherBranch *CleanupOtherBranch `json:"other_branch,omitzero"`
}

// A branch a clean-up never deletes, and what is known of its work.
type CleanupOtherBranch struct {
	Branch string `json:"branch"`

	// Its work is delivered, by the same rule as the session's branch.
	Merged bool `json:"merged"`

	// How, or why not, in words.
	State string `json:"state"`
}

// A repo a clean-up leaves as it is, and why.
type CleanupSkip struct {
	SessionID     string `json:"session_id"`
	SessionTitle  string `json:"session_title"`
	SessionRepoID string `json:"session_repo_id"`
	RepoName      string `json:"repo_name"`
	Branch        string `json:"branch"`
	Reason        string `json:"reason"`
}

// `GET /worktrees/cleanup`: what a clean-up would do, and what it would not.
type CleanupPlan struct {
	Items   []CleanupItem `json:"items"`
	Skipped []CleanupSkip `json:"skipped"`

	// Every `write` repo of the scope has its branch merged, empty or gone:
	// what makes archiving a task offer the clean-up.
	AllMerged bool `json:"all_merged"`

	// The containers the scope's agents started and labelled; none when no
	// container engine answered in time.
	Containers []CleanupContainer `json:"containers" wire:"default" ts:"optional"`
}

// A container an agent labelled with the id of its session (workspace spec,
// section 2, "Containers of a task").
type CleanupContainer struct {
	// The full id.
	ID string `json:"id"`

	// The program that lists it, and removes it: `podman` or `docker`.
	Engine  string `json:"engine"`
	Name    string `json:"name"`
	Image   string `json:"image"`
	Running bool   `json:"running"`

	// Started with `--rm`: its anonymous volumes may go with it.
	AutoRemove   bool   `json:"auto_remove"`
	SessionID    string `json:"session_id"`
	SessionTitle string `json:"session_title"`
}

// One container of a clean-up as the dialog showed it.
type CleanupContainerTarget struct {
	ID        string `json:"id"`
	Engine    string `json:"engine"`
	SessionID string `json:"session_id"`
}

// One item of a clean-up as the dialog showed it: what the confirmation
// binds. `local_tip` present deletes the branch at that commit, and
// `remote_tip` present deletes it on `origin` at that commit.
type CleanupTarget struct {
	SessionID     string  `json:"session_id"`
	SessionRepoID string  `json:"session_repo_id"`
	Branch        string  `json:"branch"`
	Worktree      bool    `json:"worktree"`
	LocalTip      *string `json:"local_tip,omitzero"`
	RemoteTip     *string `json:"remote_tip,omitzero"`

	// The unsaved work the dialog showed for this item: an item holding more
	// by the time it runs is refused, and one shown clean is never deleted
	// with unsaved work, whatever `discard_unsaved` says.
	Uncommitted    uint32 `json:"uncommitted" wire:"default"`
	UnsavedCommits uint32 `json:"unsaved_commits" wire:"default"`
}

// `POST /worktrees/cleanup`.
type CleanupRequest struct {
	Scope CleanupScope    `json:"scope"`
	Items []CleanupTarget `json:"items"`

	// Also the items whose worktree or branch holds work nothing else has,
	// up to what each item says the dialog showed.
	DiscardUnsaved bool `json:"discard_unsaved" wire:"default" ts:"optional"`

	// The containers to remove, running ones included.
	Containers []CleanupContainerTarget `json:"containers" wire:"default" ts:"optional"`
}

// What became of one item.
type CleanupOutcome struct {
	SessionID       string `json:"session_id"`
	SessionRepoID   string `json:"session_repo_id"`
	Branch          string `json:"branch"`
	WorktreeRemoved bool   `json:"worktree_removed"`

	// Deleted on this machine.
	LocalDeleted bool `json:"local_deleted"`

	// Deleted on `origin`.
	RemoteDeleted bool `json:"remote_deleted"`

	// Why the item, or its remote part, was not done.
	Refused *string `json:"refused,omitzero"`
}

// What became of one container.
type CleanupContainerOutcome struct {
	ID string `json:"id"`

	// Why it was not removed; absent when it was.
	Refused *string `json:"refused,omitzero"`
}

type CleanupResult struct {
	Items      []CleanupOutcome          `json:"items"`
	Containers []CleanupContainerOutcome `json:"containers" wire:"default" ts:"optional"`
}
