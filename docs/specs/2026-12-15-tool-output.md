# Tool output before the model reads it

A tool's output enters the agent's context once and is then read again, from the cache, at every
later step of the conversation. Calin bounds that output at its source where a runner offers a
supported way to do it, measures what each tool call handed the model, and tells agents how to ask
for less. It never rewrites a command and never sits between an agent and its shell.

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
- `reads_back`, when a string of the call's input names a file an earlier call of the same agent
  saved: that call's `item_id`. The runner remembers the last 64 such files of the process; a
  restart forgets them.
- The event carries the agent's `agent_id` like every runner event: a subagent's calls are its own.

It is measurement only. Nothing in Calin derives state from it, and it is apart from `usage` and
`context_usage`. Codex emits none: its app server does not say what its model received.

## 4. What agents are told

Every agent's system prompt has a short `Tool output` section: cut output at its source (filters,
quiet flags, line ranges), read a saved output's part with the file-reading tool instead of running
the command again, and say so where it relies on an output it cut, since a cut output cannot show
that something is absent.

## 5. Not done

- No shell interception: Calin does not rewrite commands or wrap the agent's shell.
- No savings claim from transcripts alone: what a lower limit saves is measured with
  `tool_output_measured` (`model_bytes`, `bound`, then `reads_back`) once agents run with it.
- The mock runner emits no `tool_output_measured`.
