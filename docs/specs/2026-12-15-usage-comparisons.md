# Task comparisons in Settings > Usage

This extends [Usage and limits](2026-11-28-integrations.md#1-usage-and-limits).
The optional `analytics` field of `GET /api/v1/usage` carries metrics for the selected
period, the previous period when one exists, and individual tasks in the selected period.
The same repo, runner, model, role and time filters apply throughout. Changing the
grouping leaves the comparison intact. All has no previous period.

Count a root and its matching children as one task. Show both task and session counts
beside the median tokens, estimated cost and elapsed time per task. Elapsed time covers
the whole task, even when filters select only part of its usage.

Expand the comparison for input and output tokens, cache reads and writes, uncached
input, mean and peak context size, original and delivered bytes for saved tool outputs,
retrievals, failures, resumes, counter resets and suggestion outcomes. Group by Task
and expand a task to inspect its metrics alongside its roles and agents.

Both byte totals cover the same saved outputs. Include an output only when both the
original and delivered sizes were measured in bytes. Leave the totals unavailable when
there are no pairs. Count only successful `Read` calls on tracked paths in the same process.
Do not convert byte counts to token or cost savings.

Show compactions separately from session failures. Requested counts the planner's
requests (`accepted`). Show deferred and declined suggestions, completed and failed
compactions, and compactions the provider initiated on its own (`observed`).

Missing measurements are unavailable. Keep reported zeroes distinct. If any price is
unknown or a counter reset makes cost ambiguous, omit the affected cost and median cost.
Some providers report zero when they do not supply prices. Explain this in the summary.
Show tokens in the chart when the period cost is incomplete and explain whether a
counter reset makes the estimate uncertain or pricing is missing. Suppress cost changes and
shares that depend on an unavailable total. Older responses without analytics keep the
existing Usage view.
