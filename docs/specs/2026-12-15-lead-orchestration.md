# The lead as orchestrator

A task's lead decides how to split the work and who does each part, without a workflow file: which
role, and which runner, model and effort for each child. Calin gives it what it needs to choose
and keeps the choices with the user, in the settings.

## 1. Roles

A role (`Settings.roles`) has a name, instructions added to the agent's system prompt, and three
fields for orchestration:

- `description`: when to dispatch the role, in a sentence. The lead reads it to choose.
- `hint`: the kind of model and effort that suit the role ("the strongest model available, high
  effort"). Advice the lead weighs, never a rule.
- `can_dispatch`: whether a child session in this role may dispatch children of its own. Absent
  means only the lead role may; the server fills it in on read. A task's lead always may.

`runner`, `model` and `effort` stay optional on a role. When the user sets one, it applies unless
the lead names another in `dispatch`. The seeded roles set none: the lead picks them per task, so
the roles work with any runner Calin has, today or later.

New installs start with six roles: `planner` (the lead), `explorer`, `coder`, `debugger`,
`tester` and `reviewer`. The planner has the plan approved with `ask_user` before it changes more
than a few lines or dispatches anything, asks the user about blockers it cannot verify, commits on
the task's branches without asking, and never merges a pull request or pushes to a default branch
without being explicitly asked.

## 2. Team settings

| Setting | Default | Bounds | Effect |
| --- | --- | --- | --- |
| `lead_role` | `planner` | a role of the list | The role of a new task's lead when the request names none |
| `max_children` | 4 | 1 to 16 | Child sessions of one session running at once |
| `max_depth` | 3 | 1 to 8 | Levels of children below a task; the last level cannot dispatch |

They replace values that were fixed in the code. The server fills in the defaults on read and
never stores them.

## 3. What the lead is told

Every agent that may dispatch gets a **Your team** section in Calin's part of its system prompt,
between Calin's own instructions and its role:

- its own runner, model and effort, and how many children run at once;
- each role: name, description, hint, and what the user set on it;
- each runner: signed in or not (a runner that is not, or whose CLI does not answer, is marked "do
  not dispatch to it"), its models with the default marked, and its current limit windows (share
  used, time to reset, or refusing).

The section is a snapshot at start. The `team_options` tool returns the same list with fresh
limits, followed by one line per session of the team: title, id, role, runner, model, effort,
state, tokens and runner-reported cost. The tool excludes Calin's Codex display estimates.
A lead calls it before a round of dispatches when limits or spend matter.

## 4. Cancelling a child and finishing the task

`cancel_child` (`session_id`) lets the agent that dispatched a child stop it at once, when its work
is no longer needed. It is a stop, not a note: nothing waits for the child's next turn.

- **Who.** Only the agent that dispatched the session, and only a direct child of its own
  session. Refused, with the reason: the agent's own session, its parent, a sibling, a grandchild
  (the refusal names the session that dispatched it), the root, and a child that another agent of
  the same session dispatched. An id outside the team, or unknown, is refused with the list of the
  agent's children still at work.
- **When.** Only while the child is at work, that is not settled (`queued`, `preparing`,
  `running` or `waiting`), the same test that counts toward `max_children`. A child in `review`
  already reported and is refused, as is one that is over. The child's own driver decides, so a
  child that comes to rest while the call is on its way is never cancelled.
- **What happens.** The child stops as when the user stops it: `cancelled`, a pending message is
  dropped, and it sends its one report (`cancelled`, with its branch names) to the agent that
  dispatched it. Then each session below it still at work stops, deepest first, without a report.
  The child goes first so that a refusal leaves everything below it as it was.
- **Afterwards.** A note to a cancelled child is recorded and starts nothing; the agent gets it
  only if the user continues the session.

The task is not done while its team works. `set_steps` with every step `done` is refused while any
session below the root is not settled. The refusal names each one by id, title and status, and
for a session further down, the title and id of the session that dispatched it. The lead can
cancel an active direct child or ask the dispatching session by `send_message` to cancel its
own child. Any other list of steps is accepted as before.

## 5. Lean messages

Every token a team sends is read in full by a model. Calin's own part of the prompt, which holds
however the user rewrites a role, says so:

- A brief points to files and lines instead of pasting them, and carries only the context its
  part needs. A note goes out only when it changes what its receiver does. A lead reads a child's
  diff rather than asking for a description of it.
- A child's report is short and complete: the outcome first; what changed (files, not diffs); how
  it was checked, with commands and counts; what is left open or not verified. No narration, no
  pasted code or logs.

## 6. In the interface

Settings → Agents has a **Team** card (lead role, children at once, levels of children) and, in
each role's editor, **When to dispatch it**, **Model and effort hint**, **May dispatch**, **What
this role is told** (the whole saved prompt as the lead or as a child: `GET
/roles/{name}/prompt?as=`) and **Reset to its default** when a default role has that name. **Add
the missing default roles** appends the defaults the list lacks (`GET /roles/defaults`), so an
install that saved its roles before this change gets the new ones without losing its edits.

### Active time

The task list counts time while at least one session in the task tree is preparing or running.
Overlapping intervals count once. Each agent node in Flow and its chat header show the active
time of that node's session, including earlier turns. Queuing, waiting and review pause the
clock. Resuming adds to the previous total. The time of the last stop stays visible separately.

The server derives intervals from the indexed session status history. A root `Session` carries
the task total. Each `TeamMember`, including the lead, carries its own session's time. Both use
an optional `active_time` with `spent_ms` for closed intervals and `running_since` for the
start of the current interval in Unix milliseconds, or `null` when paused. While paused,
`stopped_at` gives the end of the last active interval, if any. Pinning or renaming a task
leaves this time unchanged. The client advances an open interval locally and hides the
duration when the server omits it.

The recorded state sets the boundary. A workflow that keeps its running slot while it waits
for child sessions continues to count. Background commands after the session enters review
do not. If the server crashes during work, the log records the failure at recovery, so the
interval can include downtime.

## 7. Compatibility

Every new field is optional. Settings saved before this change load as they were: their roles
have no description or hint, and only the lead role may dispatch, as before.
