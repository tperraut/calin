// What a session looks like as a task in the list: its state, its group, the counts. This is
// the one place that reads `Session.attention` for it; everything else asks here.
import type { Attention } from "@calin/client/gen/Attention";
import type { CheckState } from "@calin/client/gen/CheckState";
import type { PullRequestState } from "@calin/client/gen/PullRequestState";
import type { Session } from "@calin/client/gen/Session";
import type { SessionStatus } from "@calin/client/gen/SessionStatus";
import type { WorkPullRequest } from "@calin/client/gen/WorkPullRequest";
import type { TaskState } from "../ui/states";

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
 * The state a task shows for each attention the server gives (README "Colours"). A plan limit
 * shows as an error: the prototype's "reached its 5-hour limit" card is an error. A stopped task
 * is a done one.
 */
const STATE_OF_ATTENTION: Readonly<Record<Attention, TaskState>> = {
  question: "question",
  permission: "permission",
  limit: "error",
  error: "error",
  review: "review",
  working: "working",
  done: "done",
  stopped: "done",
};

/** The state an attention shows, for a task and for each agent of its team. */
export const stateOfAttention = (attention: Attention): TaskState => STATE_OF_ATTENTION[attention];

/** What the hover card says about each attention, in a line. */
export const ATTENTION_TEXT: Readonly<Record<Attention, string>> = {
  question: "Needs you: an agent asks a question.",
  permission: "Needs you: an agent asks your permission.",
  limit: "Error: a plan limit was reached.",
  error: "Error: the task failed.",
  review: "To review: read the result, then accept it or send it back.",
  working: "Working. Nothing is needed from you.",
  done: "Done. Nothing is left to do.",
  stopped: "Stopped.",
};

/** The attention the server gave; the index fills it for every session it lists. */
export const attentionOf = (session: Session): Attention => session.attention ?? "working";

/** The state a task shows: its icon and colour everywhere (README "Colours"). */
export const taskStateOf = (session: Session): TaskState => stateOfAttention(attentionOf(session));

/** The group of a task that is not archived. */
export function taskGroupOf(session: Session): TaskGroup {
  if (session.pinned === true) return "pinned";
  const state = taskStateOf(session);
  if (state === "working") return "in-progress";
  if (state === "done") return "done";
  return "needs-you";
}

/**
 * The statuses the server takes each action in, so a control shows only where it works. They
 * restate the manager's guards in `calin-core`: `interrupt` (a turn, or one waiting for a
 * slot) and `stop` (anything not over).
 */
export const canInterrupt = (status: SessionStatus): boolean =>
  status === "running" || status === "waiting" || status === "queued";
export const isOpen = (status: SessionStatus): boolean =>
  status !== "done" && status !== "failed" && status !== "cancelled";
export const canStop = isOpen;

/** A task is a root session: the sessions it dispatched are its agents' work, not tasks. */
export const isTask = (session: Session): boolean => session.parent_session_id === null;

const lastUpdatedFirst = (a: Session, b: Session): number => b.updated_at - a.updated_at;
const newestCreatedFirst = (a: Session, b: Session): number =>
  b.created_at - a.created_at || a.id.localeCompare(b.id);

export type TaskList = {
  groups: { group: TaskGroup; tasks: Session[] }[];
  archived: Session[];
  /** Tasks that are not archived. */
  current: number;
};

/** The Current tasks list: each non-empty group in order, newest first, then the archived. */
export function listTasks(sessions: readonly Session[]): TaskList {
  const tasks = sessions.filter(isTask);
  const live = tasks.filter((session) => session.archived !== true);
  return {
    groups: TASK_GROUPS.map((group) => ({
      group,
      tasks: live
        .filter((session) => taskGroupOf(session) === group)
        .sort(group === "in-progress" ? newestCreatedFirst : lastUpdatedFirst),
    })).filter((entry) => entry.tasks.length > 0),
    archived: tasks.filter((session) => session.archived === true).sort(lastUpdatedFirst),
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

export type PullLine = {
  number: number;
  state?: PullRequestState;
  checks?: CheckState;
};

/** One repo of a task's card, with the pull requests of the task in it. */
export type RepoLine = { repoId: string; name: string; pulls: PullLine[] };

/** The order a repo's pull requests are listed in: by number, the lowest first. */
export const byNumber = (a: { number: number }, b: { number: number }): number =>
  a.number - b.number;

/** The repo a pull request of unknown repo is listed under. */
export const UNKNOWN_REPO = "";

/**
 * What the card of a task lists: its repos in order, then the repos only its pull requests
 * name, each with the pull requests it opened and the ones linked to it. `nameOf` names a repo
 * the task did not attach.
 */
export function repoLines(
  session: Session,
  nameOf: (repoId: string) => string,
  listed: readonly WorkPullRequest[] = [],
): RepoLine[] {
  const lines = new Map<string, RepoLine>();
  for (const repo of session.attached_repos) {
    lines.set(repo.repo_id, { repoId: repo.repo_id, name: repo.name, pulls: [] });
  }
  const lineOf = (repoId: string | undefined): RepoLine => {
    const id = repoId ?? UNKNOWN_REPO;
    let line = lines.get(id);
    if (line === undefined) {
      line = { repoId: id, name: id === UNKNOWN_REPO ? "Repo unknown" : nameOf(id), pulls: [] };
      lines.set(id, line);
    }
    return line;
  };
  for (const pull of session.pull_requests) {
    lineOf(pull.repo_id).pulls.push({
      number: pull.number,
      state: pull.state,
      checks: pull.checks,
    });
  }
  for (const link of session.linked_pull_requests) {
    const line = lineOf(link.repo_id);
    if (!line.pulls.some((pull) => pull.number === link.number)) {
      const known = listed.find(
        (pull) => pull.repo_id === link.repo_id && pull.number === link.number && !pull.unread,
      );
      line.pulls.push({ number: link.number, state: known?.state, checks: known?.checks });
    }
  }
  return [...lines.values()].map((line) => ({ ...line, pulls: line.pulls.toSorted(byNumber) }));
}
