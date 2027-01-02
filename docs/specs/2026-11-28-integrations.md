# Usage, issues and automations

Status: accepted · 2026-11-28 · milestone M6

Three additions that make Calin useful day to day: knowing what it costs and how close the agent
plan's limits are, starting work from an issue, and starting work without being there.

## 1. Usage and limits

### What is recorded

Agents already report running totals (`usage` events: cost, input and output tokens). M6 adds the
plan limits that the agent CLI reports while it runs.

- A runner may report **limit windows**: a name (`five_hour`, `seven_day`), how much of the window
  is used (0 to 1), when it resets, and whether requests are currently refused. The Claude runner
  takes them from the CLI's `rate_limit_event`. They are recorded in the session log as a
  `limits` event attributed to the agent, at most once a minute per agent unless a value moved by
  more than one point or the refused state changed.
- The server keeps the newest report per runner in memory and serves it. It is not kept on disk:
  after a restart the server asks the CLI again (see "Limits without an agent", below).

### Limits without an agent (2026-12-08)

A runner may also report the limits **now**, with no agent and no model call. The Claude runner
starts the CLI once in its headless mode (in an empty private directory, like the model list) and
sends one `get_usage` control request. The answer's `rate_limits` holds a window per key
(`five_hour`, `seven_day`, `seven_day_opus`, ...), `null` for those that do not apply; each window
has `utilization_precise` (percent, 0 to 100; `utilization` when it is missing), `resets_at` (an
ISO 8601 date) and `locked_reason`. They map to the windows above with the same names as the
`rate_limit_event`: `used` is the percent over 100, clamped to 0..1, `resets_at` is in Unix
milliseconds, and a window **refuses** when `locked_reason` is set or when it is fully used. A key
that is not a window (it has no figure) is skipped; every field is optional. The CLI says
`rate_limits_available: false` with no `rate_limits` when it is signed out, and that is a failure to
report, not an empty report. The call has a time limit of 15 seconds. The Codex runner asks its
app-server `account/rateLimits/read` (no turn) and reads the snapshot like the
`account/rateLimits/updated` notification. A runner with neither never reports this way. The mock
reports its usual window, so dry run shows the plan ring at once.

The manager asks every runner that can, at start, and asks again when `GET /usage/limits` finds the
newest report of a runner (or the last attempt, if it failed) older than five minutes. The refresh
runs in the background, one at a time per runner, and the request is answered with what is known
now. A failure is a debug log: the user never sees an error for it. It adds no session event.

The answer replaces the runner's windows, so a refusal that the board kept is cleared when the
CLI says the window is open, and set when it says the window is locked. Two cases keep the board as
it is: an agent reported or was refused after the question was asked (the board has newer
information), and a failed or empty answer.

### What can be asked

`GET /api/v1/usage?from=&to=&by=&repo=&runner=&model=&role=` returns totals, a breakdown, a
series and the previous period over a time range (the filters and the extra answers are the
2026-12-07 revision below).

- `from` and `to` are Unix milliseconds; the default range is the last 30 days. The range is at
  most 366 days, except `from=0`, which means "all": since the first usage record, not cut.
- `by` is `day` (default), `session`, `repo`, `runner`, `model` or `role`.
- Cost and tokens are attributed to the moment they were reported, by taking the difference
  between consecutive `usage` events of an agent (totals are cumulative per agent process and may
  restart from zero when a process restarts without resuming; a decrease is treated as a restart,
  never as negative usage).
- `by=day` uses the server's local time zone and returns every day of the range, including days
  with nothing. `by=repo` attributes a session's usage to its primary repo; sessions without a
  repo are grouped under no repo. `by=session` returns root sessions, each including its
  descendants' usage, most expensive first, at most 200.
- The numbers come from an index projection that can be rebuilt from the logs.

`GET /api/v1/usage/limits` returns the newest limit windows per runner, with when they were
reported.

### Filters, the series and one task's detail (2026-12-07)

- **Filters** are `repo` (a repo id: the session's primary repo), `runner`, `model` and `role`
  (the role of the session's lead). Each is a comma-separated list: the values of one filter are
  alternatives (OR), the filters together all have to hold (AND). `~` stands for "none" (no repo,
  no model, no role). `by` stays one choice and is independent of the filters.
- **Answers added** to `Usage`, all optional: `previous`, the totals of the period of the same
  length right before `from` with the same filters (absent for `from=0`); `series`, the use per
  bucket split by the current grouping, as the top six groups by cost plus one `Other` group
  (`by=day` has one group, `all`); `options`, the values that exist in the range for each filter,
  whatever the filters, so a page can offer them.
- **Buckets**: the days of the series, and the rows of `by=day`, are one per day up to 92 days
  of range, one per week (from Monday) up to 400 days, one per month beyond. `series.bucket`
  says which; row and point keys are the first local date of the bucket.
- **Roles** come from the session's `role` (its lead's role); a session without one is grouped
  under the empty key.
- `GET /api/v1/usage/sessions/{id}?from=&to=&repo=&runner=&model=&role=` answers for one root
  session (`404` for any other id) with the same range and filters: its use per role, and under
  each role its agents (session title, agent role, runner, model, cost, tokens) most expensive
  first. A subagent (Claude's Task tool) is not listed: the runner reports its tokens only inside
  the running totals of the agent that ran it, with no cost of its own, so its use is part of that
  agent's line. Listing subagents needs a runner event that does not exist yet.

### What the user sees

A Usage page: three figures (today, this period, the change against the period before), the plan
limits as labelled meters with their reset times ("5-hour window: 62% used, resets at 18:00"),
filters (a period of today, 7, 30, 90 days or all, and chips for repo, runner, model and role),
a "group by" choice of its own, a stacked bar chart per day (cost or tokens) and a table of the
groups, sortable, where a task unfolds to its roles and agents. The view is in the address.
When a window is refusing requests the app says so wherever sessions are started, with the reset
time. Cost is what the agent CLI reports; on a subscription plan it is an estimate of value used,
not a bill, and the page says so.

### When the allowance runs out (2026-11-29)

A runner tells the orchestrator that the lead's turn ended because the plan's allowance is spent
(`LimitReached`, sent before that turn's end, with the window and its reset time when known). How
each CLI says it:

| Runner | Signal | Checked against |
| --- | --- | --- |
| Claude Code | a failed `result` after a `rate_limit_event` whose status (or a window's) is `rejected`, or whose text says "hit your … limit" or "usage limit reached" (`…\|<epoch seconds>` gives the reset) | the CLI's own code (2.1.332); no recording |
| Codex | a `failed` turn, or an `error` it will not retry, whose `codexErrorInfo` is `usageLimitExceeded`; the window is the last snapshot's full one | the app-server schema (0.172.0); no recording |
| mock | `demo: limit` in the turn's text, once per agent and never in a handoff | `make e2e` |

A throttle (`rateLimitExceeded`, "rate limited") is not exhaustion and never moves a session.

Then the window is marked refused on the board of `GET /usage/limits` (and logged as `limits`),
and:

- **Fallback**, when `Settings::fallback` is on and lists pairs: the first pair, in the user's
  order, whose runner is not the exhausted one, is installed, is not known to be signed out, and
  has no refused window on the board, takes over. The lead moves there through the handoff of
  the workflows spec, section 3 (a new lead in the same worktrees, handed a summary), and the
  cut turn's text is its first task. The transcript says "`claude` reached its 5-hour limit;
  continued on `codex` · `<model>`." It applies to plain sessions and to workflow `agent` steps,
  whose node goes on with the new lead.
- **Waiting**, when fallback is off, empty, or no pair is left: the session becomes `waiting`
  with the reason `limit`, the transcript says why, and the app shows the reset time from the
  board. `POST /sessions/{id}/resume` runs the cut turn again on the current lead (a 409 unless
  the session waits on a limit). A message sent meanwhile starts a turn as usual, and the cut turn
  follows it; when other messages wait behind the cut turn already, all run in their order. The cut
  turn is its own text and every message the agent read during it. An agent that exits meanwhile,
  with an error or not, changes nothing but that it is started again for the cut turn: no agent is
  needed to wait, nor to wait for a slot once the turn was resumed. What it was written and did not
  read follows that turn. A stop ends the cut turn with the session. Taking back a message that waited
  for a slot leaves the session waiting on the limit as before, its timer armed.
  A message of a cut turn that holds others cannot be taken back: the agent read them all.

The limit can also stop a turn the CLI began by itself while the lead rested (a background command
ended, a wakeup fell due). A session in `review` then goes on or waits the same way, and what it
runs is "Continue where you stopped.": what the turn was about is in the lead's conversation. A
session with any other status keeps it.

### Automatic resume (2026-12-08)

A session that **waits** on a limit continues by itself when the limit has reset. Fallback keeps
priority: this applies only to the waiting case above.

- **The setting is per task and on by default.** `Session::auto_resume` (a boolean; absent means
  on) is set at creation (`CreateSessionRequest::auto_resume`) and changed later with
  `PUT /sessions/{id}/auto-resume` (`{ "enabled": bool }`, any session state, `204`), which logs
  `auto_resume_changed`. The log stays the source of truth: the index column is rebuilt from it.
  A child session takes its root's value when it is dispatched; changing the root later does not
  move children that exist already.
- **When.** One timer per session, armed when the session starts waiting on a limit with the
  setting on. It fires at the refused window's reset time plus a margin of 45 seconds. When the
  runner gave no reset time, it fires after 30 minutes, at most 4 times in a row, and the session
  then stays waiting for the user. A timer never fires sooner than 60 seconds after it was armed,
  so a turn that hits the limit again at once cannot loop. The timer looks at
  the clock every minute, since it stands still while the machine sleeps: a reset that passed
  meanwhile is acted on within a minute of waking. It is dropped when the session is resumed,
  messaged, or its setting turned off.
- **What it does.** When the timer fires it first checks that the session still waits with the
  reason `limit`, is not archived and still has the setting on; otherwise it does nothing. Then
  it does what `POST /sessions/{id}/resume` does, through the manager: one code path. The
  transcript says "Usage is back: continued automatically." A turn that hits the limit again
  waits again and the timer is armed from the new reset time.
- **Before.** When the session starts waiting, the transcript says "`claude` reached its 5-hour
  limit. No fallback is free: Calin will continue this task at 18:02." (the server's local
  time; "on 2026-12-09 at 09:30" when it is not today), or "... in about 30 minutes." when no
  reset time is known. With the setting off, or the unknown-reset waits used up, the line is the
  one above: "resume it once the limit has reset". An `auto_resume_armed { at }` event follows
  the `waiting` status with the due time (Unix ms), so that the app can say it; a later status,
  or `auto_resume_changed { enabled: false }`, ends it. Turning the setting on while the session
  waits arms it from the board's reset, else the last refused window in the log (a reset
  already past resumes after the minimum wait), and says the same line.
- **Restart.** A session that waits on a limit is no longer failed by a restart, since it has no
  agent to lose: it stays waiting. At start the timers of those with the setting on are armed
  again, from the board when it knows the reset (it does not after a restart), else from the last
  `limits` event of the session's log, else after the 30 minutes. What the session owes its agent is
  read back from its log: the cut turn, which runs in its own words as without a restart, and the
  user's messages that waited behind it (`input_queued` with no `input_handed`). A turn the CLI began
  by itself is asked to go on.
- **Repeats.** The cut turn is handed over once per resume, with or without a restart, even when the
  agent had acted on it before the limit: Calin cannot tell how far it got. An agent that continues its
  conversation sees what it did. Work can still be repeated where it does not: on a fallback runner,
  which is handed a summary, and on a runner that had not reported a conversation yet. A message is
  handed twice when the process dies after the agent read it and before `input_handed` is in the log.
- **Dry run.** `demo: limit` makes the mock hit the limit once. `CALIN_MOCK_LIMIT_RESET_MS` sets
  how far ahead the mock says the window resets (default: the end of the 5-hour stretch), and
  shortens the margin to 1 second, so that a test of the real binary does not wait for hours.

### No session budgets (2026-11-30)

Session budgets (a cap on a tree's tokens or cost, with a notice at 80 % and a hold at 100 %)
were built on 2026-11-29 and removed on 2026-11-30: what the user wanted was to see, at any time,
the estimated cost and the plan use, not a cap. Gone: `CreateSessionRequest::budget`,
`Settings::default_budget`, `Session::budget`, `PUT /sessions/{id}/budget`, the `budget` wait
reason, the Budget pill and editor, and the order by budget use. What stays of the past:

- **Old logs.** A `budget_set` event in an existing log still parses, as `ignored`, which every
  reader skips: events are append-only and a log is never rewritten. Any event type this build
  does not know parses the same way.
- **Old data.** The index drops its `sessions.budget` column: its schema version goes from 9 to
  10, so an old data directory's index is dropped and rebuilt from the logs at the first start,
  as for every schema change. Old `settings.json` files with `default_budget`, and requests that
  still send `budget`, are read with the field ignored.
- **A workflow's own `budget_usd`** (workflows spec) is a different, older feature and stays: the
  run ends failed when it is spent.

### What every session shows

The session header shows at all times, on a phone too, in one line that opens the details:

- **the estimated cost** of the session's tree (the root and its child sessions), as the runners
  report it, prefixed "≈" and titled "Estimated cost": on a subscription plan it is a value, not a
  bill. For Codex, Calin estimates the API equivalent of each usage increment at the current
  model rates from [models.dev](https://models.dev/api.json). It prices cached reads and writes
  separately from the remaining input and output. It uses standard rates, without service
  or context tier adjustments. Missing prices leave the tokens available and the cost unknown.
  The server caches rates in memory and refreshes daily outside dry run. The request sends
  no task data. Estimates apply to existing history too. Logs and workflow budgets use only
  runner-reported costs.
- **the 5-hour and the weekly plan use** (`five_hour` and `seven_day` windows) of the runners its
  agents run on, the fuller of each kind when several runners report one, from the same store as
  the Usage page (one `GET /usage/limits`, then `limits` events). A window no runner reported yet
  is left out, not shown as zero: the mock runner of dry run reports only the 5-hour window.

The details list the use by agent and child session and every window of every runner with its
reset time. The session list sorts by "Needs you first" (default), "Recent" or "Cost" (estimated
cost of the session's tree, highest first), remembered in the browser; the agents of a session and
its child sessions can be ordered by cost the same way.

## 2. Issues

- `GET /api/v1/repos/{id}/issues?state=&q=` lists a repo's GitHub issues through `gh`: number,
  title, state, labels, author, updated time, URL. `state` is `open` (default) or `closed`; `q`
  filters by text. At most 50, newest first. A repo with no GitHub remote, or `gh` unavailable,
  is a 409 with the reason.
- `GET /api/v1/repos/{id}/issues/{number}` returns one issue with its body (Markdown).
- A session can be created **from an issue**: `CreateSessionRequest.issue` names the repo and the
  number. The server fetches the issue and stores a reference on the session (`Session.issue`:
  repo id, number, title, URL). The session's prompt is what the user wrote, followed by the
  issue's title, body and URL under a clear heading, so the agent has the text without needing
  network access. The repo is attached as the primary repo unless the request says otherwise.
- A session can start from **several issues**, even several of one repo:
  `CreateSessionRequest.issues` lists them. `issue`, still accepted for old clients and
  automations, counts as the first of the list; an issue named twice counts once; more than
  `MAX_FROM_ISSUES` (10) is a 400, before any issue is read. The server reads each issue in turn
  (one that cannot be read fails the start with a message that names it, as for one issue) and
  hands the agent one section per issue, in the order given, each built as for a single issue,
  after a line that says how many there are. `Session.issue` is the first issue; the others are
  `started_from` links (GitHub work spec, section 1), so they show in the Info panel, on the
  issues table and on the session row, and nobody can unlink them. The repos of all the issues
  are attached after the first issue's, which is primary. The task is titled after the first
  issue. Neither the one issue's text nor the several are capped in size today.
- The web app: an Issues tab per repo in the new-session flow (search, pick one, the prompt box
  keeps what you type as extra instructions), the issue shown as a chip on the session, and a
  link to it.

Other trackers are not part of this milestone.

## 3. Automations

An automation starts a session by itself: on a schedule, or when something appears on GitHub.

### Definition

Stored in `<home>/automations.json` (machine-local; the server's machine is where they run).

| Field | Meaning |
| --- | --- |
| `name` | Shown in lists. |
| `enabled` | Off by default when created. |
| `trigger` | `schedule` with a five-field cron expression in the server's local time, or `issue` with a repo and an optional label, or `pull_request` with a repo. |
| `session` | The prompt, workflow, repos, runner, model, optional effort and permission mode. |
| `auto_archive` | Off when left out. Archive each session it started once that session finishes its work. |
| `once` | Off when left out. Switch the automation off after its first scheduled run that starts a session. |

- The prompt is a template. `{{date}}` is the local date. For an `issue` or `pull_request`
  trigger, `{{number}}`, `{{title}}`, `{{body}}`, `{{url}}` and `{{author}}` describe the item.
- An automated session runs unattended, so its permission mode must be `autonomous` or
  `accept_edits`; `ask` is refused when the automation is saved.
- An `issue` trigger starts the session from that issue (section 2), so its pull request closes it.

### When it fires

- **Schedule**: at each matching minute while the server runs. Times missed while the server was
  down are not made up afterwards.
- **Issue / pull request**: the server asks GitHub through `gh` every 5 minutes for open items
  of that repo (with that label, for issues) and fires once for each item it has not seen. When
  the automation is enabled, everything that already exists is marked as seen, so enabling never
  starts a backlog. What has been seen is remembered across restarts.
- At most one session of an automation is active at a time (queued, preparing, running or
  waiting). A fire that finds one still active is skipped and recorded as skipped. A schedule
  therefore never piles up; a trigger keeps the item unseen and tries again at the next poll.
- An automation is switched off automatically after 3 consecutive runs that end `failed`, with
  the reason recorded, so a broken one cannot burn the plan unattended.
- **Once**: when an enabled automation with `once` fires from its schedule and starts a session, it
  is switched off right after, with no `disabled_reason` (that is for failures). A skipped or failed
  fire and a manual run do not switch it off; switching it on again arms it for one more run.
- **Auto archive**: when a session started by a run of an automation with `auto_archive` reaches
  review or done, the server archives it the way the archive route does (archive only: no worktree
  or branch is touched). The setting is read when the session finishes; a deleted automation does
  nothing. A session that waits for the user or failed is not archived. It happens once per run, so
  a session the user unarchived and continued stays. It needs no browser open.
- Sessions started by automations count against the queue like any other and are marked with the
  automation that started them (`Session.automation_id`).
- Dry run: schedules fire; GitHub triggers do not poll.

### Routes

`GET /automations`, `POST /automations`, `GET`/`PUT`/`DELETE /automations/{id}`,
`POST /automations/{id}/run` (start one now, whatever the trigger; for an issue or pull request
trigger the request names the item's number), and `GET /automations/{id}/runs` (the last 50
fires: when, what fired it, the session started or why it was skipped).

Each automation is returned with its next scheduled time (for a schedule) or its last poll time
and result (for a trigger), and its last run.

### What the user sees

An Automations page: the list with trigger in words ("Every weekday at 08:00", "New issue labelled
`agent` in api"), enabled switch, next and last run with the session's status; an editor with the
same repo, workflow and permission controls as the new-session form, a schedule chooser (every day,
weekdays, weekly, every N hours, or a custom cron expression) that shows the next five times it
would fire (`GET /automations/cron?expr=`), the two options above, and a "Run now" button; the run
history. An automation that was
switched off after failures says so and why.

In Settings, the Scheduled tasks table has a sortable Model & effort column after Task.
It shows the saved model and effort, with Default for each unset choice.
Tasks with the same model sort by effort in the order shown in the form, starting with Default.
The Scheduled tasks form offers the same tools, models and effort levels as
New task. Tool, Model and Effort start at Default. Choosing a tool lists its models.
Switching tools resets Model and Effort to Default. Changing the model keeps the effort.
The editor preserves saved choices even if the tool no longer lists the model.
Scheduled runs and Run now both use the saved effort. When the task omits effort,
Calin applies the usual session defaults at the start of each run.

## 4. Home

The sessions list gains a summary line above it: how many sessions need the user (waiting, or in
review), how many are running or queued, and the plan limit that is closest to full. "Needs you"
sessions sort first.

## 5. Not in this milestone

- Other trackers (Linear, Jira), webhooks from GitHub (polling only), and automations that react
  to pushes or comments.
- Cost budgets across sessions. A workflow's own budget remains the only spending limit.
