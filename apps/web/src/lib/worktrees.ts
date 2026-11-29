import type { WorktreeInfo } from "../gen/WorktreeInfo";
import { sizeWords } from "./attachments";
import { isSettled } from "./delivery";
import { compareText, counted } from "./format";

// The Worktrees page: workspace spec, section 2. Pure.

export type WorktreeSort = "activity" | "size" | "repo";

export type WorktreeFilter = {
  /** A registry repo id; `undefined` for every repo. */
  repo?: string;
  safeOnly: boolean;
  sort: WorktreeSort;
};

/** One worktree, by its session and its session repo. */
export const worktreeKey = (worktree: { session_id: string; session_repo_id: string }): string =>
  `${worktree.session_id}/${worktree.session_repo_id}`;

/** What deleting it would lose beyond what a branch keeps; `undefined` when nothing. */
export function unsavedWords(worktree: WorktreeInfo): string | undefined {
  const parts: string[] = [];
  if (worktree.uncommitted > 0)
    parts.push(counted(worktree.uncommitted, "uncommitted file", "uncommitted files"));
  if (worktree.unpushed > 0)
    parts.push(counted(worktree.unpushed, "unpushed commit", "unpushed commits"));
  return parts.length === 0 ? undefined : parts.join(", ");
}

/**
 * Safe to delete: every pull request merged or closed (none at all is not
 * safe: the work went nowhere yet), nothing uncommitted, nothing unpushed.
 */
export const isSafe = (worktree: WorktreeInfo): boolean =>
  worktree.pull_requests.length > 0 &&
  worktree.pull_requests.every(isSettled) &&
  unsavedWords(worktree) === undefined;

const orders: Record<WorktreeSort, (a: WorktreeInfo, b: WorktreeInfo) => number> = {
  activity: (a, b) => b.last_activity - a.last_activity,
  // Unknown sizes go last.
  size: (a, b) => (b.size_bytes ?? -1) - (a.size_bytes ?? -1),
  repo: (a, b) => compareText(a.repo_name, b.repo_name) || b.last_activity - a.last_activity,
};

/** A worktree's size in words; "size unknown" until it was measured (workspace spec, section 2). */
export const worktreeSize = (worktree: WorktreeInfo): string =>
  worktree.size_bytes === null ? "size unknown" : sizeWords(worktree.size_bytes);

/** True while some size is still being measured: the list is worth reading again. */
export const sizesPending = (worktrees: readonly WorktreeInfo[]): boolean =>
  worktrees.some((one) => one.size_bytes === null);

/** The worktrees to show, filtered and sorted. */
export function viewWorktrees(
  all: readonly WorktreeInfo[],
  filter: WorktreeFilter,
): WorktreeInfo[] {
  return all
    .filter((worktree) => filter.repo === undefined || worktree.repo_id === filter.repo)
    .filter((worktree) => !filter.safeOnly || isSafe(worktree))
    .sort(orders[filter.sort]);
}

/** The repos the list holds, by name, for the filter. */
export function worktreeRepos(all: readonly WorktreeInfo[]): { id: string; name: string }[] {
  const byId = new Map(all.map((worktree) => [worktree.repo_id, worktree.repo_name]));
  return [...byId].map(([id, name]) => ({ id, name })).sort((a, b) => compareText(a.name, b.name));
}
