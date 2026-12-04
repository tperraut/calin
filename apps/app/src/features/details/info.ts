// What the right panel's Info tab says about a task: its steps, its to-dos, its pull requests
// repo by repo, the issues it is linked to, its artifacts. Pure; InfoPanel only draws it.
import type { IssueRef } from "@calin/client/gen/IssueRef";
import type { PlanEntry } from "@calin/client/gen/PlanEntry";
import type { SessionRepo } from "@calin/client/gen/SessionRepo";
import type { StepState } from "@calin/client/gen/StepState";
import type { TaskStep } from "@calin/client/gen/TaskStep";
import type { WorkLink } from "@calin/client/gen/WorkLink";
import type { WorkPullRequest } from "@calin/client/gen/WorkPullRequest";
import { formatDuration } from "@calin/client/words";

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

export type RepoPulls = { repo: string; pulls: WorkPullRequest[] };

/**
 * The pull requests repo by repo: each attached repo in order, with its pull requests or none
 * yet, then the repos of the team's other sessions that opened one.
 */
export function pullsByRepo(
  repos: readonly Pick<SessionRepo, "repo_id" | "name">[],
  pulls: readonly WorkPullRequest[],
): RepoPulls[] {
  const rows: RepoPulls[] = repos.map((repo) => ({
    repo: repo.name,
    pulls: pulls.filter((pull) => pull.repo_id === repo.repo_id),
  }));
  const attached = new Set(repos.map((repo) => repo.repo_id));
  for (const pull of pulls) {
    if (attached.has(pull.repo_id)) continue;
    const name = pull.repository?.split("/").pop() ?? pull.repo_id;
    const row = rows.find((one) => one.repo === name);
    if (row === undefined) rows.push({ repo: name, pulls: [pull] });
    else row.pulls.push(pull);
  }
  return rows;
}

/** "2 of 3 repos": how many repos have a pull request. */
export const pullsCount = (rows: readonly RepoPulls[]): string =>
  rows.length === 0
    ? ""
    : `${rows.filter((row) => row.pulls.length > 0).length} of ${rows.length} repos`;

export type LinkedIssue = { key: string; repo: string; number: number; title: string; url: string };

/** The issue the task started from, then the ones linked to it, each once. */
export function issuesOf(
  started: IssueRef | null,
  links: readonly WorkLink[],
  repoName: (repoId: string) => string,
): LinkedIssue[] {
  const all = [
    ...(started === null ? [] : [{ ...started }]),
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
    });
  }
  return issues;
}

/**
 * A task's artifacts. The server has no model of artifacts yet (README "Not designed yet": how
 * an artifact is made), so there are none to list; the panel says so.
 */
export function artifactsOf(): { available: false } {
  return { available: false };
}
