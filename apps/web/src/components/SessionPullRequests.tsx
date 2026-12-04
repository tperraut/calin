import { createMemo, createSignal, For, Match, Show, Switch } from "solid-js";
import type { WorkPullRequest } from "@calin/client/gen/WorkPullRequest";
import { checkLook, pullRequestHref, reviewLook } from "../lib/delivery";
import { errorMessage } from "../lib/errors";
import { originWords } from "@calin/client/links";
import { counted } from "../lib/format";
import { cardOrder, chipLook, chipName, treePulls } from "../lib/sessionPulls";
import type { Look } from "../lib/status";
import { workItemPath } from "../lib/work";
import type { SessionNode } from "../state/sessionsList";
import { toneText } from "./Badge";
import { Icon } from "./Icon";
import { Popover } from "./Popover";
import { pullStateLook, StateMark, stateClass } from "./WorkState";

/** Reads a session's pull requests in full: `GET /sessions/{id}/pull-requests`. */
export type LoadPullRequests = (sessionId: string) => Promise<WorkPullRequest[]>;

const needDot = { danger: "bg-tone-danger", attention: "bg-tone-attention" } as const;

/**
 * The pull requests of a session row's tree as one chip, the icon and the
 * count in GitHub's color of the most urgent state, a dot for what needs the
 * reader (GitHub work spec, section 4).
 * Resting on it, reaching it with the keyboard or clicking it opens the card.
 */
export function SessionPullsChip(props: { node: SessionNode; load?: LoadPullRequests }) {
  const pulls = createMemo(() => treePulls(props.node));
  const look = () => chipLook(pulls());
  const chipColor = () => {
    const state = look().state;
    return state === undefined ? undefined : pullStateLook(state).color;
  };
  const [entries, setEntries] = createSignal<readonly WorkPullRequest[]>();
  const [failure, setFailure] = createSignal<string>();
  function load(): void {
    const id = props.node.session.id;
    setFailure(undefined);
    props.load?.(id).then(
      (found) => setEntries(cardOrder(found)),
      (reason: unknown) => setFailure(errorMessage(reason)),
    );
  }
  return (
    <Show when={pulls().length > 0}>
      <Popover
        label={counted(pulls().length, "pull request", "pull requests")}
        triggerLabel={chipName(pulls())}
        title={chipName(pulls())}
        triggerClass={[
          "flex min-h-11 min-w-11 shrink-0 items-center justify-center gap-1 px-2 text-xs font-medium -outline-offset-2 hover:bg-sunken aria-expanded:bg-sunken",
          stateClass(chipColor()),
        ].join(" ")}
        trigger={
          <span
            data-part="pulls-chip"
            data-state={look().state ?? "mixed"}
            data-need={look().need}
            class="flex items-center gap-1"
          >
            <Icon name="pullRequest" class="size-3.5" />
            <span class="font-mono tabular-nums">{pulls().length}</span>
            <Show when={look().need}>
              {(need) => (
                <span aria-hidden="true" class={`size-1.5 rounded-full ${needDot[need()]}`} />
              )}
            </Show>
          </span>
        }
        preview
        wide
        onOpen={load}
      >
        {() => (
          <PullRequestCard
            entries={entries()}
            failure={failure()}
            onRetry={load}
            waiting={props.load !== undefined}
          />
        )}
      </Popover>
    </Show>
  );
}

/** The card: one entry per pull request, or what keeps them from showing. */
function PullRequestCard(props: {
  entries: readonly WorkPullRequest[] | undefined;
  failure: string | undefined;
  waiting: boolean;
  onRetry: () => void;
}) {
  return (
    <Switch>
      <Match when={props.failure}>
        {(message) => (
          <div role="alert" class="flex flex-col items-start gap-2 p-3 text-sm">
            <p>The pull requests could not be read: {message()}</p>
            <button type="button" class="btn" onClick={() => props.onRetry()}>
              Try again
            </button>
          </div>
        )}
      </Match>
      <Match when={props.entries}>
        {(entries) => (
          <Show
            when={entries().length > 0}
            fallback={<p class="p-3 text-sm text-muted">No pull request found.</p>}
          >
            <ul class="divide-y divide-line py-1" data-part="pull-entries">
              <For each={entries()} keyed={(one) => `${one.repo_id}#${one.number}`}>
                {(entry) => <PullRequestEntry pull={entry()} />}
              </For>
            </ul>
          </Show>
        )}
      </Match>
      <Match when={props.waiting}>
        <p class="p-3 text-sm text-muted" aria-busy="true">
          Loading pull requests…
        </p>
      </Match>
    </Switch>
  );
}

/** The card's short words for checks and review, so they fit a phone's line; the title keeps the full ones. */
const shortWords: Record<string, string> = {
  "Checks failing": "CI failing",
  "Checks pending": "CI pending",
  "Checks passing": "CI passing",
  "Changes requested": "Changes asked",
};

/**
 * What matters most about a pull request in play besides its state: failing
 * checks, else its review, else its checks. One word, so the line keeps to one row.
 */
function extraLook(pull: WorkPullRequest): Look | undefined {
  if (pull.unread === true || (pull.state !== "open" && pull.state !== "draft")) return undefined;
  if (pull.checks === "failing") return checkLook(pull.checks);
  return reviewLook(pull.review) ?? checkLook(pull.checks);
}

/**
 * "Open • CI failing": the state with its icon, then the extra, in their tones.
 * It never shrinks: the words stay whole and `owner/repo` gives way instead.
 */
function StateLine(props: { pull: WorkPullRequest }) {
  return (
    <span class="flex shrink-0 items-center gap-1.5">
      <Show
        when={props.pull.unread !== true}
        fallback={<span data-part="unread">State not read yet</span>}
      >
        <StateMark look={pullStateLook(props.pull.state)} />
      </Show>
      <Show when={extraLook(props.pull)}>
        {(look) => (
          <span class={["inline-flex items-center gap-1", toneText[look().tone]]}>
            <span aria-hidden="true" class="size-1.5 rounded-full bg-current" />
            <span title={look().label}>{shortWords[look().label] ?? look().label}</span>
          </span>
        )}
      </Show>
    </span>
  );
}

/**
 * How a pull request the tree did not open is linked, in the Links panel's
 * words ("linked by hand"); nothing for one it opened.
 */
function linkedWords(pull: WorkPullRequest): string | undefined {
  const first = pull.sessions[0];
  if (first === undefined || pull.sessions.some((one) => one.origin === "opened")) return undefined;
  return originWords[first.origin];
}

/** One pull request: the title, then its state, `owner/repo`, number and lines; it leads to its Work page. */
function PullRequestEntry(props: { pull: WorkPullRequest }) {
  const external = () => pullRequestHref(props.pull.url);
  const lines = () =>
    props.pull.additions === undefined || props.pull.deletions === undefined
      ? undefined
      : { added: props.pull.additions, removed: props.pull.deletions };
  return (
    <li class="flex items-stretch" data-part="pull-entry">
      <a
        href={workItemPath(props.pull.repo_id, "pull_request", props.pull.number)}
        class="flex min-h-11 min-w-0 flex-1 flex-col justify-center gap-1 px-3 py-2 -outline-offset-2 hover:bg-sunken"
      >
        <span class="flex min-w-0 items-baseline gap-2">
          <span class="truncate text-sm font-medium" title={props.pull.title}>
            {props.pull.title}
          </span>
          <Show when={linkedWords(props.pull)}>
            {(words) => (
              <span data-part="linked" class="ml-auto shrink-0 text-xs text-muted">
                {words()}
              </span>
            )}
          </Show>
        </span>
        <span class="flex min-w-0 items-center gap-1.5 overflow-hidden text-xs text-muted">
          <StateLine pull={props.pull} />
          <span aria-hidden="true">·</span>
          <Show when={props.pull.repository}>
            {(repository) => (
              <span class="min-w-0 truncate font-mono" title={repository()}>
                {repository()}
              </span>
            )}
          </Show>
          <span class="shrink-0 font-mono">#{props.pull.number}</span>
          <Show when={lines()}>
            {(counts) => (
              <span class="ml-auto shrink-0 pl-2 font-mono tabular-nums" data-part="lines">
                <span class="text-tone-success">+{counts().added}</span>{" "}
                <span class="text-tone-danger">−{counts().removed}</span>
                <span class="sr-only">
                  {" "}
                  lines: {counts().added} added, {counts().removed} removed
                </span>
              </span>
            )}
          </Show>
        </span>
      </a>
      <Show when={external()}>
        {(href) => (
          <a
            href={href()}
            target="_blank"
            rel="noopener noreferrer"
            class="flex min-h-11 min-w-11 shrink-0 items-center justify-center text-muted -outline-offset-2 hover:bg-sunken hover:text-fg"
            aria-label={`Open #${props.pull.number} on GitHub`}
            title="Open on GitHub"
          >
            <Icon name="external" class="size-3.5" />
          </a>
        )}
      </Show>
    </li>
  );
}
