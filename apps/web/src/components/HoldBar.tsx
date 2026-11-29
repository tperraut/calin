import { Show } from "solid-js";
import type { Budget } from "../gen/Budget";
import type { LimitWindow } from "../gen/LimitWindow";
import type { SessionUsage } from "../gen/SessionUsage";
import { budgetUseWords } from "../lib/budget";
import { createRequest } from "../lib/request";
import { momentText, windowName } from "../lib/usage";
import { BudgetEditor } from "./BudgetEditor";
import { ErrorNote } from "./ErrorNote";
import { Popover } from "./Popover";

/** The reason of `waiting` while the lead's plan is out (integrations spec, section 1). */
export const LIMIT_REASON = "limit";
/** The reason of `waiting` while the tree's budget is spent. */
export const BUDGET_REASON = "budget";

/** "claude's 5-hour window is spent; it resets at 18:00." */
export function limitText(runner: string, window: LimitWindow | undefined, now: number): string {
  if (!window) return `${runner}'s plan is out for now.`;
  const spent = `${runner}'s ${windowName(window.name).toLowerCase()} is spent`;
  return window.resets_at === null
    ? `${spent}.`
    : `${spent}; it resets at ${momentText(window.resets_at, now)}.`;
}

/**
 * Above the message box while the session holds a turn back: the lead's plan
 * ran out and no fallback could take over. Says until when, and runs the
 * turn again on the reader's word.
 */
export function HoldBar(props: {
  reason: string | null;
  runner: string;
  /** The runner's window that refuses now, from the shared limits. */
  window: LimitWindow | undefined;
  now: number;
  onResume: () => Promise<void>;
}) {
  const resume = createRequest(() => props.onResume());
  return (
    <Show when={props.reason === LIMIT_REASON}>
      <section
        aria-label="Plan limit reached"
        data-part="hold"
        class="flex shrink-0 flex-col gap-2 border-t border-tone-attention bg-attention-soft p-3"
      >
        <div class="flex flex-wrap items-center gap-x-3 gap-y-2">
          <p class="min-w-0 flex-1 basis-60 text-sm">
            <span class="font-medium">Plan limit reached.</span>{" "}
            {limitText(props.runner, props.window, props.now)} No fallback could take over.
          </p>
          <div class="flex items-center gap-2">
            <a href="/settings" class="btn btn-ghost">
              Fallback settings
            </a>
            <button
              type="button"
              class="btn"
              disabled={resume.busy()}
              onClick={() => void resume.run()}
            >
              {resume.busy() ? "Resuming…" : "Resume"}
            </button>
          </div>
        </div>
        <ErrorNote message={resume.error()} />
      </section>
    </Show>
  );
}

/**
 * Above the message box while the next turn waits because the budget is
 * spent: raise it (the held turn then runs), continue once, or stop.
 */
export function BudgetBar(props: {
  reason: string | null;
  budget: Budget | null | undefined;
  used: SessionUsage;
  /** Absent on a child session: its budget is its root's. */
  onRaise?: (budget: Budget) => Promise<void>;
  onContinue: () => Promise<void>;
  onStop: () => Promise<void>;
}) {
  const once = createRequest(() => props.onContinue());
  const stop = createRequest(() => props.onStop());
  return (
    <Show when={props.reason === BUDGET_REASON}>
      <section
        aria-label="Budget reached"
        data-part="hold"
        class="flex shrink-0 flex-col gap-2 border-t border-tone-attention bg-attention-soft p-3"
      >
        <div class="flex flex-wrap items-center gap-x-3 gap-y-2">
          <p class="min-w-0 flex-1 basis-60 text-sm">
            <span class="font-medium">Budget reached:</span>{" "}
            <span class="font-mono">{budgetUseWords(props.budget, props.used)}</span>. The next turn
            waits for you; nothing is lost.
          </p>
          <div class="flex flex-wrap items-center gap-2">
            <Show
              when={props.onRaise}
              fallback={<span class="text-xs text-muted">Raise it on the root session.</span>}
            >
              {(onRaise) => (
                <Popover label="Raise the budget" triggerClass="btn" trigger={<>Raise…</>}>
                  {(close) => (
                    <div class="p-3">
                      <BudgetEditor
                        value={props.budget}
                        saveLabel="Raise"
                        onSave={async (budget) => {
                          await onRaise()(budget);
                          close();
                        }}
                      />
                    </div>
                  )}
                </Popover>
              )}
            </Show>
            <button
              type="button"
              class="btn"
              disabled={once.busy()}
              onClick={() => void once.run()}
            >
              Continue once
            </button>
            <button
              type="button"
              class="btn text-tone-danger hover:not-disabled:border-tone-danger"
              disabled={stop.busy()}
              onClick={() => void stop.run()}
            >
              Stop
            </button>
          </div>
        </div>
        <ErrorNote message={once.error() ?? stop.error()} />
      </section>
    </Show>
  );
}
