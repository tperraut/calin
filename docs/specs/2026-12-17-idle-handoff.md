# Returning to a large idle task

The server keeps ordinary resume by default. Set `CALIN_IDLE_HANDOFF=observe`
to record eligibility only, then `fresh` to opt in. Prefix a follow-up with
`/resume ` to keep the conversation for that message. The prefix stays in
the transcript. Calin removes it from the runner input only in fresh mode.

Only an immediate user follow-up in a root task in review can qualify.
Measure from the lead's idle event to the message, never to dispatch.
Require at least one hour and 100,000 used tokens. Take the latest reported
context for this turn of this lead, model and native conversation, including
a reading just after turn end. Reject missing or estimated readings, a
subsequent compaction or model change, and stale or incomplete checkpoints.
Leave live compaction under planner control. Skip queued, active, background,
child, workflow and recovery work and outstanding questions or permissions.

Build the checkpoint locally from the log through the clean boundary. Limit
the entire prefix to 8192 UTF-8 bytes. Quote historical material as data.
Keep user goals, constraints, answers, reports, completed work and references
to file and command events. Leave out tool payloads and reasoning. Fall back
to resume for suspicious or oversized required text. The next action is the
new message. The session briefing still supplies current worktree paths.

Record the decision and checkpoint size against the input. Recheck before
launch. Use the same runner, settings, permissions and directories. Start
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
504 UTF-8 bytes. Both finished with 900 uncached input tokens, 300 cache
writes, 2,400 cache reads, 1,050 output tokens and no failed sessions.
The mock emits fixed counters. It cannot measure actual rereads, retries,
provider input or completion quality. Keep fresh mode opt-in until a
matched provider evaluation includes those costs.
