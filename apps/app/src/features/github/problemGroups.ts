import type { GithubLimit } from "@calin/client/gen/GithubLimit";
import type { RepoProblem } from "@calin/client/gen/RepoProblem";
import { resumeTime } from "../flow/AutoResume";
import type { ReadTimes } from "./work";

/** Repos that could not be read for the same reason, said once. */
export type ProblemGroup = { reason: string; repos: string[]; keptAt?: number };

/**
 * One group per reason, in the order the reasons first appear, each with its repos' names once:
 * thirty-five repos that all failed the same way are one line, not thirty-five. `keptAt` is when
 * the oldest rows still shown for one of them were read.
 */
export function groupProblems(problems: readonly RepoProblem[]): ProblemGroup[] {
  const groups = new Map<string, ProblemGroup>();
  for (const problem of problems) {
    const group = groups.get(problem.problem) ?? { reason: problem.problem, repos: [] };
    if (!group.repos.includes(problem.name)) group.repos.push(problem.name);
    // The server writes an absent `kept_at` as null.
    if (typeof problem.kept_at === "number")
      group.keptAt = Math.min(group.keptAt ?? Infinity, problem.kept_at);
    groups.set(problem.problem, group);
  }
  return [...groups.values()];
}

/** What a group says: a single repo is named; several are counted, and named in the fold. */
export function groupSummary(group: ProblemGroup, now: number): string {
  const said =
    group.repos.length === 1
      ? `${group.repos[0]}: ${group.reason}`
      : `Could not read ${group.repos.length} repos: ${group.reason}`;
  return group.keptAt === undefined
    ? said
    : `${said} (showing what was read at ${resumeTime(group.keptAt, now)})`;
}

/** When the list on screen was read from GitHub, and when it is read again. */
export function readSummary(times: ReadTimes, now: number): string {
  const read = `Read from GitHub at ${resumeTime(times.at, now)}.`;
  if (times.next === undefined) return read;
  return times.next <= now
    ? `${read} Next read: due now.`
    : `${read} Next read at ${resumeTime(times.next, now)}.`;
}

/**
 * The one line for GitHub's hourly budget: reached (nothing is asked until it resets) or nearly
 * spent (reads are spaced out until then). `times` are those of the lists on screen.
 */
export function limitSummary(
  limit: GithubLimit,
  times: ReadTimes | undefined,
  now: number,
): string {
  const resumes = resumeTime(limit.resumes_at, now);
  const read =
    times === undefined ? "" : ` The lists show what was read at ${resumeTime(times.at, now)};`;
  if (limit.reached) {
    return times === undefined
      ? `GitHub's hourly limit is reached. Reads resume at ${resumes}.`
      : `GitHub's hourly limit is reached.${read} reads resume at ${resumes}.`;
  }
  const left = typeof limit.remaining === "number" ? ` (${limit.remaining} left)` : "";
  const spent = `GitHub's hourly budget is nearly spent${left}.`;
  if (times?.next === undefined) return `${spent} Reads are spaced out until ${resumes}.`;
  const next = times.next <= now ? "is due now" : `is at ${resumeTime(times.next, now)}`;
  return `${spent}${read} the next read ${next}.`;
}
