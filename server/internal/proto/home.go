package proto

// Setting up the home repo and adding repos from the web app (workspace
// spec, section 6).

// `GET /folders`: the sub-folders of one folder on the server's machine.
type FolderListing struct {
	// The folder, absolute and resolved.
	Path string `json:"path"`

	// Its parent; absent at the root.
	Parent *string `json:"parent"`

	// The user's home folder, where the picker starts.
	Home string `json:"home"`

	// The folder itself holds `.git`.
	Git bool `json:"git"`

	// By name.
	Folders []FolderEntry `json:"folders"`

	// More folders than are listed.
	Truncated bool `json:"truncated"`
}

type FolderEntry struct {
	Name string `json:"name"`

	// It holds `.git`: a clone, or a linked worktree.
	Git bool `json:"git"`
}

// A folder on the server's machine, absolute.
type FolderRequest struct {
	Path string `json:"path"`
}

// `POST /home/preview`: what setting up a home repo in a folder would do.
type HomeSetupPlan struct {
	Path   string `json:"path"`
	Exists bool   `json:"exists"`

	// `git init` would run: the folder is not a repository yet.
	GitInit bool `json:"git_init"`

	// Paths relative to the folder, in the order they would be written.
	Create []string `json:"create"`

	// What is there already and would be kept as it is.
	Keep []string `json:"keep"`
}

// `POST /home/init`: what was done, and the settings with the new home repo.
type HomeSetup struct {
	Path        string   `json:"path"`
	Initialized bool     `json:"initialized"`
	Created     []string `json:"created"`
	Kept        []string `json:"kept"`
	Settings    Settings `json:"settings"`
}

// `POST /home/scan`: the clones directly under a folder.
type FolderScan struct {
	Path  string      `json:"path"`
	Repos []FoundRepo `json:"repos"`

	// Folders that were skipped, and why.
	Notes []string `json:"notes"`
}

type FoundRepo struct {
	// Its folder's name.
	Name string `json:"name"`

	// Absolute and resolved.
	Path string `json:"path"`

	// Its `origin` remote, without a password or token.
	URL *string `json:"url"`

	// The home repo's `.calin/repos.yaml` declares it already.
	Declared bool `json:"declared"`
}

// `POST /home/repos`.
type AddReposRequest struct {
	// The folder that was scanned; it becomes a scan root.
	Folder string `json:"folder"`

	// The clones to add, as the scan named them.
	Paths []string `json:"paths"`
}

// What `POST /home/repos` added, and where the home repo stands.
type AddedRepos struct {
	// The names they were declared under.
	Added  []string   `json:"added"`
	Status HomeStatus `json:"status"`
}

// `GET /home/status`.
type HomeStatus struct {
	HomeRepo *string `json:"home_repo"`

	// `.calin/repos.yaml` has changes that are not committed.
	ReposFileUncommitted bool `json:"repos_file_uncommitted"`
}

// `GET /home/pull` and `POST /home/pull`: the automatic pull of the home
// repo (workspace spec, section 8).
type HomePull struct {
	// A home repo is set and `Settings::home_pull` is not off.
	Enabled bool `json:"enabled"`

	// A pull is running now.
	Running bool `json:"running"`

	// Unix milliseconds. Absent until the first pull of this run ends.
	LastAttemptAt *int64 `json:"last_attempt_at"`

	// Unix milliseconds of the last pull that ended well (`up_to_date` or
	// `pulled`), kept across restarts.
	LastPulledAt *int64 `json:"last_pulled_at"`

	// The short hash the home repo's `HEAD` was on at the last attempt, or
	// at the last good pull when none ran yet.
	Head *string `json:"head"`

	// How the last attempt of this run ended.
	Outcome *HomePullOutcome `json:"outcome"`

	// Unix milliseconds of the next automatic pull; absent when off.
	NextAt *int64 `json:"next_at"`
}

// How a pull of the home repo ended.
type HomePullOutcome struct {
	Kind HomePullKind `json:"kind"`

	// Git's words, or the reason there was nothing to pull; absent for
	// `up_to_date` and `pulled`.
	Message *string `json:"message"`
}

type HomePullKind string

const (
	HomePullKindUpToDate      HomePullKind = "up_to_date"
	HomePullKindPulled        HomePullKind = "pulled"
	HomePullKindNothingToPull HomePullKind = "nothing_to_pull"
	HomePullKindConflict      HomePullKind = "conflict"
	HomePullKindFailed        HomePullKind = "failed"
)

// `POST /home/commit`.
type HomeCommit struct {
	// The new commit; absent when there was nothing to commit.
	Commit *string    `json:"commit"`
	Status HomeStatus `json:"status"`
}
