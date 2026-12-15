// What the right panel's Info tab says about a task: its steps, its to-dos, its pull requests
// repo by repo, the issues it is linked to. Pure; InfoPanel only draws it.
import type { IssueRef } from "@calin/client/gen/IssueRef";
import type { LinkOrigin } from "@calin/client/gen/LinkOrigin";
import type { PlanEntry } from "@calin/client/gen/PlanEntry";
import type { SessionRepo } from "@calin/client/gen/SessionRepo";
import type { StepState } from "@calin/client/gen/StepState";
import type { TaskStep } from "@calin/client/gen/TaskStep";
import type { WorkLink } from "@calin/client/gen/WorkLink";
import type { WorkPullRequest } from "@calin/client/gen/WorkPullRequest";
import { formatDuration } from "@calin/client/words";
import { byNumber } from "../../model/task";

type Look = { label: string; color: string; hollow: boolean };

/** A step's dot and words: done in green, the one under way in its state's colour. */
export const STEP_LOOK: Readonly<Record<StepState, Look>> = {
  pending: { label: "to do", color: "var(--c-muted)", hollow: true },
  running: { label: "running", color: "var(--c-state-working)", hollow: false },
  done: { label: "done", color: "var(--c-state-done)", hollow: false },
  failed: { label: "failed", color: "var(--c-state-error)", hollow: false },
  needs_user: { label: "needs you", color: "var(--c-state-question)", hollow: false },
};

/** What the right of a step's row says: the time it took, else where it stands. */
export function stepTime(step: TaskStep, now: number): string {
  if (step.spent_ms !== null) return formatDuration(step.spent_ms);
  if (step.state === "running" && step.started_at !== null)
    return `running · ${formatDuration(now - step.started_at)}`;
  return step.state === "pending" ? "" : STEP_LOOK[step.state].label;
}

/** The step under way: the one the panel marks. */
export const currentStep = (steps: readonly TaskStep[]): number =>
  steps.findIndex((step) => step.state === "running" || step.state === "needs_user");

/** To-dos are the lead's task list (`plan_updated`); the done ones are ticked. */
export const todosOf = (
  plan: readonly PlanEntry[],
): { text: string; done: boolean; now: boolean }[] =>
  plan.map((entry) => ({
    text: entry.content,
    done: entry.status === "completed",
    now: entry.status === "in_progress",
  }));

export type RepoPulls = {
  repo: string;
  /** The repo's worktree in this task, for the editor buttons; absent for a repo not attached. */
  path?: string;
  pulls: WorkPullRequest[];
};

/**
 * The pull requests repo by repo: each attached repo in order, with its pull requests or none
 * yet, then the repos of the team's other sessions that opened one.
 *
 * `repositoryOf` gives an attached repo's `owner/name` on GitHub, when known: a pull request
 * that names that repository belongs to the attached repo, whatever repo id it came in under
 * and whatever the clone's folder is called.
 */
export function pullsByRepo(
  repos: readonly (Pick<SessionRepo, "repo_id" | "name"> & { path?: string })[],
  pulls: readonly WorkPullRequest[],
  repositoryOf: (repoId: string) => string | undefined = () => undefined,
): RepoPulls[] {
  const rows: (RepoPulls & { repository?: string })[] = repos.map((repo) => ({
    repo: repo.name,
    ...(repo.path === undefined ? {} : { path: repo.path }),
    repository: repositoryOf(repo.repo_id)?.toLowerCase(),
    pulls: pulls.filter((pull) => pull.repo_id === repo.repo_id),
  }));
  const attached = new Set(repos.map((repo) => repo.repo_id));
  for (const pull of pulls) {
    if (attached.has(pull.repo_id)) continue;
    const repository = pull.repository?.toLowerCase();
    const name = pull.repository?.split("/").pop() ?? pull.repo_id;
    const row =
      rows.find((one) => repository !== undefined && one.repository === repository) ??
      rows.find((one) => one.repo === name);
    if (row === undefined) rows.push({ repo: name, repository, pulls: [pull] });
    else row.pulls.push(pull);
  }
  // The repository was only there to match: a row is its name, its worktree and its pulls.
  return rows.map((row) => ({
    repo: row.repo,
    ...(row.path === undefined ? {} : { path: row.path }),
    pulls: row.pulls.toSorted(byNumber),
  }));
}

/** Which linked session a pull request's code is in: the one that opened it, else its branch's. */
const ORIGIN_RANK: Readonly<Record<string, number>> = { opened: 0, branch: 1 };

/**
 * The worktree a pull request's code is in, for its editor buttons: the repo's worktree in the
 * session that opened it (a task can hold several pull requests of one repo, each from its own
 * session). `reposOf` gives a session's repos once read. Absent when no linked session has it.
 */
export function worktreeOf(
  pull: Pick<WorkPullRequest, "repo_id" | "branch" | "sessions">,
  reposOf: (
    sessionId: string,
  ) => readonly Pick<SessionRepo, "repo_id" | "path" | "branch">[] | undefined,
): string | undefined {
  const rank = (origin: string) => ORIGIN_RANK[origin] ?? 2;
  const linked = [...pull.sessions].sort((a, b) => rank(a.origin) - rank(b.origin));
  for (const session of linked) {
    const repos = reposOf(session.session_id) ?? [];
    const repo =
      repos.find((one) => one.repo_id === pull.repo_id) ??
      repos.find((one) => pull.branch !== null && one.branch === pull.branch);
    if (repo !== undefined) return repo.path;
  }
  return undefined;
}

/** "2 of 3 repos": how many repos have a pull request. */
export const pullsCount = (rows: readonly RepoPulls[]): string =>
  rows.length === 0
    ? ""
    : `${rows.filter((row) => row.pulls.length > 0).length} of ${rows.length} repos`;

export type LinkedIssue = {
  key: string;
  repo: string;
  number: number;
  title: string;
  url: string;
  origin: LinkOrigin;
};

/** How an issue came to the task, when that is worth saying beside it. */
export const issueOrigin = (origin: LinkOrigin): string =>
  origin === "started_from" ? "started from" : origin === "opened" ? "created here" : "";

/** The issue the task started from, then the ones linked to it, each once. */
export function issuesOf(
  started: IssueRef | null,
  links: readonly WorkLink[],
  repoName: (repoId: string) => string,
): LinkedIssue[] {
  const all = [
    ...(started === null ? [] : [{ ...started, origin: "started_from" as const }]),
    ...links.filter((link) => link.kind === "issue"),
  ];
  const seen = new Set<string>();
  const issues: LinkedIssue[] = [];
  for (const issue of all) {
    const key = `${issue.repo_id}#${issue.number}`;
    if (seen.has(key)) continue;
    seen.add(key);
    issues.push({
      key,
      repo: repoName(issue.repo_id),
      number: issue.number,
      title: issue.title,
      url: issue.url,
      origin: issue.origin,
    });
  }
  return issues;
}
