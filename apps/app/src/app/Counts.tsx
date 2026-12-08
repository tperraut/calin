import { createSignal, For, onSettled, Show, useContext } from "solid-js";
import { windowLabel } from "../features/settings/model";
import { runnerLabel } from "../model/choices";
import { countTasks } from "../model/task";
import { IconButton } from "../ui/IconButton";
import { ProgressRing } from "../ui/ProgressRing";
import { ProviderIcon } from "../ui/ProviderIcon";
import { STATE_LOOK } from "../ui/states";
import { Tooltip } from "../ui/Tooltip";
import { href } from "./address";
import { AppDataContext } from "./data";
import {
  formatCost,
  formatPercent,
  formatReset,
  formatResetAt,
  type Provider,
  type Quota,
} from "./usage";

function Count(props: { color: string; count: number; label: string }) {
  return (
    <span class="inline-flex items-center gap-1 whitespace-nowrap">
      <span
        aria-hidden="true"
        class="inline-block size-2 flex-none rounded-full"
        style={{ background: props.color }}
      />
      {props.count} {props.label}
    </span>
  );
}

/** Running, need you, to review: the tasks by what they wait for. */
export function TaskCounts() {
  const { sessions } = useContext(AppDataContext);
  const counts = () => countTasks(sessions.list());
  return (
    <>
      <Count color={STATE_LOOK.working.color} count={counts().running} label="running" />
      <Count color={STATE_LOOK.question.color} count={counts().needYou} label="need you" />
      <Count color={STATE_LOOK.review.color} count={counts().review} label="to review" />
    </>
  );
}

/** How often a countdown is recomputed; a minute is its smallest unit. */
const TICK_MS = 30_000;

/** One window in full words: "5-hour window 18% used, resets Tue 14:59". */
function describeWindow(name: string, quota: Quota): string {
  const reset = quota.resets_at === null ? "" : `, resets ${formatResetAt(quota.resets_at)}`;
  return `${windowLabel(name)} ${formatPercent(quota.used)} used${quota.refused ? " (refused)" : ""}${reset}`;
}

/** What a provider's group says in full words, for its tooltip and its accessible name. */
export function describeProvider(provider: Provider): string {
  const windows = [
    provider.fiveHour && describeWindow("five_hour", provider.fiveHour),
    provider.sevenDay && describeWindow("seven_day", provider.sevenDay),
  ].filter((text) => text !== undefined);
  return `${runnerLabel(provider.runner)}: ${windows.join("; ")}`;
}

/**
 * A window's ring and the time before its reset. The time hides when the usage area is narrow
 * (`times`: the container-query class of the group); the tooltip keeps it.
 */
function Window(props: { quota: Quota; hours: string; now: number; times: string }) {
  const left = () => formatReset(props.quota.resets_at, props.now, true);
  return (
    <span class="inline-flex items-center gap-1 whitespace-nowrap">
      <ProgressRing
        value={props.quota.used}
        refused={props.quota.refused}
        label={`${props.hours} limit: ${formatPercent(props.quota.used)} used`}
      />
      <Show when={left()}>{(text) => <span class={props.times}>{text()}</span>}</Show>
    </span>
  );
}

/** `[icon] (18) 2 h 43 | (53) 2 d 5 h`: one runner's 5-hour and 7-day windows, the ones it has. */
function ProviderGroup(props: { provider: Provider; now: number; times: string }) {
  const text = () => describeProvider(props.provider);
  return (
    <Tooltip text={text()} placement="above">
      <span
        role="img"
        aria-label={text()}
        data-provider={props.provider.runner}
        class="inline-flex items-center gap-2 whitespace-nowrap"
      >
        <ProviderIcon runner={props.provider.runner} />
        <Show when={props.provider.fiveHour}>
          {(quota) => <Window quota={quota()} hours="5 hour" now={props.now} times={props.times} />}
        </Show>
        <Show when={props.provider.fiveHour && props.provider.sevenDay}>
          <span aria-hidden="true" class="h-4 w-px flex-none bg-line" />
        </Show>
        <Show when={props.provider.sevenDay}>
          {(quota) => <Window quota={quota()} hours="7 day" now={props.now} times={props.times} />}
        </Show>
      </span>
    </Tooltip>
  );
}

/**
 * Each runner's plan windows, one group per runner. The times go when the usage area is too
 * narrow for them: 1 runner below 340 px, 2 or more below 620 px (measured with the desk's
 * status bar, where two runners with their times first need about 620 px beside the day's cost).
 */
export function Quotas(props: { always?: boolean }) {
  const { usage } = useContext(AppDataContext);
  const [now, setNow] = createSignal(Date.now());
  onSettled(() => {
    const timer = setInterval(() => setNow(Date.now()), TICK_MS);
    return () => clearInterval(timer);
  });
  // `always`: the desk's status bar gives the area the room it needs, so the times stay.
  const times = () => {
    if (props.always === true) return "";
    return usage.providers().length > 1 ? "@max-[620px]:hidden" : "@max-[340px]:hidden";
  };
  return (
    <For each={usage.providers()} keyed={(provider) => provider.runner}>
      {(provider) => <ProviderGroup provider={provider()} now={now()} times={times()} />}
    </For>
  );
}

/** The day's estimated cost, once read. */
export function TodayCost() {
  const { usage } = useContext(AppDataContext);
  return (
    <Show when={usage.todayCost() !== undefined}>
      <span class="whitespace-nowrap">today ≈ {formatCost(usage.todayCost() ?? 0)}</span>
    </Show>
  );
}

/** Forces a read of every CLI's limits: spins while it runs, says why when it fails. */
function RefreshUsage() {
  const { usage } = useContext(AppDataContext);
  const tip = () => {
    const why = usage.refreshNote();
    if (why !== undefined) return `Could not refresh: ${why}`;
    return usage.refreshing() ? "Refreshing the usage…" : "Refresh the usage";
  };
  return (
    <>
      <IconButton
        icon="refreshUsage"
        label="Refresh the usage"
        tooltip={tip()}
        tooltipPlacement="above"
        busy={usage.refreshing()}
        disabled={usage.refreshing()}
        onClick={() => void usage.refreshNow()}
      />
      <span role="status" class="sr-only">
        {usage.refreshNote() === undefined ? "" : `Could not refresh: ${usage.refreshNote()}`}
      </span>
    </>
  );
}

/**
 * The day's cost and the runners' plan limits, as a link to Settings > Usage, then the refresh
 * button beside it (a button inside a link is not valid). It is the container the times of the
 * groups measure themselves against, so it takes the room its parent leaves it.
 */
export function UsageArea(props: {
  class?: string;
  align?: "start" | "end";
  /** False where the day's cost is shown elsewhere (the desk's status bar, on its right). */
  cost?: boolean;
  /** True where the times always show: the area takes the room it needs (the status bar). */
  times?: boolean;
}) {
  return (
    <div
      class={[
        "flex min-w-0 items-center gap-2",
        // Without `times` it is the container the groups' times measure themselves against.
        props.times === true ? undefined : "@container flex-1",
        props.align === "start" ? "justify-start" : "justify-end",
        props.class,
      ]}
    >
      <a
        href={href({ view: "settings", page: "usage" })}
        class="flex min-w-0 flex-wrap items-center gap-x-4 gap-y-1 text-muted hover:text-text"
        data-usage-link=""
      >
        <Show when={props.cost !== false}>
          <TodayCost />
        </Show>
        <Quotas always={props.times} />
        <span class="sr-only">Usage</span>
      </a>
      <RefreshUsage />
    </div>
  );
}
