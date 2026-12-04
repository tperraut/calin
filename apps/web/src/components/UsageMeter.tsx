import { createMemo, For, Show } from "solid-js";
import type { RunnerLimits } from "@calin/client/gen/RunnerLimits";
import type { SessionUsage } from "@calin/client/gen/SessionUsage";
import { compactCount } from "../lib/format";
import { byCost, costWords, planUse, shortWindow, usageWords } from "../lib/sessionUse";
import { percentUsed } from "../lib/usage";
import { LimitMeters } from "./LimitMeters";
import { Popover } from "./Popover";

/** An agent or a child session, and what it used. */
export type UsePart = { label: string; used: SessionUsage };

/** Why the cost is an estimate: what the runners report, not a bill. */
const ESTIMATE =
  "Estimated cost, as the runners report it. On a subscription plan it is a value, not a bill.";

/**
 * The session's estimated cost and the 5-hour and weekly plan use of the runners it runs on, in
 * one line that is always in view, on a phone too (integrations spec, section 1, "What every
 * session shows"). The line opens the details.
 */
export function UsageMeter(props: {
  /** The tree's use: this session's and its children's. */
  used: SessionUsage;
  /** The newest reports of the runners in use only. */
  limits: readonly RunnerLimits[];
  now: number;
  /** The agents and child sessions that used it, with what each used. */
  parts?: readonly UsePart[];
}) {
  const cost = createMemo(() => costWords(props.used));
  const windows = createMemo(() => planUse(props.limits));
  const shown = () => cost() !== undefined || windows().length > 0;
  return (
    <Show when={shown()}>
      <Popover
        label="Cost and plan use"
        triggerLabel="Cost and plan use"
        triggerClass="-my-2 inline-flex min-h-11 items-center gap-1.5 rounded px-1 font-mono text-xs hover:text-fg lg:min-h-8"
        trigger={
          <>
            <Show when={cost()}>
              {(words) => (
                <span data-part="cost" title={ESTIMATE}>
                  {words()}
                </span>
              )}
            </Show>
            <For each={windows()} keyed={(window) => window.name}>
              {(window, index) => (
                <span data-part="window" class={window().refused ? "text-tone-danger" : undefined}>
                  <Show when={cost() !== undefined || index() > 0}>· </Show>
                  {shortWindow(window().name)} {percentUsed(window().used)}
                </span>
              )}
            </For>
          </>
        }
      >
        {() => (
          <div class="flex max-h-[70dvh] flex-col gap-4 overflow-y-auto p-3 text-sm">
            <section aria-label="This session's use" class="flex flex-col gap-1">
              <h3 class="font-medium">This session and its children</h3>
              <p class="font-mono">{usageWords(props.used)}</p>
              <p class="text-xs text-muted">{ESTIMATE}</p>
            </section>
            <Show when={(props.parts ?? []).length > 1}>
              <section aria-label="Cost by agent and child session" class="flex flex-col gap-1.5">
                <h3 class="font-medium">By cost</h3>
                <ol class="flex flex-col gap-1">
                  <For each={byCost(props.parts ?? [], (part) => part.used)}>
                    {(part) => (
                      <li class="flex items-center gap-2">
                        <span class="min-w-0 flex-1 truncate" title={part.label}>
                          {part.label}
                        </span>
                        <span class="font-mono text-xs text-muted">
                          {compactCount(part.used.tokens)} tok
                        </span>
                        <span class="text-right font-mono text-xs">
                          {costWords(part.used) ?? "—"}
                        </span>
                      </li>
                    )}
                  </For>
                </ol>
              </section>
            </Show>
            <section aria-label="Plan limits in use" class="flex flex-col gap-2">
              <h3 class="font-medium">Plan limits</h3>
              <LimitMeters limits={props.limits} now={props.now} />
            </section>
          </div>
        )}
      </Popover>
    </Show>
  );
}
