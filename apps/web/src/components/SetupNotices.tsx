import { createMemo, For, Show } from "solid-js";
import { formatDuration } from "../lib/format";
import { createClock } from "../lib/media";
import { createRequest } from "../lib/request";
import { lastLines, setupNotices, type SetupNotice } from "../lib/setupProgress";
import type { SessionStore } from "../state/sessionStore";

/** One repo's setup: running with its time and last lines, or failed with its log and Retry. */
function SetupRow(props: { notice: SetupNotice; now: number; onRetry?: () => Promise<void> }) {
  const retry = createRequest(() => props.onRetry?.() ?? Promise.resolve());
  const running = () => props.notice.state === "running";
  return (
    <div
      class={[
        "flex flex-col gap-1.5 rounded-md border px-3 py-2 text-xs",
        running() ? "border-line bg-sunken" : "border-tone-danger/40 bg-danger-soft",
      ]}
      data-part="setup-progress"
      data-state={props.notice.state}
    >
      <div class="flex flex-wrap items-center gap-x-3 gap-y-1">
        {/* Polite: a screen reader hears that setup started or failed, not every line of it. */}
        <span class="min-w-0 flex-1" aria-live="polite">
          <Show
            when={running()}
            fallback={
              <span class="text-tone-danger">
                The setup of <span class="font-medium">{props.notice.repo}</span> failed.
              </span>
            }
          >
            Setting up <span class="font-medium text-fg">{props.notice.repo}</span> for this
            session; it waits until this ends.
          </Show>
        </span>
        <Show when={running()}>
          <span class="tabular-nums text-muted" data-part="setup-elapsed">
            {formatDuration(props.now - props.notice.startedAt)}
          </span>
        </Show>
        <Show when={!running() && props.onRetry}>
          <button
            type="button"
            class="btn min-h-11 lg:min-h-8"
            disabled={retry.busy()}
            onClick={() => void retry.run()}
          >
            {retry.busy() ? "Retrying…" : "Retry"}
          </button>
        </Show>
      </div>
      <Show
        when={running()}
        fallback={
          <details>
            <summary class="cursor-pointer text-muted">Log</summary>
            <pre class="mt-1 max-h-60 overflow-auto font-mono whitespace-pre-wrap text-fg">
              {props.notice.log || "It printed nothing."}
            </pre>
          </details>
        }
      >
        <Show when={lastLines(props.notice.log)}>
          {(tail) => (
            <pre
              class="max-h-32 overflow-hidden font-mono whitespace-pre-wrap text-muted"
              data-part="setup-tail"
            >
              {tail()}
            </pre>
          )}
        </Show>
      </Show>
      <Show when={retry.error()}>
        {(message) => (
          <span role="alert" class="text-tone-danger">
            {message()}
          </span>
        )}
      </Show>
    </div>
  );
}

/**
 * The repos being set up after their worktree was made again, and those whose setup failed
 * (workspace spec, section 2, "Setup progress"). The session waits meanwhile; this says why.
 */
export function SetupNotices(props: { store: SessionStore }) {
  const notices = createMemo(() => setupNotices(props.store.view().transcript));
  const now = createClock(() => notices().some((notice) => notice.state === "running"));
  const repoId = (name: string): string | undefined =>
    props.store.repos().find((repo) => repo.name === name)?.id;
  return (
    <For each={notices()} keyed={(notice) => notice.key}>
      {(notice) => {
        const retry = (): (() => Promise<void>) | undefined => {
          const id = repoId(notice().repo);
          return id === undefined ? undefined : () => props.store.retrySetup(id);
        };
        return (
          <SetupRow notice={notice()} now={Math.max(now(), notice().startedAt)} onRetry={retry()} />
        );
      }}
    </For>
  );
}
