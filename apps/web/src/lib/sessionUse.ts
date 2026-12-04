import type { LimitWindow } from "@calin/client/gen/LimitWindow";
import type { RunnerLimits } from "@calin/client/gen/RunnerLimits";
import type { SessionUsage } from "@calin/client/gen/SessionUsage";
import { compactCount, formatCost } from "./format";

// What a session used and the plan windows of its runners, as every session shows them
// (integrations spec, section 1, "What every session shows"). Pure.

/** A session's own use plus each child's. */
export function treeUsage(
  own: SessionUsage,
  children: readonly (SessionUsage | null | undefined)[],
) {
  return children.reduce<SessionUsage>(
    (sum, child) => ({
      cost_usd: sum.cost_usd + (child?.cost_usd ?? 0),
      tokens: sum.tokens + (child?.tokens ?? 0),
    }),
    own,
  );
}

/**
 * The use of the tree a session belongs to: its own running totals, which
 * are live, and the other sessions' of the tree as the list has them.
 */
export function sessionTreeUsage(
  own: { cost_usd: number; tokens_in: number; tokens_out: number } | null,
  sessionId: string,
  tree: readonly { id: string; usage?: SessionUsage | null }[],
): SessionUsage {
  return treeUsage(
    { tokens: (own?.tokens_in ?? 0) + (own?.tokens_out ?? 0), cost_usd: own?.cost_usd ?? 0 },
    tree.filter((one) => one.id !== sessionId).map((one) => one.usage),
  );
}

/** "1.2M tok · $0.40": what was used, short. */
export const usageWords = (used: SessionUsage): string =>
  `${compactCount(used.tokens)} tok · ${formatCost(used.cost_usd)}`;

/**
 * The tree's estimated cost, "≈ $0.40"; its tokens when no runner reported a cost (Codex on a
 * ChatGPT plan has no price per call); `undefined` while nothing was used.
 */
export function costWords(used: SessionUsage): string | undefined {
  if (used.cost_usd > 0) return `≈ ${formatCost(used.cost_usd)}`;
  if (used.tokens > 0) return `${compactCount(used.tokens)} tok`;
  return undefined;
}

/** The plan windows every session shows: 5-hour, then weekly. */
export const PLAN_WINDOWS = ["five_hour", "seven_day"] as const;

/**
 * The fuller report of each window of `PLAN_WINDOWS` among the runners in use, in that order;
 * a window no runner reported is left out, never shown as zero.
 */
export function planUse(reports: readonly RunnerLimits[]): LimitWindow[] {
  return PLAN_WINDOWS.flatMap((name) => {
    const found = fullest(
      reports.map((report) => ({
        ...report,
        windows: report.windows.filter((one) => one.name === name),
      })),
    );
    return found === undefined ? [] : [found];
  });
}

/** The reports of the runners in `runners`, in that order. */
export function limitsOf(
  limits: readonly RunnerLimits[],
  runners: readonly string[],
): RunnerLimits[] {
  return runners.flatMap((runner) => limits.filter((report) => report.runner === runner));
}

/** "5h", "7d", or the window's own name, for a chip. */
export function shortWindow(name: string): string {
  const match = /^(five|seven|\d+)_(hour|day)/.exec(name);
  if (!match) return name;
  const count = match[1] === "five" ? 5 : match[1] === "seven" ? 7 : Number(match[1]);
  return `${count}${match[2] === "hour" ? "h" : "d"}`;
}

/** The window closest to full among `reports`. */
export function fullest(reports: readonly RunnerLimits[]): LimitWindow | undefined {
  return reports
    .flatMap((report) => report.windows)
    .reduce<LimitWindow | undefined>(
      (best, one) => (!best || one.used > best.used ? one : best),
      undefined,
    );
}

/**
 * Items by estimated cost, highest first. Tokens break ties, which orders the agents of a runner
 * that reports no cost; a tie of both keeps the given order.
 */
export function byCost<T>(items: readonly T[], used: (item: T) => SessionUsage): T[] {
  return items.toSorted(
    (a, b) => used(b).cost_usd - used(a).cost_usd || used(b).tokens - used(a).tokens,
  );
}

/** What one agent used, as a session's use reads. */
export const agentUsage = (agent: {
  cost_usd: number;
  tokens_in: number;
  tokens_out: number;
}): SessionUsage => ({ cost_usd: agent.cost_usd, tokens: agent.tokens_in + agent.tokens_out });
