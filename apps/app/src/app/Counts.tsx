import { createSignal, onSettled, Show, useContext } from "solid-js";
import { countTasks } from "../model/task";
import { ProgressRing } from "../ui/ProgressRing";
import { STATE_LOOK } from "../ui/states";
import { AppDataContext } from "./data";
import { formatCost, formatPercent, formatReset, formatResetAt, type Quota } from "./usage";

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

function Window(props: { label: string; hours: string; quota: Quota | undefined; now: number }) {
  const left = () => formatReset(props.quota?.resets_at, props.now);
  const resetAt = () => props.quota?.resets_at ?? undefined;
  return (
    <Show when={props.quota}>
      {(quota) => (
        <span
          class="inline-flex items-center gap-1 whitespace-nowrap"
          title={resetAt() === undefined ? undefined : `Resets ${formatResetAt(resetAt() ?? 0)}`}
        >
          {props.label}
          <ProgressRing
            value={quota().used}
            refused={quota().refused}
            label={`${props.hours} limit: ${formatPercent(quota().used)} used`}
          />
          <Show when={left()}>{(text) => <span>{text()}</span>}</Show>
        </span>
      )}
    </Show>
  );
}

/** The plan's 5-hour and 7-day use as rings, each when a runner reported it, with time to reset. */
export function Quotas() {
  const { usage } = useContext(AppDataContext);
  const [now, setNow] = createSignal(Date.now());
  onSettled(() => {
    const timer = setInterval(() => setNow(Date.now()), TICK_MS);
    return () => clearInterval(timer);
  });
  return (
    <>
      <Window label="5 h" hours="5 hour" quota={usage.fiveHour()} now={now()} />
      <Window label="7 d" hours="7 day" quota={usage.sevenDay()} now={now()} />
    </>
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
