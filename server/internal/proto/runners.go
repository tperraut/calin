package proto

// What each runner offers: `GET /api/v1/runners`; and what Claude Code reads from files:
// `GET /api/v1/catalog`.

// One model a runner's CLI lists.
type ModelInfo struct {
	// What the CLI's model option takes, for example `sonnet` or `gpt-6.2-sol`.
	ID string `json:"id"`

	// The CLI's name for it, for display.
	Label       string `json:"label"`
	Description string `json:"description" wire:"default"`

	// The one the runner uses when none is chosen, when the CLI says which.
	Default bool `json:"default" wire:"default"`

	// US dollars per million output tokens in the public price catalog, when
	// it knows the model: the app orders model families by it.
	OutputPrice *float64 `json:"output_price,omitzero"`
}

// A runner this server can start, with what its CLI last said about itself.
type RunnerInfo struct {
	// The id sessions name it by, for example `claude`, `codex` or `mock`.
	ID string `json:"id"`

	// True for the server's default runner, which is listed first.
	Default bool `json:"default"`

	// Whether the CLI is signed in; absent when no probe could tell.
	SignedIn *bool `json:"signed_in"`

	// The models the CLI lists, in its order. "Default", the runner's own
	// choice, is always available and is never one of them. A failed probe
	// keeps the last list.
	Models []ModelInfo `json:"models"`

	// Unix milliseconds of the last probe that answered; absent when none did.
	CheckedAt *int64 `json:"checked_at"`

	// Why the last probe failed, when it did.
	Problem *string `json:"problem"`
}

// What a catalog entry is.
type CatalogKind string

const (

	// A subagent definition, `agents/<name>.md`. A role can run as one.
	CatalogKindAgent CatalogKind = "agent"

	// A skill, `skills/<name>/SKILL.md`.
	CatalogKindSkill CatalogKind = "skill"

	// A slash command, `commands/<name>.md`.
	CatalogKindCommand CatalogKind = "command"
)

// Where a catalog entry comes from.
type CatalogSource string

const (

	// Claude Code's own folder on this machine (`~/.claude`).
	CatalogSourceUser CatalogSource = "user"

	// The home repo's `.claude` folder.
	CatalogSourceProject CatalogSource = "project"

	// An installed Claude Code plugin.
	CatalogSourcePlugin CatalogSource = "plugin"
)

// One agent, skill or slash command that Claude Code finds in files.
type CatalogEntry struct {
	Kind CatalogKind `json:"kind"`

	// What Claude Code calls it: the one `--agent` takes, or what follows
	// the `/` of a skill or command. A plugin's entries read `plugin:name`.
	Name string `json:"name"`

	// The description in the file's front matter; empty when it has none.
	Description string        `json:"description"`
	Source      CatalogSource `json:"source"`

	// Absolute path of the file on this machine, links resolved: what an
	// editor link opens. Shown to the same readers as a session repo's `path`.
	Path *string `json:"path"`
}

// The text of one catalog entry's file (`GET /catalog/file`).
type CatalogFile struct {
	// The whole file, or its first part when `truncated`.
	Text string `json:"text"`

	// True when the file is larger than the server reads and `text` stops short.
	Truncated bool `json:"truncated"`
}
