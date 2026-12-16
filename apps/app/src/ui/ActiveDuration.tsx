import type { ActiveTime } from "@calin/client/gen/ActiveTime";
import { formatDuration } from "@calin/client/words";
import { Show } from "solid-js";
import { useNow } from "../app/useNow";

export const ACTIVE_TICK_MS = 1_000;

/** The closed intervals, plus the open one up to `now` (docs/specs/2026-12-15-lead-orchestration.md, "Active time"). */
export function activeMs(time: ActiveTime, now: number): number {
  if (time.running_since === null) return time.spent_ms;
  return time.spent_ms + Math.max(0, now - time.running_since);
}

/**
 * The active time of a task or of one agent: the duration alone, named in its tooltip and for
 * screen readers. It ticks only while an interval is open, and shows nothing without a time.
 */
export function ActiveDuration(props: { time: ActiveTime | undefined; class?: string }) {
  return (
    <Show when={props.time}>
      {(time) => (
        <Show
          when={time().running_since !== null}
          fallback={<Duration ms={time().spent_ms} class={props.class} />}
        >
          <Ticking time={time()} class={props.class} />
        </Show>
      )}
    </Show>
  );
}

function Ticking(props: { time: ActiveTime; class?: string }) {
  const [now] = useNow(ACTIVE_TICK_MS);
  return <Duration ms={activeMs(props.time, now())} class={props.class} />;
}

function Duration(props: { ms: number; class?: string }) {
  const text = () => formatDuration(props.ms);
  return (
    <span
      data-part="active-time"
      role="timer"
      title="Active time"
      aria-label={`Active time: ${text()}`}
      class={["whitespace-nowrap tabular-nums", props.class]}
    >
      {text()}
    </span>
  );
}
