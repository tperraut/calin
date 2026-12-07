import type { Api } from "@calin/client/api/http";
import type { LimitWindow } from "@calin/client/gen/LimitWindow";
import type { RunnerLimits } from "@calin/client/gen/RunnerLimits";
import { createSignal } from "solid-js";

/** How often the status bar reads the day's cost and the plan windows again. */
export const USAGE_REFRESH_MS = 60_000;

/** One plan window as the status bar shows it: use from 0 to 1, reset in Unix ms, refused. */
export type Quota = Pick<LimitWindow, "used" | "resets_at" | "refused">;
export type Quotas = { fiveHour?: Quota; sevenDay?: Quota };

/** The fullest of each plan window over every runner that reported one, with its own reset. */
export function quotas(limits: readonly RunnerLimits[]): Quotas {
  const fullest = (name: string): Quota | undefined => {
    const best = limits
      .flatMap((runner) => runner.windows.filter((window) => window.name === name))
      .reduce<LimitWindow | undefined>(
        (top, window) => (top === undefined || window.used > top.used ? window : top),
        undefined,
      );
    return best && { used: best.used, resets_at: best.resets_at, refused: best.refused };
  };
  return { fiveHour: fullest("five_hour"), sevenDay: fullest("seven_day") };
}

const MINUTE = 60_000;
const HOUR = 60 * MINUTE;
const DAY = 24 * HOUR;

/** Time before a reset: "2 d 5 h", "3 h 10 min", "12 min"; nothing when unknown or past. */
export function formatReset(resetsAt: number | null | undefined, now: number): string | undefined {
  if (resetsAt === null || resetsAt === undefined || resetsAt <= now) return undefined;
  const left = resetsAt - now;
  if (left >= DAY) return `${Math.floor(left / DAY)} d ${Math.floor((left % DAY) / HOUR)} h`;
  if (left >= HOUR) return `${Math.floor(left / HOUR)} h ${Math.floor((left % HOUR) / MINUTE)} min`;
  return `${Math.max(1, Math.floor(left / MINUTE))} min`;
}

/** The exact local date and time of a reset, for a tooltip. */
export function formatResetAt(resetsAt: number): string {
  return new Date(resetsAt).toLocaleString(undefined, {
    weekday: "short",
    day: "numeric",
    month: "short",
    hour: "2-digit",
    minute: "2-digit",
  });
}

/** Local midnight of `now`: "today" is the browser's day. */
export function startOfDay(now: Date): number {
  return new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
}

export const formatPercent = (share: number): string => `${Math.round(share * 100)}%`;
export const formatCost = (usd: number): string => `$${usd.toFixed(2)}`;

export type UsageStore = ReturnType<typeof createUsage>;

/** The day's cost and the plan's 5-hour and 7-day use, for the status bar. */
export function createUsage(
  api: Pick<Api, "getUsage" | "getUsageLimits">,
  now: () => Date = () => new Date(),
) {
  const [todayCost, setTodayCost] = createSignal<number | undefined>();
  const [windows, setWindows] = createSignal<Quotas>({});
  const refresh = (): void => {
    // A failed read keeps the last value: the status bar is a summary, not where errors show.
    api.getUsage({ from: startOfDay(now()) }).then(
      (usage) => setTodayCost(usage.totals.cost_usd),
      () => undefined,
    );
    api.getUsageLimits().then(
      (limits) => setWindows(quotas(limits)),
      () => undefined,
    );
  };
  return {
    todayCost,
    fiveHour: () => windows().fiveHour,
    sevenDay: () => windows().sevenDay,
    refresh,
    /** Reads now and every minute; the returned function stops. */
    start(): () => void {
      refresh();
      const timer = setInterval(refresh, USAGE_REFRESH_MS);
      return () => clearInterval(timer);
    },
  };
}
