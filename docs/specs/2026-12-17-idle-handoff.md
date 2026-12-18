# Returning to a large idle task

The server resumes by default. Set `CALIN_IDLE_HANDOFF=observe` to record
eligibility only or `fresh` to opt in. [Task preferences](2026-12-18-task-preferences.md)
can override this and offer Ask every time. In Ask and automatic fresh modes,
prefix a follow-up with `/resume ` to keep the conversation for that message.
The prefix stays in the transcript. Calin removes it from the runner input.

Only an immediate user follow-up in a root task in review can qualify.
Measure from the lead's idle event to the message, never to dispatch.
Require at least one hour and 100,000 used tokens. Take the latest reported
context for this turn of this lead, model and native conversation, including
a reading just after turn end. Reject missing or estimated readings, a
subsequent compaction or model change, and stale or incomplete checkpoints.
Leave live compaction under planner control. Skip queued, active, background,
child, workflow and recovery work and outstanding questions or permissions.

For a live lead, track idle time and reported usage as events arrive. If
the recorded message arrived too soon, record the gap and usage without
reading the log again. Replay when the timing is unknown after a restart
or a gap in the events, and for every potential handoff.

Build the checkpoint locally from the log through the clean boundary. Limit
the entire prefix to 8192 UTF-8 bytes. Quote historical material as data.
Keep the task context, repos, user messages, questions, decisions and
the lead's latest result. Resume if any required text is unsafe, missing,
stale or too large. The last lead item must be completed, nonempty text.
A later tool, unfinished item or failure invalidates earlier progress text.
Skip turns the live driver knows were interrupted. After a restart the
log can show unfinished or failed work but does not record every interrupt.
Replace ordinary GitHub issue and pull request links
with their kind, repository and number. Discard queries and fragments.
Reject links with credentials.

For each recognized check, keep the latest command that mentions it and
the status of that command. A pipeline or compound command only reports
an overall status. Never infer that each check ran or passed. Recognize
checks inside shell, environment and RTK wrappers, including when a
redirection, pipeline or another command follows the check. Ignore
check names that appear only in arguments. Reserve a separate, bounded
list for other failed commands. Keep recent
distinct paths per repo and cite recent team reports by event ID. Include
short safe reports when space permits. Limit each list and omit tool
arguments, output and reasoning. The next action is the new message.
The session briefing still supplies current worktree paths.

Record the decision and checkpoint size against the input. When the original
conversation continues, include a reason in `idle_return`. Distinguish time
and usage thresholds, missing or stale context, interrupted work, incomplete
or unsafe history, size, observation mode and explicit resume. Use only a
fixed category, never the rejected text. A final result above the byte
limit counts as too large. Older events may omit the reason.
Recheck before launch. Use the same runner, settings, permissions and directories. Start
without a resume ID. The old lead stays resumable until the new native ID
and lead are durable together. Show the switch in chat. Restart never
redispatches a logged input. A start cut short requires manual recovery
as for any interrupted turn. Rebuild eligibility from the log after restart.

Compare the two modes on matched completed tasks, counting checkpoint bytes
separately from actual provider input, cache creation, reads and output.
Include rereads, retries and later turns. Mock usage cannot establish savings.

## Reproducible dry run

Run the `matched_mock_tasks` test in `calin-core` with `--nocapture`.
It reads [task analytics](2026-12-15-usage-comparisons.md) after three
turns in each mode. In a pair of mock root tasks with no children,
the ordinary path sent zero checkpoint bytes and the fresh path sent
523 UTF-8 bytes. Both finished with 900 uncached input tokens, 300 cache
writes, 2,400 cache reads, 1,050 output tokens and no failed sessions.
The mock emits fixed counters. It cannot measure actual rereads, retries,
provider input or completion quality. Keep fresh mode opt-in until a
matched provider evaluation includes those costs.
