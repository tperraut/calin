# Tool output before the model reads it

Large results can increase the context that a model processes in later turns. Calin limits
inline output when the runner can save the full result for later use. The transcripts do
not show how often a model processes each result or which parts the provider caches.

## 1. What the runners offer

Read from Claude Code 2.1.332 (its code and recorded transcripts) and Codex 0.177.4:

| Tool | Limit | Past the limit | The whole output |
| --- | --- | --- | --- |
| Claude `Bash` | setting `bashOutputMaxChars`, default 30000 characters, clamped to 4000–128000 | the model gets a 2 KB preview and the path, in `<persisted-output>` | saved under `~/.claude/projects/<cwd>/<conversation>/tool-results/`; the result's `tool_use_result` carries `persistedOutputPath` and `persistedOutputSize` |
| Claude MCP tools (Calin's and the user's) | variable `MAX_MCP_OUTPUT_TOKENS`, default 25000 | the model gets `Error: result (N characters across M lines) exceeds maximum allowed tokens. Output has been saved to <path>.` | saved in the same folder |
| Claude `Read` | variable `CLAUDE_CODE_FILE_READ_MAX_OUTPUT_TOKENS`, default 25000 | refused: `File content (N tokens) exceeds maximum allowed tokens (25000)`; the model reads again with `offset` and `limit` | the file itself |
| Codex shell | config `tool_output_token_limit` | cut; the rest is dropped | none the model can read back |

`BASH_MAX_OUTPUT_LENGTH` alone does not change what Claude's model receives inline: the setting's
own description says it only sizes the read-back window unless `bashOutputMaxChars` is set.

A saved output belongs to one Claude conversation, so to one Calin agent: each agent has its own
working directory and conversation id. Reading one back with `Read` is bounded by `Read`'s own
limit and its `offset` and `limit`. In the Calin logs of 2026-12-15, `Read` calls on such files
ran with no permission request (3 of 3), while a shell command on the same file asked (1 of 1).

## 2. Bounds Calin sets

For each Claude Code agent, Calin passes `--settings {"bashOutputMaxChars":16000}` and sets
`MAX_MCP_OUTPUT_TOKENS=10000` in its environment. Past them, Claude Code saves the whole output and
the model can read the part it needs, so nothing is lost.

- `CALIN_BASH_OUTPUT_CHARS` and `CALIN_MCP_OUTPUT_TOKENS` set other values; `0` keeps Claude
  Code's own default.
- The user's own limits win, higher or lower. Calin sets the shell limit only when neither the
  server's environment (`BASH_MAX_OUTPUT_LENGTH`) nor a settings file the CLI reads for that agent
  (`<config dir>/settings.json`, `<cwd>/.claude/settings.json`, `<cwd>/.claude/settings.local.json`,
  with `bashOutputMaxChars` or an `env` entry for `BASH_MAX_OUTPUT_LENGTH`) sets one. The same holds
  for `MAX_MCP_OUTPUT_TOKENS`. Managed settings rank above `--settings` in Claude Code anyway.
- `Read` keeps Claude Code's limit: a lower one would turn reads that fit today into refusals and
  extra steps.
- Codex keeps its own limit. Lowering it would drop output the model cannot get back.

Calin's own tools (`list_repos`, `team_options` and the others) answer in a few lines each, so
they need no bound of their own; in a Claude agent, `MAX_MCP_OUTPUT_TOKENS` covers them too.

## 3. Measurement

After each tool result of a Claude Code agent, right after the tool item's `item_completed` (and
its `plan_updated`, if any), the runner emits:

```json
{"type": "tool_output_measured", "item_id": "toolu_…", "tool": "Bash", "model_bytes": 2310,
 "bound": {"kind": "saved", "full": 113858, "unit": "bytes"}, "reads_back": "toolu_…"}
```

- `model_bytes`: UTF-8 bytes of the text blocks of the result the model received. Images are not
  counted.
- `bound`, only when the CLI kept the whole output from the model. `saved`: a preview and a path;
  `refused`: none of it. `full` is the whole output's size as the CLI reported it, in `unit`:
  `bytes` for Bash (`persistedOutputSize`; it equals the saved file's byte count, checked on files
  whose byte and character counts differ), `chars` for an MCP result (the CLI's own count), `tokens`
  for a refused `Read` (the CLI's own estimate).
- `reads_back` records the original call's `item_id` for a successful `Read` of the exact
  saved path. The runner remembers the last 64 saved files in the process. Shell commands,
  failed reads and reads after a restart do not count.
- The event carries the agent's `agent_id` like every runner event: a subagent's calls are its own.

Usage totals include only saved results with both sizes in bytes. Retrievals count successful
reads of tracked files, including files with original sizes in other units. Codex does not
report model-facing sizes through its app server and emits no such event.

## 4. What agents are told

Every agent's system prompt has a short `Tool output` section: cut output at its source (filters,
quiet flags, line ranges), read a saved output's part with the file-reading tool instead of running
the command again, and say so where it relies on an output it cut, since a cut output cannot show
that something is absent.

## 5. Not done

- No shell interception: Calin does not rewrite commands or wrap the agent's shell.
- Saved bytes and retrievals describe tool behavior. They cannot establish token or cost savings.
- The mock runner emits no `tool_output_measured`.

## 6. Workflow checks

`CALIN_CHECK_OUTPUT=1` enables saving verbose workflow checks by default.
[Task preferences](2026-12-18-task-preferences.md) override that default for both
capture and retrieval. Each check combines stdout and stderr on one pipe.
Calin buffers up to 8 MiB of raw output per command in memory. Only after the pipe drains
completely does Calin write results over 4096 bytes to a private file and publish it
atomically alongside the session log. Files may contain secrets and remain until the
session data is removed.

The completed check item in the transcript always keeps the ordinary tail of up to
16 KiB. Only a lead prompt that references the output gets a preview or warning.
If output exceeds 8 MiB, Calin discards the buffer. The prompt keeps the ordinary tail
and warns that the command exceeded the limit and no full file is available. If storage
fails or the pipe fails to drain, the prompt also keeps the ordinary tail and warns that
full output is unavailable. A lingering drain cannot write a file. Calin never advertises
a partial file.

For saved output, each reference in a lead prompt uses at most 4096 bytes, including
the exit status or reason, the omitted byte count and the tail.
Short output stays unchanged. A partial result cannot prove absence. Calin directs the
lead to read ranges with `read_check_output` instead of repeating the command. The tool
takes a check id and a zero-based byte offset in the calling session only. An optional
`limit` asks for 1 to 4096 bytes, default 4096. Each result includes the next offset.
Text ranges respect UTF-8 characters. Invalid bytes display as replacement characters.
When the tail contains a replacement character, the preview reports the original size
and leaves the omitted byte count unknown. Missing files and invalid offsets are errors.

The workflow test counts UTF-8 bytes and characters separately in the prompt handed to
the test runner and in the range responses delivered over MCP, including their headers.
These counts are test-only. At runtime, Calin counts raw command bytes for capture and
preview sizes. It emits no `tool_output_measured` for the check item and adds no usage
counters for workflow previews or range reads. Claude's own tool results still follow
section 3. How much of a prompt or range reaches the provider, how many tokens it costs
and how much the provider caches remain unknown.

Setup goes to the transcript and failed clean commands to the server log. Neither sends
its output to the lead.

In an offline Codex CLI 0.178.0 probe, a local Responses endpoint requested an
`exec_command` that printed 120014 ASCII bytes and exited 7. The command event contained
the whole output. The next request and rollout held 10213 characters in the tool result,
including the truncation warning. The middle marker was gone and the model got no
retrieval path. Keep the runner's limits and the source filtering guidance.
