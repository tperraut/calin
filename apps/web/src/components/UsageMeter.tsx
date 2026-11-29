import { createMemo, For, Show } from "solid-js";
import type { Budget } from "../gen/Budget";
import type { RunnerLimits } from "../gen/RunnerLimits";
import type { SessionUsage } from "../gen/SessionUsage";
import {
  budgetShare,
  byUse,
  budgetWords,
  fullest,
  isNone,
  shareText,
  shareTone,
  shortWindow,
  usageWords,
} from "../lib/budget";
import { compactCount } from "../lib/format";
import { percentUsed } from "../lib/usage";
import { BudgetEditor } from "./BudgetEditor";
import { LimitMeters } from "./LimitMeters";
import { Popover } from "./Popover";

/** An agent or a child session, and the tokens it used. */
export type UsePart = { label: string; tokens: number };

const toneText = {
  success: "text-muted",
  attention: "text-tone-attention",
  danger: "text-tone-danger",
} as const;
const toneFill = {
  success: "bg-tone-success",
  attention: "bg-tone-attention",
  danger: "bg-tone-danger",
} as const;

/**
 * The session's use against its budget and the plan windows of the runners
 * it runs on, in one line that is always in view (integrations spec,
 * section 1). The line opens the details, where the budget is edited.
 */
export function UsageMeter(props: {
  /** The tree's use: this session's and its children's. */
  used: SessionUsage;
  budget: Budget | null | undefined;
  /** The newest reports of the runners in use only. */
  limits: readonly RunnerLimits[];
  now: number;
  /** Absent on a child session: its budget is its root's. */
  onBudget?: (budget: Budget) => Promise<void>;
  /** The agents and child sessions that used it, with their tokens. */
  parts?: readonly UsePart[];
}) {
  const share = createMemo(() => budgetShare(props.budget, props.used));
  const window = createMemo(() => fullest(props.limits));
  const tone = () => shareTone(share());
  // Nothing used, nothing capped and no window known yet: nothing to say.
  const hasUse = () => !isNone(props.budget) || props.used.tokens > 0 || props.used.cost_usd > 0;
  const shown = () => hasUse() || !!window();
  return (
    <Show when={shown()}>
      <Popover
        label="Usage and limits"
        triggerLabel="Usage and limits"
        triggerClass="-my-2 inline-flex min-h-11 items-center gap-1.5 rounded px-1 font-mono text-xs hover:text-fg lg:min-h-8"
        trigger={
          <>
            <Show
              when={!isNone(props.budget)}
              fallback={
                <Show when={props.used.tokens > 0 || props.used.cost_usd > 0}>
                  <span data-part="use">{usageWords(props.used)}</span>
                </Show>
              }
            >
              <span data-part="use" class={toneText[tone()]}>
                {shareText(share())} of budget
              </span>
              <span
                aria-hidden="true"
                class="inline-block h-1.5 w-8 overflow-hidden rounded-full bg-line"
              >
                <span
                  class={["block h-full rounded-full", toneFill[tone()]]}
                  style={{ width: `${Math.min(100, share() * 100)}%` }}
                />
              </span>
            </Show>
            <Show when={window()}>
              {(fullestWindow) => (
                <span
                  data-part="window"
                  class={fullestWindow().refused ? "text-tone-danger" : undefined}
                >
                  <Show when={shown() && hasUse()}>· </Show>
                  {shortWindow(fullestWindow().name)} {percentUsed(fullestWindow().used)}
                </span>
              )}
            </Show>
          </>
        }
      >
        {(close) => (
          <div class="flex max-h-[70dvh] flex-col gap-4 overflow-y-auto p-3 text-sm">
            <section aria-label="This session's use" class="flex flex-col gap-1">
              <h3 class="font-medium">This session and its children</h3>
              <p class="font-mono">{usageWords(props.used)}</p>
              <p class="text-muted">
                Budget: {budgetWords(props.budget)}
                <Show when={!isNone(props.budget)}> · {shareText(share())} used</Show>
              </p>
            </section>
            <Show when={(props.parts ?? []).length > 1}>
              <section aria-label="Use by agent and child session" class="flex flex-col gap-1.5">
                <h3 class="font-medium">By use</h3>
                <ol class="flex flex-col gap-1">
                  <For each={byUse(props.parts ?? [], (part) => part.tokens)}>
                    {(entry) => (
                      <li class="flex items-center gap-2">
                        <span class="min-w-0 flex-1 truncate" title={entry.item.label}>
                          {entry.item.label}
                        </span>
                        <span class="font-mono text-xs text-muted">
                          {compactCount(entry.item.tokens)} tok
                        </span>
                        <span class="w-10 text-right font-mono text-xs">
                          {shareText(entry.share)}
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
            <section aria-label="Budget" class="flex flex-col gap-2 border-t border-line pt-3">
              <h3 class="font-medium">Budget</h3>
              <Show
                when={props.onBudget}
                fallback={
                  <p class="text-xs text-muted">A child session shares its root's budget.</p>
                }
              >
                {(onBudget) => (
                  <BudgetEditor
                    value={props.budget}
                    clearable={true}
                    onSave={async (budget) => {
                      await onBudget()(budget);
                      close();
                    }}
                  />
                )}
              </Show>
            </section>
          </div>
        )}
      </Popover>
    </Show>
  );
}
