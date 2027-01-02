package proto

// A local git clone Calin knows about.
type Repo struct {
	ID string `json:"id"`

	// Unique, and used as the folder name of the repo inside a session.
	Name string `json:"name"`

	// Absolute path of the clone on this machine.
	Path string `json:"path"`

	// The default branch in effect: the one the clone records, or, without a
	// clone, the declared one.
	DefaultBranch *string `json:"default_branch"`

	// The default branch `repos.yaml` declares. Calin records it in the clone,
	// and nothing else changes it there.
	DeclaredDefaultBranch *string `json:"declared_default_branch"`

	// The branches of the test and production environments `repos.yaml` names.
	// They are names only: Calin does not know what deploys from them.
	DevBranch  *string `json:"dev_branch"`
	ProdBranch *string `json:"prod_branch"`
	RemoteURL  *string `json:"remote_url"`

	// False when the home repo declares this repo but no clone of it was found
	// on this machine. `path` is empty then, and the repo cannot be attached
	// until it is cloned.
	Available bool `json:"available" wire:"default=true"`

	// True when the home repo's `.calin/repos.yaml` lists this repo.
	Declared bool `json:"declared" wire:"default"`

	// True for the home repo itself.
	Home bool `json:"home" wire:"default"`

	// The git URL the home repo declares for it.
	URL *string `json:"url"`

	// Shell command run in a new worktree of this repo before the agent starts.
	Setup *string `json:"setup"`

	// Shell commands that validate a change in this repo.
	Checks []string `json:"checks" wire:"default"`

	// Shell command run in a worktree of this repo when its task is
	// archived, before its build folders are freed.
	Clean *string `json:"clean"`

	// True while a clone started with `POST /repos/{id}/clone` is running.
	Cloning bool `json:"cloning" wire:"default"`

	// Why the last clone or resolution attempt failed, or a declared branch
	// could not be applied, when that happened.
	Problem *string `json:"problem"`
}

// How a repo takes part in a session.
type RepoMode string

const (

	// A git worktree on the session's branch, inside the session folder.
	RepoModeWrite RepoMode = "write"

	// The clone itself, with edits denied.
	RepoModeRead RepoMode = "read"

	// The clone itself, edited in place on whatever branch it is on.
	RepoModeLive RepoMode = "live"
)

// One repo of a session's repo set.
type SessionRepo struct {
	ID        string `json:"id"`
	SessionID string `json:"session_id"`
	RepoID    string `json:"repo_id"`

	// The repo's name, unique within the session.
	Name string   `json:"name"`
	Mode RepoMode `json:"mode"`

	// Absolute path the agent works in: the worktree, or the clone itself.
	Path string `json:"path"`

	// The session's branch in this repo. Absent for `read` and `live`.
	Branch *string `json:"branch"`

	// The commit the session's worktree started from. Changes are measured against the branch
	// a pull request targets instead when it is known (`RepoChanges::target`).
	BaseRef *string `json:"base_ref"`

	// True for the repo the agent's working directory is in.
	Primary bool `json:"primary"`
}

// One repo of a session's repo set, in short: what a list of sessions shows.
type SessionRepoSummary struct {
	// The `SessionRepo` id: what the routes under `/sessions/{id}/repos/` take.
	ID string `json:"id"`

	// The registry repo's id.
	RepoID  string   `json:"repo_id"`
	Name    string   `json:"name"`
	Mode    RepoMode `json:"mode"`
	Primary bool     `json:"primary"`
}

// What happened to a file.
type FileOp string

const (
	FileOpCreate FileOp = "create"
	FileOpEdit   FileOp = "edit"
	FileOpDelete FileOp = "delete"
	FileOpRename FileOp = "rename"
)

type RegisterRepoRequest struct {
	// Absolute path of a git clone on the server's machine.
	Path string `json:"path"`

	// Defaults to the folder name.
	Name *string `json:"name" ts:"optional"`
}

// A repo to attach when a session is created.
type AttachRepoRequest struct {
	RepoID string `json:"repo_id"`

	// `write` when absent.
	Mode *RepoMode `json:"mode" ts:"optional"`
}

// How a path differs from the session's base in one repo.
type ChangeStatus string

const (
	ChangeStatusAdded    ChangeStatus = "added"
	ChangeStatusModified ChangeStatus = "modified"
	ChangeStatusDeleted  ChangeStatus = "deleted"
	ChangeStatusRenamed  ChangeStatus = "renamed"

	// New and not yet known to git.
	ChangeStatusUntracked ChangeStatus = "untracked"
)

type ChangedFile struct {
	// Relative to the repo root, with `/` separators.
	Path string `json:"path"`

	// The previous path of a renamed file.
	OldPath *string      `json:"old_path"`
	Status  ChangeStatus `json:"status"`
	Added   uint32       `json:"added"`
	Removed uint32       `json:"removed"`
	Binary  bool         `json:"binary"`
}

// Committed, staged, unstaged and untracked changes in one session repo.
type RepoChanges struct {
	SessionRepoID string  `json:"session_repo_id"`
	Name          string  `json:"name"`
	Branch        *string `json:"branch"`

	// The merge base with the comparison branch, or the session's start
	// commit under Automatic. Null when a comparison is unavailable.
	BaseRef *string `json:"base_ref"`

	// The selected branch or the branch Automatic resolved. Absent when
	// comparing with the start commit or when no comparison is available.
	Target *string `json:"target,omitzero"`

	// The session's pull request number when known under Automatic.
	PullRequest *uint32 `json:"pull_request,omitzero"`

	// The worktree and the session's branch are both gone from the clone:
	// nothing is left to compare, and `files` is empty (workspace spec,
	// section 2, "Cleaning up merged work").
	BranchDeleted bool          `json:"branch_deleted,omitzero"`
	Files         []ChangedFile `json:"files"`
	Added         uint32        `json:"added"`
	Removed       uint32        `json:"removed"`
}

// Both sides of one changed file, for a side-by-side or inline diff view.
type FileDiff struct {
	Path    string  `json:"path"`
	OldPath *string `json:"old_path"`

	// Content at the base; absent for a new file, a binary file or one that is too large.
	Old *string `json:"old"`

	// Content in the working tree; absent for a deleted file, a binary file or one that is too large.
	New    *string `json:"new"`
	Binary bool    `json:"binary"`

	// True when a side was left out because it exceeds the size limit.
	TooLarge bool `json:"too_large"`
}

type EntryKind string

const (
	EntryKindFile    EntryKind = "file"
	EntryKindDir     EntryKind = "dir"
	EntryKindSymlink EntryKind = "symlink"
)

// One entry of a directory listing.
type TreeEntry struct {
	Name string `json:"name"`

	// Relative to the repo root, with `/` separators.
	Path string    `json:"path"`
	Kind EntryKind `json:"kind"`

	// Bytes, for files.
	Size *uint64 `json:"size"`

	// True when git ignores the entry.
	Ignored bool `json:"ignored"`
}

type FileContent struct {
	Path string `json:"path"`

	// Absent for a binary file or one that is too large to edit.
	Text     *string `json:"text"`
	Binary   bool    `json:"binary"`
	TooLarge bool    `json:"too_large"`
	Size     uint64  `json:"size"`

	// Identifies this exact content. Send it back as `expected_hash` when saving.
	Hash string `json:"hash"`
}

type WriteFileRequest struct {
	Text string `json:"text"`

	// The `hash` of the content the edit started from. When it no longer
	// matches the file on disk the save is refused with 409, so an agent's
	// concurrent edit is never overwritten silently. Absent when creating a file.
	ExpectedHash *string `json:"expected_hash" ts:"optional"`
}

// One of the commands a repo declares in the home repo's `repos.yaml`.
type RepoCommandKey string

const (
	RepoCommandKeySetup  RepoCommandKey = "setup"
	RepoCommandKeyChecks RepoCommandKey = "checks"
	RepoCommandKeyClean  RepoCommandKey = "clean"
)

// `PUT /repos/{id}/settings`: the branches and commands of a declared repo that
// change. An absent one stays as `repos.yaml` has it; a blank one, and an empty
// `checks`, remove the key.
type RepoSettings struct {
	DefaultBranch *string   `json:"default_branch" ts:"optional"`
	DevBranch     *string   `json:"dev_branch" ts:"optional"`
	ProdBranch    *string   `json:"prod_branch" ts:"optional"`
	Setup         *string   `json:"setup" ts:"optional"`
	Checks        *[]string `json:"checks" ts:"optional"`
	Clean         *string   `json:"clean" ts:"optional"`
}

// `PUT /repos/{id}/default-branch`: one of `GET /repos/{id}/branches`.
type DefaultBranchRequest struct {
	Branch string `json:"branch"`
}

// `PUT /repos/{id}/settings` and `POST /repo-proposals/{id}/accept`: the
// repo list after `repos.yaml` was written, and whether it is committed.
type RepoSettingsSaved struct {
	Repos  []Repo     `json:"repos"`
	Status HomeStatus `json:"status"`
}

// A command an agent proposed for a repo with `propose_repo_commands`
// (workspace spec, section 6, "Repo commands"). Only the user's Accept
// writes it to `repos.yaml`. A newer proposal for the same repo and key
// replaces it.
type RepoProposal struct {
	ID       string         `json:"id"`
	RepoID   string         `json:"repo_id"`
	RepoName string         `json:"repo_name"`
	Key      RepoCommandKey `json:"key"`

	// The proposed value: one command at most for `setup` and `clean`,
	// the list for `checks`. Empty proposes removing the key.
	Value []string `json:"value"`

	// Why the agent proposes it, in its words.
	Reason string `json:"reason"`

	// The session whose agent proposed it.
	SessionID string `json:"session_id"`

	// Unix milliseconds.
	ProposedAt int64 `json:"proposed_at"`
}

// Summary is the session repo in short.
func (r SessionRepo) Summary() SessionRepoSummary {
	return SessionRepoSummary{ID: r.ID, RepoID: r.RepoID, Name: r.Name, Mode: r.Mode, Primary: r.Primary}
}
