// What the Usage page computes before it draws: the request a view makes, the figures, and the
// scale and stacking of the chart. Pure, so a test can hold it against a known dataset.
import type { UsageQuery } from "@calin/client/api/http";
import type { UsageBucket } from "@calin/client/gen/UsageBucket";
import type { UsageGroup } from "@calin/client/gen/UsageGroup";
import type { UsageSeries } from "@calin/client/gen/UsageSeries";
import type { UsageMeasure, UsagePeriod, UsageView } from "../../app/address";
import { estimatedCost, formatCost, startOfDay } from "../../app/usage";

/** How many days a period covers, counting today; "all" has no count. */
const PERIOD_DAYS: Readonly<Record<Exclude<UsagePeriod, "all">, number>> = {
  today: 1,
  "7": 7,
  "30": 30,
  "90": 90,
};

/**
 * The range of a period in Unix milliseconds: whole local days up to the end of today, so the
 * period before it (which the server works out) is the same number of whole days. "All" starts
 * at 0, which the server reads as "since the first record".
 */
export function periodRange(period: UsagePeriod, now: Date): { from: number; to?: number } {
  if (period === "all") return { from: 0 };
  const first = new Date(
    now.getFullYear(),
    now.getMonth(),
    now.getDate() - (PERIOD_DAYS[period] - 1),
  );
  const after = new Date(now.getFullYear(), now.getMonth(), now.getDate() + 1);
  return { from: startOfDay(first), to: after.getTime() };
}

/** The request a view makes. Read from the view's fields, never from a signal set a moment ago. */
export function usageQuery(view: UsageView, now: Date): UsageQuery {
  const { from, to } = periodRange(view.period, now);
  return {
    from,
    to,
    by: view.by,
    repo: view.repo,
    runner: view.runner,
    model: view.model,
    role: view.role,
  };
}

export const formatTokens = (count: number): string =>
  count >= 1_000_000
    ? `${(count / 1_000_000).toFixed(1)}M`
    : count >= 1000
      ? `${Math.round(count / 1000)}k`
      : String(count);

/** A cost with cents below $10 and whole dollars above, short enough for an axis. */
const shortCost = (usd: number): string => (usd >= 10 ? `$${Math.round(usd)}` : formatCost(usd));

export const formatMeasure = (value: number, measure: UsageMeasure): string =>
  measure === "cost" ? estimatedCost(value) : `${formatTokens(value)} tokens`;

/** What a group counts for under a measure: its cost, or the tokens in and out together. */
export const valueOf = (
  group: Pick<UsageGroup, "cost_usd" | "tokens_in" | "tokens_out">,
  measure: UsageMeasure,
): number => (measure === "cost" ? group.cost_usd : group.tokens_in + group.tokens_out);

/** How this period compares with the one before it, or nothing when there is no before. */
export function change(
  current: number | undefined,
  previous: number | undefined,
): { percent: number; up: boolean } | undefined {
  if (current === undefined || previous === undefined || previous <= 0) return undefined;
  const percent = Math.round(((current - previous) / previous) * 100);
  return { percent: Math.abs(percent), up: percent >= 0 };
}

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

/** `2026-11-09` as "Nov 9"; a month bucket as "Nov 2026" (`long` adds the year to a day). */
export function dateLabel(date: string, bucket: UsageBucket, long = false): string {
  const [year, month, day] = date.split("-").map(Number);
  const name = MONTHS[(month ?? 1) - 1] ?? date;
  if (bucket === "month") return `${name} ${year}`;
  const text = `${name} ${day}`;
  return long ? `${text}, ${year}` : text;
}

/** What a bucket is called in a sentence: "day", "week of" and so on. */
export const BUCKET_NOUN: Readonly<Record<UsageBucket, string>> = {
  day: "day",
  week: "week",
  month: "month",
};

export type StackedSegment = { key: string; value: number; y: number; height: number };
export type StackedBar = { date: string; total: number; segments: StackedSegment[] };
export type Stacked = {
  /** The top of the scale: the largest tick. */
  max: number;
  /** From the baseline up; `y` is from the top of the plot. */
  ticks: { value: number; y: number; label: string }[];
  bars: StackedBar[];
};

/** The most grid lines above the baseline. */
const MAX_TICKS = 4;

/** The step of the scale: 1, 2, 2.5 or 5 times a power of ten, with at most `MAX_TICKS` steps. */
export function niceStep(max: number): number {
  if (max <= 0) return 1;
  const unit = 10 ** Math.floor(Math.log10(max / MAX_TICKS));
  for (const factor of [1, 2, 2.5, 5, 10]) {
    if (Math.ceil(max / (unit * factor)) <= MAX_TICKS) return unit * factor;
  }
  return unit * 10;
}

/**
 * The bars of a series for a plot `height` px high: each bucket's groups stacked in the order
 * of `series.keys` from the bottom, on a scale that ends at a round number above the tallest.
 */
export function stack(series: UsageSeries, measure: UsageMeasure, height: number): Stacked {
  const bars = series.points.map((point) => {
    const found = new Map(point.groups.map((group) => [group.key, valueOf(group, measure)]));
    const values = series.keys.flatMap((key) => {
      const value = found.get(key.key);
      return value === undefined || value <= 0 ? [] : [{ key: key.key, value }];
    });
    return { date: point.date, values, total: values.reduce((sum, one) => sum + one.value, 0) };
  });
  const step = niceStep(Math.max(0, ...bars.map((bar) => bar.total)));
  const max = step * Math.max(1, Math.ceil(Math.max(0, ...bars.map((bar) => bar.total)) / step));
  const scale = height / max;
  const label = measure === "cost" ? shortCost : formatTokens;
  const ticks = [];
  for (let index = 0; index <= Math.round(max / step); index += 1) {
    const value = index * step;
    ticks.push({ value, y: height - value * scale, label: label(value) });
  }
  return {
    max,
    ticks,
    bars: bars.map((bar) => {
      let below = 0;
      const segments = bar.values.map(({ key, value }) => {
        below += value;
        return { key, value, y: height - below * scale, height: value * scale };
      });
      return { date: bar.date, total: bar.total, segments };
    }),
  };
}
