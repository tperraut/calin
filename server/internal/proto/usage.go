package proto

// Usage, plan limits, issues and automations. The rules are in
// `docs/specs/2026-11-28-integrations.md`.

type UsageTotals struct {
	CostUSD   float64 `json:"cost_usd"`
	TokensIn  uint64  `json:"tokens_in"`
	TokensOut uint64  `json:"tokens_out"`

	// Root sessions that used anything in the range.
	Sessions uint32 `json:"sessions"`
}

// What a session's own agents used: running totals.
type SessionUsage struct {
	CostUSD float64 `json:"cost_usd"`
	Tokens  uint64  `json:"tokens"`
}

type UsageBy string

const (
	UsageByDay     UsageBy = "day"
	UsageBySession UsageBy = "session"
	UsageByRepo    UsageBy = "repo"
	UsageByRunner  UsageBy = "runner"
	UsageByModel   UsageBy = "model"

	// By the role of the session's lead (empty for a session without one).
	UsageByRole UsageBy = "role"
)

// How long one point of a `by=day` breakdown and of the series is: the
// server picks it from the length of the range so a chart stays readable.
type UsageBucket string

const (
	UsageBucketDay UsageBucket = "day"

	// From Monday.
	UsageBucketWeek  UsageBucket = "week"
	UsageBucketMonth UsageBucket = "month"
)

type UsageRow struct {
	// What the row is about: the first local date `YYYY-MM-DD` of a day,
	// week or month, a session id, a repo id (empty for sessions without a
	// repo), a runner id, a model name or a role (empty for none).
	Key string `json:"key"`

	// The same, for display: the date, the session's title, the repo's name.
	Label  string      `json:"label"`
	Totals UsageTotals `json:"totals"`
}

// `GET /api/v1/usage`.
type Usage struct {
	// Unix milliseconds, as applied after defaults and clamping.
	From   int64       `json:"from"`
	To     int64       `json:"to"`
	By     UsageBy     `json:"by"`
	Totals UsageTotals `json:"totals"`
	Rows   []UsageRow  `json:"rows"`

	// What the same range's length before `from` used, with the same
	// filters. Absent when the range starts at the first record (`from=0`).
	Previous *UsageTotals `json:"previous" ts:"optional"`

	// The grouping over time, for a chart.
	Series *UsageSeries `json:"series" ts:"optional"`

	// The values each filter can take in the range, whatever the filters.
	Options   *UsageOptions   `json:"options" ts:"optional"`
	Analytics *UsageAnalytics `json:"analytics,omitzero"`
}

type UsageAnalytics struct {
	Current  TaskMetrics  `json:"current"`
	Previous *TaskMetrics `json:"previous,omitzero"`
	Tasks    []TaskUsage  `json:"tasks"`
}

type TaskUsage struct {
	ID      string      `json:"id"`
	Title   string      `json:"title"`
	Metrics TaskMetrics `json:"metrics"`
}

type TaskMetrics struct {
	Tasks             uint64   `json:"tasks"`
	Sessions          uint64   `json:"sessions"`
	TokensIn          uint64   `json:"tokens_in"`
	TokensOut         uint64   `json:"tokens_out"`
	UncachedInput     *uint64  `json:"uncached_input,omitzero"`
	CacheRead         *uint64  `json:"cache_read,omitzero"`
	CacheWrite        *uint64  `json:"cache_write,omitzero"`
	CostUSD           *float64 `json:"cost_usd,omitzero"`
	MedianTokens      *float64 `json:"median_tokens,omitzero"`
	MedianCostUSD     *float64 `json:"median_cost_usd,omitzero"`
	MedianDurationMS  *float64 `json:"median_duration_ms,omitzero"`
	ContextMean       *float64 `json:"context_mean,omitzero"`
	ContextPeak       *uint64  `json:"context_peak,omitzero"`
	FailedSessions    uint64   `json:"failed_sessions"`
	Resumes           uint64   `json:"resumes"`
	CounterResets     uint64   `json:"counter_resets"`
	Suggestions       uint64   `json:"suggestions"`
	Accepted          uint64   `json:"accepted"`
	Declined          uint64   `json:"declined"`
	Deferred          uint64   `json:"deferred" wire:"default"`
	Completed         uint64   `json:"completed" wire:"default"`
	FailedCompactions uint64   `json:"failed_compactions" wire:"default"`
	Observed          uint64   `json:"observed" wire:"default"`
	ToolBytesBefore   *uint64  `json:"tool_bytes_before,omitzero"`
	ToolBytesAfter    *uint64  `json:"tool_bytes_after,omitzero"`
	Retrievals        *uint64  `json:"retrievals,omitzero"`
}

// One value a filter offers: what to send and what to show.
type UsageOption struct {
	// The value to send back; `~` stands for "none" (no repo, no role, no model).
	Value string `json:"value"`
	Label string `json:"label"`
}

// The values that exist in the range, for each filter.
type UsageOptions struct {
	Repos   []UsageOption `json:"repos"`
	Runners []UsageOption `json:"runners"`
	Models  []UsageOption `json:"models"`
	Roles   []UsageOption `json:"roles"`
}

// A group of the chart: one of the biggest ones, or the rest.
type UsageSeriesKey struct {
	Key   string `json:"key"`
	Label string `json:"label"`

	// True for the one group that adds up everything not in the top.
	Other bool `json:"other"`
}

type UsageGroup struct {
	Key       string  `json:"key"`
	CostUSD   float64 `json:"cost_usd"`
	TokensIn  uint64  `json:"tokens_in"`
	TokensOut uint64  `json:"tokens_out"`
}

// One bucket of the range: its first local date and what each group used
// in it. A group that used nothing is left out.
type UsagePoint struct {
	Date   string       `json:"date"`
	Groups []UsageGroup `json:"groups"`
}

// The range over time, split by the grouping: the biggest groups first,
// the rest as one "Other". For `by=day` there is one group, `all`.
type UsageSeries struct {
	Bucket UsageBucket      `json:"bucket"`
	Keys   []UsageSeriesKey `json:"keys"`

	// Every bucket of the range in order, the empty ones included.
	Points []UsagePoint `json:"points"`
}

// One agent's use inside a task, in the range.
type UsageAgent struct {
	AgentID      string `json:"agent_id"`
	SessionID    string `json:"session_id"`
	SessionTitle string `json:"session_title"`

	// The agent's own role: `lead` for the one that talks to the user.
	AgentRole string      `json:"agent_role"`
	Runner    string      `json:"runner"`
	Model     *string     `json:"model"`
	Totals    UsageTotals `json:"totals"`
}

// What one role of a task used, with the agents behind it, the most
// expensive first.
type UsageRole struct {
	// Empty for sessions without a role.
	Role   string       `json:"role"`
	Totals UsageTotals  `json:"totals"`
	Agents []UsageAgent `json:"agents"`
}

// `GET /api/v1/usage/sessions/{id}`. Subagents are not listed: their use
// is in the totals of the agent that ran them.
type UsageSession struct {
	ID     string      `json:"id"`
	Title  string      `json:"title"`
	Totals UsageTotals `json:"totals"`
	Roles  []UsageRole `json:"roles"`
}

// One window of the agent plan's limits, as the agent CLI reports it.
type LimitWindow struct {
	// The CLI's name for it, for example `five_hour` or `seven_day`.
	Name string `json:"name"`

	// The share of the window already used, from 0 to 1.
	Used float64 `json:"used"`

	// When the window resets, in Unix milliseconds, when the CLI says.
	ResetsAt *int64 `json:"resets_at"`

	// True while requests are refused because of this window.
	Refused bool `json:"refused"`
}

// The newest limits a runner reported. `GET /api/v1/usage/limits` returns one per runner.
type RunnerLimits struct {
	Runner     string        `json:"runner"`
	Windows    []LimitWindow `json:"windows"`
	ReportedAt int64         `json:"reported_at"`
}

type IssueState string

const (
	IssueStateOpen   IssueState = "open"
	IssueStateClosed IssueState = "closed"
)

// Why a closed issue was closed, as GitHub says (`stateReason`).
type IssueStateReason string

const (
	IssueStateReasonCompleted  IssueStateReason = "completed"
	IssueStateReasonNotPlanned IssueStateReason = "not_planned"
)

// A GitHub issue of a repo, as listed.
type Issue struct {
	Number uint32     `json:"number"`
	Title  string     `json:"title"`
	State  IssueState `json:"state"`

	// Why it was closed; absent while open, and when GitHub did not say.
	StateReason *IssueStateReason `json:"state_reason" ts:"optional"`
	Labels      []string          `json:"labels"`
	Author      *string           `json:"author"`

	// Unix milliseconds; absent when GitHub did not say.
	CreatedAt *int64 `json:"created_at" ts:"optional"`

	// Logins of the people it is assigned to; absent when GitHub did not say.
	Assignees *[]string `json:"assignees" ts:"optional"`
	UpdatedAt int64     `json:"updated_at"`
	URL       string    `json:"url"`
}

type IssueDetail struct {
	Issue Issue `json:"issue"`

	// Markdown.
	Body string `json:"body"`

	// Oldest first. Filled in when one issue is asked for; empty in lists.
	Comments []WorkComment `json:"comments" wire:"default"`
}

// The issue a session was started from.
type IssueRef struct {
	RepoID string `json:"repo_id"`
	Number uint32 `json:"number"`
	Title  string `json:"title"`
	URL    string `json:"url"`
}

// Names the issue to start a session from.
type FromIssue struct {
	RepoID string `json:"repo_id"`
	Number uint32 `json:"number"`
}

// What starts an automation.
//
//wire:union tag=kind
//sumtype:decl
type AutomationTrigger interface {
	Message
	isAutomationTrigger()
}

// A five-field cron expression in the server's local time.
//
//wire:variant AutomationTrigger schedule
type TriggerSchedule struct {
	Cron string `json:"cron"`
}

// A new open issue in a repo, with this label when one is given.
//
//wire:variant AutomationTrigger issue
type TriggerIssue struct {
	RepoID string  `json:"repo_id"`
	Label  *string `json:"label"`
}

// A new open pull request in a repo.
//
//wire:variant AutomationTrigger pull_request
type TriggerPullRequest struct {
	RepoID string `json:"repo_id"`
}

// The session an automation starts. `prompt` is a template.
type AutomationSession struct {
	Prompt   string              `json:"prompt"`
	Workflow *string             `json:"workflow"`
	Repos    []AttachRepoRequest `json:"repos" wire:"default"`
	Runner   *string             `json:"runner"`
	Model    *string             `json:"model"`

	// `autonomous` or `accept_edits`. `ask` is refused.
	PermissionMode PermissionMode `json:"permission_mode"`
	Effort         *Effort        `json:"effort,omitzero"`
}

// The body of `POST /automations` and `PUT /automations/{id}`.
type AutomationRequest struct {
	// 1 to 80 characters.
	Name    string            `json:"name"`
	Enabled bool              `json:"enabled"`
	Trigger AutomationTrigger `json:"trigger"`
	Session AutomationSession `json:"session"`

	// Archive each session it started once that session finishes its work
	// (review or done). Off when left out.
	AutoArchive bool `json:"auto_archive" wire:"default"`

	// Switch off after the first scheduled run that starts a session. Off
	// when left out.
	Once bool `json:"once" wire:"default"`
}

type AutomationOutcome string

const (

	// A session was started.
	AutomationOutcomeStarted AutomationOutcome = "started"

	// Nothing was started: the previous session of this automation is still active.
	AutomationOutcomeSkipped AutomationOutcome = "skipped"

	// The session could not be created.
	AutomationOutcomeFailed AutomationOutcome = "failed"
)

// One time an automation fired.
type AutomationRun struct {
	ID string `json:"id"`
	At int64  `json:"at"`

	// What fired it, in words: `schedule`, `issue #12`, `pull request #7` or `manual`.
	Cause     string            `json:"cause"`
	Outcome   AutomationOutcome `json:"outcome"`
	SessionID *string           `json:"session_id"`

	// The started session's status now.
	SessionStatus *SessionStatus `json:"session_status"`

	// Why it was skipped or failed.
	Detail *string `json:"detail"`
}

type Automation struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Enabled     bool              `json:"enabled"`
	Trigger     AutomationTrigger `json:"trigger"`
	Session     AutomationSession `json:"session"`
	AutoArchive bool              `json:"auto_archive"`
	Once        bool              `json:"once"`

	// The trigger in words, for example "Every weekday at 08:00".
	TriggerText string `json:"trigger_text"`

	// For a schedule that is enabled: the next time it will fire.
	NextRunAt *int64 `json:"next_run_at"`

	// For an issue or pull request trigger: when GitHub was last asked.
	LastPollAt *int64 `json:"last_poll_at"`

	// Why the last poll failed, when it did.
	LastPollProblem *string        `json:"last_poll_problem"`
	LastRun         *AutomationRun `json:"last_run"`

	// Set when Calin switched the automation off after repeated failures.
	DisabledReason *string `json:"disabled_reason"`
	CreatedAt      int64   `json:"created_at"`
}

// The body of `POST /automations/{id}/run`.
type RunAutomationRequest struct {
	// For an issue or pull request trigger: the item to run on. Required there.
	Number *uint32 `json:"number" ts:"optional"`
}

// `GET /automations/cron?expr=`: what a cron expression means.
type CronPreview struct {
	// The expression in words. Absent when it is not valid.
	Text *string `json:"text"`

	// The next five times it would fire, in Unix milliseconds.
	Next []int64 `json:"next"`

	// Why the expression is not valid.
	Problem *string `json:"problem"`
}
