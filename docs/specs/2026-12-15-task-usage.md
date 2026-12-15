# Task usage and comparisons

The Usage page compares equal periods of local activity. Each task is a root and all its
descendants. Apply the existing filters to individual readings before grouping them by root.
Use medians across tasks and show the number of tasks. A comparison describes the selected
workload and cannot establish the savings caused by a change.

Keep the provider's cumulative readings in the log. Project consecutive readings per agent
into increments once, including across replay. The agent, session, tree and Usage report all
use those increments. A decrease starts a new counter series under the integrations spec.
Count these boundaries explicitly. A provider correction can look like a restart, so retain
the raw estimate for inspection and withhold the comparable cost when a boundary is ambiguous.
Never subtract a guessed duplicate from a historical log.

Input includes cache reads and creations where reported. Show a breakdown only for components
that cover the selected readings. Missing counters and unpriced providers must remain unknown.
Context samples describe the size of the active window. Report their mean and peak separately
from cumulative usage. Count actual failed sessions and returns to work separately from
counter series changes. Tool output bytes and compaction decisions measure activity only.
Keep all observations local to the existing log and its rebuildable index.

## Compaction decisions

The percentage in Settings → Agents defaults to 25. Compare each session's reported usage to
its own context window. Suggest compaction only above the threshold, never at equality or
with an unknown window. The root planner can defer, decline or request compaction for itself
or a descendant. No suggestion starts compaction automatically.

Attribute each decision to its target session. Count requests, completions and failures
independently. A provider compaction outside a Calin request counts as observed. Do not
credit the planner or infer a completed compaction from a drop in context size.

## Tool output

Compare only pairs of original and delivered UTF-8 byte lengths for the same saved result.
Exclude counts in characters or tokens from both sides. A retrieval is an observed read of a
saved result within the same process. Show an unavailable value if the runner has no observations.
These measurements describe the observed calls and do not estimate billing or total tokens saved.
