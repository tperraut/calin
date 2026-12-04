// What a session looks like as a task in the list: its state, its group, the counts. This is
// the one place that reads `Session.status` for it; everything else asks here.
import type { Session } from "@calin/client/gen/Session";
import type { TaskState } from "../ui/states";
import { isPinned } from "./pins";

/** The groups of the Current tasks list, in their order, then the archived ones. */
export type TaskGroup = "pinned" | "needs-you" | "in-progress" | "done";
export const TASK_GROUPS: readonly TaskGroup[] = ["pinned", "needs-you", "in-progress", "done"];
export const GROUP_LABEL: Readonly<Record<TaskGroup, string>> = {
  pinned: "Pinned",
  "needs-you": "Needs you",
  "in-progress": "In progress",
  done: "Done",
};

/**
 * Why a waiting session waits. The wire has no reason yet (the team-model lot adds one as an
 * optional field): a session that waits shows a question until then. Read the field here.
 */
function waitingState(_session: Session): TaskState {
  return "question";
}

/** The state a task shows: its icon and colour everywhere (README "Colours"). */
export function taskStateOf(session: Session): TaskState {
  switch (session.status) {
    case "waiting":
      return waitingState(session);
    case "review":
      return "review";
    case "failed":
      return "error";
    case "done":
    case "cancelled":
      return "done";
    case "queued":
    case "preparing":
    case "running":
    case "shipping":
      return "working";
  }
}

/** The group of a task that is not archived. */
export function taskGroupOf(session: Session): TaskGroup {
  if (isPinned(session)) return "pinned";
  const state = taskStateOf(session);
  if (state === "working") return "in-progress";
  if (state === "done") return "done";
  return "needs-you";
}

/** A task is a root session: the sessions it dispatched are its agents' work, not tasks. */
export const isTask = (session: Session): boolean => session.parent_session_id === null;

const newestFirst = (a: Session, b: Session): number => b.updated_at - a.updated_at;

export type TaskList = {
  groups: { group: TaskGroup; tasks: Session[] }[];
  archived: Session[];
  /** Tasks that are not archived. */
  current: number;
};

/** The Current tasks list: each non-empty group in order, newest first, then the archived. */
export function listTasks(sessions: readonly Session[]): TaskList {
  const tasks = sessions.filter(isTask);
  const live = tasks.filter((session) => session.archived !== true).sort(newestFirst);
  return {
    groups: TASK_GROUPS.map((group) => ({
      group,
      tasks: live.filter((session) => taskGroupOf(session) === group),
    })).filter((entry) => entry.tasks.length > 0),
    archived: tasks.filter((session) => session.archived === true).sort(newestFirst),
    current: live.length,
  };
}

export type TaskCounts = { running: number; needYou: number; review: number };

/** What the status bar counts, over tasks that are not archived. */
export function countTasks(sessions: readonly Session[]): TaskCounts {
  const counts: TaskCounts = { running: 0, needYou: 0, review: 0 };
  for (const session of sessions) {
    if (!isTask(session) || session.archived === true) continue;
    const state = taskStateOf(session);
    if (state === "working") counts.running += 1;
    else if (state === "review") counts.review += 1;
    else if (state !== "done") counts.needYou += 1;
  }
  return counts;
}

/** How many pull requests a task row counts: the ones it opened and the ones linked to it. */
export const pullRequestCount = (session: Session): number =>
  session.pull_requests.length + session.linked_pull_requests.length;
