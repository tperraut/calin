import { createSignal, For, Show, useContext } from "solid-js";
import type { CiRun } from "../gen/CiRun";
import type { LinkedSession } from "../gen/LinkedSession";
import type { WorkIssue } from "../gen/WorkIssue";
import type { WorkPullRequest } from "../gen/WorkPullRequest";
import { checkLook, pullRequestHref, pullRequestStateLook, reviewLook } from "../lib/delivery";
import { absoluteTime, relativeTime } from "../lib/format";
import { createRequest } from "../lib/request";
import { sessionLook } from "../lib/status";
import { issueStateLook, runLook, workItemPath } from "../lib/work";
import { sessionPath } from "../panels/registry";
import { AppContext } from "../state/app";
import { Badge, toneText } from "./Badge";

/** When it last changed, as a time element: relative on screen, absolute on hover. */
export function Updated(props: { at: number; now: number }) {
  return (
    <time datetime={new Date(props.at).toISOString()} title={absoluteTime(props.at)}>
      updated {relativeTime(props.at, props.now)}
    </time>
  );
}

/** The sessions linked to an item: a chip each, with its status in a word, leading to it. */
export function LinkedSessionChips(props: { sessions: readonly LinkedSession[]; class?: string }) {
  return (
    <Show when={props.sessions.length > 0}>
      <span class={["flex flex-wrap items-center gap-1", props.class]} data-part="sessions">
        <For each={props.sessions} keyed={(one) => one.session_id}>
          {(one) => (
            <a
              href={sessionPath(one().session_id)}
              class="inline-flex min-h-11 max-w-56 items-center gap-1.5 rounded-full px-1 text-xs -outline-offset-2 hover:text-fg lg:min-h-0 lg:py-0.5"
              aria-label={`Session ${one().title}: ${sessionLook(one().status).label}`}
              title={one().title}
            >
              <span class="inline-flex min-w-0 items-center gap-1.5 rounded-full bg-sunken px-2 py-0.5">
                <span
                  aria-hidden="true"
                  class={[
                    "size-1.5 shrink-0 rounded-full bg-current",
                    toneText[sessionLook(one().status).tone],
                  ]}
                />
                <span class="truncate text-fg">{one().title}</span>
              </span>
            </a>
          )}
        </For>
      </span>
    </Show>
  );
}

/** A row of a list: its title's link covers it all, so the whole row is the target. */
const rowClass =
  "relative -mx-2 flex flex-col gap-1.5 rounded-md px-2 py-2.5 has-[a:hover]:bg-sunken focus-within:bg-sunken";

/** What sits on a row and acts on its own, above the row's link. */
const above = "relative z-10";

function RowTitle(props: { href: string; number: number; title: string }) {
  return (
    <a
      href={props.href}
      class="flex min-w-0 items-baseline gap-2 outline-none after:absolute after:inset-0 after:rounded-md focus-visible:after:outline-2 focus-visible:after:outline-accent"
    >
      <span class="shrink-0 font-mono text-sm text-muted">#{props.number}</span>
      <span class="min-w-0 font-medium wrap-break-word">{props.title}</span>
    </a>
  );
}

const repoChip = "rounded-full border border-line px-2 py-0.5 text-fg";

/** "octocat · updated 3 min ago": kept together so a narrow row wraps before it, not in it. */
function Byline(props: { author: string | null; at: number; now: number }) {
  return (
    <span class="whitespace-nowrap">
      <Show when={props.author}>{(author) => <>{author()} · </>}</Show>
      <Updated at={props.at} now={props.now} />
    </span>
  );
}

export function PullRequestRow(props: { pull: WorkPullRequest; repo: string; now: number }) {
  const looks = () =>
    [
      pullRequestStateLook(props.pull.state),
      checkLook(props.pull.checks),
      reviewLook(props.pull.review),
    ].filter((look) => look !== undefined);
  return (
    <li class={rowClass} data-part="pull-request">
      <RowTitle
        href={workItemPath(props.pull.repo_id, "pull_request", props.pull.number)}
        number={props.pull.number}
        title={props.pull.title}
      />
      <span class="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted">
        <For each={looks()}>{(look) => <Badge look={look} />}</For>
        <span class={repoChip}>{props.repo}</span>
        <Byline author={props.pull.author} at={props.pull.updated_at} now={props.now} />
      </span>
      <LinkedSessionChips sessions={props.pull.sessions} class={above} />
    </li>
  );
}

export function IssueRow(props: { item: WorkIssue; repo: string; now: number }) {
  return (
    <li class={rowClass} data-part="issue">
      <RowTitle
        href={workItemPath(props.item.repo_id, "issue", props.item.issue.number)}
        number={props.item.issue.number}
        title={props.item.issue.title}
      />
      <span class="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted">
        <Badge look={issueStateLook(props.item.issue.state)} />
        <span class={repoChip}>{props.repo}</span>
        <For each={props.item.issue.labels}>
          {(label) => <span class="rounded-full bg-sunken px-2 py-0.5">{label}</span>}
        </For>
        <Byline author={props.item.issue.author} at={props.item.issue.updated_at} now={props.now} />
      </span>
      <LinkedSessionChips sessions={props.item.sessions} class={above} />
    </li>
  );
}

/** A run: its state, workflow and title, where it ran, and the pull request of its branch. */
export function RunRow(props: { run: CiRun; repo: string; now: number }) {
  const app = useContext(AppContext);
  const rerun = createRequest(() => app.work.rerunFailed(props.run.repo_id, props.run.id));
  const [rerunDone, setRerunDone] = createSignal(false);
  return (
    <li class={rowClass} data-part="run">
      <span class="flex min-w-0 items-baseline gap-2">
        <span class="shrink-0 text-sm text-muted">{props.run.workflow}</span>
        <span class="min-w-0 font-medium wrap-break-word">{props.run.title}</span>
      </span>
      <span class="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted">
        <Badge look={runLook(props.run.state)} pulse={props.run.state === "in_progress"} />
        <span class={repoChip}>{props.repo}</span>
        <Show when={props.run.branch}>{(branch) => <span class="font-mono">{branch()}</span>}</Show>
        <span>{props.run.event}</span>
        <Updated at={props.run.updated_at} now={props.now} />
        <Show when={props.run.pull_request}>
          {(number) => (
            <a
              href={workItemPath(props.run.repo_id, "pull_request", number())}
              class="relative z-10 inline-flex min-h-11 items-center font-mono text-accent underline lg:min-h-0"
            >
              #{number()}
            </a>
          )}
        </Show>
        <Show when={pullRequestHref(props.run.url)}>
          {(url) => (
            <a
              href={url()}
              target="_blank"
              rel="noopener noreferrer"
              class="relative z-10 inline-flex min-h-11 items-center text-accent underline lg:min-h-0"
              aria-label={`Run ${props.run.id} on GitHub (opens in a new tab)`}
            >
              Logs
            </a>
          )}
        </Show>
      </span>
      <Show when={props.run.state === "failure"}>
        <span class={`${above} flex flex-wrap items-center gap-2 text-xs`}>
          <Show
            when={!rerunDone()}
            fallback={<span class="text-muted">Failed jobs asked to run again</span>}
          >
            <button
              type="button"
              class="btn px-3 text-sm"
              disabled={rerun.busy()}
              onClick={() => void rerun.run().then(() => setRerunDone(rerun.error() === undefined))}
            >
              {rerun.busy() ? "Asking…" : "Re-run failed jobs"}
            </button>
          </Show>
          <Show when={rerun.error()}>
            {(message) => (
              <span role="alert" class="text-tone-danger">
                {message()}
              </span>
            )}
          </Show>
        </span>
      </Show>
      <LinkedSessionChips sessions={props.run.sessions} class={above} />
    </li>
  );
}
