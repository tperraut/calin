# Context compaction

Settings → Agents → Team sets `compaction_threshold_percent` to a whole percentage
from 1 through 100. The default is 25. For each session Calin compares the latest
reported context size with that model's window. It ignores estimates and missing
or zero counts. Only a value strictly above the threshold qualifies.
The next reading at or below it arms another suggestion.
If the setting changes after a suggestion, recheck the last reported usage against the
current percentage before accepting a request and again at the turn boundary. Do not send a
stale request to a runner. Keep the original reading in the log for later inspection.
Selecting a different model cancels pending requests and suppresses suggestions from the old model until the switch takes effect.

Only the root planner receives suggestions, on its next ordinary input or Calin
tool response. A suggestion never starts a turn. The planner can ignore it or use
`decide_compaction` to defer, decline or request compaction for itself or a
descendant. A deferral leaves the choice open without further reminders.
A decline closes it for this crossing. Another team's sessions and in-process
subagents are out of scope.
Roles keep their existing runner, model and effort selection rules.

The target driver serializes the decision with input and permission handling.
It waits for a clean turn boundary before issuing a request to the same live
process. Both the decision and the provider call require a live planner, a
supported target and a current reading above the current threshold. A change
of model, native session or context window expires the old choice. Missing
counts and estimates cannot authorize compaction. A stale approval fails
without sending anything to the provider. Messages wait through compaction.
No turn is interrupted, no permission changes, and Calin never restarts a
provider to compact it.

An accepted request ends once. Stopping or losing the target before confirmation
records a failure. Confirmation remains final even if the process exits immediately
afterwards. A provider-initiated boundary supersedes any unsent request.

An idle child stays in review while its agent compacts. Only new work resumes
the session. The normal admission rule applies to compaction as well. The
parallel session queue governs roots and children belong to their root's team.
An idle compaction has no work turn to interrupt. The driver rejects stale
interrupts, even if an earlier status check saw a running turn. On server
restart, close unconfirmed requests once as failed, including idle children.
When a provider hits its limit during compaction, record that limit. Only
pending work may pause or switch to a fallback. Never replay the finished turn.

- [Codex](https://developers.openai.com/codex/app-server/) accepts
  `thread/compact/start` on an open thread. An empty response acknowledges
  the call. A completed `contextCompaction` item confirms it.
- [Claude Code](https://code.claude.com/docs/en/agent-sdk/skills) must list
  `compact` in `system.init.slash_commands`. Calin sends the built-in
  `/compact` and looks for `system.compact_boundary`. Success alone can
  mean the conversation was too short.

The target's log records `compaction` events with an `action` of `suggested`,
`deferred`, `declined`, `requested`, `completed` or `failed`. A provider
boundary outside a Calin request is `observed`. Each new suggestion stores
the original `threshold_percent`, `used_tokens` and `max_tokens` together in
`context`. Its parent is the `context_usage` event that crossed the threshold.
Older records and other actions omit `context`. Calin never infers a compaction
from a drop in token counts.
