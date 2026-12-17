# Step checklists

The lead sends milestones and their checklists together with `set_steps`. Each step
can include `todos`. The step title identifies the step. An item has a stable `id`
within that step and a `text` label. The lead supplies `done` for `kind: "agent"`
and `blocking` for `kind: "manual"`. Only the user can check a manual item.
The same step and item keep the user's check across lead updates, reload and replay.

The Info panel lists the checklists by step. All items have checkboxes. Agent items
are read-only. Where no step has a checklist, keep showing the runner's native plan.
When the lead is waiting on manual work it declares the step as `needs_user` and
marks the required manual items as blocking. Those open items use the same color
as the step and name the step they block.

Checking the last blocker of a waiting step puts it back in progress and tells the
lead to continue once. The lead decides when the step is done. A repeat check,
a nonblocking item or a partial completion never starts a turn. A check cannot
answer a question, grant permission or restart a stopped or archived task.
