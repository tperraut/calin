import { For, Show } from "solid-js";
import { absoluteTime, relativeTime } from "../lib/format";
import type { PullRequest } from "../gen/PullRequest";
import { checkLook, pullRequestHref, pullRequestStateLook, reviewLook } from "../lib/delivery";
import { workItemPath } from "../lib/work";
import type { Look } from "../lib/status";
import { Badge, toneText } from "./Badge";
import { Icon } from "./Icon";
import { Popover } from "./Popover";

/** State, then checks and review when something was reported: each one a word, never a color alone. */
export const pullRequestLooks = (pullRequest: PullRequest): Look[] =>
  [
    pullRequestStateLook(pullRequest.state),
    checkLook(pullRequest.checks),
    reviewLook(pullRequest.review),
  ].filter((look) => look !== undefined);

/**
 * A pull request's number, leading to it in a new tab. One that dry run made
 * up has nowhere to lead: it is the same words, not a link.
 */
export function PullRequestLink(props: {
  pullRequest: PullRequest;
  /** The repo it belongs to, for the link's name; absent when the text around says it. */
  repo?: string;
  /** "Pull request #12" instead of "#12". */
  long?: boolean;
  class?: string;
}) {
  const text = (): string =>
    props.long === true
      ? `Pull request #${props.pullRequest.number}`
      : `#${props.pullRequest.number}`;
  const name = (): string =>
    `Pull request #${props.pullRequest.number}` +
    (props.repo === undefined ? "" : ` for ${props.repo}`);
  return (
    <Show
      when={pullRequestHref(props.pullRequest.url)}
      fallback={
        <span
          data-pull-request={props.pullRequest.number}
          class={[{ "font-mono": props.long !== true }, props.class]}
          title={props.pullRequest.url}
        >
          {text()}
        </span>
      }
    >
      {(href) => (
        <a
          data-pull-request={props.pullRequest.number}
          href={href()}
          target="_blank"
          rel="noopener noreferrer"
          aria-label={`${name()} (opens in a new tab)`}
          title={props.pullRequest.title}
          class={[
            "inline-flex min-h-11 min-w-11 items-center text-accent underline decoration-line underline-offset-4 hover:decoration-current",
            { "font-mono": props.long !== true },
            props.class,
          ]}
        >
          {text()}
        </a>
      )}
    </Show>
  );
}

/**
 * One pull request in full, for the popover of its repo in the strip: its
 * title, the way to it (or the made-up address dry run recorded), its state,
 * checks and review in words, and when Calin last saw it change.
 */
export function PullRequestDetails(props: {
  pullRequest: PullRequest;
  repo: string;
  /** The catalog repo, for the way to the pull request in full on the Work page. */
  repoId?: string;
  now: number;
}) {
  return (
    <div class="flex flex-col gap-2 p-3 text-sm">
      <p class="font-medium wrap-break-word">{props.pullRequest.title}</p>
      <PullRequestLink pullRequest={props.pullRequest} repo={props.repo} long={true} />
      <Show when={props.repoId}>
        {(repoId) => (
          <a
            href={workItemPath(repoId(), "pull_request", props.pullRequest.number)}
            class="inline-flex min-h-11 items-center text-accent underline lg:min-h-0"
          >
            Checks, reviews and comments
          </a>
        )}
      </Show>
      <Show when={pullRequestHref(props.pullRequest.url) === undefined}>
        <span class="font-mono text-xs wrap-anywhere text-muted">{props.pullRequest.url}</span>
      </Show>
      <span data-part="looks" class="flex flex-wrap gap-1">
        <For each={pullRequestLooks(props.pullRequest)}>
          {(look) => (
            <>
              {" "}
              <Badge look={look} />
            </>
          )}
        </For>
      </span>
      <p class="text-xs text-muted">
        Updated{" "}
        <time
          datetime={new Date(props.pullRequest.updated_at).toISOString()}
          title={absoluteTime(props.pullRequest.updated_at)}
        >
          {relativeTime(props.pullRequest.updated_at, props.now)}
        </time>
      </p>
    </div>
  );
}

/**
 * A repo's pull request in the strip, in short: its number, its state, and
 * its checks and review once reported, each a word. It opens the pull
 * request in full, with the way to it.
 */
export function PullRequestChip(props: {
  pullRequest: PullRequest;
  repo: string;
  repoId?: string;
  now: number;
}) {
  const looks = () => pullRequestLooks(props.pullRequest);
  const words = () => looks().map((look) => look.label);
  return (
    <Popover
      label={`Pull request of ${props.repo}`}
      triggerLabel={`Pull request #${props.pullRequest.number} of ${props.repo}: ${words().join(", ")}`}
      triggerClass="flex min-h-11 shrink-0 items-center gap-1.5 rounded px-1.5 text-xs whitespace-nowrap -outline-offset-2 hover:bg-sunken lg:min-h-0 lg:py-1"
      trigger={
        <>
          <Icon name="pullRequest" class={`size-3.5 ${toneText[looks()[0].tone]}`} />
          <span data-part="chip-text" class="flex items-center gap-1.5">
            <span class="font-mono text-fg">#{props.pullRequest.number}</span>
            <For each={looks()}>
              {(look) => (
                <>
                  {" "}
                  <span class={["font-medium", toneText[look.tone]]}>{look.label}</span>
                </>
              )}
            </For>
          </span>
        </>
      }
    >
      {() => (
        <PullRequestDetails
          pullRequest={props.pullRequest}
          repo={props.repo}
          repoId={props.repoId}
          now={props.now}
        />
      )}
    </Popover>
  );
}
