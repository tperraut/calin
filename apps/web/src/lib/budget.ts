import type { Budget } from "../gen/Budget";
import type { LimitWindow } from "../gen/LimitWindow";
import type { RunnerLimits } from "../gen/RunnerLimits";
import type { SessionUsage } from "../gen/SessionUsage";
import { compactCount, formatCost } from "./format";

/** No budget: neither cap is set. */
export const isNone = (budget: Budget | null | undefined): boolean =>
  !budget || (budget.tokens === null && budget.cost_usd === null);

/** How much of `budget` `used` takes: the larger share of either cap; 0 without a budget. */
export function budgetShare(budget: Budget | null | undefined, used: SessionUsage): number {
  if (!budget || isNone(budget)) return 0;
  const of = (value: number, cap: number | null): number =>
    cap === null ? 0 : cap <= 0 ? 1 : value / cap;
  return Math.max(of(used.tokens, budget.tokens), of(used.cost_usd, budget.cost_usd));
}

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

/** "2M tokens", "$5.00", "2M tokens or $5.00", "none". */
export function budgetWords(budget: Budget | null | undefined): string {
  if (!budget || isNone(budget)) return "none";
  const parts: string[] = [];
  if (budget.tokens !== null) parts.push(`${compactCount(budget.tokens)} tokens`);
  if (budget.cost_usd !== null) parts.push(formatCost(budget.cost_usd));
  return parts.join(" or ");
}

/** "3.1k of 1.8k tokens, $0.0250 of $5.00": the use against each cap there is. */
export function budgetUseWords(budget: Budget | null | undefined, used: SessionUsage): string {
  if (!budget || isNone(budget)) return usageWords(used);
  const parts: string[] = [];
  if (budget.tokens !== null)
    parts.push(`${compactCount(used.tokens)} of ${compactCount(budget.tokens)} tokens`);
  if (budget.cost_usd !== null)
    parts.push(`${formatCost(used.cost_usd)} of ${formatCost(budget.cost_usd)}`);
  return parts.join(", ");
}

/** "1.2M tok · $0.40": what was used, short. */
export const usageWords = (used: SessionUsage): string =>
  `${compactCount(used.tokens)} tok · ${formatCost(used.cost_usd)}`;

/** 0.62 → "62%", whole points. */
export const shareText = (share: number): string => `${Math.round(Math.max(0, share) * 100)}%`;

/** The tone of a share: calm, near the 80 % notice, spent. */
export function shareTone(share: number): "success" | "attention" | "danger" {
  if (share >= 1) return "danger";
  if (share >= 0.8) return "attention";
  return "success";
}

/** The budget a form's two fields say: empty fields are no cap; `undefined` when one is not a number. */
export function budgetFromFields(tokens: string, cost: string): Budget | undefined {
  const read = (text: string): number | null | undefined => {
    const trimmed = text.trim().replaceAll(/[\s,_]/g, "");
    if (trimmed === "") return null;
    const value = Number(trimmed.replace(/^\$/, ""));
    return Number.isFinite(value) && value >= 0 ? value : undefined;
  };
  const tokenCap = read(tokens);
  const costCap = read(cost);
  if (tokenCap === undefined || costCap === undefined) return undefined;
  return { tokens: tokenCap === null ? null : Math.round(tokenCap), cost_usd: costCap };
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

/** Each item with its share of the items' total, most first; a tie keeps the given order. */
export function byUse<T>(
  items: readonly T[],
  use: (item: T) => number,
): { item: T; share: number }[] {
  const total = items.reduce((sum, item) => sum + Math.max(0, use(item)), 0);
  return items
    .map((item) => ({ item, share: total > 0 ? Math.max(0, use(item)) / total : 0 }))
    .toSorted((a, b) => b.share - a.share);
}
