import type { GithubLimit } from "@calin/client/gen/GithubLimit";
import type { RepoProblem } from "@calin/client/gen/RepoProblem";
import { resumeTime } from "../flow/AutoResume";

/** Repos that could not be read for the same reason, said once. */
export type ProblemGroup = { reason: string; repos: string[] };

/**
 * One group per reason, in the order the reasons first appear, each with its repos' names once:
 * thirty-five repos that all failed the same way are one line, not thirty-five.
 */
export function groupProblems(problems: readonly RepoProblem[]): ProblemGroup[] {
  const groups = new Map<string, ProblemGroup>();
  for (const problem of problems) {
    const group = groups.get(problem.problem) ?? { reason: problem.problem, repos: [] };
    if (!group.repos.includes(problem.name)) group.repos.push(problem.name);
    groups.set(problem.problem, group);
  }
  return [...groups.values()];
}

/** What a group says: a single repo is named; several are counted, and named in the fold. */
export function groupSummary(group: ProblemGroup): string {
  return group.repos.length === 1
    ? `${group.repos[0]}: ${group.reason}`
    : `Could not read ${group.repos.length} repos: ${group.reason}`;
}

/**
 * The one line for GitHub's hourly budget: reached (nothing is asked until it resets) or nearly
 * spent (what was read is kept until then). `keptAt` is when the lists on screen were read.
 */
export function limitSummary(limit: GithubLimit, keptAt: number | undefined, now: number): string {
  const resumes = resumeTime(limit.resumes_at, now);
  const read =
    keptAt === undefined ? "" : ` The lists show what was read at ${resumeTime(keptAt, now)};`;
  if (limit.reached) {
    return keptAt === undefined
      ? `GitHub's hourly limit is reached. Reads resume at ${resumes}.`
      : `GitHub's hourly limit is reached.${read} reads resume at ${resumes}.`;
  }
  const left = limit.remaining === undefined ? "" : ` (${limit.remaining} left)`;
  return keptAt === undefined
    ? `GitHub's hourly budget is nearly spent${left}. Reads are spaced out until ${resumes}.`
    : `GitHub's hourly budget is nearly spent${left}.${read} they are read again after ${resumes}.`;
}
