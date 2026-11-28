import { createMemo, Show } from "solid-js";
import { needsAttention, repoNames, rollUp, sendBackMessage } from "../lib/delivery";
import { absoluteTime, relativeTime } from "../lib/format";
import { createRequest } from "../lib/request";
import type { SessionStore } from "../state/sessionStore";
import { Icon } from "./Icon";

/**
 * The session's pull requests together, beside the action that ships them:
 * what stands out in one line, when they last changed, and the way to have
 * the server look again. Each one in full is in its repo's entry of the strip.
 * "Send back to the agent" writes the message and leaves the sending to the reader.
 */
export function PullRequestSection(props: {
  store: SessionStore;
  /** Puts a draft in the message box; absent where there is none to fill. */
  onSendBack?: (text: string) => void;
}) {
  const delivery = () => props.store.delivery;
  const pullRequests = createMemo(() => delivery().pullRequests());
  const nameOf = (id: string) => repoNames(props.store.repos())(id);
  const refresh = createRequest(() => delivery().refresh());
  const newest = (): number =>
    pullRequests().reduce((latest, one) => Math.max(latest, one.updated_at), 0);
  // api.rs, "While `shipping`": a message starts a turn then, so there is someone to send it to.
  const sendBack = (): string =>
    props.store.status() === "shipping" && pullRequests().some(needsAttention)
      ? sendBackMessage(pullRequests(), nameOf)
      : "";

  return (
    <div
      role="region"
      aria-label="Pull requests"
      class="flex max-w-full min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-xs"
    >
      <p data-part="roll-up" class="min-w-0 font-medium wrap-break-word text-fg">
        {rollUp(pullRequests(), nameOf)}
      </p>
      <p class="text-muted">
        Updated{" "}
        <time datetime={new Date(newest()).toISOString()} title={absoluteTime(newest())}>
          {relativeTime(newest(), delivery().now())}
        </time>
      </p>
      <button
        type="button"
        class="btn btn-ghost gap-1 px-1.5 text-xs lg:min-h-0 lg:py-1"
        aria-label="Refresh pull requests"
        title="Ask GitHub for the state of the pull requests now"
        disabled={refresh.busy()}
        onClick={() => void refresh.run()}
      >
        <Icon name="refresh" class={refresh.busy() ? "size-3.5 pulse" : "size-3.5"} />
        {refresh.busy() ? "Refreshing…" : "Refresh"}
      </button>
      <Show when={refresh.error()}>
        {(message) => (
          <p role="alert" class="basis-full rounded bg-danger-soft px-2 py-1 text-sm">
            The pull requests could not be refreshed: {message()}
          </p>
        )}
      </Show>
      <Show when={sendBack() !== "" && props.onSendBack}>
        {(onSendBack) => (
          <p class="flex basis-full flex-wrap items-center gap-2 rounded bg-attention-soft px-2 py-1 text-sm">
            <span class="min-w-0 flex-1 basis-40">
              Something needs fixing before these can merge.
            </span>
            <button type="button" class="btn" onClick={() => onSendBack()(sendBack())}>
              Send back to the agent
            </button>
          </p>
        )}
      </Show>
    </div>
  );
}
