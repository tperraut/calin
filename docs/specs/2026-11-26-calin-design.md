# Calin: design spec

Status: accepted, in implementation · 2026-11-26 · progress in [status.md](../status.md)

Calin is a self-hosted orchestrator for coding agents, inspired by
[cezar](https://github.com/open-mercato/cezar). It runs as one small server on a VPS, is used from
a phone or any laptop, and has a desktop app that either runs it locally or connects to the server.

It differs from cezar in three ways, which are the reason to build it:

1. **A session spans several repositories.** Sessions start from a home repo and attach any number
   of other repos. Changes, files, terminal and pull requests are shown across all of them at once.
2. **Orchestration is drawn as a graph.** Who spawned whom, who said what to whom and which agent
   touched which repo are recorded as events and rendered live.
3. **The workbench is built in.** Editor, diff, terminal and search are part of the app, so a
   session can be reviewed and corrected from a phone without another tool.

Implementation follows the milestones in section 11.

## Contents

1. [Goals and non-goals](#1-goals-and-non-goals)
2. [Architecture](#2-architecture)
3. [Multi-repo sessions](#3-multi-repo-sessions)
4. [Agents and events](#4-agents-and-events)
5. [Graph views](#5-graph-views)
6. [Built-in workbench](#6-built-in-workbench)
7. [Workflows](#7-workflows)
8. [Remote access and security](#8-remote-access-and-security)
9. [Feature map against cezar](#9-feature-map-against-cezar)
10. [Repository layout and development method](#10-repository-layout-and-development-method)
11. [Milestones](#11-milestones)
12. [Risks and things to verify](#12-risks-and-things-to-verify)
13. [Decisions and open questions](#13-decisions-and-open-questions)

## 1. Goals and non-goals

**Goals**

- One orchestrator reachable from a phone and several laptops, with agents that keep working when
  every client is closed.
- Sessions that start in the home repo (skills, rules, agents, docs) and work across sibling repos,
  with one view of everything they changed.
- A live, replayable picture of how agents are orchestrated and how they communicate.
- Editor, diff, terminal and search built in and usable on a phone.
- A server small enough for a cheap VPS, and a web app that stays fast on a phone.
- Agents run through their own CLIs with the existing login. No API key is required.

**Non-goals for the first version**

- Multiple users, teams or permissions. Calin is single-user.
- Native phone apps and a relay service. A VPS makes them unnecessary; the phone uses a PWA.
- One hand-written integration per agent CLI. Calin has two runners: Claude Code and ACP.
- Replacing an IDE. The editor is for reading, reviewing and correcting, without language servers.
- Telemetry of any kind.

**Principles**

- *The home repo owns configuration.* Skills, rules, workflows and the repo list live there under
  git. Calin stores runtime state only, and that state can be deleted and rebuilt.
- *The event log is the truth.* Every view is a replay of a session's log.
- *Nothing merges on its own.* Every session ends at a human review step.
- *Works with zero configuration.* Every setting has a working default.

## 2. Architecture

![Calin system architecture](diagrams/calin-architecture.svg)

Interactive version: [calin-architecture.html](diagrams/calin-architecture.html). Its nodes link to
the other diagrams.

One Go process contains everything. It runs on the VPS, or inside the desktop app.

| Part | Responsibility |
| --- | --- |
| API gateway | REST under `/api/v1`, one WebSocket per client for subscriptions and event replay, and one socket per open terminal |
| Orchestrator | Sessions and their repo sets, the queue, the lifecycle, the workflow engine |
| Agent runners | Start and steer agent CLIs; turn each CLI's output into Calin events |
| Calin MCP tools | The channel agents use to talk back: dispatch, message, attach a repo, ask the user |
| Event bus | Appends each event to the log, updates the index, pushes it to clients, in that order |
| Repo services | Worktrees, diffs, the file API and watcher, the terminal's PTY, pull requests through `gh` |

### Stack

| Layer | Choice | Reason |
| --- | --- | --- |
| Server | Go, `net/http` | One binary, low memory, fast builds and tests, a wide standard library. Ported from Rust in December 2026 ([Go server](2026-12-28-go-server.md)). |
| Index | SQLite in WAL mode | Cross-repo and graph queries without a database server |
| Event store | One append-only NDJSON file per session | Cheap to write, trivially replayable, readable with standard tools |
| Wire types | Defined in Go, generated to TypeScript | The server and the web app cannot disagree; drift fails the build |
| Web app | SolidJS 2, Vite+ (`vp`), Bun as package manager | Small bundles and fine-grained updates suit long live transcripts on a phone |
| Styling | Tailwind v4 and Kobalte | Accessible unstyled components that exist for Solid |
| Editor and diff | CodeMirror 6 | Works with touch input and loads on demand; Monaco is not usable on a phone |
| Terminal | xterm.js over a server PTY | Standard, and already proven in cezar |
| Graph | Custom Solid renderer on SVG with an incremental tree layout | See [Graph views](#5-graph-views) |
| Desktop | Tauri 2 | Small shell; runs the `calin` binary for local mode |
| Phone | PWA with web push | Installable, and no app store or relay |

### Two ways to run

- **Server.** `calin serve` on the VPS, behind HTTPS. The web app is embedded in the binary.
- **Desktop.** The Tauri app has connection profiles. *Local* starts the `calin` binary
  on loopback. *Remote* is a window onto a Calin server. Both can be configured side by side.

### State on disk

```
~/.calin/                      machine-local, safe to delete
  repos.json                   the repo registry of this machine
  calin.db                     SQLite index, rebuilt from the logs if missing
  sessions/<id>/
    events.ndjson              the session's event log
    session.json               what the session was created with
    work/                      the working directory of a session with no repo; before
                               2026-11-30, its worktrees (work/api/, work/web/)
      artifacts/               files agents create for the user (2026-11-29-workspace.md, section 7)

<repo>/.worktrees/<slug>-<session id>/ a session's worktree of that repo, kept out of git by the
                               repo's info/exclude (2026-11-29-workspace.md, section 2)
    attachments/<id>/<name>    files sent with messages (2026-11-29-workspace.md, section 1)

<home repo>/.calin/            versioned with your other configuration
  repos.yaml                   logical repo names, git URLs, checks, named sets
  workflows/*.yaml
```

Resource targets, to be measured from M0 onward: under 50 MB of memory for an idle server, and an
initial web bundle under 250 KB compressed with the editor, terminal and graph loaded on demand.

## 3. Multi-repo sessions

This is the part cezar cannot do. In cezar a task belongs to one project and its state lives inside
that repo; tags only group tasks on a list. In Calin a session never belongs to a repo.

![Calin data model](diagrams/calin-data-model.svg)

Interactive version: [calin-data-model.html](diagrams/calin-data-model.html).

### Repo registry

The home repo lists the repos you work with, by logical name:

```yaml
# <home repo>/.calin/repos.yaml
repos:
  api:           { url: git@github.com:you/api.git,  checks: ["cargo test"], setup: "cargo fetch" }
  web:           { url: git@github.com:you/web.git,  checks: ["bun run check"], setup: "bun install",
                   clean: "rm -rf node_modules .next" }
  design-system: { url: git@github.com:you/ds.git }
sets:
  storefront: [api, web, design-system]
```

Every field of a repo is optional. `setup` runs in each new worktree before the agent starts;
`checks` validate a change, in order, at a workflow's `check` step; `clean` runs in a worktree
when its task is archived, before its build folders are freed (workspace spec, section 5,
"Freeing build folders"). `clean` must delete only what a build or an install makes again,
never a tracked file, and Calin never guesses it. The three can be edited from Settings →
Projects, and an agent can propose them; the user accepts or rejects a proposal there
(workspace spec, section 6, "Repo commands").

Each machine resolves a name to a local clone by matching the remote URL under its scan roots
(for example `~/code`). The same file therefore works on the VPS and on each laptop, where paths
differ. A repo with no local clone is cloned on first use. Without a `repos.yaml`, Calin lists every
clone it finds under the scan roots.

### Repo set

- A session has a repo set: one `session_repo` row per attached repo. The home repo is one of them.
- Each attached repo gets a worktree inside the repo itself, at `<repo>/.worktrees/<slug>-<session id>`
  (workspace spec, section 2; before 2026-11-30, inside the session folder). The home repo is the exception:
  it is attached as the live checkout unless the session asks for a worktree of it. The branch name is stored once on
  the session and used in every repo, so related branches are easy to find.
- The agent's working directory is the home repo, so a session starts where you would start
  Claude by hand. The worktrees are granted as additional directories.
- A repo can be attached in three ways: chosen at start (one by one or as a named set), added by you
  mid-session, or requested by the agent through the `attach_repo` tool when it discovers it needs it.
- Attach modes: `write` (a worktree, the default), `read` (the main checkout, edits denied) and
  `live` (edit the main checkout in place).
- A repo attached `read`, other than the primary repo, can be attached again in `write` mode: its
  worktree takes the place of the read entry, in the same position of the repo set. Every other
  repeat is refused. The read-only rule then no longer covers the main checkout, as for any repo
  attached `write`.
- After creating a worktree Calin runs the repo's `setup` command. Idle worktrees are reclaimed
  after a period; the branch is kept and the worktree is restored on Continue.
- The session list shows each session's repo set. Every `Session`, in `GET /sessions` and in each
  `session_upserted` frame, carries `attached_repos`: per repo its session repo id, registry repo
  id, name, mode and whether it is primary, the primary repo first. An attached repo is announced
  on the `sessions` topic at once, like a status change.
- The session view shows one entry per repo from what the server already has:
  `SessionDetail::repos` (mode, branch, base ref), the session's pull requests
  (`GET /sessions/{id}/pull-requests`: number, URL, state, checks, review), and the
  `added`/`removed` totals of `GET /sessions/{id}/changes`. A repo's pull requests are listed by
  number, the lowest first.

### Unified changes

- One Changes view per session, grouped by repo, with a total across repos.
- Each repo's diff is anchored at its merge-base with the freshest base ref. cezar's history shows
  that a stale local `main` otherwise inflates diffs by orders of magnitude.
- Each change records the agent and the event that made it, so a hunk can be traced to the tool call
  that wrote it.
- A review note on a line is sent back to the agent as a message, with the file and repo attached.
- Sessions overlap view: which running sessions touch the same repo or file, across the workspace.

### Delivery

The change set of a session is its attached repos and their pull requests. Calin
opens no pull request itself: the agents do, with `gh`, and Calin links each one to the session that
opened it (GitHub work spec, section 1). The session shows a combined status for PRs, CI and
reviews. A red CI run can send the session back to the agent.

### Session lifecycle

![Calin session lifecycle](diagrams/calin-session-lifecycle.svg)

Interactive version: [calin-session-lifecycle.html](diagrams/calin-session-lifecycle.html).

## 4. Agents and events

![A multi-repo session, from start to review](diagrams/calin-session-sequence.svg)

Interactive version: [calin-session-sequence.html](diagrams/calin-session-sequence.html).

### Runners

One interface, these implementations:

| Runner | Transport | Covers |
| --- | --- | --- |
| Claude Code | `claude -p` with `--input-format stream-json --output-format stream-json` | Claude Code, with resume, partial messages, subagents and cost |
| Codex | `codex app-server`, JSON-RPC 2.0 over stdio (codex-cli 0.172.0) | Codex, with resume, reasoning summaries, plans, tokens and the plan's limit windows |
| ACP | Agent Client Protocol, JSON-RPC over stdio | Not built: Codex covers the second agent |
| Mock | Replays recorded fixtures | Tests, end-to-end runs and demos with no login |

The Claude runner passes `--add-dir` for each attached repo and the session's artifacts folder, `--mcp-config` for Calin's tools,
`--permission-prompt-tool` so that permission requests appear in the UI, and `--resume` to continue.
All of these flags exist in the installed CLI (2.1.332). It also passes `--replay-user-messages`:
the CLI echoes each user message when it reads it. A message written during a turn is read after
the running tool call returns, in the same turn; one written after the last tool call is read in a
turn the CLI starts by itself once the first ends (both observed on 2.1.333). The echo is how Calin
knows a message was handed over (`input_handed`) and whether another turn follows. Every message is
written with a `uuid` of its own: when several wait at the end of a turn the CLI reads them all in
one turn, and it echoes each of them only when they have one (`fixtures/claude/2.1.352/merged-messages`
and `merged-messages-without-ids`). Counting one echo for several messages would leave Calin waiting
for a turn that never comes. An id echoed twice counts once.

A permission request is always answered, so that the CLI never waits on one. Asked while no turn of
Calin's runs (by a turn the CLI began by itself, or by a subagent in the background), it gets the
policy's answer, and a no with the reason when it would need the user. A background subagent whose
request still waits for the user when the lead's turn ends, or is interrupted, gets that no too. An
answer the user gave while the session waits for a slot stays owed until the session waits for none,
whatever became of the turn, or until the one that asked is gone.

Calin also shows an agent that runs and produces nothing, whatever the cause. A lead whose turn
runs with no tool call open and no output for 15 minutes (`SilentAfter`) gives its session, and the
task above it, the attention `silent`. The index works it out from the agent's last output and the
clock; no event records it, so once a minute the store announces the sessions that fell silent.
The 15 minutes start again when the turn begins and when the session is `running` again, so a wait
for a slot, a limit or the user is not silence.
Nothing is interrupted or restarted.

Calin does not write such a message at once. It holds it (`input_queued`, `next_step`) until a tool
call of the lead's own runs, and writes it then (`input_queued` again, `written`): the CLI reads it
when that call returns, the same step it would have read it at had it been written on arrival. It
cannot be later: recorded on 2.1.333 with a three-call turn, a message written while the first call
ran was read when that call returned, and one written just after the first call's result was read
only when the second call returned (`fixtures/claude/2.1.333/mid-turn-at-tool-use` and
`mid-turn-at-tool-result`, and the mapper test that replays them). A message that arrives while a
call already runs is written at once. Reports, notes and answers are held the same way, so none
overtakes a message held before it. What is still held when the turn ends starts the next turn, one
input after the other, as a message that waited for the turn's end does. While Calin holds a
`user_message`, whatever it waits for, the user can take it back (`input_withdrawn`, the "Messages"
semantics in `api.rs`): the session's driver decides, the task that hands inputs, so a message is
handed or withdrawn, never both. The log keeps the `user_message`; the transcript hides it. A
waiting input survives a restart only in a session that waits on a usage limit (integrations spec,
section 1). Any other fails with the restart and nothing hands what waited, so such a message can be
taken back afterwards too. Codex is sent a
message only between turns: its app-server has a `turn/steer` request (0.172.0 schema) that Calin
does not use yet.

The driver's inbox owns every input from its arrival until its turn is over, in one state at a time:
it waits in Calin, was written to the agent, was read by it, or is held because the allowance ran out
on its turn. Every end goes through the same moves. The end of a turn finishes what was read. A limit
holds it. An agent that is gone gives back what it did not read. A stop or a failure ends them all.
The held turn is those inputs, joined, never a copy of their text kept elsewhere.

The Codex runner keeps one `codex app-server` per agent. It sends `initialize`, then
`thread/start` (or `thread/resume` to continue) in the agent's working directory with the model,
the session briefing as `developerInstructions` and Calin's tool endpoint as the config key
`mcp_servers.calin`, then one `turn/start` per user message. Interrupt is `turn/interrupt`; stop
closes its input. Permission modes map to Codex's approval policy and sandbox:

| Calin mode | `approvalPolicy` | Sandbox of each turn |
| --- | --- | --- |
| `ask` | `untrusted` | read-only |
| `accept_edits` | `untrusted` | workspace-write over the working directory, the other attached repos and granted directories |
| `autonomous` | `never` | none: `danger-full-access` on the thread, `dangerFullAccess` on each turn |

Autonomous on Codex is full access to the machine as the user, network included, and Codex never
asks: the user chose not to validate any step (decided 2026-11-30). The names are those of the
0.172.0 app-server schema (`codex app-server generate-json-schema`), and the `interrupt` fixture
was recorded with them.

Every approval Codex asks for (a command, a patch, extra sandbox permissions, a tool server's
elicitation, which is how it asks before a call to one of Calin's tools) reaches Calin as a
permission request, so the session's mode and policy decide it as they do for Claude. A patch
names its files, so `accept_edits` allows edits inside the session's repos. Codex has no channel
for a denial's message; the model only learns that the call was declined. Token totals come from
`thread/tokenUsage/updated` with no cost (a ChatGPT plan has no price per call), and the plan's
5-hour and weekly windows from `account/rateLimits/updated`.

Codex runs each of its own subagents as another thread on the same connection. Calin reports one
subagent per turn of such a thread, from its `turn/started` to its `turn/completed`, so a subagent
given a second task shows as a second one. The call that gave the task names it
(`collabAgentToolCall` or `subAgentActivity`, depending on the model), and its approvals carry its
key. One still waiting for an answer when the subagent or the lead's turn ends is declined, since
nobody can answer it any more, and the session stops waiting for it. The call has often returned
before the subagent starts: it stays the cause of the subagent's `agent_spawned`, which gives the
subagent its name.

The tokens of every thread add up to the lead's total, which goes on over restarts: Calin hands the
runner the totals the agent last reported, and the runner adds what the threads spend from then on.
A resumed thread first repeats what it spent before, which is not added again. So the total never
falls, whether the log has its subagents' tokens or, from before they counted, the lead's alone.

A command counts as left in the background once the model went on without its result (it began
another message, or finished another answer), or once its turn ended before the command did, an
interrupted turn included. It ends with the `item/completed` of its item, which Codex sends when
the process ends, in a later turn or between turns. The order of these notifications is in the
0.179.0 fixtures. A command Codex asked about that was not allowed never ran, so it does not count.

A thread that closes or is unloaded (`thread/closed`, `thread/status/changed` to `notLoaded`) ends
its subagent and the commands it left. The lead's thread ends every subagent and command. No
recording has either for the lead's thread.

Each runner also says what its CLI offers: whether it is signed in (`claude auth status`,
`codex login status`) and its models (Claude's `list_models` control request in headless mode
with `--safe-mode`; Codex's `model/list` on an app-server). `GET /runners` serves that list,
cached for a minute; a failed probe keeps the last models. The new-session form offers only
those runners and models, with "default", the runner's own choice, always first.

For Claude, Calin keeps the CLI's choices in order, then adds each distinct `resolvedModel`
that has no choice of its own, up to 200 choices in total. The added choice shows the exact ID
so users can pin a version even when an alias changes. Calin marks the first choice that
resolves to Claude's default, or the exact ID if only `default` reports that version.

`GET /runners` adds `output_price` to each model that the public price catalog knows
(`2026-11-28-integrations.md`, "the estimated cost"). The app orders model families by the price of
their newest version, since no CLI says which family is the strongest. Neither the server nor the
app holds a list of model names.

Each runner is tested against recorded transcripts of the real CLI. This is cezar's golden-fixture
practice and it is what keeps a runner correct when the CLI changes.

### Changing the lead's model

At creation Calin uses the model in the request, then the role's model for that runner,
then the runner's model in Settings. If none applies, the runner chooses.

A paired browser can send `PUT /api/v1/sessions/{id}/model` with `{"model":"opus"}` or
`{"model":null}` for the runner's default. The server validates names as it does at creation
and refuses archived sessions. A change records `model_changed` and returns 204. Repeating the
same choice returns 204 without another event.

The current turn finishes on its original model. While a different model is selected, Calin
holds unsent input for the next turn even when the runner accepts input during a tool call.
Input already sent stays with the running agent, even if the agent reads it in a turn it
starts itself. Calin never sends that input twice. Selecting the running model again restores
normal mid-turn delivery.

Before Calin starts its next turn, it restarts the same lead on its native conversation if
the model or effort changed. Each choice preserves the other.
A workflow step or resume request that specifies a model or changes runner sets the choice
for that lead. Changing runner without specifying a model selects the new runner's default.

The session and its team entry expose `selected_model` for the next turn, absent for the runner's
default. Replay preserves this choice, including aliases. The existing `model` describes what
ran. Reports and usage from the current turn still belong to that model.

### Codex overload

Calin shows Codex retries in the transcript. A retry counts as overload when Codex reports
`serverOverloaded` or wraps an explicit overload reason in a stream error. On later WebSocket
retries Codex 0.178.0 can replace that code with `responseStreamDisconnected`. Calin recognizes
the CLI's exact capacity notice in `additionalDetails` as the same overload. A disconnect,
HTTP status, rate limit or spent allowance alone never counts. Two consecutive overload
retries on the same model in one turn exclude that model for ten minutes across the server.
Agent output, tool activity or a different retry breaks the streak. If Codex ends a turn
because of overload, Calin excludes the model and tries to continue immediately, even
without a prior retry. The error notification and turn completion count as one failure.

For a lead or a child, Calin prefers available Codex models in the configured fallback order,
then the catalog default, then the remaining catalog order. It skips excluded models and
models already tried for this turn. It interrupts a retry only if it can resume the same
conversation. At the turn boundary it changes the session model. If the agent has produced
no output and attempted no tool call, Calin gives the new model the original turn input.
After any progress, Calin asks the agent to continue without repeating completed work.
Queued inputs keep their order. A user stop or interrupt cancels recovery. A model the
user selects during the switch takes precedence. If no alternative is available, Calin
says so and leaves the current turn to Codex. If the last alternative becomes unavailable
after Calin has requested an interrupt, it continues on the selected model. A different
retry cannot undo an interrupt already sent. A successful turn needs no continuation.

Child dispatch applies the same exclusion to named, inherited and default Codex models.
Calin announces a substitution or refuses dispatch if no alternative is available.
Exclusions live in memory. They leave settings, login and usage limits unchanged.
The mock runner can simulate these signals with its own catalog. The transcript names
the runner that reported the overload, including Mock in dry runs. A simulated overload
never excludes a model on another runner, even when both use the same model name.

### Event model

Every runner emits the same normalized events, modeled on ACP's vocabulary:

- Items with a stable id and a lifecycle: text, reasoning, tool call (`started`, `delta`, `completed`).
- Plan updates, usage and cost, status changes.
- Orchestration events: `agent.spawned`, `message.sent`, `repo.attached`, `file.changed`,
  `permission.requested`, `question.asked`, `check.finished`.

Each event has a per-session sequence number, the agent that emitted it and a **parent event**.
The parent is the cause: the tool call that produced a spawn, the message that woke an agent.
Clients subscribe with their last sequence number and receive what they missed, then live events.

### Calin MCP tools

Agents talk to the orchestrator through an MCP endpoint that Calin serves and scopes with a
per-session token:

| Tool | Effect |
| --- | --- |
| `attach_repo` | Add a repo to the session and receive its worktree path |
| `link_pull_request` | The lead links its root session to a pull request the user asked to review, or to one its task opened that is not linked (GitHub work spec, section 1) |
| `dispatch` | Start a child session with a brief, a repo subset and a budget |
| `send_message` | Message another agent in the session tree, or the user |
| `report` | Return a result or a verdict to the parent |
| `ask_user` | Ask a question and park until answered |
| `team_options` | The roles, runners, models, current limits and spend a lead chooses children by (`2026-12-15-lead-orchestration.md`) |
| `request_permission` | Target of the permission prompt; resolved in the UI or by policy |

A thin `calin` CLI offers the same operations for agents without MCP support.

### Two kinds of delegation

- **Child session.** A separate agent process with its own worktrees, forked from the parent's
  branch, and a budget carved out of the parent's. It reports back into the parent's conversation.
  This is cezar's dispatch model and it is the safe way to run work in parallel. A child session
  never has the Claude Code advisor, a costly stronger model each call of which reads the whole
  transcript uncached; the task's option (`advisor`, off by default) gives it to the root's lead only.
- **In-session agent.** An agent's own subagents, or a reviewer, sharing the session's worktrees.
  The runner reports them from the CLI's stream, so they appear in the graph without extra work.

### Permissions

Three modes per session: *ask* (requests appear as cards in the UI and as push notifications),
*accept edits* (file edits are allowed, commands ask) and *autonomous* (never asks). cezar has no
channel for answering a permission request from its UI; Calin has one from the start.

### Browser tab

Across the desktop and phone layouts, the Calin favicon shows a yellow dot in its lower right
corner when the status bar's **need you** count is positive. Pinned tasks count. Reviews alone
leave the icon plain. The icon follows live session updates and returns to the plain logo
when the count reaches zero or the app frame closes.

## 5. Graph views

The graph is a first-class view, not a decoration, because the data model records causality.

| View | Shows |
| --- | --- |
| Session graph | Agents, repos and you as nodes. Edges for spawned, messaged and changed. Live, with counts on edges. |
| Timeline | One lane per agent. Turns and tool calls as spans, messages as arrows between lanes, waiting as gaps. |
| Workflow | The workflow's nodes and edges with the current run overlaid: active node, taken edges, loop counts. |
| Workspace map | Sessions against repos across the whole workspace, with overlaps highlighted. |

Common behavior:

- Selecting a node filters the transcript to that agent. Selecting an edge lists its messages.
- A scrubber replays the session from its log, so a finished run can be watched again.
- The picture must not jump while agents work: adding a node moves existing nodes as little as
  possible, and what does move is animated.

A spike measured this at 200 nodes and 300 edges on a phone-sized viewport with the CPU throttled
four times (`spikes/graph-layout/README.md`). Its results set the approach:

- **Rendering: Solid on SVG.** Solid creates the elements; one frame loop writes `transform` and
  path data directly. Panning, 20 animated message pulses and growth at two nodes per second all
  held 60 frames per second with under 1% slow frames. A canvas fallback is not needed at this size.
- **Layout: a small incremental tree layout, not ELK.** The spawn tree is laid out by a hand-written
  algorithm on the main thread (0.1 ms). Message and changed-file edges are drawn as curves over it
  and do not influence positions. ELK's layered layout moved 91% of existing nodes per added node
  (766 px on average); its most stable configuration matched the tree layout's 11.5 px average but
  took 160 ms per added node and adds 474 kB compressed.
- **ELK stays an option for the workflow view**, where the graph is a general DAG and is edited
  rather than growing live.
- **`@dschz/solid-flow` 1.0** now targets Solid 2 and worked on first try. It is the candidate for
  the workflow editor in M4 (it adds 71 kB compressed). It is three days into 1.0 with one
  maintainer, so re-check it then.
- Not measured: a real phone. All rasterization in the spike was in software; check on a device
  early in M3.

### Completing skills in a draft

New task and chat share a picker from the Settings catalog. Typing `/` anywhere in the
draft lists skills and commands. Typing `$` lists skills. The text between the latest
trigger and the caret filters the list until whitespace ends the query.
Arrow keys move the selection. Enter, Tab or a tap inserts the name with the typed prefix
and keeps the rest of the draft. Escape hides the list for that query without editing the
text. A new trigger opens it again.

### Opening long conversations

The web app shares the state it builds from a session's events across the open task.
The graph prepares the planner's conversation. Opening a conversation directly loads
the graph and team together and defers the other sessions' histories until a view needs them.
Session updates that arrive together trigger one refresh, including when the first read
is still in progress.

A replay builds state privately until the subscription reaches its head. Live events keep
their original sequence numbers. An inactive view can be reused within the same connection
owner by asking for events after its last applied sequence. Each socket keeps its active
views and the four most recently closed sessions in memory. A cold read starts when the
first reader has neither an active view nor a saved subscription or event cursor.
This happens in a fresh tab, after a reload, on a new socket client, or after four other
sessions displace the inactive view. Closing the last reader before the first event or
acknowledgement can also leave the next reader starting from zero. A transport reconnect
within the same client resumes from its cursor. A cached chat opened while reconnecting waits for
the server to confirm the replay head before deciding where unread messages begin.
Joining a replay that already covers the reader's cursor leaves that replay running.
Opening Flow or Info can start the planner read before the user clicks the chat.
A click during that read shares the remaining wait.

On a cold read the paired browser requests `GET /api/v1/sessions/{id}/conversation`.
When the task list already reports at most 60 events, the browser can read that short
log on the existing socket instead. Older servers still support socket replay.
The response contains original events in order, the last sequence at the time of the
read (`head_seq`), a flag for earlier history (`has_older`), and the total numbers of
prompts and questions through that sequence. These totals count withdrawn prompts
and answered questions too. Only a snapshot can skip sequence numbers. The browser
subscribes after `head_seq`, even when the last returned event has a smaller sequence.
The socket continues to require contiguous events.

The writer selects event offsets from SQLite at a fixed log head. A worker then
reads only those lines of the log. Schema 24 adds a conversation row key, an
item kind and a tool item ID to the events index so a read can group related events without
parsing every line. On the first startup after upgrading from schema 23, Calin
rebuilds the index from the existing event logs. Later startups reuse the index.
The response starts with the latest 60 transcript rows. It reaches farther back
to fill the first 30 lead blocks, keeping tool runs and subagent groups together.
It preserves pending actions, file links, stop reasons and work in progress. Events before
`recent_from` provide context, such as a prior repo attachment, without inserting
isolated old messages into the recent conversation. Pending requests stay actionable.
Completed items replace their streaming deltas. When local rows run out, the same
route with `?full=true` returns the whole log through a new head. The browser keeps live
events beyond that head. Readers share one request. A saved position outside the snapshot requires the
full history before scrolling. An unread marker outside it can wait until the user
selects **Jump to new**. A subagent view or an absent planner recap when ordering
artifacts by value may also require the full history.

The first render normally shows the latest 30 blocks. Scrolling near the top or activating
**Show older messages** adds up to 30 earlier blocks and keeps the current text in place.
Pending questions and permissions stay actionable regardless of their position in history.
Returning to a saved place restores the previous window start and pixel offset, so it
can render more than 30 blocks. Older saved positions with only a pixel offset use the
full list on the first return. **Jump to new** reveals the unread marker on demand even
when it falls outside the initial window.

Run `node e2e/chat-open.mjs target/go/calin <sessions> <task-id> "<reply text>"`
on an idle machine after building the release and installing the e2e dependencies.
Use a private fixture directory containing one subdirectory per session in the task,
each with its own `session.json` and `events.ndjson`. Choose a task at rest with more than
30 blocks, an enabled message box and a unique phrase visible in the last reply. The check copies
those files to a temporary dry-run server. It times four paths until the reply and enabled
message box are visible. Fresh links and reloads start at navigation. Flow timings start
at the click, once as soon as the link appears on a fresh task graph and once after
returning to the graph from chat. At least 95 of 100 opens in each group must take
less than 300 ms.

### Code samples in Markdown

Each fenced code block in a conversation or preview has a **Copy code** button. It copies the
sample with its indentation and line breaks, excluding the fences and surrounding text.
**Copy message** still copies the full Markdown message. Long lines scroll within the block,
with equal space at both ends and the copy button always in reach.

The user's own messages and answers are drawn as Markdown too. In them, triple backticks around
several lines make a code block wherever on a line the backticks sit, and words that follow the
opening ones stay in the code unless they name its language. The agent receives the text as typed.

### Retrying a failed session in Flow (2026-12-16)

The bottom of a failed lead or child card shows the reason from the latest `session_status`
and a Retry button, even before the agent has a conversation. A new status clears the failure.
Retry stays on the graph and resumes only that session. A paired browser can retry an
unarchived task. The button waits for the request and shows any refusal on the card.

Flow and chat name the current runner when resuming a failed or stopped session.
An empty resume request still runs a turn held for a usage limit. If a session failed
before its runner reported a conversation ID, Calin finishes preparing its repos and hands the agent
the original task with its context and attachments, or the child's dispatch brief.
This also works after a server restart. A runner with a conversation ID continues that conversation.
If preparation failed before a named workflow began, its original definition is unavailable.
Retry asks the user to start a new task with that workflow so no steps are skipped.

## 6. Built-in workbench

| Tool | First version | Later |
| --- | --- | --- |
| Files | One tree with a root per attached repo; quick open across all roots | |
| Editor | CodeMirror 6, tabs, syntax highlighting, save into the worktree, change markers | Language servers proxied from the server |
| Diff | Side by side on wide screens, inline on a phone; per repo and across repos | Compare variants of the same task |
| Search | ripgrep on the server, across the session's repos | |
| Terminal | A shell in any attached worktree; several tabs | Shared terminal that the agent can read |
| Review | Comment on a line and send it to the agent | |

Saving a file is an ordinary event in the log, attributed to you, so manual corrections appear in
the timeline next to the agent's changes.

## 7. Workflows

Workflows are YAML graphs in the home repo, in the spirit of cezar's `version: 2` format: nodes,
edges and output ports, with every cycle passing through a loop node so every run is finite.

Calin adds:

- `repo:` on a check node, so a command runs in one repo's worktree. A check without `repo:` runs
  each changed repo's default checks from `repos.yaml`.
- A `parallel` node that starts several child sessions and waits for all of them.
- Node types kept from cezar: `agent`, `check`, `loop`, `gate.human`, `ask-user`, `dispatch`,
  `git.commit`, `github.draft-pr`.

The built-in workflow needs no file: run the agent on the prompt, then stop at review.

## 8. Remote access and security

A Calin server gives whoever signs in a shell and agents with a shell. Access control is therefore
part of the first network-reachable milestone, not a later addition.

- Sign-in through OpenID Connect (Auth0, or any provider that speaks it), then a same-site session
  cookie. Only identities on an allow-list are admitted; an empty allow-list admits nobody.
- Device tokens for the desktop app and the CLI, issued after a browser sign-in.
- TLS from Caddy on a public domain.
- Every state-changing request is checked for origin. There is no cross-origin API.
- On loopback (desktop local mode) there is no sign-in; requests are checked against DNS rebinding.
- Each agent's MCP token is valid for its own session tree only.
- Agents are not sandboxed in the first version. They run as the `calin` user with a full shell in
  the session's worktrees. Run the server as a dedicated user without sudo.
- Later: one systemd scope per session for memory limits and for reaping leftover processes.

`calin server install` writes the systemd unit and the proxy configuration. Agent logins (`claude`,
`gh`) are done once on the server, through the built-in terminal.

## 9. Feature map against cezar

| cezar feature | Calin | When |
| --- | --- | --- |
| Uses your own agent CLI login | Kept | M1 |
| Live run: text, tool calls, tokens, cost | Kept | M1 |
| Worktree per task | Changed: a worktree per repo per session | M1, M2 |
| Multiple projects, switch between them | Replaced by multi-repo sessions | M2 |
| Skills as Markdown | Kept, read from the home repo | M1 |
| Task dispatch to child tasks | Kept, and drawn in the graph | M3 |
| Workflows as YAML graphs, mixed agents per step | Kept, with per-repo checks | M4 |
| Queue, parallel limit, budgets | Kept; session budgets removed 2026-11-30 (integrations spec, section 1) | M4 |
| Autonomous mode | Kept | M4 |
| Server install on a VPS | Kept | M5 |
| Responsive phone UI | Kept, as a PWA with push | M5 |
| Desktop app | Kept; ships the `calin` binary instead of managing a Node install | M5 |
| Run on a GitHub issue, draft PRs | Kept; one PR per changed repo | M2, M6 |
| Dashboard, usage and cost | Kept | M6 |
| Automations: schedules and triggers | Kept | M6 |
| Run a task ×2 or ×3 and compare | Deferred | after M6 |
| Jira and Linear | Deferred until the tracker is chosen | after M6 |
| No database, plain files | Changed: logs as files, plus a SQLite index | M0 |
| Eleven agent backends | Changed: Claude Code and ACP | M1, M4 |
| Managers, design mode, HTML artifacts, webhooks, agent config editor | Not planned yet | |
| Native phone apps and relay, telemetry | Dropped | |

cezar is about 131,000 lines of server code and 136,000 lines of web code. Calin does not aim to
match that; the map above is the cut.

## 10. Repository layout and development method

```
calin/
  server/             the Go module
    cmd/calin/        the calin binary
    internal/
      proto/          wire types and events; generates TypeScript
      core/           sessions, store, event feeds, queue, automations
      git/            worktrees, diff, remotes, pull requests
      process/        every child process
      term/           pseudo-terminals
      agents/         runner interface; claude, codex and mock runners
      workflow/       YAML graph engine
      auth/           sign-in, device tokens, paired browsers
      push/           Web Push
      install/        server installation files and checks
      server/         HTTP API, WebSocket, MCP endpoint, files
  packages/client/    generated wire types and the API client
  apps/app/           SolidJS app
  e2e/                browser end-to-end scenarios
  docs/specs/         dated specs, this file first
  fixtures/           recorded agent transcripts
  AGENTS.md
```

What keeps agent-written code coherent is the harness around it, more than any skill set:

- **`AGENTS.md` as a router.** For each kind of task: what to read first and the rules that apply.
- **One validation command.** Format, lint, type-check, tests and a type-drift check, fast enough to
  run before every commit.
- **The mock runner.** The whole app runs offline, so end-to-end tests are cheap and deterministic.
- **Golden fixtures.** A runner change must replay every recorded transcript unchanged.
- **Dated specs.** A feature starts as a short spec in `docs/specs/`; code cites it.
- **A few project skills.** Solid reactivity rules (agents tend to write React idioms), server
  conventions, and how to verify a UI change in a real browser.

Skill sets:

- **Superpowers** from the first commit. Its design, plan, test-first and review skills are
  stack-agnostic and suit a project that is still being shaped interactively.
- **Open Mercato skills** from M2 or M3, selectively: pipeline setup, spec writing, autonomous PR
  creation, PR review and QA. They assume a GitHub repo with a validation command and labels, and
  they overlap Superpowers, so only one of the two should drive a given session.
- From M1 Calin is developed inside Calin, which is the earliest honest test of it.

## 11. Milestones

Each milestone ends with something usable. No dates are attached.

| | Milestone | Done when |
| --- | --- | --- |
| M0 | Skeleton | The validation command passes; the server serves the web app; a mock session streams events to the browser and survives a reload |
| M1 | One session, real agent, real repos | A real Claude Code session runs in a worktree per attached repo with a live transcript, permissions, changes grouped by repo, diff, editor and terminal; it can be interrupted, stopped and continued |
| M2 | Home repo and delivery | The repo list comes from the home repo, a repo can be attached mid-session by you or by the agent, and a session opens linked draft PRs |
| M3 | Graph | Agents dispatch children and message each other through MCP; the session graph and timeline are live and replayable |
| M4 | Workflows | YAML graphs run with per-repo checks, gates, queue and budgets; the ACP runner works with one more agent |
| M5 | Everywhere | OpenID Connect sign-in, `calin server install`, the PWA with push, and the desktop app in local and remote mode |
| M6 | Integrations | GitHub issues, PR and CI watch, schedules and triggers, usage and cost |

Section 12 lists the technical unknowns and the milestone that settles each.

## 12. Risks and things to verify

| Risk | How it is settled |
| --- | --- |
| Vite+ with the Solid plugin and Bun | Settled in M0: the scaffold builds, type-checks and lints with Vite+ 1.8, Solid 2.0 and Bun 1.4. |
| The Claude stream-json protocol is not a versioned public contract | Golden fixtures per CLI version. The mapper ignores what it does not know, and a CLI version other than the recorded one logs a warning; surfacing that warning in the UI is still to do. |
| Granting a new directory to a running Claude session | Settled on CLI 2.1.332: the CLI asks permission for a path outside its directories, and once Calin allows it the read, edit or write goes through. The request also carries an `addDirectories` suggestion for the rest of the session. No restart is needed. |
| A custom graph renderer is real work | Spike done: SVG with a hand-written tree layout holds 60 frames per second at 200 nodes under a 4x CPU throttle. A real device is still to be checked in M3. |
| Disk use: a worktree and dependencies per repo per session | `setup` commands, idle reclamation, and a disk view from M2 |
| A public server that hands out shells | The server refuses any non-loopback bind until sign-in ships in M5 |
| Scope: cezar is a large product | The feature map is the cut. Every milestone is usable on its own. |
| Subscription logins on a headless server | Verify that `claude` login and token refresh work unattended on the VPS in M1 |

## 13. Decisions and open questions

Decided on 2026-11-26:

- **The home repo** does not exist yet. It will be the repo every session is launched from. It holds
  `.calin/repos.yaml` and the workflows, plus a script that links its skills and instructions into
  the host's global Claude configuration. Skills therefore load in every session regardless of the
  working directory, and docs refer to other repos by their name in `repos.yaml`, not by path.
- **The home repo in a session** is attached in `live` mode by default: the agent works in the
  home checkout itself, as when launching Claude there by hand. A session can opt into a private
  worktree of it instead. Every other repo defaults to `write` (a worktree).
- **Reach**: a public domain with OpenID Connect sign-in (Auth0 or another provider).

Still open:

1. **Other agents.** Which CLIs besides Claude Code do you use? This sets when the ACP runner is due.
2. **Tickets.** Which tracker: GitHub Issues, Linear, another?
3. **Parallel agents.** Is a child session with its own worktrees the right default, or do you
   mostly want several agents working in one shared set of worktrees?

## References

- cezar: <https://github.com/open-mercato/cezar> (`AGENTS.md`, `AGENT_PROTOCOL.md`, `docs/reference.md`)
- Open Mercato skills: <https://github.com/open-mercato/skills>
- Superpowers: <https://github.com/obra/superpowers>
- Vite+: <https://viteplus.dev/>, <https://voidzero.dev/posts/announcing-vite-plus-beta>
- Solid port of xyflow: <https://jsr.io/@dschz/solid-flow>
- Agent Client Protocol, Rust SDK: <https://docs.rs/crate/agent-client-protocol/0.14.0/source/README.md>
