# Calin

A self-hosted orchestrator for coding agents. One small server runs Claude Code or Codex in git
worktrees, records what they do, and shows it live in a web app that also works on a phone.

**Status: an early MVP that changes fast.** Inspired by [cezar](https://github.com/open-mercato/cezar).

A planner agent gives the work out to child agents, and you see who talks to whom:

![A task's agent graph: a planner with two child agents and the messages between them, next to the task's steps, to-do list, pull requests, issue and artifacts](docs/screenshots/flow.png)

## What it does

- **Tasks, not chats.** Describe the work; a planner agent gives it out to coder, reviewer and
  tester agents. You see who started whom, and each one's cost.
- **It calls you only when needed.** A task that needs an answer or a permission moves to
  "Needs you"; finished work moves to "To review".
- **Several repos in one task.** Each repo gets its own worktree; you review every change in one
  place, and the pull requests the agents open show on the task.
- **The workbench is built in.** Diff, editor, terminal and search are part of the app.
- **GitHub work in one table.** Your issues, pull requests and deployments across repos; start a
  task from an issue.

One task can change several repos, and you review every diff in one place before the pull requests:

![The Changes tool: the files changed in the api and web repos, and the diff of one of them](docs/screenshots/changes.png)

Edit a file without leaving the task:

![The built-in editor with a Rust file open in the task's worktree](docs/screenshots/editor.png)

Run commands in the task's worktree:

![The built-in terminal showing git log, git show and the contents of two files](docs/screenshots/terminal.png)

It works on a phone too:

<img src="docs/screenshots/phone.png" alt="A task's agent graph on a phone" width="280">

## Install

Each [release](https://github.com/tperraut/calin/releases/latest) holds one file per system. It is
the program itself: there is nothing to unpack. You also need `git`, and `claude` or `codex` signed
in; `gh` signed in is needed for GitHub.

**Mac with Apple silicon, macOS 13 or newer**

```sh
mkdir -p ~/.local/bin
curl -fL -o ~/.local/bin/calin https://github.com/tperraut/calin/releases/latest/download/calin-darwin-arm64
chmod +x ~/.local/bin/calin
~/.local/bin/calin serve
```

**Linux on x86-64, any distribution**

```sh
mkdir -p ~/.local/bin
curl -fL -o ~/.local/bin/calin https://github.com/tperraut/calin/releases/latest/download/calin-linux-amd64
chmod +x ~/.local/bin/calin
~/.local/bin/calin serve
```

Open <http://127.0.0.1:4680>. Calin runs as long as that terminal stays open; Ctrl+C stops it. To
look around with simulated agents, start it with `CALIN_DRY_RUN=1` in front.

To type only `calin serve`, `~/.local/bin` must be on your `PATH`. On a Mac it is not by default:

```sh
echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.zshrc    # then open a new terminal
```

**Update.** When a new version is out, an icon with a green dot shows in the status bar: click it and
confirm. Calin installs the new version and restarts, which stops the tasks that run. Keep the file
in a folder you can write to, such as `~/.local/bin`, or Calin cannot replace it.
[More in the guide](docs/guide.md#updates)

**On a Mac, download with `curl`, not a browser.** Apple has not checked the program (it is not
notarized), so macOS blocks a copy downloaded with a browser. To allow that copy, run it once, then
open System Settings > Privacy & Security, scroll down to Security and click **Open Anyway**. The
button is there for about an hour
([Apple's steps](https://support.apple.com/guide/mac-help/open-a-mac-app-from-an-unknown-developer-mh40616/mac)).

## Build from source

You need git, curl, a C compiler and [Go](https://go.dev/dl) 1.21 or newer.

```sh
make setup                                  # once: Vite+, the pinned Go and the web dependencies
make build                                  # the web app, then the binary that embeds it
CALIN_DRY_RUN=1 target/go/calin serve       # every agent is simulated: no login, no cost
```

Open <http://127.0.0.1:4680>. Without `CALIN_DRY_RUN`, Calin runs the `claude` or `codex` CLI it
finds on `PATH`, and `gh` with your login for GitHub.

## Use it from your other devices

The server listens on this computer only. Two ways to open it up:

| Way | How |
| --- | --- |
| Private network (Tailscale, Headscale) | Set `CALIN_PRIVATE_URLS`. Only browsers you paired get in. [Guide](docs/guide.md#reaching-calin-over-a-private-network) |
| Public domain with sign-in | `calin server install` writes the service files behind Caddy and an OpenID Connect provider. [Guide](docs/guide.md#9-running-on-a-server) |

Whoever gets in can run a shell on that machine, and agents are not sandboxed.

## Choose how tasks resume and save check output

In **Settings → Behaviour**, choose **Idle conversations** and **Recoverable check output**.
Choose **Ask every time** to decide between resuming and starting fresh on each eligible
follow-up. Cancel keeps your message and attachments in the composer.

**New Task** lets you override either preference. **Use default** follows later changes
without a restart. **Server default** in Settings uses the launch variables below.
Both features default to Off. An explicit Off overrides an enabled launch variable.
[How task preferences work](docs/specs/2026-12-18-task-preferences.md)

<details>
<summary>Every environment variable</summary>

| Variable | Effect |
| --- | --- |
| `CALIN_HOME` | Data directory. Default `~/.calin`. `calin serve --home <dir>` overrides it. A session's worktrees are not in it: each lives in its repo, at `<repo>/.worktrees/`, which Calin adds to that repo's `.git/info/exclude`. |
| `CALIN_DRY_RUN=1` | Run every agent on the built-in mock runner. |
| `CALIN_MOCK_DELAY_MS` | Delay between the mock runner's chunks. Default 40. |
| `CALIN_IDLE_HANDOFF` | Server default is Off when unset. `observe` records eligibility in `idle_return` events. `fresh` starts a new conversation for eligible root follow-ups after at least an hour idle with at least 100,000 reported context tokens. Prefix your message with `/resume ` to keep the conversation. In dry run only, `mock` lowers the thresholds to zero minutes and one token for browser tests. See [idle handoff](docs/specs/2026-12-17-idle-handoff.md). |
| `CALIN_MOCK_LIMIT_RESET_MS` | Dry run, for tests of the real binary: how many milliseconds ahead the mock runner's `demo: limit` says its usage window resets (default: the end of the current 5-hour stretch). When set, a task that waits on that limit also continues by itself one second after the reset instead of 45 seconds. |
| `CALIN_CLAUDE_BIN` | Path of the Claude Code CLI. Default `claude` on `PATH`. When it runs, `claude` is the default runner; without it sessions run on the mock runner. |
| `CALIN_BASH_OUTPUT_CHARS` | How many characters of a shell command's output a Claude Code agent's model receives inline. Default 16000; Claude Code clamps it to 4000–128000. Past it, Claude Code saves the whole output to a file and the model gets a preview and the path. `0` keeps Claude Code's own default (30000). Calin sets nothing when your own Claude Code settings or environment already set `bashOutputMaxChars` or `BASH_MAX_OUTPUT_LENGTH`. ([Spec](docs/specs/2026-12-15-tool-output.md)) |
| `CALIN_MCP_OUTPUT_TOKENS` | The same for an MCP tool's result, in tokens (`MAX_MCP_OUTPUT_TOKENS`). Default 10000. `0` keeps Claude Code's own default (25000). Calin sets nothing when your environment or Claude Code settings already set `MAX_MCP_OUTPUT_TOKENS`. Codex agents keep Codex's own limits, which drop what does not fit. |
| `CALIN_CODEX_BIN` | Path of the Codex CLI. Default `codex` on `PATH`. When it runs, `codex` is offered as a runner, and is the default when Claude Code is missing. Dry run never starts it. |
| `CALIN_CHECK_OUTPUT` | Server default is Off when unset. Set to `1` to save workflow check output over 4096 bytes and up to 8 MiB per command in the session directory. The lead gets a tail preview and can read ranges with `read_check_output`. Above 8 MiB, Calin saves no file and shows the usual tail with a warning. Files can contain secrets and use disk space until you remove the session data. [Details](docs/specs/2026-12-15-tool-output.md#6-workflow-checks) |
| `CALIN_GH_BIN` | Path of the GitHub CLI, which opens and watches pull requests with your `gh` login. Default `gh` on `PATH`. Never run in dry run, where pull requests are made up. |
| `CALIN_GCLOUD_BIN` | Path of the Google Cloud CLI, which Doctor checks and which the Google Cloud button signs in with (`gcloud auth login`). Default `gcloud` on `PATH`. |
| `CALIN_CONTAINER_BIN` | Path of the container engine whose containers the clean-up lists, with the command line of Docker. Default: `podman` and `docker` on `PATH`, those that are installed. Dry run uses none unless this is set. |
| `CALIN_LOG` | Log filter, for example `debug` or `calin_core=trace`. Default `info`. |
| `CALIN_PRIVATE_URLS` | Private network mode: the exact origins your other devices type, comma-separated, for example `http://calin-perso.tail.example:4680,http://100.64.0.5:4680`. Calin also listens on each `http` origin whose host is an address, which must be a Tailscale address (`100.64.0.0/10` or `fd7a:115c:a1e0::/48`); a name needs such an address on the same port. Through these origins every request needs a paired browser, and the first browser pairs on this computer only. Cannot be set with `CALIN_PUBLIC_URL`. The server refuses to start when an entry is not valid. |
| `CALIN_PUBLIC_URL` | The exact origin users type, for example `https://calin.example.com`. Setting it selects public mode: the server still listens on loopback only, behind a reverse proxy that terminates TLS, and every request must come from a signed-in browser or carry a device token. Must be `https`. The server refuses to start unless the four variables below it are valid too. |
| `CALIN_OIDC_ISSUER` | Public mode: the OpenID Connect provider's issuer URL, for example `https://your-tenant.eu.auth0.com/`. Register `<CALIN_PUBLIC_URL>/auth/callback` with it as the redirect URI. |
| `CALIN_OIDC_CLIENT_ID` | Public mode: the client id registered with the provider. |
| `CALIN_OIDC_CLIENT_SECRET` | Public mode, optional: the client secret. Without it Calin is a public client and relies on PKCE alone. |
| `CALIN_ALLOWED_USERS` | Public mode: who may sign in, comma-separated: email addresses, or `sub:<subject>`. Must not be empty. Sessions and device tokens of an identity removed from it end at the next start. They are kept in `auth.json` in the data directory. |
| `CALIN_PUSH_CONTACT` | Public mode, optional: a `mailto:` address, for example `mailto:admin@example.com`, that push services can reach whoever runs the server at. Default: the public URL. Push notifications keep their key pair in `push-vapid-key.json` and the devices that subscribed in `push-subscriptions.json`, in the data directory. |
| `CALIN_UNSAFE_DEV_ALLOW_HTTP_LOOPBACK=1` | **Unsafe, for development and automated browser tests only.** Lets `CALIN_PUBLIC_URL` and `CALIN_OIDC_ISSUER` be plain `http` on `localhost` or `127.0.0.1` with an explicit port, and push subscriptions point at a push service on `http://127.0.0.1:<port>`. Never set it on a real server: sign-in over plain HTTP protects nothing. Any value other than `1` is an error. |
| `CALIN_UNSAFE_DEV_UPDATE_URL` | **Unsafe, for development and automated browser tests only.** A stand-in for GitHub's releases: plain `http` on `localhost` or `127.0.0.1` with an explicit port and no path. Also read in dry run. Never set it on a real server: it decides which program replaces Calin. Any other value is an error. |
| `CALIN_ARTIFACTS_DIR` | Not a setting: Calin sets it for every agent, to the folder where its session's files for you go. Scripts and skills can use it as their output folder. |
| `CLAUDE_CODE_ENABLE_TODO_TOOLS=1` | Enables Claude Code's native task tools for every model. Calin's step checklists work without this setting. |
| `CLAUDE_CODE_DISABLE_ADVISOR_TOOL=1` | Not Calin's own: Calin sets it for Claude Code agents whose task has the advisor off, which is the default and always the case for child sessions, because each advisor call re-reads the whole conversation uncached. A task can turn the advisor on for its main agent; Claude Code's own settings then decide whether one exists. Set in Calin's own environment, it turns the advisor off for every agent and the task option shows as unavailable. |

</details>

## Documentation

- [User guide](docs/guide.md): tasks, review, workflows, GitHub, running on a server.
- [AGENTS.md](AGENTS.md): layout, rules and `make` targets for whoever changes the code.
- [Design spec](docs/specs/2026-11-26-calin-design.md) and [status](docs/status.md).

## License

Copyright (c) 2026 Thomas P.

Calin is free software under the GNU Affero General Public License, version 3 or (at your option)
any later version. See [LICENSE](LICENSE). If you run a modified Calin as a service that others
reach over a network, the license requires you to offer them its source.
