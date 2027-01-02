/**
 * The states a task can show (README "Colours"): one icon and one colour each, everywhere. "Waiting
 * for agents" is for an agent of the team only: its own turn ended while the sessions it dispatched
 * still work, which is not a "To review".
 */
export type TaskState =
  | "question"
  | "permission"
  | "error"
  | "review"
  | "silent"
  | "working"
  | "waiting"
  | "done";

export const TASK_STATES: readonly TaskState[] = [
  "question",
  "permission",
  "error",
  "review",
  "silent",
  "working",
  "waiting",
  "done",
];

/** What a state is called, and its colour token. */
export const STATE_LOOK: Readonly<Record<TaskState, { label: string; color: string }>> = {
  question: { label: "Question", color: "var(--c-state-question)" },
  permission: { label: "Permission", color: "var(--c-state-permission)" },
  error: { label: "Error", color: "var(--c-state-error)" },
  review: { label: "To review", color: "var(--c-state-review)" },
  silent: { label: "Silent", color: "var(--c-state-question)" },
  working: { label: "Working", color: "var(--c-state-working)" },
  waiting: { label: "Waiting for agents", color: "var(--c-state-working)" },
  done: { label: "Done", color: "var(--c-state-done)" },
};
