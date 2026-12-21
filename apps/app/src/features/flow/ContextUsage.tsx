import type { ContextCategory } from "@calin/client/gen/ContextCategory";
import type { ContextDetail } from "@calin/client/gen/ContextDetail";
import type { ContextUsage } from "@calin/client/sessionView";
import { createSignal, For, Show, useContext } from "solid-js";
import { FormFactorContext } from "../../app/formFactor";
import { estimatedCost, formatCost } from "../../app/usage";
import { Button } from "../../ui/Button";
import { Popover } from "../../ui/Popover";
import { ProgressRing } from "../../ui/ProgressRing";
import type { FlowAgent } from "./team";

export function teamUsage(agents: readonly FlowAgent[]): string {
  if (agents.some((agent) => agent.cost === 0 && agent.tokens > 0)) {
    const tokens = agents.reduce((sum, agent) => sum + agent.tokens, 0);
    return `${formatTokens(tokens)} tokens`;
  }
  return estimatedCost(agents.reduce((sum, agent) => sum + agent.cost, 0));
}

export function agentUsage(agent: FlowAgent): string {
  return agent.runner === "codex" ? teamUsage([agent]) : formatCost(agent.cost);
}

/** 950, 3.5k, 182k, 1M: tokens in the fewest characters that still tell them apart. */
export function formatTokens(tokens: number): string {
  const short = (value: number, unit: string, from: number) =>
    `${(value >= from ? Math.round(value) : Math.round(value * 10) / 10).toString()}${unit}`;
  // 999,600 would round to "1000k".
  if (tokens >= 999_500) return short(tokens / 1_000_000, "M", 10);
  if (tokens >= 1000) return short(tokens / 1000, "k", 10);
  return String(tokens);
}

/** The share of the window used, from 0 to 1. */
export const contextShare = (usage: ContextUsage): number =>
  usage.max_tokens === 0 ? 0 : usage.used_tokens / usage.max_tokens;

const percentOf = (tokens: number, usage: ContextUsage): string => {
  const share = usage.max_tokens === 0 ? 0 : tokens / usage.max_tokens;
  return share > 0 && share < 0.01 ? "<1%" : `${Math.round(share * 100)}%`;
};

export type ContextRow = {
  category: ContextCategory;
  /** Finer rows under it, largest first. */
  details: ContextDetail[];
  /** The buffer and the free space: not what fills the window. */
  muted: boolean;
};

/**
 * What the popover lists: the categories that fill the window, largest first, then the
 * buffer kept for compaction and the free space. A deferred category is not in the window.
 */
export function contextRows(usage: ContextUsage): ContextRow[] {
  const byKind = (kind: ContextCategory["kind"]) =>
    usage.categories.filter((category) => category.kind === kind && category.tokens > 0);
  const row = (category: ContextCategory, muted: boolean): ContextRow => ({
    category,
    muted,
    details: usage.details
      .filter((detail) => detail.category === category.id && detail.tokens > 0)
      .sort((a, b) => b.tokens - a.tokens),
  });
  return [
    ...byKind("used")
      .sort((a, b) => b.tokens - a.tokens)
      .map((category) => row(category, false)),
    ...[...byKind("buffer"), ...byKind("free")].map((category) => row(category, true)),
  ];
}

/** "182k / 1M". */
export const contextSize = (usage: ContextUsage): string =>
  `${formatTokens(usage.used_tokens)} / ${formatTokens(usage.max_tokens)}`;

/** The context's ring, with the percentage used inside. */
export function ContextRing(props: { usage: ContextUsage; size?: number }) {
  return (
    <ProgressRing
      value={contextShare(props.usage)}
      size={props.size}
      label={`Context: ${Math.round(contextShare(props.usage) * 100)}% used, ${contextSize(props.usage)} tokens`}
    />
  );
}

/** What uses the context, largest first. */
export function ContextBreakdown(props: { usage: ContextUsage }) {
  const rows = () => contextRows(props.usage);
  return (
    <div class="flex flex-col gap-2">
      <div class="flex items-baseline justify-between gap-2">
        <span class="font-semibold text-text">Context</span>
        <span class="text-muted">
          {formatTokens(props.usage.used_tokens)} of {formatTokens(props.usage.max_tokens)} tokens
          <Show when={props.usage.estimated}> · estimate</Show>
        </span>
      </div>
      <Show
        when={rows().length > 0}
        fallback={<p class="m-0 text-muted">This tool does not say what the context is made of.</p>}
      >
        <ul class="m-0 flex list-none flex-col gap-1 p-0">
          <For each={rows()}>
            {(row) => (
              <li class={["flex flex-col gap-1", row.muted ? "text-muted" : "text-text"]}>
                <span class="flex items-baseline justify-between gap-2">
                  <span class="min-w-0 break-words">{row.category.name}</span>
                  <span class="flex-none text-muted">
                    {formatTokens(row.category.tokens)} ·{" "}
                    {percentOf(row.category.tokens, props.usage)}
                  </span>
                </span>
                <For each={row.details}>
                  {(detail) => (
                    <span class="flex items-baseline justify-between gap-2 pl-3 text-muted">
                      <span class="min-w-0 break-words">{detail.name}</span>
                      <span class="flex-none">{formatTokens(detail.tokens)}</span>
                    </span>
                  )}
                </For>
              </li>
            )}
          </For>
        </ul>
      </Show>
    </div>
  );
}

/**
 * An agent's context in its conversation header: the ring and "182k / 1M". It opens what fills
 * the window: a popover on a desk, a section under the header on a phone.
 */
export function ContextBadge(props: { usage: ContextUsage }) {
  const form = useContext(FormFactorContext);
  const [open, setOpen] = createSignal(false);
  let anchor: HTMLSpanElement | undefined;
  return (
    <>
      <span ref={(element) => (anchor = element)} class="inline-flex">
        <Button size="small" selected={open()} onClick={() => setOpen((was) => !was)}>
          <ContextRing usage={props.usage} />
          {contextSize(props.usage)}
        </Button>
      </span>
      <Show
        when={form?.desk() ?? true}
        fallback={
          <Show when={open()}>
            <section
              aria-label="Context"
              class="w-full rounded-box border border-line bg-card p-3 text-label"
            >
              <ContextBreakdown usage={props.usage} />
            </section>
          </Show>
        }
      >
        <Popover open={open()} anchor={anchor} label="Context" onClose={() => setOpen(false)}>
          <ContextBreakdown usage={props.usage} />
        </Popover>
      </Show>
    </>
  );
}
