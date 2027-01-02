# Fixtures

Recorded transcripts of real agent CLIs. Runner tests replay them and assert the
normalized events that come out, so a runner change cannot silently alter how a
real transcript is interpreted.

- `claude/<cli version>/<name>.jsonl`: Claude Code driven the way the Claude
  runner drives it (`claude -p --input-format stream-json --output-format
  stream-json`). One record per line: `{"dir": "in" | "out", "msg": {...}}`,
  where `in` is what Calin wrote to the CLI's stdin and `out` is what the CLI
  printed.
- `claude/<cli version>/<name>.expected.jsonl`: what the runner's mapper makes
  of that recording, one output per line. The golden test in `server/internal/agents`
  compares against it.
- `claude/scenarios/<name>.json`: what was asked of the CLI to get the
  recording of the same name, so that it can be recorded again.
- `raw/`: unscrubbed recordings. Git-ignored. They contain local paths and
  details of the recording account and must never be committed.

- `codex/<cli version>/<name>.jsonl`: Codex driven through `codex app-server`
  by the Codex runner itself, both directions, in the same record format.
  `codex/scenarios/<name>.json` is what was asked.

## Claude Code recordings

| Recording | What it holds |
| --- | --- |
| `read-and-shell` | A read and a shell command, streamed, with no permission prompt |
| `two-turns-with-permission` | Two turns in one process, recorded without partial messages; a write is allowed, a command fails |
| `deny-permission` | A write is denied twice, with a message; the agent gives up |
| `interrupt` | An interrupt request during a long command, then a second turn in the same process |
| `edit-existing-file` | A read, then an allowed edit of an existing file |
| `resume` | A second process continues the conversation of `edit-existing-file` |
| `subagent` | A subagent runs a tool; its output carries `parent_tool_use_id`, which is how the runner attributes it to the subagent the `Agent` call started |
| `parallel-subagents` | Two subagents the CLI launches in the background on its own: each `Agent` call returns at once (`async_launched`), their output interleaves, one ends with its `task_notification`, the other is still running when the turn ends |
| `background-command` (2.1.333) | A `Bash` call with `run_in_background`: `task_started` (`task_type` `local_bash`, `is_backgrounded` true), the call returns at once, the turn ends, the process ends with the command still running |
| `background-command-awaited` (2.1.333) | The same, then a foreground `sleep` waits: the command's `task_notification` (`status` `completed`) arrives mid-turn, and the foreground call has its own `task_started` and notification (`is_backgrounded` false) |
| `merged-messages` (2.1.352) | Three messages with a `uuid` written after the turn's last call: the CLI reads them in one turn it starts by itself and echoes each |
| `merged-messages-without-ids` (2.1.352) | The same without a `uuid`: one echo for the three |
| `unknown-model` | The API refuses the model: an error result |
| `resume-missing` | `--resume` of a conversation that does not exist: an error result, then the CLI exits |

The first two predate `scripts/record-claude.py` and have no scenario file.
CLI 2.1.332 has no `TodoWrite` tool, so no recording holds a plan; the mapper's
plan handling is covered by a unit test instead.

## Claude Code probes

`claude-probes/<cli version>/<name>.jsonl` holds one question put to the CLI with no turn and no
model call, in the same record format. They are not replayed through the mapper (which needs a
turn), so they have no `.expected.jsonl`: `server/internal/agents` tests parse them directly.

| Recording | What it holds |
| --- | --- |
| `usage` | `get_usage` answered for a signed-in plan: the five-hour and seven-day windows. The scrubber keeps only those two windows, with made-up figures, and drops the plan, spend and model details |
| `usage-signed-out` | The same request with a config directory that holds no sign-in: `rate_limits_available: false` |

Record them with `usage: true` in the scenario (`claude-probes/scenarios/`), for example
`scripts/record-claude.py fixtures/claude-probes/scenarios/usage.json --out
fixtures/raw/claude-<version>/usage.jsonl --scrub fixtures/claude-probes/<version>/usage.jsonl`.
A window that is locked (`locked_reason` set) has never been observed, so no recording shows one.

## Adding or refreshing a recording

Never edit a fixture by hand. Record it again:

```sh
scripts/record-claude.py fixtures/claude/scenarios/<name>.json \
    --out fixtures/raw/claude-<version>/<name>.jsonl \
    --scrub fixtures/claude/<version>/<name>.jsonl
```

The script runs the real CLI in a new temporary directory (it costs tokens; the
scenarios use the cheapest model), answers its permission requests as the
scenario says and writes both directions to the raw file. Its docstring lists
what a scenario can ask for. `resume` continues the raw recording of
`edit-existing-file`, so record that one first, into the same directory.

`--scrub` runs `scripts/scrub-fixture.py`, which removes machine and account
details and refuses to write a file that still contains the user name, the host
name, the home directory or the working directory. Read the scrubbed file before
committing it all the same, and teach the scrubber about anything it missed.

A model does not answer the same way twice, so a new recording differs from the
old one. Regenerate its expected file and review the difference. The command that
rewrote expected files belonged to the Rust server and has no Go version yet: until
then, `cd server && go test ./internal/agents` shows how a recording differs.

## Codex recordings

Made with codex-cli 0.172.0, model `gpt-6-luna`, on a ChatGPT plan:

| Recording | What it holds |
| --- | --- |
| `edit-file` | `ask`: a command and a patch, each asked about and allowed; reasoning, streamed text, tokens, limit windows |
| `deny-command` | `accept_edits`: a patch is still asked about (`untrusted`), denied, declined; the agent gives up |
| `interrupt` | `autonomous`: `turn/interrupt` during `sleep 20`, the command fails, a second turn runs |
| `resume` | `thread/resume` of `edit-file`'s thread in a new process; the model remembers |
| `unknown-model` | A model the plan does not offer: the turn fails with an error |

Made with codex-cli 0.179.0. Codex has two ways to run subagents and the model decides which:
`gpt-6-luna` announces one with a `subAgentActivity` item (its name, no prompt), `gpt-5.6-luna`
with a `spawnAgent` call (its prompt). The recordings of the second end in `-v1`. In both, the
subagent is another thread on the connection with no `thread/started` of its own; each task is a
turn of that thread, from `turn/started` to `turn/completed`.

| Recording | What it holds |
| --- | --- |
| `subagent`, `subagent-v1` | A subagent runs a command; the lead waits for it |
| `parallel-subagents`, `parallel-subagents-v1` | Two subagents; the slow one is still running when the turn ends, and ends between turns |
| `subagent-again`, `subagent-again-v1` | The same subagent gets a second task: a second turn of its thread |
| `stop-subagent`, `stop-subagent-v1` | The lead stops a subagent: its turn ends `interrupted`. In v1 its command's `item/completed` (`failed`) comes after that turn's end |
| `interrupt-subagent` | `turn/interrupt` ends the lead's turn only; the subagent finishes after the next turn |
| `nested-subagents` | A subagent starts one of its own and ends before it |
| `subagent-permission` | `accept_edits`: a subagent's command is asked about, with the subagent's `threadId` |
| `subagent-background-command` | A command outlives the subagent that started it |
| `resume-subagent` | A new process resumes the thread of `stop-subagent`: no subagent comes back, and the thread's token total is repeated under its last turn's id |
| `background-command` | A command still running when the turn ends: its `item/completed` comes when the process ends, between turns |
| `background-command-later-turn` | The same, ending while a later turn runs another command |
| `background-command-awaited` | The model goes on, then polls the command until it ends in the same turn |
| `background-command-stopped` | The model stops a command with Ctrl-C: `item/completed` is `failed` |
| `interrupt-command` | `turn/interrupt` during `sleep 20`: the command runs on and completes in the next turn |

A `~/.codex/AGENTS.md` ends up in the recording, because the agents do what it says. Hide it from
the CLI, and only from it, with a wrapper (Linux, bubblewrap):

```sh
export empty="$(mktemp)" CALIN_CODEX_BIN="$(mktemp)"
printf '#!/bin/sh\nexec bwrap --dev-bind / / --ro-bind %s "$HOME/.codex/AGENTS.md" codex "$@"\n' \
    "$empty" > "$CALIN_CODEX_BIN"
chmod +x "$CALIN_CODEX_BIN"
```

The `0.178.0/overload` recording uses the real Codex CLI with a local Responses server
and an empty `CODEX_HOME`. The server returns a `response.failed` event with error code
`server_is_overloaded` and `error.headers["retry-after"]` set to `"1"`. With WebSockets
disabled and two stream retries, the CLI reports two disconnections with the capacity
message in `additionalDetails`, then a terminal `serverOverloaded` error.

For `overload` only, start this loopback responder in a separate terminal with Ncat.
Stop it with Ctrl+C after recording.

```sh
export reply="$(mktemp)"
printf 'HTTP/1.1 200 OK\r\nRetry-After: 1\r\nContent-Type: text/event-stream\r\nConnection: close\r\n\r\n' > "$reply"
printf '%s\n' 'event: response.failed' 'data: {"type":"response.failed","response":{"id":"resp_probe","status":"failed","error":{"type":"server_error","code":"server_is_overloaded","headers":{"retry-after":"1"},"message":"The requested model is currently overloaded. Please retry."}}}' '' >> "$reply"
ncat -lk 127.0.0.1 49187 --sh-exec 'dd bs=65536 count=1 of=/dev/null 2>/dev/null && cat "$reply"'
```

The recorder ran a scenario through the Codex runner and wrote both directions to a raw
file. It belonged to the Rust server and has no Go version yet; its last source is
`record_codex.rs` in commit `1cebb5a4`. Without the configuration below, it would contact
your usual provider for `overload`: give just that recording a fresh Codex home.

```sh
probe="$(mktemp -d)"
cp fixtures/codex/overload.toml "$probe/config.toml"
export CODEX_HOME="$probe"
```

Scrub every recording:

```sh
scripts/scrub-fixture.py fixtures/raw/codex-<version>/<name>.jsonl \
    fixtures/codex/<version>/<name>.jsonl --workdir <the "workdir" of the raw file's last line>
```

`resume` continues the raw recording of `edit-file`, and `resume-subagent` that of `stop-subagent`;
record those first. The
golden tests replay both directions: what the runner writes must equal what was
recorded, and what it makes of the output must equal `<name>.expected.jsonl`.
