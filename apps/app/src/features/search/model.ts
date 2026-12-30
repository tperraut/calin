// Search: what can be found, and how a query picks from it. Pure; the page only draws it.
import type { Session } from "@calin/client/gen/Session";
import type { WorkIssue } from "@calin/client/gen/WorkIssue";
import type { WorkPullRequest } from "@calin/client/gen/WorkPullRequest";
import {
  GITHUB_LABEL,
  GITHUB_LISTS,
  href,
  SETTINGS_LABEL,
  SETTINGS_PAGES,
  taskHref,
} from "../../app/address";
import { keysFor, type Shortcut } from "../../app/keys";
import { isTask, taskStateOf } from "../../model/task";
import { STATE_LOOK } from "../../ui/states";
import { previewParam } from "../github/model";

export type ResultGroup = "Task" | "Pull request" | "Issue" | "Action";

export type Result = {
  id: string;
  group: ResultGroup;
  label: string;
  /** A few words after the label: the task's state, the repo of an item. */
  detail?: string;
  /** The keys of an action that has some, as the tooltips write them. */
  keys?: string;
  /** The address the result opens. */
  to: string;
  /** What the query is matched against, lower case. */
  haystack: string;
};

/** The most results shown: a longer list is a query that says too little. */
export const MAX_RESULTS = 50;
/** What the page lists before anything is typed. */
const RECENT_TASKS = 8;

const lower = (parts: readonly (string | undefined)[]): string =>
  parts
    .filter((part): part is string => part !== undefined)
    .join(" ")
    .toLowerCase();

/** The tasks, newest activity first, the archived last. */
export function taskResults(sessions: readonly Session[]): Result[] {
  const tasks = sessions.filter(isTask);
  const order = (a: Session, b: Session) =>
    Number(a.archived === true) - Number(b.archived === true) || b.updated_at - a.updated_at;
  return [...tasks].sort(order).map((session) => {
    const state = STATE_LOOK[taskStateOf(session)].label;
    return {
      id: `task:${session.id}`,
      group: "Task",
      label: session.title,
      detail: session.archived === true ? `${state}, archived` : state,
      to: taskHref(session.id),
      haystack: lower([
        session.title,
        session.branch ?? undefined,
        ...session.attached_repos.map((repo) => repo.name),
      ]),
    };
  });
}

type Named = {
  repoKey: (item: { repo_id: string; repository?: string }) => string;
  repoName: (item: { repo_id: string; repository?: string }) => string;
};

export function pullResults(pulls: readonly WorkPullRequest[], names: Named): Result[] {
  return pulls.map((pull) => ({
    id: `pull:${pull.repo_id}#${pull.number}`,
    group: "Pull request",
    label: `${pull.title} #${pull.number}`,
    detail: names.repoName(pull),
    to: href({
      view: "github",
      list: "pulls",
      preview: previewParam(names.repoKey(pull), pull.number),
    }),
    haystack: lower([
      pull.title,
      `#${pull.number}`,
      names.repoName(pull),
      pull.branch ?? undefined,
      pull.author ?? undefined,
    ]),
  }));
}

export function issueResults(issues: readonly WorkIssue[], names: Named): Result[] {
  return issues.map(({ repo_id, issue }) => ({
    id: `issue:${repo_id}#${issue.number}`,
    group: "Issue",
    label: `${issue.title} #${issue.number}`,
    detail: names.repoName({ repo_id }),
    to: href({
      view: "github",
      list: "issues",
      preview: previewParam(names.repoKey({ repo_id }), issue.number),
    }),
    haystack: lower([
      issue.title,
      `#${issue.number}`,
      names.repoName({ repo_id }),
      ...issue.labels,
    ]),
  }));
}

/** The places and commands of the app, with their keys. */
export function actionResults(shortcuts: readonly Shortcut[]): Result[] {
  const action = (id: string, label: string, to: string, keys?: string): Result => ({
    id: `action:${id}`,
    group: "Action",
    label,
    keys,
    to,
    haystack: label.toLowerCase(),
  });
  return [
    action("new", "New task", href({ view: "new" }), keysFor("new", shortcuts)),
    action(
      "home-terminal",
      "Home terminal",
      href({ view: "terminal" }),
      keysFor("home", shortcuts),
    ),
    action("archived", "Archived tasks", href({ view: "archived" })),
    ...GITHUB_LISTS.map((list) =>
      action(`github-${list}`, `GitHub: ${GITHUB_LABEL[list]}`, href({ view: "github", list })),
    ),
    ...SETTINGS_PAGES.map((page) =>
      action(
        `settings-${page}`,
        `Settings: ${SETTINGS_LABEL[page]}`,
        href({ view: "settings", page }),
      ),
    ),
  ];
}

/**
 * What a query finds: every word of it must be in the result, in any order. An empty query lists
 * the latest tasks and then the actions. Titles that start with the query come first.
 */
export function search(query: string, all: readonly Result[]): Result[] {
  const words = query
    .toLowerCase()
    .split(/\s+/)
    .filter((word) => word !== "");
  if (words.length === 0) {
    const tasks = all.filter((result) => result.group === "Task").slice(0, RECENT_TASKS);
    return [...tasks, ...all.filter((result) => result.group === "Action")];
  }
  const found = all.filter((result) => words.every((word) => result.haystack.includes(word)));
  const starts = (result: Result) => Number(!result.label.toLowerCase().startsWith(words[0] ?? ""));
  return found
    .map((result, at) => ({ result, at }))
    .sort((a, b) => starts(a.result) - starts(b.result) || a.at - b.at)
    .map(({ result }) => result)
    .slice(0, MAX_RESULTS);
}
