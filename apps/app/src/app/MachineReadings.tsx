import type { SystemMemory } from "@calin/client/gen/SystemMemory";
import { For, Show } from "solid-js";
import { Icon } from "../ui/Icon";
import { ringColor } from "../ui/ProgressRing";
import { readingsOf } from "./memory";

/** The use of the machine, one block per resource: its icon, its share as a bar, its numbers. */
export function MachineReadings(props: { use: SystemMemory }) {
  return (
    <div class="divide-y divide-line">
      <For each={readingsOf(props.use)} keyed={(reading) => reading.title}>
        {(reading) => (
          <section class="py-3 first:pt-0 last:pb-0" data-reading={reading().icon}>
            <div class="flex items-center gap-2">
              <span class="inline-flex text-muted">
                <Icon name={reading().icon} />
              </span>
              <span class="flex-1 font-medium">{reading().title}</span>
              <Show when={reading().percent !== undefined}>
                <span class="font-medium tabular-nums">{reading().percent}%</span>
              </Show>
            </div>
            <Show when={reading().percent !== undefined}>
              <div class="mt-2 h-1 overflow-hidden rounded-full bg-line" aria-hidden="true">
                <div
                  class="h-full rounded-full"
                  data-bar=""
                  style={{
                    width: `${reading().percent}%`,
                    background: ringColor((reading().percent ?? 0) / 100),
                  }}
                />
              </div>
            </Show>
            <Show when={reading().summary}>
              {(summary) => <div class="mt-2 text-muted tabular-nums">{summary()}</div>}
            </Show>
            <Show when={reading().details.length > 0}>
              <dl class="mt-2 space-y-1">
                <For each={reading().details} keyed={false}>
                  {(detail) => (
                    <div
                      class={[
                        "flex justify-between gap-4",
                        detail().part === true ? "pl-4 text-muted" : undefined,
                      ]}
                    >
                      <dt>{detail().label}</dt>
                      <dd class="whitespace-nowrap tabular-nums">{detail().value}</dd>
                    </div>
                  )}
                </For>
              </dl>
            </Show>
          </section>
        )}
      </For>
    </div>
  );
}
