# AGENTS.md: working in this repository

Calin is a self-hosted orchestrator for coding agents. One Go server runs agent CLIs in git
worktrees, records everything they do as an append-only event log, and serves a SolidJS web app
that shows sessions live. A session can span several repositories.

Read `docs/specs/2026-11-26-calin-design.md` before changing behavior. `docs/status.md` says which
milestone is in progress and what is done.

## Commands

Everything goes through `make`, which puts the toolchains on `PATH` itself. Do not call `go`,
`vp` or `bun` from a bare shell and assume they resolve to the right version.

| Command | What it does |
| --- | --- |
| `make check` | The validation gate: gofmt, vet, staticcheck, the exhaustive and sum-type linters and the race-enabled tests of the server, generated-type drift, shared client check and tests, then check, tests and build of the web app, and the release script's tests. `make check-server`, `check-client`, `check-app` and `check-release` run one part |
| `make ci` | `make check` without the web app build: what the CI workflow runs |
| `make gen` | Regenerate the JSON codec (`codec_gen.go`) and `packages/client/src/gen/` from `server/internal/proto` |
| `make samples` | Record again the answers the wire type and session manager tests compare with (`testdata/`). Read the diff: each line is a change of behaviour |
| `make fmt` | Format Go and web code |
| `make dev-server` | Server with the mock runner on `127.0.0.1:4680`, its data in `target/dev-home` |
| `make dev-app` | The web app's dev server on port 5174, proxying `/api` to the server |
| `make build` | Web app (`apps/app`), then the binary that embeds it, `target/go/calin`, whose version is `dev`. The web build runs only when a file it reads is newer than `apps/app/dist/index.html` |
| `make release-build VERSION=1.2.3` | The binary a release holds for this system, `target/release/calin-<os>-<arch>`, then a check that it starts, tells its version and serves the web app. On Linux it is static and needs glibc's static library (`libc6-dev` on Debian and Ubuntu, `glibc-static` on Fedora) |
| `make e2e` | `make -j4 e2e` is faster: its four scripts are independent. Drives the built binary in a headless browser: the mock runner in local mode, then sign-in in public mode against a stand-in provider, then private network mode on `[::1]`, then an update of Calin from a stand-in for GitHub, on copies of the binary. Exit 2 means no browser was found, which is not a pass. |
| `make load` | Measures the server with ten mock agents (`e2e/load/README.md`) |

`make check` must pass before any commit. If you need a narrower loop, run the underlying command
with the same `PATH` and `GOFLAGS` the Makefile exports: without `GOFLAGS`, each worktree adds its own
copy of the compiled code to the Go build cache.

## CI and releases

`.github/workflows/ci.yml` runs `make ci` (lint and tests, no browser) on every push to `main` and
every pull request. The runner's own Go downloads the version `server/go.mod` names, as on a
developer's machine. The gate has one definition, in the Makefile. Change a check there, not in the
workflow.

On `main` the same run also releases (`docs/specs/2026-12-30-releases-and-updates.md`). The commit
messages decide the version and are its notes: `feat`, `fix`, `perf` and `!` or a `BREAKING CHANGE:`
footer make a release, the other types do not. `CHANGELOG.md` is written by the release: never edit
it by hand. The logic is in `scripts/release.sh`, tested by `make check-release`; the workflow only
calls it. A pull request never builds the release binaries: a build that breaks shows on `main`, where
it publishes nothing.

## Merging pull requests

Merge a pull request with a merge commit: `gh pr merge --merge`, or Merge commit in Calin's merge
dialog. It keeps each commit's ID, so merging one long-lived branch into another again brings no
false conflict. Do not squash: the release reads its version and notes from the commits, so each one
carries a message in the style of `git log`.

## Layout

| Path | What lives there | Rules |
| --- | --- | --- |
| `server/cmd/calin` | The `calin` binary | Argument parsing and wiring only. |
| `server/internal/proto` | Every type that crosses the network: REST bodies, WebSocket frames, events | The single source of truth. Change a shape here first, run `make gen`, then use it. Never edit `codec_gen.go` or `packages/client/src/gen/` by hand. New fields on existing types are optional so old logs still parse. |
| `server/internal/core` | Sessions, the store (`store`: SQLite index + NDJSON logs, event feeds), the session manager (`manager`), repos, worktrees, automations, settings | No HTTP and no process spawning here. The log is the source of truth; the index must be rebuildable from it. |
| `server/internal/git` | Everything that runs `git` or `gh`, or touches a checkout: worktrees, changes, diffs, directory listings, file reads and writes | Shells out to the CLIs. Every path from outside goes through its one path-safety check (`path.go`). Deletes a branch only through `DeleteSessionBranch` (compare-and-delete, at the commit the user confirmed). |
| `server/internal/process` | Starts child processes, each leading its own process group, reads their output and kills what they leave | Every child process goes through it: no package waits on a program by itself. |
| `server/internal/containers` | Lists the containers agents labelled with their session and removes one, through `podman` and `docker` | Its rules are `docs/specs/2026-11-29-workspace.md`, section 2, "Containers of a task". Never passes a flag that deletes volumes. Only the confirmed clean-up reaches `Remove`. No test runs the real engine. |
| `server/internal/term` | Pseudo-terminals for the built-in terminal, and the process table reader (`processes.go`) the server's memory reading shares | No HTTP here; the server bridges a terminal to its socket. |
| `server/internal/workflow` | Workflow files: parsing, validation, templates and the engine | Pure: no I/O, no other package of this module. Its rules are `docs/specs/2026-11-27-workflows.md`; change the spec first. |
| `server/internal/auth` | Sign-in with OpenID Connect, sessions, device tokens, paired browsers | The most security-sensitive code here. No web framework. Prefer refusing to guessing; every refusal has a test; no secret in any log (`internal/secret` hides it when printed). Its rules are `docs/specs/2026-11-27-remote-access.md`. |
| `server/internal/push` | Web Push: VAPID keys, subscriptions, encryption, sending | Crypto from the standard library only. An endpoint is a capability URL: log its host, never the URL. |
| `server/internal/install` | Renders and checks a server installation | Never changes the machine: it renders files and commands, and runs read-only probes. Rendered files have golden tests. |
| `server/internal/update` | Finds new releases, replaces the running binary and goes back when the new one does not start | Its rules are `docs/specs/2026-12-30-releases-and-updates.md`, sections 4 and 5. It replaces a running executable: refuse rather than guess, and every refusal has a test. Only the confirmed route reaches `Apply`. |
| `server/internal/agents` | The runner interface and its implementations (`mock`, `claude`, `codex`) | Nothing runner-specific leaks past the interface. Every runner emits the event bodies of `internal/proto` only. A runner is tested against recorded fixtures in `fixtures/`. |
| `server/internal/server` | HTTP routes, the WebSocket, the tool endpoint, static assets | Routes live under `/api/v1` and match the table in `internal/proto/api.go` exactly. Handlers stay thin and call `internal/core`. |
| `server/internal/outbound`, `secret`, `files`, `text` | Shared helpers: HTTP requests to other servers, values that must not be printed, path resolution and folder removal, text for people | Look here before writing a helper. |
| `server/internal/testkit` | Helpers that tests of several packages share: whether a process is still alive, what a test left running, a sign-in provider, GitHub's releases | Only tests and the stand-ins in `server/tools` import it. Works on Linux and macOS alike: no `/proc` without a fallback. |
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
  re-runs, deletes or commits for the user, or updates Calin itself is `confirmed` in the route list: it redeems a
  single-use token bound to exactly what it does, which only a paired browser (local mode) or a
  browser session (public mode) can get (`docs/specs/2026-11-29-github-work.md`, section 7).
- **Routes that make an agent act need a paired browser.** Starting a session, sending a message,
  answering a permission request or a question, resuming, and starting or scheduling
  an automation are `paired`, and so are both WebSockets: in local mode only a paired
  browser gets through, with no token and no dialog (same spec, section 7.1). Server-side starts
  call the manager, not HTTP.
- **Every route is guarded.** In public mode every `/api` route and both WebSocket upgrades need
  a session or a device token. Routes are registered through the one list the guard test walks;
  never add a route beside it.
- **No OpenSSL, no C++ toolchain.** TLS and cryptography are Go's own (`crypto/...`). The only C is
  SQLite, so a C compiler is needed. A dependency that needs OpenSSL, CMake or a C++ compiler does
  not go in.

## Go

- The version is the one in `server/go.mod`. The standard library comes first: a new dependency
  needs a reason in the pull request.
- Errors are returned, wrapped with `%w` when the caller may look inside, and carry a kind
  (`core.ErrorKind`) where a route turns them into a status. `panic` is for a broken invariant only.
- Every goroutine has an owner that waits for it to end, and a way to be told to stop: a context,
  or a channel its owner closes. The tests of a package that starts goroutines or processes run
  through `testkit.Main`, which fails when one is left.
- A read follows the caller's context. A call that changes a repo or a file runs to its end when the
  caller leaves (`context.WithoutCancel`), with its own time limit.
- A closed set of types is an interface marked `//sumtype:decl`, an enum a named type with
  constants: the linters fail a `switch` that misses a case. Do not silence them with a `default`.
- Tests sit next to the code they cover and run with `-race`. Anything touching disk uses
  `t.TempDir()`; never the real `~/.calin`. The data directory always comes from one resolver that
  honors `CALIN_HOME` (`core.ResolveHome`).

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
- `docs/specs/2026-12-30-releases-and-updates.md`: how a release is made, and how Calin updates itself.
- `docs/specs/2026-12-28-go-server.md`: how the server was ported from Rust, and where Go
  breaks silently (section 2).
- `server/internal/proto/api.go`: the REST route table.
- `server/internal/proto/ws.go`: the WebSocket protocol.
- `server/internal/proto/terminal.go`: the terminal socket.
