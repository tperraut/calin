package proto

type IdleMode string

const (
	IdleModeOff     IdleMode = "off"
	IdleModeObserve IdleMode = "observe"
	IdleModeAsk     IdleMode = "ask"
	IdleModeFresh   IdleMode = "fresh"
)

type TaskPreferences struct {
	IdleHandoff *IdleMode `json:"idle_handoff,omitzero"`
	CheckOutput *bool     `json:"check_output,omitzero"`
}

// Machine-local settings, stored in the data directory.
type Settings struct {
	// Absolute path of the home repo: the repo sessions are launched from,
	// which lists the other repos in `.calin/repos.yaml`. Absent until set.
	HomeRepo *string `json:"home_repo"`

	// Directories searched for local clones of the repos the home repo declares.
	ScanRoots []string `json:"scan_roots" wire:"default"`

	// Where a declared repo with no local clone is cloned to. The server
	// fills in its default (`<data dir>/repos`) when this is absent.
	CloneRoot *string `json:"clone_root"`

	// How many root sessions may be preparing or running at once. Others wait
	// as `queued`, oldest first. The server fills in its default (4) when
	// this is absent. Child sessions do not count: they have their own limit.
	MaxParallel *uint32 `json:"max_parallel"`

	// The runner of a session that names none. Absent, or a runner this
	// server does not have, leaves the server's own default.
	DefaultRunner *string `json:"default_runner"`

	// The model of a session that names none, by runner id. A runner that
	// is not listed uses its CLI's own default.
	DefaultModels map[string]string `json:"default_models" wire:"default"`

	// The effort of a session that names none, by runner id. A runner
	// that is not listed uses its CLI's own default.
	DefaultEfforts map[string]Effort `json:"default_efforts" wire:"default" ts:"optional"`

	// The permission mode of a session that names none, however it starts
	// (composer, automation, pull request or impact session, API). The server
	// fills in its default (`autonomous`) when this is absent.
	DefaultPermissionMode *PermissionMode `json:"default_permission_mode" ts:"optional"`

	// How often, in minutes, pull requests and CI runs are read again from
	// GitHub, for linked sessions and the Work page. 0 turns that off. The
	// server fills in its default (5) when absent.
	// Never in dry run.
	GithubRefreshMinutes *uint32 `json:"github_refresh_minutes" ts:"optional"`

	// How often the server looks for a new version of Calin, in minutes: 0 to
	// 1440, 0 is never. The server fills in its default (15) when this is absent.
	// Never in dry run.
	UpdateCheckMinutes *uint32 `json:"update_check_minutes" ts:"optional"`

	// Pull the home repo every 5 minutes (workspace spec, section 8).
	// Absent means on. Never in dry run.
	HomePull *bool `json:"home_pull" ts:"optional"`

	// The one GitHub project of the home repo, as `owner/number` or its URL.
	// Optional: without it nothing of projects shows.
	GithubProject *string `json:"github_project" ts:"optional"`

	// Move the project's items when a session's pull request opens or
	// merges. Off by default.
	ProjectAutoMove *bool `json:"project_auto_move" ts:"optional"`

	// The roles an agent can be started in: the lead of a new session
	// (`planner` unless the request names another) and the children it
	// dispatches. The server fills in four (planner, coder, reviewer,
	// tester) when this is absent; an empty list means no roles.
	Roles *[]Role `json:"roles" ts:"optional"`

	// The role of a new task's lead when its request names none. The server
	// fills in `planner` when this is absent.
	LeadRole *string `json:"lead_role" ts:"optional"`

	// How many child sessions of one session may run at once. The server
	// fills in its default (4) when this is absent.
	MaxChildren *uint32 `json:"max_children" ts:"optional"`

	// How many levels of child sessions may lie below a task: a session at
	// the last level cannot dispatch. The server fills in its default (3).
	MaxDepth                   *uint32 `json:"max_depth" ts:"optional"`
	CompactionThresholdPercent *uint32 `json:"compaction_threshold_percent" ts:"optional"`

	// How long worktrees and archived sessions are kept. Stored only: no
	// job reclaims anything yet. Absent means no limit at all.
	WorktreeRetention *WorktreeRetention `json:"worktree_retention" ts:"optional"`

	// Where a session goes on when its lead's plan allowance runs out
	// (integrations spec, section 1). Off by default.
	Fallback        Fallback         `json:"fallback" wire:"default"`
	TaskPreferences *TaskPreferences `json:"task_preferences,omitzero"`
}

// What an agent started in a role runs on and is told. Each absent field
// leaves the choice to what the request names, else the settings' defaults.
type Role struct {
	// Unique, one line, for example `reviewer`.
	Name   string  `json:"name"`
	Runner *string `json:"runner" ts:"optional"`

	// Applies only when the agent runs on the role's runner.
	Model *string `json:"model" ts:"optional"`

	// Applies only when the agent runs on the role's runner.
	Effort *Effort `json:"effort" ts:"optional"`

	// The Claude Code agent this role runs as (`CatalogKind::Agent`): its
	// name as `GET /catalog` lists it. Absent runs the role as before.
	// Applies only when the agent runs on Claude.
	Agent *string `json:"agent" ts:"optional"`

	// Added to the agent's system prompt.
	Instructions string `json:"instructions" wire:"default"`

	// When to dispatch this role, in a sentence: what a lead reads to choose it.
	Description string `json:"description" wire:"default"`

	// The kind of model and effort that suit the role: advice a lead weighs when it
	// chooses them for a dispatch. A `runner`, `model` or `effort` set above decides instead.
	Hint string `json:"hint" wire:"default"`

	// Whether a child session in this role may dispatch children of its own. Absent
	// means only the lead role may (`Settings::lead_role`); the server fills it in.
	CanDispatch *bool `json:"can_dispatch" ts:"optional"`
}

// Limits on what is kept on disk; 0 means no limit.
type WorktreeRetention struct {
	// Keep the worktrees of at most this many finished sessions.
	KeepFinished uint32 `json:"keep_finished" wire:"default"`

	// Reclaim a worktree nobody used for this many days.
	IdleDays uint32 `json:"idle_days" wire:"default"`

	// Delete an archived session after this many days.
	ArchivedDays uint32 `json:"archived_days" wire:"default"`
}

// A runner and one of its models.
type RunnerModel struct {
	Runner string `json:"runner"`

	// The runner's own default when absent.
	Model *string `json:"model"`
}

// The runners and models a session may continue on, in the user's order.
// Off, or an empty order, means a session that runs out waits instead.
type Fallback struct {
	Enabled bool          `json:"enabled" wire:"default"`
	Order   []RunnerModel `json:"order" wire:"default"`
}

// A named group of repos from the home repo's `.calin/repos.yaml`.
type RepoSet struct {
	Name string `json:"name"`

	// In the order the home repo lists them. Unknown names are dropped.
	RepoIDs []string `json:"repo_ids"`
}

// Whom a role's prompt is previewed for (`GET /roles/{name}/prompt?as=`).
type PromptFor string

const (

	// The lead of a task the user starts.
	PromptForLead PromptFor = "lead"

	// A child session another agent dispatched.
	PromptForChild PromptFor = "child"
)

// The whole system prompt an agent started in a role is given, before any
// repo is attached (`GET /roles/{name}/prompt`).
type RolePrompt struct {
	Text string `json:"text"`
}
