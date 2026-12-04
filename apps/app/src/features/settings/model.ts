// What the settings pages say and the small rules behind them. Pure; the pages only draw it.
import type { Effort } from "@calin/client/gen/Effort";
import type { PermissionMode } from "@calin/client/gen/PermissionMode";
import type { Role } from "@calin/client/gen/Role";
import type { RunnerModel } from "@calin/client/gen/RunnerModel";
import type { SessionStatus } from "@calin/client/gen/SessionStatus";
import type { WorktreeInfo } from "@calin/client/gen/WorktreeInfo";
import type { WorktreeRetention } from "@calin/client/gen/WorktreeRetention";

const RUNNER_NAMES: Readonly<Record<string, string>> = { claude: "Claude Code", codex: "Codex" };

/** A runner as the user knows it: "Claude Code", else its id. */
export const runnerLabel = (id: string): string => RUNNER_NAMES[id] ?? id;

/** A runner and model pair as one line: "Codex · gpt-6", or the runner alone for its own default. */
export const pairLabel = (pair: RunnerModel): string =>
  pair.model === null ? runnerLabel(pair.runner) : `${runnerLabel(pair.runner)} · ${pair.model}`;

export const EFFORTS: readonly { value: Effort; label: string }[] = [
  { value: "low", label: "Low" },
  { value: "medium", label: "Medium" },
  { value: "high", label: "High" },
  { value: "xhigh", label: "Extra high" },
];

export const PERMISSIONS: readonly { value: PermissionMode; label: string; hint: string }[] = [
  { value: "ask", label: "Ask", hint: "Every tool call waits for you." },
  {
    value: "accept_edits",
    label: "Accept edits",
    hint: "Commands wait for you; file edits inside the repos are allowed.",
  },
  { value: "autonomous", label: "Autonomous", hint: "Nothing waits for you." },
];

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

/** A role with nothing set but its name: it runs on whatever the settings default to. */
export const newRole = (name: string): Role => ({ name, instructions: "" });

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

/** When a window resets, as a few words ("in 2 h"); nothing when the server gives no time. */
export function resetsIn(at: number | null, now: number = Date.now()): string | undefined {
  if (at === null) return undefined;
  const minutes = Math.max(0, Math.round((at - now) / 60_000));
  if (minutes < 60) return `resets in ${minutes} min`;
  if (minutes < 2 * 24 * 60) return `resets in ${Math.round(minutes / 60)} h`;
  return `resets in ${Math.round(minutes / (24 * 60))} d`;
}
