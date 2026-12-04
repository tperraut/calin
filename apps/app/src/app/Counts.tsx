import { For, Show, useContext } from "solid-js";
import { countTasks } from "../model/task";
import { STATE_LOOK } from "../ui/states";
import { AppDataContext } from "./data";
import { formatCost, formatPercent } from "./usage";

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

/** The plan's 5-hour and 7-day use, each when a runner reported it; joined by "·" when compact. */
export function Quotas(props: { compact?: boolean }) {
  const { usage } = useContext(AppDataContext);
  const parts = () => {
    const label = props.compact === true ? "" : ":";
    const shown: string[] = [];
    const fiveHour = usage.fiveHour();
    const sevenDay = usage.sevenDay();
    if (fiveHour !== undefined) shown.push(`5 h${label} ${formatPercent(fiveHour)}`);
    if (sevenDay !== undefined) shown.push(`7 d${label} ${formatPercent(sevenDay)}`);
    return shown;
  };
  return (
    <Show
      when={props.compact === true}
      fallback={<For each={parts()}>{(part) => <span class="whitespace-nowrap">{part}</span>}</For>}
    >
      <Show when={parts().length > 0}>
        <span class="whitespace-nowrap">{parts().join(" · ")}</span>
      </Show>
    </Show>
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
