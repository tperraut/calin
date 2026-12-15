import type { Api } from "@calin/client/api/http";
import type { LimitWindow } from "@calin/client/gen/LimitWindow";
import type { RunnerLimits } from "@calin/client/gen/RunnerLimits";
import type { Usage } from "@calin/client/gen/Usage";
import { createSignal } from "solid-js";

/** How often the status bar reads the day's cost and the plan windows again. */
export const USAGE_REFRESH_MS = 60_000;
/** How long "Could not refresh" stays on the refresh button. */
export const REFRESH_NOTE_MS = 5_000;

/** One plan window as the status bar shows it: use from 0 to 1, reset in Unix ms, refused. */
export type Quota = Pick<LimitWindow, "used" | "resets_at" | "refused">;
/** What one runner reports of the two windows the status bar draws; a window it lacks is absent. */
export type Provider = { runner: string; fiveHour?: Quota; sevenDay?: Quota };

/** The runners shown first, in this order; any other follows by id. */
const FIRST_RUNNERS = ["claude", "codex"];

const rank = (runner: string): number => {
  const at = FIRST_RUNNERS.indexOf(runner);
  return at < 0 ? FIRST_RUNNERS.length : at;
};

/**
 * Each runner that reported a 5-hour or a 7-day window, as one provider: Claude, Codex, then the
 * others by id. A runner with neither (a window of another name only) has nothing to draw.
 */
export function providers(limits: readonly RunnerLimits[]): Provider[] {
  const quota = (runner: RunnerLimits, name: string): Quota | undefined => {
    const found = runner.windows.find((window) => window.name === name);
    return found && { used: found.used, resets_at: found.resets_at, refused: found.refused };
  };
  return limits
    .map((runner) => ({
      runner: runner.runner,
      fiveHour: quota(runner, "five_hour"),
      sevenDay: quota(runner, "seven_day"),
    }))
    .filter((provider) => provider.fiveHour !== undefined || provider.sevenDay !== undefined)
    .sort((a, b) => rank(a.runner) - rank(b.runner) || a.runner.localeCompare(b.runner));
}

const MINUTE = 60_000;
const HOUR = 60 * MINUTE;
const DAY = 24 * HOUR;

/**
 * Time before a reset: "2 d 5 h", "3 h 10 min", "12 min"; nothing when unknown or past. `compact`
 * drops the unit of the minutes after hours: "2 h 43".
 */
export function formatReset(
  resetsAt: number | null | undefined,
  now: number,
  compact = false,
): string | undefined {
  if (resetsAt === null || resetsAt === undefined || resetsAt <= now) return undefined;
  const left = resetsAt - now;
  if (left >= DAY) return `${Math.floor(left / DAY)} d ${Math.floor((left % DAY) / HOUR)} h`;
  if (left >= HOUR) {
    const minutes = Math.floor((left % HOUR) / MINUTE);
    return compact
      ? `${Math.floor(left / HOUR)} h ${String(minutes).padStart(2, "0")}`
      : `${Math.floor(left / HOUR)} h ${minutes} min`;
  }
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
export const estimatedCost = (usd: number | undefined): string =>
  usd === undefined ? "Unknown" : `≈ ${formatCost(usd)}`;

export function periodCost(usage: Usage | undefined): number | undefined {
  return usage?.analytics === undefined ? usage?.totals.cost_usd : usage.analytics.current.cost_usd;
}

export type UsageStore = ReturnType<typeof createUsage>;

/** The day's cost and each runner's 5-hour and 7-day use, for the status bar. */
export function createUsage(
  api: Pick<Api, "getUsage" | "getUsageLimits">,
  now: () => Date = () => new Date(),
) {
  const [todayCost, setTodayCost] = createSignal<number | undefined>();
  const [shown, setShown] = createSignal<Provider[]>([]);
  const [refreshing, setRefreshing] = createSignal(false);
  const [refreshNote, setRefreshNote] = createSignal<string | undefined>();
  let noteTimer: ReturnType<typeof setTimeout> | undefined;
  const readCost = () =>
    api.getUsage({ from: startOfDay(now()) }).then(
      (usage) => setTodayCost(periodCost(usage)),
      () => undefined,
    );
  const refresh = (): void => {
    // A failed read keeps the last value: the status bar is a summary, not where errors show.
    void readCost();
    api.getUsageLimits().then(
      (limits) => setShown(providers(limits)),
      () => undefined,
    );
  };
  return {
    todayCost,
    providers: shown,
    /** True while a forced refresh runs. */
    refreshing,
    /** Why the last forced refresh failed, for a few seconds. */
    refreshNote,
    refresh,
    /**
     * The refresh button: the server asks every CLI for its limits now, then the cost is read
     * again. A failure keeps the old numbers and leaves a short note.
     */
    async refreshNow(): Promise<void> {
      if (refreshing()) return;
      setRefreshing(true);
      clearTimeout(noteTimer);
      setRefreshNote(undefined);
      try {
        const [limits] = await Promise.all([api.getUsageLimits({ fresh: true }), readCost()]);
        setShown(providers(limits));
      } catch (failure) {
        setRefreshNote(failure instanceof Error ? failure.message : String(failure));
        noteTimer = setTimeout(() => setRefreshNote(undefined), REFRESH_NOTE_MS);
      } finally {
        setRefreshing(false);
      }
    },
    /** Reads now and every minute; the returned function stops. */
    start(): () => void {
      refresh();
      const timer = setInterval(refresh, USAGE_REFRESH_MS);
      return () => {
        clearInterval(timer);
        clearTimeout(noteTimer);
      };
    },
  };
}
