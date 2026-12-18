# Task preferences

Settings → Behaviour selects idle handoff (Off, Observe, Ask every time, Start fresh automatically)
and recoverable workflow output (Off or On). Each can fall back to the server environment.
New Task can override either value independently. Store only explicit overrides in session.json.
When a task uses the default, read the current setting at the next follow-up, workflow check or
tool request. Existing tasks and clients that omit these fields inherit the defaults.
Use the task override first, then the saved setting, then the launch variable, then Off.
Explicit Off overrides an enabled launch variable. The mock thresholds remain dry-run only.

The optional task_preferences object has idle_handoff (off, observe, ask, fresh) and
check_output (boolean). Changing Settings does not change task overrides. Children inherit
the parent's overrides. Only root tasks can start fresh after idle time. Check capture,
tool discovery and reads honor the calling session's policy. Disabling access keeps saved files.

For [idle handoff](2026-12-17-idle-handoff.md), Ask uses the same eligibility rules as
automatic handoff. The web app sends idle = "check" with a message. If a choice is needed,
POST messages returns 200 with after_seq before recording the message or moving uploads.
Cancel keeps the draft. Resume or Start fresh resubmits once with idle = {"resume": n}
or {"fresh": n} using that sequence. Reject stale replies before taking uploads.
Check eligibility again at dispatch. When a fresh start is unsafe, resume.
A sent message still returns 202. Clients without the choice protocol resume in Ask mode.
An explicit /resume prefix bypasses the question. Never hold a slot while waiting for a choice.
