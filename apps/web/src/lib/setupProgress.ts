import type { Item } from "../gen/Item";
import type { TranscriptEntry } from "../state/sessionReducer";

// The setup of a recreated worktree, told while it runs and when it failed:
// workspace spec, section 2, "Setup progress". Pure.

/** A repo whose latest setup runs, or failed. */
export type SetupNotice = {
  /** The setup item's id. */
  key: string;
  /** The repo's name, as the setup item names it. */
  repo: string;
  state: "running" | "failed";
  /** When the setup started, Unix milliseconds. */
  startedAt: number;
  /** All it printed so far, as the item holds it. */
  log: string;
};

/** How many of the last lines a notice shows. */
export const TAIL_LINES = 6;

function setupOf(item: Item): { repo: string; log: string } | undefined {
  const content = item.content;
  if (content.kind !== "tool" || content.name !== "setup") return undefined;
  const input = content.input;
  const repo =
    typeof input === "object" && input !== null && !Array.isArray(input) ? input.repo : undefined;
  return typeof repo === "string" ? { repo, log: content.output ?? "" } : undefined;
}

/** The repos whose latest setup is running or failed, in the order they first ran. */
export function setupNotices(transcript: readonly TranscriptEntry[]): SetupNotice[] {
  const latest = new Map<string, SetupNotice | undefined>();
  for (const entry of transcript) {
    if (entry.kind !== "item") continue;
    const setup = setupOf(entry.item);
    if (setup === undefined) continue;
    // A setup that will not finish is no longer running.
    const state = entry.interrupted ? "interrupted" : entry.item.status;
    latest.set(
      setup.repo,
      state === "running" || state === "failed"
        ? { key: entry.item.id, repo: setup.repo, state, startedAt: entry.ts, log: setup.log }
        : undefined,
    );
  }
  return [...latest.values()].filter((notice) => notice !== undefined);
}

/** The last `count` lines of `log` that hold something. */
export function lastLines(log: string, count = TAIL_LINES): string {
  return log
    .split("\n")
    .filter((line) => line.trim() !== "")
    .slice(-count)
    .join("\n");
}
