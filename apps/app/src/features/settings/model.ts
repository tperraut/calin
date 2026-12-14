// What the settings pages say and the small rules behind them. Pure; the pages only draw it.
import type { Role } from "@calin/client/gen/Role";
import type { RunnerModel } from "@calin/client/gen/RunnerModel";
import type { SessionStatus } from "@calin/client/gen/SessionStatus";
import type { WorktreeInfo } from "@calin/client/gen/WorktreeInfo";
import type { WorktreeRetention } from "@calin/client/gen/WorktreeRetention";
import { runnerLabel } from "../../model/choices";

/** A runner and model pair as one line: "Codex · gpt-6", or the runner alone for its own default. */
export const pairLabel = (pair: RunnerModel): string =>
  pair.model === null ? runnerLabel(pair.runner) : `${runnerLabel(pair.runner)} · ${pair.model}`;

/** A change of one value of a record: `undefined` removes the key (the CLI's own default). */
export function withEntry<V>(
  record: Readonly<Record<string, V>> | undefined,
  key: string,
  value: V | undefined,
): Record<string, V> {
  const next = { ...record };
  if (value === undefined) delete next[key];
  else next[key] = value;
  return next;
}

/** The list with the item at `from` moved by `by` places; the same list when it cannot move. */
export function moved<T>(list: readonly T[], from: number, by: -1 | 1): T[] {
  const to = from + by;
  const next = [...list];
  if (to < 0 || to >= next.length) return next;
  [next[from], next[to]] = [next[to] as T, next[from] as T];
  return next;
}

export const samePair = (a: RunnerModel, b: RunnerModel): boolean =>
  a.runner === b.runner && a.model === b.model;

/** A role with nothing set but its name: it runs on whatever the lead or the settings choose. */
export const newRole = (name: string): Role => ({
  name,
  instructions: "",
  description: "",
  hint: "",
});

/** `roles` followed by each default role whose name none of them has. */
export const withMissingDefaults = (roles: readonly Role[], defaults: readonly Role[]): Role[] => [
  ...roles,
  ...defaults.filter((one) => !roles.some((role) => role.name === one.name)),
];

/** The retention numbers, with 0 for what the server stores as absent: 0 means no limit. */
export const retentionOf = (stored: WorktreeRetention | undefined | null): WorktreeRetention =>
  stored ?? { keep_finished: 0, idle_days: 0, archived_days: 0 };

/** Where a worktree stands: what the user can safely do with it. */
export type WorktreeState = "in-use" | "unsaved" | "safe";

const BUSY: readonly SessionStatus[] = [
  "queued",
  "preparing",
  "running",
  "waiting",
  "review",
  "shipping",
];

/**
 * Safe to delete (docs/guide.md, "Cleaning up worktrees"): nothing uncommitted, nothing
 * unpushed, no session still on it, and either every pull request merged or closed or, with no
 * pull request, the branch pushed to its own branch on the remote.
 */
export function worktreeState(worktree: WorktreeInfo): WorktreeState {
  if (BUSY.includes(worktree.session_status)) return "in-use";
  if (worktree.uncommitted > 0 || worktree.unpushed > 0) return "unsaved";
  const done = worktree.pull_requests.every(
    (pull) => pull.state === "merged" || pull.state === "closed",
  );
  const shipped = worktree.pull_requests.length > 0 ? done : worktree.upstream;
  return shipped ? "safe" : "unsaved";
}

/** A size in bytes as a few characters; "size unknown" while the server has not measured it. */
export function sizeOf(bytes: number | null): string {
  if (bytes === null) return "size unknown";
  const units = ["B", "kB", "MB", "GB"];
  let value = bytes;
  let unit = 0;
  while (value >= 1000 && unit < units.length - 1) {
    value /= 1000;
    unit += 1;
  }
  return `${unit === 0 ? value : value.toFixed(1)} ${units[unit]}`;
}

const WINDOW_NAMES: Readonly<Record<string, string>> = {
  five_hour: "5-hour window",
  seven_day: "7-day window",
};

/** A window's name as people say it; an unknown one keeps the server's name. */
export const windowLabel = (name: string): string =>
  WINDOW_NAMES[name] ?? name.replaceAll("_", " ");

/** How long until `at`, as a few words ("in 2 h", "in 9 min"); "in 0 min" once it passed. */
export function untilOf(at: number, now: number = Date.now()): string {
  const minutes = Math.max(0, Math.round((at - now) / 60_000));
  if (minutes < 60) return `in ${minutes} min`;
  if (minutes < 2 * 24 * 60) return `in ${Math.round(minutes / 60)} h`;
  return `in ${Math.round(minutes / (24 * 60))} d`;
}

/** When a window resets, as a few words ("resets in 2 h"); nothing when the server gives no time. */
export function resetsIn(at: number | null, now: number = Date.now()): string | undefined {
  return at === null ? undefined : `resets ${untilOf(at, now)}`;
}
