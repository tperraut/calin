# AGENTS.md: working in this repository

Calin is a self-hosted orchestrator for coding agents. One Rust server runs agent CLIs in git
worktrees, records everything they do as an append-only event log, and serves a SolidJS web app
that shows sessions live. A session can span several repositories.

Read `docs/specs/2026-11-26-calin-design.md` before changing behavior. `docs/status.md` says which
milestone is in progress and what is done.

## Commands

Everything goes through `make`, which puts the toolchains on `PATH` itself. Do not call `cargo`,
`vp` or `bun` from a bare shell and assume they resolve.

| Command | What it does |
| --- | --- |
| `make check` | The validation gate: Rust format, clippy, tests, generated-type drift, shared client check and tests, then check, tests and build of the web app |
| `make ci` | `make check` without the web app build: what the CI workflow runs |
| `make gen` | Regenerate `packages/client/src/gen/` from `crates/calin-proto` |
| `make fmt` | Format Rust and web code |
| `make dev-server` | Server with the mock runner on `127.0.0.1:4680` |
| `make dev-app` | The web app's dev server on port 5174, proxying `/api` to the server |
| `make build` | Web app (`apps/app`), then the release binary that embeds it, `target/release/calin`. The web build runs only when a file it reads is newer than `apps/app/dist/index.html` |
| `make e2e` | Drives the built binary in a headless browser: the mock runner in local mode, then sign-in in public mode against a stand-in provider, then private network mode on `[::1]`. Exit 2 means no browser was found, which is not a pass. |
| `make go-check` | The gate of the Go port in `server/`: gofmt, vet, staticcheck, exhaustive and sum-type linters, race-enabled tests, and its TypeScript types against `packages/client/src/gen/`. Not part of `make check` yet. `make go-fmt` formats, `make go-build` builds |
| `make go-gen` | Regenerate the JSON codec of the Go wire types after a change in `server/internal/proto`; `make go-samples` asks serde again for the answers its tests compare with, and plays `server/internal/core/manager/testdata/scripts.json` on the Rust session manager again for the logs the Go one must leave |

`make check` must pass before any commit. If you need a narrower loop, run the underlying command
with the same `PATH` the Makefile exports.

## CI

`.github/workflows/ci.yml` runs `make ci` (lint and tests, no build and no browser) on every push to
`main` and every pull request. It installs Rust and Vite+ the way `make setup` does, so the gate
has one definition, in the Makefile. Change a check there, not in the workflow.

## Merging pull requests

A pull request of this repository is merged with rebase only: `gh pr merge --rebase`, or Rebase
in Calin's merge dialog. Never squash it and never make a merge commit, so each commit of the
branch lands on `main` as it is. Since every commit reaches `main`, each one carries a message in
the style of `git log`.

## Layout

| Path | What lives there | Rules |
| --- | --- | --- |
| `crates/calin-proto` | Every type that crosses the network: REST bodies, WebSocket frames, events | The single source of truth. Change a shape here first, run `make gen`, then use it. Never edit `packages/client/src/gen/` by hand. New fields on existing types are optional so old logs still parse. |
| `crates/calin-core` | Sessions, the store (SQLite index + NDJSON logs), the event bus, the session manager | No HTTP and no process spawning here. The log is the source of truth; the index must be rebuildable from it. |
| `crates/calin-git` | Everything that runs `git` or touches a checkout: worktrees, changes, diffs, directory listings, file reads and writes | A blocking library: callers use `spawn_blocking`. Shells out to the `git` CLI. Every path from outside goes through its one path-safety function. Deletes a branch only through `delete_session_branch` (compare-and-delete, at the commit the user confirmed). |
| `crates/calin-term` | Pseudo-terminals for the built-in terminal, and the `ps` process table reader (`processes`) the server's memory reading shares | No HTTP here; the server bridges a terminal to its socket. |
| `crates/calin-workflow` | Workflow files: parsing, validation, templates and the engine | Pure: no I/O, no other crate of this workspace. Its rules are `docs/specs/2026-11-27-workflows.md`; change the spec first. |
| `crates/calin-auth` | Sign-in with OpenID Connect, sessions, device tokens | The most security-sensitive code here. No web framework, no other crate of this workspace. Prefer refusing to guessing; every refusal has a test; no secret in any `Debug` or log. Its rules are `docs/specs/2026-11-27-remote-access.md`. |
| `crates/calin-push` | Web Push: VAPID keys, subscriptions, encryption, sending | Crypto from `ring` only. An endpoint is a capability URL: log its host, never the URL. |
| `crates/calin-install` | Renders and checks a server installation | Never changes the machine: it renders files and commands, and runs read-only probes. Rendered files have golden tests. |
| `crates/calin-agents` | The runner interface and its implementations (`mock`, `claude`, `codex`) | Nothing runner-specific leaks past the interface. Every runner emits `calin_proto::EventBody` only. A runner is tested against recorded fixtures in `fixtures/`. |
| `crates/calin-server` | axum routes, the WebSocket, static assets | Routes live under `/api/v1` and match the table in `calin-proto/src/api.rs` exactly. Handlers stay thin and call `calin-core`. |
| `crates/calin-cli` | The `calin` binary | Argument parsing and wiring only. |
| `crates/calin-testkit` | Helpers that tests of several crates share, such as whether a process is still alive | A dev-dependency only. Works on Linux and macOS alike: no `/proc` without a fallback. |
| `server` | The Go port of the server (`docs/specs/2026-12-28-go-server.md`), one package per crate under `internal/`. `internal/proto` mirrors `crates/calin-proto`, `internal/git` mirrors `crates/calin-git`. `internal/process` runs every child process. `porting/*.tsv` maps each Rust test to its Go test | The Rust code is still the source of truth: change a shape there first. Never edit `codec_gen.go` by hand. `server/RUST_COMMIT` names the commit the port follows. |
| `packages/client` | The wire types (`src/gen/`), the REST and WebSocket clients (`src/api/`) and their test builders (`src/testing/`), imported by the web app as `@calin/client/*` | No UI code and no app state. The app imports it through a path alias; it is never built on its own. |
| `apps/app` | The SolidJS app the binary serves (`docs/design/redesign/` is its source of truth) | See "Web app" below. Each screen lives in its own folder under `src/features/`; see `docs/guide.md` for its addresses. |
| `e2e` | Browser end-to-end scenarios and their harness | Runs against the real binary in dry run. A change to a user-visible flow updates its scenario in the same commit. |
| `docs/specs` | Dated design specs and diagrams | A feature that changes behavior starts or updates a spec. |
| `fixtures` | Recorded agent transcripts | Never edited by hand; re-record instead. |

## Invariants

- **Events are append-only.** An event that was written is never changed or removed. `seq` starts
  at 1 and increases by one per event within a session, with no gaps.
- **Log first.** An event is appended to the session's log before it is indexed or sent to any
  client. A client never sees an event that a restart would lose.
- **Replay is exact.** Subscribing with `after_seq = n` delivers every event with `seq > n` once,
  in order, then live events. No duplicates and no gaps across the replay-to-live switch.
- **Zero configuration.** Every setting has a working default. Opt-in behavior hides behind a
  `CALIN_*` environment variable, documented in the README the same commit it is added.
- **Dry run always works.** `CALIN_DRY_RUN=1` runs every agent on the mock runner with no login
  and no network. Tests and end-to-end checks rely on it.
- **Nothing merges on its own.** No code path merges, force-pushes or deletes a user's branch.
  The one exception to merging is a merge the user clicks on a pull request page and confirms in a dialog
  that names the pull request and the method; it never deletes the branch. No automation,
  workflow, poller or agent tool may reach it: it is a confirmed action.
- **A branch is deleted only when merged, and only by a click.** Calin deletes a branch only as
  a confirmed action the user clicks, only a branch Calin created for a session, and only when
  that branch is merged. No automation, workflow, poller, retention rule or agent tool may reach
  it (`docs/specs/2026-11-29-workspace.md`, section 2, "Cleaning up merged work").
- **Confirmed actions need the web app's page.** A route that merges, posts as the user, closes,
  re-runs, deletes or commits for the user is `Access::Confirmed` in the route list: it redeems a
  single-use token bound to exactly what it does, which only a paired browser (local mode) or a
  browser session (public mode) can get (`docs/specs/2026-11-29-github-work.md`, section 7).
- **Routes that make an agent act need a paired browser.** Starting a session, sending a message,
  answering a permission request or a question, resuming, shipping, and starting or scheduling
  an automation are `Access::Paired`, and so are both WebSockets: in local mode only a paired
  browser gets through, with no token and no dialog (same spec, section 7.1). Server-side starts
  call the manager, not HTTP.
- **Every route is guarded.** In public mode every `/api` route and both WebSocket upgrades need
  a session or a device token. Routes are registered through the one list the guard test walks;
  never add a route beside it.
- **No OpenSSL, no C++ toolchain.** TLS is rustls on `ring`. A dependency that needs OpenSSL,
  `aws-lc`, CMake or a C++ compiler does not go in.

## Rust

- Edition 2024, `unsafe` is forbidden, clippy warnings are errors.
- Errors: `thiserror` enums in libraries, `anyhow` only in the binary. No `unwrap`/`expect`
  outside tests, except on invariants explained in a comment.
- Async is tokio. Blocking work (SQLite, git, file walks) goes through `spawn_blocking` or a
  dedicated thread; never block the runtime.
- Tests sit next to the code they cover. Anything touching disk uses `tempfile`; never the real
  `~/.calin`. The data directory always comes from one resolver that honors `CALIN_HOME`.

## Web app

- **This is Solid 2**, not Solid 1.x: `solid-js@2`, `@solidjs/web`, `@solidjs/vite-plugin`. Much
  of what models remember is the 1.x API. Before using a Solid API, confirm it exists in the
  installed package's types and docs under `apps/app/node_modules/`.
- Solid is not React. Components run once. Do not destructure props, do not early-return on
  reactive state, read signals where the value is used, and use Solid's control-flow components
  for conditionals and lists.
- Vite+ is the toolchain: `vp dev`, `vp build`, `vp check`, `vp test`. Test imports come from
  `vite-plus/test`. Configuration lives in `vite.config.ts`; there is no separate Vitest, ESLint
  or Prettier configuration.
- Bun is the package manager, through `vp install` / `vp add`. Add a dependency only when the
  task needs it, and check that it supports Solid 2 before adding it.
- Wire types are imported from `@calin/client/gen/`. Never restate one by hand.
- All server state arrives over REST and the one event WebSocket. Each open terminal has its own
  socket. Both kinds are opened only from `@calin/client/api/`; components do not call `fetch` or open
  sockets themselves.
- Look and behaviour come from `docs/design/redesign/` (its README and the two prototypes): the
  colours are tokens in `src/styles/tokens.css`, the icons Material Symbols through `src/ui/Icon`.
- Every screen works at desk width and at 390 px; below 1024 px the phone layout applies. Touch
  targets are at least 44 px on a phone (`min-h-11`), paddings and margins multiples of 4 px, and
  a phone page never scrolls sideways. The app has the dark theme only.

## Comments and prose

Write a comment only when the code cannot say it: a link to a spec section or another external
reference, behavior forced by a dependency or platform, or a one-line note on a very specific case.
Never narrate the code. Cite the spec section rather than restating it. Commit messages lead with
what changed.

## Related documents

- `docs/specs/2026-11-26-calin-design.md`: the design, with diagrams in `docs/specs/diagrams/`.
- `docs/specs/2026-11-27-workflows.md`: workflow files, the engine, and how a run moves a session.
- `docs/specs/2026-11-27-remote-access.md`: public mode, sign-in, device tokens, install, push, desktop.
- `docs/specs/2026-12-05-private-network.md`: private network mode, Calin reached over a tailnet by
  paired browsers.
- `docs/specs/2026-12-15-lead-orchestration.md`: roles, the lead's team and how it chooses runners,
  models and effort for its children.
- `docs/specs/2026-12-15-tool-output.md`: the limits on tool output Claude agents run with, and the
  `tool_output_measured` event.
- `docs/status.md`: milestone progress.
- `crates/calin-proto/src/api.rs`: the REST route table.
- `crates/calin-proto/src/ws.rs`: the WebSocket protocol.
- `crates/calin-proto/src/terminal.rs`: the terminal socket.
