import type { Api } from "@calin/client/api/http";
import type { RunnerLimits } from "@calin/client/gen/RunnerLimits";
import { createSignal } from "solid-js";

/** How often the status bar reads the day's cost and the plan windows again. */
export const USAGE_REFRESH_MS = 60_000;

/** The fullest use of each plan window over every runner that reported one, from 0 to 1. */
export function quotas(limits: readonly RunnerLimits[]): { fiveHour?: number; sevenDay?: number } {
  const fullest = (name: string): number | undefined => {
    const used = limits.flatMap((runner) =>
      runner.windows.filter((window) => window.name === name).map((window) => window.used),
    );
    return used.length === 0 ? undefined : Math.max(...used);
  };
  return { fiveHour: fullest("five_hour"), sevenDay: fullest("seven_day") };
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
  const [windows, setWindows] = createSignal<{ fiveHour?: number; sevenDay?: number }>({});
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
