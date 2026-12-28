// What an agent does now, under its state: a node of the graph and a row of the Agents panel
// draw it the same way. The durations tick with the shared clock.
import { formatDuration } from "@calin/client/words";
import { createMemo, For, Show, type Accessor } from "solid-js";
import { useNow } from "../../app/useNow";
import { ACTIVITY_TICK_MS, activityLine, elapsedLabel, type ActivityLine } from "./activity";
import type { FlowAgent } from "./team";

/** The colour of a line that warns: the agent may be stuck and the user may want to look. */
export const SILENT_COLOR = "var(--c-state-question)";

/** The line of an agent and the clock it counts with. */
export function useActivity(agent: () => Pick<FlowAgent, "activity" | "state">): {
  line: Accessor<ActivityLine | undefined>;
  now: Accessor<number>;
} {
  const [now] = useNow(ACTIVITY_TICK_MS);
  const line = createMemo(() => activityLine(agent().activity, agent().state, now()));
  return { line, now };
}

/** The line, in the question colour when it warns. */
export function ActivityText(props: { line: ActivityLine | undefined; class?: string }) {
  return (
    <Show when={props.line}>
      {(line) => (
        <span
          data-part="activity"
          data-silent={line().silent ? "" : undefined}
          class={["break-words", props.class]}
          style={{ color: line().silent ? SILENT_COLOR : "var(--c-muted)" }}
        >
          {line().text}
        </span>
      )}
    </Show>
  );
}

/** "Running… 2 min 10 s" since `since`, in the question colour past the silent threshold. */
export function RunningFor(props: { since: number; class?: string }) {
  const [now] = useNow(ACTIVITY_TICK_MS);
  const elapsed = createMemo(() => elapsedLabel(props.since, now()));
  return (
    <span
      data-part="running-for"
      data-silent={elapsed().silent ? "" : undefined}
      class={props.class}
      style={{ color: elapsed().silent ? SILENT_COLOR : undefined }}
    >
      Running… {elapsed().text}
    </span>
  );
}

/** The subagents of the CLI that run now, one line each: what they were asked, and for how long. */
export function RunningSubagents(props: { agent: FlowAgent; now: number }) {
  return (
    <For each={props.agent.runningSubagents} keyed={(sub) => sub.id}>
      {(sub) => (
        <span data-part="subagent" class="flex gap-1 break-words text-muted">
          <span aria-hidden="true">↳</span>
          <span class="min-w-0">
            {sub().name}
            {sub().since === undefined ? "" : ` · ${formatDuration(props.now - sub().since!)}`}
          </span>
        </span>
      )}
    </For>
  );
}
