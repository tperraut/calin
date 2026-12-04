import { Show } from "solid-js";
import type { LimitWindow } from "@calin/client/gen/LimitWindow";
import { createRequest } from "../lib/request";
import { momentText, windowName } from "../lib/usage";
import { ErrorNote } from "./ErrorNote";

/** The reason of `waiting` while the lead's plan is out (integrations spec, section 1). */
export const LIMIT_REASON = "limit";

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
