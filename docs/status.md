# Status

Milestones are defined in [the design spec](specs/2026-11-26-calin-design.md#11-milestones).
Update this file in the same commit that finishes an item.

## M0: Skeleton (done 2026-11-27)

- [x] Rust workspace, toolchain pin, Makefile with the validation gate
- [x] `calin-proto`: wire types, REST and WebSocket contract, TypeScript generation
- [x] Web app scaffold: Solid 2, Vite+, Bun
- [x] `calin-core`: store (SQLite index + NDJSON logs), event bus, session manager
- [x] `calin-agents`: runner interface and the mock runner
- [x] `calin-server` and `calin-cli`: REST, WebSocket with replay, embedded web app, `calin serve`
- [x] Web app: session list, new session, live transcript with reconnect and replay
- [x] End to end, in a real browser against the real binary: a mock session streams, survives a
      reload with an identical transcript, takes a second turn, and can be stopped
- [x] Scrubbed Claude Code recordings in `fixtures/` (ahead of M1)

Known gaps carried forward:

- The WebSocket `error` frame names no topic, so the web app cannot tell which subscribe failed.
- `session_upserted` is sent on creation and on status changes only, so `head_seq` and
  `updated_at` in the session list lag in between.
- Stopping a session leaves its running items open; the web app should show them as interrupted.
- Log lines are flushed but not fsynced: they survive a crash of the process, not a power cut.
- Replay loads a session's whole backlog into memory.
- The graph spike is done (`spikes/graph-layout/README.md`): SVG with a small tree layout, no ELK
  for the session graph. It was measured in a headless browser only, not on a phone.

## M1: One session, real agent, real repos (done 2026-11-27)

Sessions take a repo set from the start, so M1 already creates one worktree per attached repo and
shows changes grouped by repo. What stays in M2 is the home repo's repo list, attaching a repo
mid-session, and pull requests.

- [x] Contract: repos, repo set, permissions, interrupt, changes, diffs, files, terminal socket
- [x] `calin-git`: worktrees, changes against a base, file diff, tree, safe file read and write
- [x] `calin-term`: pseudo-terminal library
- [x] `calin-agents`: Claude Code runner over stream-json, tested against the recorded fixtures;
      mock runner asks for permission
- [x] Core and server: repo registry, repo set and worktrees, permission flow, interrupt, continue
      after stop or failure, file-change events, all new routes, terminal socket
- [x] Web: repo picker, permission mode, permission cards, interrupt
- [x] Web: Changes with diff view, Files with editor, Terminal
- [x] A real Claude Code session through the server's API: worktree on its own branch, a
      permission request allowed over the API, the edit in changes and diff, a second turn
- [x] `make e2e` covering repos, permissions, changes, files and the terminal with the mock runner
- [x] The same real session driven from the web app

Known gaps carried forward from M1:

- Claude Code 2.1.332 has no `TodoWrite` tool, so no plan is shown for real sessions yet. Find
  what the CLI uses for task lists now and map it.
- A tool call cut short by an interrupt is recorded as `failed`; there is no `interrupted` status.
- A CLI version other than the recorded one only logs a warning.
- `file_changed` for a rename carries no old path.
- Output produced inside a subagent is attributed to the lead agent until M3.
- Idle worktrees are never reclaimed yet.
- Branch names are slugs of the whole first prompt line and can be long.
- An agent that edits files through its shell instead of an edit tool produces no `file_changed`
  event. The Changes list is still right (it asks git), but the tab's count badge, which counts
  events, is not.
- In the Changes list a long branch name squeezes the repo name; the repo name should win.
- A permission card is listed after the tool call it belongs to; they should be one card.
- A 409 from saving a file does not say which of its three causes it was, except in its message.
- Real-agent runs are checked by hand; `make e2e` covers the mock runner only.

## M2: Home repo and delivery (done 2026-11-27, except the check against real GitHub)

- [x] Contract: settings, repo catalog from the home repo, clone, repo sets, attach mid-session,
      the tool endpoint for agents, ship and pull requests
- [x] Core and server: settings, `.calin/repos.yaml`, scan and clone, attach mid-session, path
      policy for attached repos with directory grants, setup command, the tool endpoint (MCP over
      HTTP), session briefing in the agent's system prompt
- [x] Web: settings, catalog with clone and sets, attach from the session page, Markdown in agent
      text, permission prompt merged into its tool card
- [x] Delivery: commit, push and one linked pull request per changed repo; watching state, checks
      and reviews; "Send back to the agent"
- [x] `make e2e` covers the home repo catalog, attach mid-session and shipping in dry run
- [x] A real Claude Code session attached a second repo through the tool endpoint and edited it
- [ ] Delivery against real GitHub. Everything was tested with a stand-in for `gh` and local bare
      remotes. A first real run should check: `gh auth status` exit codes (offline currently reads
      as "not signed in"), the shapes of `statusCheckRollup` and `reviewDecision`, that
      `gh pr create` prints only the URL, repo resolution from a worktree, and drafts on plans
      that refuse them. Needs a repository the owner agrees to open test pull requests in.
      Read-only checks on 2026-11-29 (gh 2.97.0, a private repo and two public ones): signed in,
      `gh auth status --active` exits 0; `gh repo view` in a Calin worktree resolves its repo;
      `statusCheckRollup` is `[]` and `reviewDecision` is `""` on a pull request without checks
      or reviews, `CheckRun` entries carry `status`/`conclusion`/`detailsUrl`/`workflowName` and
      `reviewDecision` can be `REVIEW_REQUIRED` (all already parsed as Calin expects); Calin's
      Work lists, a merged pull request in full and an unknown number (404) answered correctly
      against the private repo. Still to check with writes: `gh pr create` output, drafts,
      comment, mark ready, close and reopen, re-run of a failed job (the test repo runs CI only
      on `main`), merge, and `gh auth status` offline.

Known gaps carried forward from M2:

- Real Claude sessions show no plan: the CLI withholds its task-list tools from current models
  unless `CLAUDE_CODE_ENABLE_TODO_TOOLS=1`. The mapping exists; Calin does not set the variable.
- Nothing marks the start or end of a ship, so the web app waits for pull request or error
  events and gives up after 30 seconds of silence.
- `error` events name a repo only in prose.
- The push remote is always `origin`; forks are not handled.
- `PUT /settings` errors name no field; `clone_root` cannot tell a stored value from the default.
- The agent prefers its shell over file tools in a freshly attached repo unless told otherwise;
  the session briefing tells it, and each shell command there still waits for approval in `ask`
  and `accept_edits`.

## M3: Orchestration graph (done 2026-11-27)

- [x] Contract: messages, questions, child sessions, graph and timeline
- [x] Subagents are agents of their own: spawned, attributed and closed, including the ones the
      CLI runs in the background
- [x] Child sessions through the tool endpoint (`dispatch`, `report`), notes (`send_message`),
      questions (`ask_user`); a child forks from its parent's commit and reports back; stop cascades
- [x] Graph (with "as of" a moment) and timeline for a whole session tree, from index projections
- [x] Web: SVG graph with a stable tree layout, timeline, scrubber and replay, question bar,
      subagent grouping and agent filter in the transcript, child sessions nested in the list
- [x] File changes made through the shell are recorded at turn end
- [x] `make e2e` covers the graph and timeline against the real server (33 checks)
- [x] On the real CLI: a lead dispatched a child, the child worked and reported, the lead merged
      the child's branch

Known gaps carried forward from M3:

- Graph edges now run in lanes beside the tree and never through a card (2026-11-28). On a
  busy session about ten lines still meet at the lead's side with overlapping arrowheads, the
  column layout's corridor between the lead and its children is crowded, and count labels can
  sit far from both cards.
- Nothing has run on a real phone; the graph's frame rates were measured in a headless browser.
- Timeline marks and arrow hit areas are smaller than 44 px.

## M4: Workflows (done 2026-11-27; second runner 2026-11-29)

- [x] Spec: `docs/specs/2026-11-27-workflows.md`
- [x] `calin-workflow`: parsing, validation, templates and the engine, as a pure library
- [x] Core and server: workflows from the home repo with lazy reload, a run inside a session
      (agent turns, checks, loops, gates, questions, parallel and fresh children, commit, ship),
      budget, the run projection
- [x] The queue: at most `max_parallel` root sessions preparing or running
- [x] Web: workflow select, the Workflow view with the run overlaid, gates
- [x] `make e2e` covers a workflow run with a check, a gate and a ship step (40 checks)
- [x] A second agent runner: Codex through `codex app-server` (2026-11-29), not ACP
- [x] A workflow run with the real Claude Code runner: the agent's first change left the repo's
      own check failing, the run looped, the agent got the failing output and fixed it, the
      check passed and the run ended in review.

Known gaps carried forward from M4:

- No editor for workflow files; they are written by hand in the home repo. (Done 2026-11-29:
  see below.)
- A run interrupted by a server restart is closed as failed, not resumed.
- The loop limit travels to the web app inside the node's label ("Up to N times").
- `question_answered` carries no comment; a gate's comment is visible only in its node outcome.
- The sessions list cannot show why a session is queued; the session page can.

## M5: Remote access (done 2026-11-28, except the desktop app and the real-world checks)

- [x] Spec: `docs/specs/2026-11-27-remote-access.md`
- [x] `calin-auth`: OpenID Connect sign-in, sessions, device tokens, as a library (206 tests)
- [x] Server: public mode, the `/auth` routes, a guard on every route and both sockets, device
      tokens, security headers and a Content-Security-Policy
- [x] Web: sign-in screen, sign out, signed-in browsers and device tokens in Settings
- [x] Installable web app: manifest, icons, a service worker that never touches `/api` or `/auth`
- [x] Web Push: `calin-push` (reproduces the RFC 8291 example byte for byte), the `/push`
      routes, triggers for waiting, review, failed and merged, notification settings
- [x] `calin server install`, `check` and `uninstall`
- [x] `make e2e` signs in through a stand-in provider against the real binary (14 checks)
- [ ] Desktop app. Needs these installed with root first (Tauri 2's own list for Fedora, checked
      2026-11-28 against https://v2.tauri.app/start/prerequisites/):
      `sudo dnf install webkit2gtk4.1-devel openssl-devel curl wget file libappindicator-gtk3-devel librsvg2-devel libxdo-devel`
      and `sudo dnf group install "c-development"`.
- [ ] Checks that need the owner: a real provider and domain; a real server (the generated Caddy
      file has never been validated by Caddy); a real phone for install and notifications.

Known gaps carried forward from M5:

- Push to a real push service over TLS is untested from the server: the library's tests run on
  loopback. A failed send is not retried.
- An open WebSocket learns that its session ended only by being closed; the web app then asks
  `/me` to find out why.
- Device tokens can delete push subscriptions, change preferences and send a test; they are
  refused only when creating a subscription or another token.
- The read-only system paths of the generated unit stop agents from installing system packages.
- `claude --version` in `calin server check` shows the CLI is installed, not that it is signed in.
- A reverse proxy that rewrites `Host` and adds no forwarding header makes outside requests look
  local to the tool endpoint's loopback check. Caddy's defaults are safe; the README says so.
- The manifest has one theme color, so the installed app's splash screen is dark in both themes.

## M6: Usage, issues and automations (done 2026-11-28, except GitHub for real)

- [x] Task comparisons in Settings → Usage include cache readings, context size, session outcomes,
      counter resets and compaction decisions. Session totals and replay preserve earlier spend
      across provider counter resets. See the [task usage spec](specs/2026-12-15-task-usage.md).

- [x] Spec: `docs/specs/2026-11-28-integrations.md`
- [x] Usage by day, session, repo, runner and model, from a rebuildable projection; the agent
      plan's limit windows, reported by the runner and shown with their reset times
- [x] GitHub issues through `gh`; a session started from an issue carries its text and its pull
      request closes it
- [x] Automations: a cron schedule, or new issues and pull requests; a baseline on enable, one
      active session at a time, switched off after three failures
- [x] Web: Usage page, issues in the new-session form, Automations pages, a summary line on the
      home page
- [x] `make e2e` covers usage, a session from an issue and an automation run (48 + 14 checks)
- [ ] Issues, issue and pull request triggers against real GitHub. Everything ran against a
      stand-in for `gh` and built-in sample issues.

Known gaps carried forward from M6:

- The usage range starts at the browser's local midnight while days are the server's, so the
  first day can be partial when the two time zones differ.
- A 400 from saving an automation names no field; the web app guesses which one from the wording.
- Cron: five fields plus `@hourly`, `@daily`, `@weekly` and `@monthly`; no seconds or `L W # ?`.
- A repo set always adds its repos as worktrees.
- Cost is what the agent CLI reports; on a subscription it is an estimate, and the page says so.

## After M6 (2026-11-28)

- [x] The mock runner follows `demo: orchestrate`, `demo: note` and `demo: ask` in a prompt and
      uses the real tool endpoint, so a dry run shows a full orchestration tree
- [x] `make e2e` covers child sessions, reports, notes and a question answered in the page
      (54 + 14 checks)
- [x] Graph edges routed in lanes
- [x] A repo attached read-only stays read-only; usage days follow the server's
- [x] `calin home init` scaffolds a home repo (repo list from a scan, two example workflows, a
      starter link script), and `docs/guide.md` is the user guide
- [x] A parent is told when a child is stopped or fails without reporting; commit and push have
      time limits; shell-made changes are recorded when a turn is stopped or fails
- [x] A real Claude session on Calin's own code, under a workflow that runs its tests: it added
      the cron aliases, the check passed, and the session ended in review
- [x] A cezar-like shell built around multi-repo sessions: session rows name their repos; a repo
      strip under a session's title scopes Changes, Files and Terminal (`?repo=`) and shows each
      repo's branch, lines and pull request; one place ships; a resizable sidebar that folds to
      icons (Ctrl+B) with a status footer, a page bar on phones; the composer is a card of pills
      (`make e2e`: 61 + 14 checks)

## Runners, models and budgets (2026-11-29)

- [x] Codex runner over `codex app-server` (codex-cli 0.172.0): threads, turns, resume,
      interrupt, reasoning summaries, plans, tokens, limit windows, approvals mapped to the
      permission modes, Calin's tool endpoint as a per-thread MCP server. Five scrubbed
      recordings in `fixtures/codex/` replay both directions. On the real CLI, through the
      server: a Codex session called `list_repos` on the tool endpoint (Codex asked through an
      MCP elicitation, the policy allowed it), was stopped, then continued its thread.
- [x] Codex in Autonomous never asks (2026-11-30): approval policy `never`, no sandbox
      (`danger-full-access`, network included); Ask and Accept edits unchanged. The `interrupt`
      recording was made again with the real CLI in that mode: it ran `sleep 20` unasked.

- [x] Runner and model discovery: `GET /runners` lists each runner with its sign-in state and
      the models its CLI lists (Claude Code's `list_models`, Codex's `model/list`), cached a
      minute, the last list kept on a failed probe. The composer's Runner and Model pills offer
      only those, "default" first (`make e2e`: 63 + 14 checks). Checked against the real CLIs:
      both answered in under a second.

- [x] Models everywhere: each session's row and header name its runner and model, which follow
      the lead (`sessions.model` in the index, schema 7); subagent groups name their model;
      Settings has a default runner and a default model per runner; a workflow `agent` step
      can name `runner` and `model` without `fresh`: another model restarts the lead on its
      conversation, another runner hands over to a new lead in the same worktrees.

- [x] Combinations: `dispatch` takes an optional `runner` and `model` for the child; `calin home
      init` scaffolds `cross-review` (Claude implements, Codex reviews, a check decides); the
      mock answers a workflow's verdict request, so a dry run plays both roles
      (`make e2e` runs the starter as written).

- [x] Fallback at the plan limit (integrations spec, section 1): runners say when the plan's
      allowance is spent (`LimitReached`); Settings holds an ordered list of runner and model
      pairs behind a switch, off by default; the session goes on with the first usable pair
      through the handoff, in plain sessions and workflow steps, or waits with the reset time
      and resumes on a click (`POST /sessions/{id}/resume`). The mock runs out on `demo: limit`
      (`make e2e` covers the wait, the resume, the settings and the handoff). Checked on the
      real CLI: `claude -p --resume <id> --model sonnet` after a haiku turn keeps the
      conversation and answers on the new model.

- [x] Automatic resume at the plan limit (integrations spec, section 1): a task that waits on a
      limit continues by itself at the reset plus 45 s (30 min, 4 times, when no reset is known);
      per task, on by default (`auto_resume` on the session and its creation request,
      `PUT /sessions/{id}/auto-resume`, `auto_resume_changed` and `auto_resume_armed` events); a
      limit wait survives a restart and is armed again. The New task page, the stop card and the
      Info tab show and change it. `CALIN_MOCK_LIMIT_RESET_MS` shortens the mock's reset for
      `make e2e`, which covers a task that continues and one that waits for the user. Not seen
      with the real CLIs' limit signal.

- [x] Session budgets and use always in view (integrations spec, section 1): a budget in tokens,
      reported cost or both, from the composer's Budget pill or Settings' default, editable in
      the session (`PUT /sessions/{id}/budget`, `budget_set` events, index schema 9); 80 %
      notice, 100 % holds the next turn (raise, continue once, stop); children share the root's
      budget. The session header shows the tree's use against the budget and the fullest plan
      window of its runners, with a popover of details. The session list sorts by needs-you,
      recent or budget use (remembered); agents order by use with their share
      (`make e2e`: 113 + 14 checks).
- [x] Session budgets removed (2026-11-30): no Budget pill, default budget, `PUT
      /sessions/{id}/budget`, 80 % notice or 100 % hold. In their place every session's header
      shows its estimated cost ("≈ $…", tokens when the runner reports no cost) and the 5-hour and
      weekly plan use of its runners; the list and the agents order by cost. Old `budget_set`
      events parse as `ignored`; index schema 10 rebuilds the index without its budget column.
      A workflow's own `budget_usd` stays.
- [x] Flow, Agents and Usage estimate Codex task costs from current OpenAI token prices
      on models.dev. Workflow budget checks still use only reported costs.

Known gaps:

- The session list's costs follow the list's own updates, which a usage report sends at most
  once per upsert interval: they can lag the session page by a few seconds.
- Codex on a ChatGPT plan reports tokens and no cost: its sessions show tokens, and order after
  every session with a cost.
- The mock runner of dry run reports only the 5-hour window, so dry run never shows a weekly one.
- How Claude Code and Codex say a plan is spent was read from Claude Code 2.1.332's own code and
  Codex 0.172.0's app-server schema; no recording holds one. A first real run out should be
  recorded into `fixtures/`.
- A turn held for a limit is lost on a server restart, but the session stays waiting (and is armed
  again); the resume then asks the lead to go on.
- In `cross-review` each move to the other runner starts a new agent, so the implementer that
  fixes after a review is not the one that implemented: it works from the handoff summary.
- After a server restart a lead that was moved to another model starts again on the session's
  first model; the runner it was moved to is kept.
- `codex login status` is read by its exit code; how it answers when signed out was not
  observed.
- A CLI installed after the server started is not listed until a restart.
- A command Codex left running, and a Codex subagent, end when Codex says so. That was recorded
  with 0.179.0; whether older versions say it too was not observed.
- An interrupt ends the lead's turn only: Codex goes on with its subagents and with the command
  the turn was waiting for, and Calin shows them until they end.
- When the lead's Codex thread closes, its subagents and commands end in Calin. A turn it was in
  does not: it needs an interrupt. No recording has that notification for the lead's thread.
- A denial's message does not reach a Codex agent; it only sees the call declined.
- `item/tool/requestUserInput` (Codex asking the user directly) is refused; agents ask through
  `ask_user` instead.

## The workspace around sessions (2026-11-29)

Spec: `docs/specs/2026-11-29-workspace.md`.

- [x] Attachments: files and images in the composer and the message box (button, paste, drop,
      the phone's picker), staged on upload, moved into the session's folder when sent, shown in
      the transcript, given to the agent as read-only paths, deleted one by one
      (`make e2e` covers them)
- [x] Worktree clean-up: a Worktrees page across repos with session, branch, size, unsaved work
      and pull requests; delete with a confirmation (a second one for unsaved work), optionally
      with the sessions' attachments; recreate from the session or by sending it a message
      (`make e2e` covers it). Never deletes a branch; no automatic reclaiming.
- [x] Configurable shortcuts: one registry of commands behind every key handler, a command
      palette (Ctrl+K), Settings → Keyboard to rebind with a conflict warning, keys in tooltips
      (`make e2e` covers the palette, a panel key and a rebinding)
- [x] Shortcuts with Option on a Mac (2026-11-30): a key is named by the plain letter the layout
      prints, or by its physical key when Option typed another character ("π" for Option+P) or
      a dead key; ⌥ in every label and in the fallback rows' hint. Unit tests with synthetic Mac
      events; not tried on a real Mac. Also fixes AZERTY, where code-first matching named the key
      marked A as Q.
- [x] Workflow editor: a graph and a side form for every node type, a YAML tab in sync both
      ways, live validation by the engine, save into the home repo with a diff first and an
      explicit "Save and commit" of that file only (`make e2e` builds, saves and commits one)
- [x] Workflow editor as a visual builder: the drawing fits its frame (and turns to fit), a
      palette of kinds, drag a way out onto a node to wire it, "+" on a free way out, Delete,
      undo and redo (Mod+Z / Mod+Shift+Z), cards with runner · model, command, loop limit, and
      the engine's problems on their node; a warning before a graph edit drops a file's comments
      (`make e2e` covers +, undo, redo and Fit)
- [x] Limits: uploads waiting to be sent share a room (40 files, 200 MB; a 409 past it), at most
      four read into memory at once, stale ones swept at start too; worktree sizes measured in
      the background with a 5 s walk limit and cached ten minutes ("size unknown" meanwhile); a
      recreated worktree runs the repo's setup command again (`make e2e` covers the cap and sizes)
- [x] Attachments tried for real (2026-11-29): Claude Code (Haiku) opened an attached PNG by its
      path with `Read`, in Ask mode with no permission prompt, and described it correctly; Codex
      (gpt-6-luna) described it correctly too, but how it opened the file does not show in the
      transcript (no tool item for it)
- [x] The Worktrees page reads pull requests from the links projection (opened, by branch, by
      hand); Open Work (Alt+W) opens `/work` (`make e2e` checks the key)
- [x] "Safe to delete" without a pull request (2026-11-30): nothing unsaved, no live session, and
      the branch on `origin` as its own branch (`WorktreeInfo.upstream`); one `isSafe` for both
      kinds, which now also refuses a worktree whose session may still write (`make e2e` pushes
      a branch and sees its row turn safe)
- [x] After a merge (2026-11-30): the merge dialog preselects a merge commit (or the first method
      the repo allows, read with `gh repo view`, and says why); once a session's pull requests
      are all merged or closed, Calin proposes deleting its worktrees and archiving it, each
      ticked only when safe, on the pull request's page, the session's page and the Worktrees
      page; Not now is remembered in the browser (`make e2e` merges #6 and acts on the offer).
- [x] Archived sessions (2026-11-30): `POST /sessions/{id}/archive` and `/unarchive` (paired-browser
      routes), a `session_archived` event, `Session::archived` (index schema 11); the list hides
      them unless **Show archived** (now a tab, below); an archived session takes no message and offers Unarchive
      (`make e2e` archives, lists, unarchives).
- [x] Worktrees inside their repo (2026-11-30): `<repo>/.worktrees/<title slug>-<session id>`,
      `/.worktrees/` added once to the repo's `info/exclude`; one path builder refuses anything
      but a plain name; a read-only checkout fails the attach with a message naming the folder.
      Worktrees made before stay in `sessions/<id>/work/` and keep working (listed, deleted,
      recreated where they were). `make e2e` checks every worktree's place and a clean
      `git status` in the repo.
- [x] Setup progress when a worktree is recreated (2026-11-30): still blocking, but the setup's
      output reaches its item live (`output` deltas, at most two a second), and a notice above
      the transcript names the repo, counts the time and shows the last lines; a failed setup
      keeps the notice with its log and Retry (`POST /sessions/{id}/repos/{rid}/setup`).
      `make e2e` watches one run, fail, and pass on Retry. A first attach's setup is not live yet.

## GitHub work (2026-11-29, spec `docs/specs/2026-11-29-github-work.md`)

- [x] Links: one projection ties sessions to issues and pull requests (started from, opened, by
      branch, by hand), rebuilt from the logs; `GET /links`, link and unlink routes; link chips on
      the session page
- [x] Work page: pull requests (Calin's or not), issues and CI runs across the catalog's GitHub
      repos with a repo filter, linked sessions on each row, and one issue or pull request in
      full (Markdown body and comments, checks with links, reviews, files); dry-run samples agree
      with each other
- [x] Actions, each a guarded route and a click: comment, close or reopen an issue, mark ready,
      ask for a review, re-run failed jobs, send failing CI to a linked or new session, start a
      session on a pull request's own branch (review or fix), and merge only through a
      confirmation that names the pull request and the method
- [x] Live state: one watcher reads pull requests and runs per repo outside shipping (linked
      sessions and what the Work page shows), with a board, back-off and a rate-limit pause; the
      interval in Settings; Refresh and "updated … ago" on the Work page; pull request state on
      session rows
- [x] One optional GitHub project: named in Settings, a Project tab by status, move an item,
      add an issue, auto-move on open and merge (off by default), the missing `project` scope
      explained with its command. Tested with a stand-in for `gh project` only: the owner's
      token has no `project` scope, so the JSON shapes are unverified.
- [x] Impact reports: a session with a built-in prompt and the repo read only, linked to the
      pull request as `impact`; its last text is the report, shown on the pull request's page
      and posted as a comment on a click; the mock writes a sample in dry run
- [x] Confirmed actions: merge, comment, close or reopen, mark ready, ask for a review, re-run,
      project moves, worktree and attachment deletion and workflow saving need a single-use
      token that only the web app's page gets (a paired browser in local mode, a browser
      session in public mode, never a device token or the agents' tool endpoint); a merge is
      bound to its head commit (`--match-head-commit`). Settings → This browser pairs another
      browser with a code. `make e2e` covers a script refused and a second browser pairing.
- [x] Linking by hand in the web app (session page and issue or pull request page), linked
      issues on session rows and the repo strip, CI runs read for repos that only have linked
      sessions, and open pull requests read with `--state=open` unless every state is shown
- [x] Quality pass on the GitHub screens: an item page with a header, one primary action, the
      others in a menu on a phone, and panels for description, checks, reviews, files, impact
      reports and comments; list rows that are one target; smaller web functions (complexity
      under 10). Every `gh` write command has a golden test of its arguments, checked against
      `gh --help` of gh 2.97.0; what GitHub answers to them is still unverified
- [x] Pull request card on session rows: one chip per row (count of the tree's pull requests,
      colored by the most urgent state) opens a card on hover, keyboard focus or click (a sheet on
      a phone) with each pull request's title, state, `owner/repo`, number and lines;
      `GET /sessions/{id}/pull-requests`; `gh pr list` asks for `additions,deletions` (`make e2e`
      covers the chip, the card and an entry leading to the Work page)
- [x] Pull request states in GitHub's colors (Primer's open, draft, done, closed; DESIGN.md
      "GitHub states"), each with its icon, from one component (`WorkState.tsx`)
      everywhere a state shows: the row chip and its card, the Work page's rows and pull request
      page, the repo strip and its popover, the Worktrees page
- [x] Issue states in GitHub's colors and icons from the same component: open (green,
      issue-opened), closed as completed (purple, issue-closed), closed as not planned (gray,
      skip); `Issue.state_reason` from `gh`'s `stateReason` (golden test of both read commands);
      a closed issue with no known reason reads as completed. Dry run has a not-planned sample (#5)
- [x] The row chip and its card also count the pull requests a session tree is linked to (by
      hand, by branch, for an impact report: what the Links panel shows), each once by repo and
      number: `Session.linked_pull_requests` from `Store::links`; the card marks them in the Links
      panel's words and says "State not read yet" until the watcher has listed one (`make e2e`
      links #5 by hand from the Links panel, sees the count go to 2 and back on unlink)
- [x] Paired-browser routes: the 12 routes that make an agent act (start, message, permission,
      question, resume, ship, automations, send CI, pull request and impact sessions)
      and both WebSockets are `Access::Paired`: in local mode only a paired browser, with no
      token and no dialog (the sockets take the key as a subprotocol); public mode unchanged.
      Closes a hole: any page on a loopback port could open the terminal socket. `make e2e`
      covers a script refused on three routes.

## First-use feedback (2026-11-30)

From a first try on a second machine (a Mac).

- [x] Terminal tab: the panel's code and xterm.js are fetched and parsed when the session page is
      idle, so a click goes straight to the socket; the empty terminal and "Starting a shell…"
      show at once (a loading frame outside the panel's chunk) and stay until the shell's first
      output, not the socket's opening, with a note when start-up files take over 1.5 s.
      Measured on Linux with bash, release build, 6 cold runs: click to prompt 211-274 ms
      before, 170-209 ms after; with a shell that takes 1.5 s to start, the indicator used to
      vanish at 150 ms over a blank terminal. `make e2e` has a timing budget (panel under 1.5 s,
      prompt under 4 s). Not checked on macOS: a zsh with heavy start-up files, and whether
      `poll(2)` on a pty (broken on some macOS versions) makes the output thread spin

- [x] Default permissions: a new session is Autonomous unless Settings → "Defaults for new
      sessions" → "Default permissions" says Ask or Accept edits
      (`Settings.default_permission_mode`, filled in as `autonomous` by the server). Applied in
      the one place a session is created (`create`) to every request that names no mode: the
      composer (its pill starts on the default each time and no longer remembers the last
      pick), pull request, impact and CI sessions, the API. Automations keep their saved mode,
      children their parent's. `make e2e` checks the pill's default and the Settings choice

- [x] Archived sessions in their own tab: **Sessions** and **Archived** (with a count) at the
      top of the session list, replacing the "Show archived" box; Order applies to both; the tab
      is remembered in the browser; each archived row has an **Unarchive** button (44 px on a
      phone, keyboard reachable); the session page keeps its own. Archive was already in the
      header of any session that is over (workspace spec, section 5). `make e2e` archives,
      finds the session under Archived, unarchives it from its row by keyboard and from its page

- [x] Home repo and repos from the web app (workspace spec, section 6): `calin home init`'s
      scaffold and scan moved from the CLI into `calin-core` (`home_init`), with `git init` in
      `calin-git`, so the CLI and the routes share one implementation. A folder picker
      (`GET /folders`, paired browsers only; Browse… beside Home repo, Scan roots and Clone
      root); **Set up a home repo** with a preview of what is written (`POST /home/preview`,
      `/home/init`); **Add repos from a folder** (`POST /home/scan`, `/home/repos`) that inserts
      entries into `repos.yaml` without touching the rest and adds the scan root; **Commit** of
      that file alone (`POST /home/commit`, a confirmed action). The home page says when no home
      repo is set. `make e2e` sets up a home repo in a temporary folder, adds two clones through
      the picker, commits and finds them in the Repos pill

- [x] Automatic pull of the home repo (workspace spec, section 8): `calin-git`'s `pull_home`
      (`git pull --rebase --autostash`, killed at a limit, never discards: a stopped rebase is
      aborted, an autostash that cannot be put back stays in the stash), a background task in the
      manager (at start, then every 5 minutes by the injected clock; never in dry run) that reloads
      the repo list and the workflows when `HEAD` moved, `Settings::home_pull`, `GET` and `POST
      /home/pull` (`SignedIn` and `Paired`), and Settings > Projects and repos showing the last pull
      time, the short hash, the last outcome, the next pull, the on/off choice and **Pull now**.
      Not covered by tests: a real remote over ssh with a passphrase or a credential helper

## Redesign: the new web app (2026-12-04)

The owner validated a new design (`docs/design/redesign/`). A new app is built in `apps/app`,
lot by lot, beside the old `apps/web`, which the binary served until the switch (below).

- [x] Shared client: the wire types, the REST and WebSocket clients and their test builders moved
      to `packages/client`, imported by both apps as `@calin/client/*`; `make gen` writes there
- [x] `apps/app` scaffold in `make check` (check, tests, build) and `make dev-app` (port 5174)
- [x] Design tokens as CSS variables, Inter and JetBrains Mono self-hosted, Material Symbols icons
      (outlined 400, bundled SVG paths, one map), base components with tests, `/dev/components`
- [x] The shell: desk layout (top bar, left panel, centre, right panel, status bar) and phone
      layout (top bar with Back, bottom bar), switched at 1024 px
- [x] An address for every view (`docs/guide.md`, section 12), one store for folds, hidden panels
      and open task tabs, a folder per screen under `src/features/` with a placeholder naming its lot
- [x] Current tasks on real data: `GET /sessions`, live through the socket, grouped (needs you,
      in progress, done, archived), archive and unarchive, the status bar's counts, today's cost
      and the 5-hour and 7-day use. Checked against `make dev-server` in a headless browser
- [x] GitHub page: pull requests and issues of every repo (table on a desk, foldable cards on a
      phone), preview drawer in the address (`?preview=`) with comments and Re-run CI, "Start a
      task" from an issue (`/new?text=`), an honest not-available-yet Deployments tab
- [x] Ship tool: Ready, Second review, Merge, Deploy as chips, the task's pull requests, one
      next action at a time with the reason when there is none, merge in order behind a dialog
      that names each pull request and head commit, then delete the worktrees and archive

- [x] Settings pages (projects, agents and roles, worktrees, behaviour, scheduled tasks,
      connectors, Doctor, usage, notifications, appearance, shortcuts) on `GET/PUT /settings` and
      the existing routes; one Save for the settings, a message when the browser is not paired
- [x] Shortcut table (`SHORTCUTS` in `app/keys.ts`): the handler, the tooltips and the Shortcuts
      page read it; a key without Ctrl or Alt never fires while typing
- [x] Search (`/search`, CTRL K): tasks, pull requests and issues from data the app already
      has, plus actions; arrow keys, Enter opens the result's address, Esc goes back

- [x] Current tasks on the team model: state from `Session.attention`, Pinned from
      `Session.pinned` (`POST /sessions/{id}/pin`, `/unpin`), a card beside each row with the
      repos, pull requests and editor buttons (phone: under the row)
- [x] New task (`/new`): one box, planner as tool, model and effort from `GET /runners` and the
      settings' defaults, the linked issue read only when its link is in the text, attachments,
      `?text=` fills and never starts
- [x] Archived tasks (`/archived`) with Unarchive; set-up (`/setup`: home repo, repos by scan,
      Doctor, repos read-only) shown in the desk's centre while no repo or tool is there

Known gaps of the new app:

- Doctor has no route of its own: its page and the status bar's warning count are built from
  `/health`, `/runners`, `/repos` and `/browser` (`features/settings/doctor.ts`); git, the
  terminal and GitHub projects are listed as "not checked yet" (`unreportedChecks`).
- Settings pages: connectors have no server side, so the page says so. Worktrees on disk are
  listed but not deleted from the new page; the retention numbers are stored and nothing acts on
  them. Scheduled tasks can be made on a schedule only (issue and pull request triggers are
  listed, not created). Keys cannot be changed yet.
- No light theme yet; every colour is a token so one can be added.
- The Zed and VS Code buttons of a task's card are greyed with their reason: the server has no
  route that opens an editor (`src/model/externalEditor.ts`).
- The set-up command and checks of a repo are shown read-only; no route edits them
  (`.calin/repos.yaml`). The "Setting up N worktrees" view of the prototype is not built: the server
  reports no worktree set-up progress except `POST .../setup` to run it again.
- A task's first pull request opened by the task has a state; a linked one has none stored.
- No deployment model on the server: the Deployed column, the Deploy step and the Deployments tab
  say "not available yet" (`src/model/deployments.ts`). No merge order either: Ship merges in the
  order the server lists the task's pull requests (`mergeOrder` in `features/ship/model.ts`).
- Ship asks a second review from a person already named on the pull requests, or typed: the
  server's `/reviewers` takes a login or `org/team` only, so no model or agent can be asked yet.

## The switch to the new app (2026-12-05)

- [x] The binary serves `apps/app` (`crates/calin-server/build.rs`); `make build` and `make e2e`
      build it. The Content-Security-Policy was checked against its build: no other origin, no
      inline script, no `eval`, no worker; `img-src` no longer takes `blob:`
- [x] Sign-in screen in public mode (`src/app/auth.ts`, `SignIn.tsx`), Sign out on the settings
      menu; favicon, manifest and icons; a `sw.js` that retires the old app's service worker
- [x] Pairing another browser (`/settings/browser`, This browser): a paired browser makes a
      pairing link `<origin>/pair#code=<code>` and sees it as an inline-SVG QR code
      (`qrcode-generator`), the link with Copy link, the code, and its expiry, with Make a new
      one; on a loopback origin it says a phone needs a tunnel. `/pair` takes the code out of the
      address as it opens and pairs only on a button press; a browser that is not paired types a
      code on the same Settings page, and every not-paired refusal links there.
      `POST /browser/codes` is `Access::Paired` in the route list. `make e2e` pairs a stranger
      through the link
- [x] Authorised devices (2026-12-05, GitHub work spec, section 7.2): `GET /browsers` and
      `DELETE /browsers/{id}` (`Access::Paired`, revoking needs the app's own origin) list and
      unpair the paired browsers. `browsers.json` now keeps how each paired, its user agent and
      when it was last seen (optional fields: an older file loads). A revoked browser is refused at
      once, its pairing codes end and its open sockets close; it may revoke itself (its cookie is
      cleared); the only paired browser cannot be revoked, so no browser ever pairs again with no
      code. Settings → This browser lists them (or, with sign-in, the signed-in browsers and device
      tokens, and makes a token) with a revoke button and a confirmation. `make e2e` revokes the
      browser paired with the link and a device token
- [x] Push notifications open `/tasks/{id}` (was the old app's `/s/{id}`). A browser subscribed
      from the old app loses its worker at the switch, so its notifications stop; the server drops
      its subscription once the push service refuses it
- [x] The socket client keeps the replay a resync asks for (the server sends it before
      `subscribed`): opening an agent from the graph showed "Reading the conversation…" for good
- [x] `make e2e` drives the new app: tasks, permissions, questions, changes and a line comment,
      the editor and its conflict, a terminal, GitHub and its preview, Ship up to the merge dialog,
      pin, archive, settings, search, Back and Forward, the paired-browser guards, phone passes,
      then sign-in in public mode
- [x] The old app (`apps/web`) and the old `DESIGN.md` are removed: `docs/design/redesign/` is
      the source of truth. Of its 1782 tests, 5 moved with what they test (the sign-in address to
      `packages/client`, the manifest checks to `apps/app`) and 1777 went with its screens
- Not in the new app, though the server has the routes (no design yet): stopping or
  interrupting a task; subscribing a browser to push notifications; opening a task's pull requests by hand (the
  Ship tool says "from Changes", which has no such action); attaching a repo to a task;
  registering or removing a repo by path; deleting a scheduled task and its run history;
  recreating a deleted worktree and re-running a set-up; closing an issue; sending failing CI to
  an agent; the timeline; workflows and their editor; impact reports; the GitHub project board;
  linking issues and pull requests by hand; deleting an attachment; the light theme

## Private network mode (2026-12-05, spec `docs/specs/2026-12-05-private-network.md`)

- [x] `CALIN_PRIVATE_URLS` names the trusted private origins (a tailnet address and its MagicDNS
      name; `https` ones accepted for a later local TLS proxy). Calin also listens on each `http`
      address entry, which must be in `100.64.0.0/10` or `fd7a:115c:a1e0::/48` (or loopback, for
      tests); a LAN, public or unspecified address stops the start. An address on no interface yet
      is retried (5 s, then 30 s) while loopback serves. Not with `CALIN_PUBLIC_URL`
- [x] Through a private origin (the private listener, or that Host on loopback), the guard wants
      the exact Host and, for writes and sockets, the exact Origin; every `/api` route and both
      sockets need a paired browser except `GET /browser` and `POST /browser/pair`; no browser is
      ever the first there; wrong codes are limited per peer address (10 per 10 minutes); the tool
      endpoint never answers; the cookie gets `Secure` over `https`; CSP names that origin's socket
- [x] After two security reviews: the private listener answers tailnet and loopback peers only
      (a LAN neighbour routing the address here is refused); in this mode a forwarded request on
      loopback that names no private origin is refused (a local TLS proxy cannot open local
      mode's rules); tailnet IPv6 peers are rate-limited one by one, not per /64
- [x] `Health.private_network` (origins, and whether each address listens) and
      `BrowserStatus.private_origin`, both optional
- [x] The app: an unpaired browser through a private origin gets a pairing screen in place of the
      app (prefilled from a pairing link); Settings → This browser makes links to the private
      origin, with a choice when there are several; Doctor has a Network check that warns while an
      address is not listening
- [x] Tests: the route list walked through a private origin, unpaired and paired; the first-browser
      rule; the Host and Origin matrix of the private listener; a real listener on `127.0.0.2` with
      both sockets; `make e2e` pairs a phone through `127.0.0.2` with a link made on loopback
- Not checked: a real Headscale network, a real phone over it, macOS, and an address that
  disappears and comes back while Calin runs (the socket is expected to survive; not verified)

## Team model for the redesign (2026-12-04)

The server side of the validated redesign (`docs/design/redesign/`): a task is a team of agents.

- [x] Why a session waits: `Session.attention` (question, permission, limit, error, review,
      working, done, stopped), from the index (the newest waiting reason, open questions and
      permission requests); a root session covers its team, and a child's change re-announces
      its root on the sessions topic (index schema 12)
- [x] Pin: `Session.pinned`, `POST /sessions/{id}/pin` and `/unpin`, a `session_pinned` event
      (index schema 13); pinning and archiving are announced on the sessions topic at once
- [x] Effort per agent (low, medium, high, xhigh): `CreateSessionRequest.effort`,
      `Settings.default_efforts` by runner, `dispatch`'s `effort`, `Session.effort` and
      `Agent.effort`, `PUT /sessions/{id}/effort` and an `effort_changed` event (index schema
      14). Claude Code gets `--effort` (per process, checked in `claude --help` 2.1.333), so a
      change restarts the lead on its conversation before its next turn; Codex gets `effort` on
      every `turn/start` (its 0.172.0 schema: "for this turn and subsequent turns"). Not tried
      against the real CLIs yet: only argument and protocol tests
- [x] Roles: `Settings.roles` (name, runner, model, effort, instructions), seeded with planner,
      coder, reviewer and tester; a new lead is the planner unless `CreateSessionRequest.role`
      names another; `dispatch` takes `role`; instructions go into the system prompt;
      `Session.role` and `Agent.team_role` (index schema 15). `Agent.role` keeps meaning
      `lead` or a subagent type, because the lead is found by it in the code, the logs and
      `make e2e`
- [x] Messages between siblings and question links: `send_message` reaches any session of the
      same tree by id, and takes `question` (`MessageKind::Question`); the graph has
      `EdgeKind::Question` and per agent node `message_count` and `tool_call_count`; the mock
      plays `demo: question`
- [x] Steps set by the planner: the `set_steps` tool (root sessions only), a `steps_set` event,
      `SessionDetail.steps` with each step's start, finish and time spent, kept per title
      (index schema 16); the mock plays `demo: steps`
- [x] Team summary: `GET /sessions/{id}/team` lists every session of the tree with its lead
      (agent id, name, role, runner, model, effort, own state, message count, cost, tokens),
      the root first
- [x] [Context compaction](specs/2026-12-15-context-compaction.md) suggestions for the root
      planner. Settings → Agents controls the threshold, which defaults to 25%.
- [x] Permission for the session: `PermissionDecision::AllowSession`; Calin allows later requests
      of the same tool name in that session by policy (index schema 17), and tells the CLI
      `allow` one call at a time instead of using Claude Code's or Codex's own session rules, so
      every call stays recorded; it never covers a file outside the session's repos, a path
      under `.git`, or a request to widen the agent's rights (`ToolAccess::Escalation`)
- [x] Security review of the branch: `PUT /settings` and `PUT /sessions/{id}/title` are now
      paired-browser routes (the roles' instructions reach every new agent's system prompt)
- [x] Small routes for the settings pages: `PUT /sessions/{id}/title` (a `session_renamed`
      event); `POST /sessions/{id}/resume` takes an optional runner and model and also resumes a
      failed or stopped session; `Settings.worktree_retention` (keep the last N finished,
      reclaim idle after N days, delete archived after N days; 0 = no limit) is stored and
      validated only, no job reclaims anything
- [ ] Editing a repo's set-up command and checks from the app: not done. They live in the home
      repo's `.calin/repos.yaml`, a file the user writes by hand, and they are shell commands
      Calin runs: it needs a decision on where an edit goes (the file, or a machine-local
      override) and a confirmed action

## The switch to the Go server (2026-12-29, spec `docs/specs/2026-12-28-go-server.md`)

Entries above this one name the crates of the Rust server; each became the package of the same name
under `server/internal/`.

- [x] The Go server in `server/` replaces the Rust one, which is deleted with its toolchain. It
      serves `~/.calin` on `127.0.0.1:4680`
- [x] `make check`, `build`, `gen`, `fmt`, `e2e`, `load` and `dev-server` use Go; the binary is
      `target/go/calin`; `make dev-server` keeps its data in `target/dev-home`
- [x] `calin import` and `CALIN_INSTANCE` are gone. Tasks already imported stay read-only
- [ ] Recording a new Codex fixture and rewriting `*.expected.jsonl`: both were Rust tools and have no
      Go version yet (`fixtures/README.md`)
- [ ] The architecture diagram (`docs/specs/diagrams/calin-architecture.*`) still names Rust

## Where the design spec and the code differ

Found while writing the user guide (2026-11-28). The code is the truth; the design spec has not
been edited for these.

- The agent's working directory is the first attached repo. The spec says it is the home repo;
  in practice the web form puts the home repo first, edited in place.
- `dispatch` takes a title, a brief and repos. The spec also gives it a budget; only a workflow
  has one.
- An agent can attach a repo as `write` or `read`, not `live`.
- Device tokens exist, but the desktop app and a `calin` client CLI that would use them do not.
- Described in the spec and not built: reclaiming idle worktrees, a review note on a line sent to
  the agent, and the view of sessions that overlap on a repo or file.

## What is left

Everything in the original plan is on `main` except:

- the desktop app (M5), which needs system packages installed with root;
- checks against the real world: pull requests and issues on GitHub, sign-in with a real
  provider and domain, an install on a real server, the app and notifications on a real phone;
- the polish items listed under each milestone above.

## Decisions since the spec

- 2026-11-26: Solid 2.0 is the current stable line and is what the scaffold installs.
- 2026-11-26: Sign-in will be OpenID Connect (Auth0 or another provider) rather than passkeys.
- 2026-11-26: The home repo does not exist yet. It will hold the repo list and workflows, and a
  script that links its skills and instructions into the host's global Claude configuration.
- 2026-12-15: Calin defaults to 16,000 Bash characters and 10,000 MCP tokens for Claude Code.
  Existing limits take precedence. Usage compares saved results with both sizes in bytes
  and counts successful reads of tracked files (`docs/specs/2026-12-15-tool-output.md`).
- 2026-12-30: Calin no longer ships. The `ship` workflow node, the `shipping` status, the routes that
  opened and refreshed pull requests, and the pull request a session recorded are gone: agents open
  pull requests with `gh`, and Calin links them (`docs/specs/2026-11-29-github-work.md`, section 1).
  The milestones above still tell how shipping was built.
- 2026-12-30: `done` means that a session was archived or that a task's pull requests were merged
  (`docs/specs/2026-11-29-workspace.md`, section 10). The index is rebuilt at the first start.
