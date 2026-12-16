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
the task's branches without asking, and never pushes directly to a default branch.

The planner merges a pull request only with the user's explicit authorization. A request to
merge a specific pull request is sufficient. The planner respects GitHub's required checks and
reviews and reports any blocker without asking the user to confirm the same request again.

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
state, tokens and cost. A lead calls it before a round of dispatches when limits or spend matter.

## 4. Lean messages

Every token a team sends is read in full by a model. Calin's own part of the prompt, which holds
however the user rewrites a role, says so:

- A brief points to files and lines instead of pasting them, and carries only the context its
  part needs. A note goes out only when it changes what its receiver does. A lead reads a child's
  diff rather than asking for a description of it.
- A child's report is short and complete: the outcome first; what changed (files, not diffs); how
  it was checked, with commands and counts; what is left open or not verified. No narration, no
  pasted code or logs.

## 5. In the interface

Settings → Agents has a **Team** card (lead role, children at once, levels of children) and, in
each role's editor, **When to dispatch it**, **Model and effort hint**, **May dispatch**, **What
this role is told** (the whole saved prompt as the lead or as a child: `GET
/roles/{name}/prompt?as=`) and **Reset to its default** when a default role has that name. **Add
the missing default roles** appends the defaults the list lacks (`GET /roles/defaults`), so an
install that saved its roles before this change gets the new ones without losing its edits.

## 6. Compatibility

Every new field is optional. Settings saved before this change load as they were: their roles
have no description or hint, and only the lead role may dispatch, as before.
