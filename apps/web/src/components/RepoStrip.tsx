import type { JSX } from "@solidjs/web";
import { For, Match, Show, Switch } from "solid-js";
import type { SessionRepo } from "@calin/client/gen/SessionRepo";
import type { WorkLink } from "@calin/client/gen/WorkLink";
import { linkWords } from "@calin/client/links";
import { workItemPath } from "../lib/work";
import { createMediaQuery, WIDE_QUERY } from "../lib/media";
import type { RepoStripEntry } from "../state/sessionRepos";
import { Icon } from "./Icon";
import { Lines } from "./Lines";
import { Popover } from "./Popover";
import { PullRequestChip } from "./PullRequests";
import { RepoModeMark } from "./SessionChips";

type StripProps = {
  entries: readonly RepoStripEntry[];
  /** The session repo id the panels are scoped to; undefined for every repo. */
  scope: string | undefined;
  onScope: (repo: SessionRepo | undefined) => void;
  /** Whether the attach form is open under the header. */
  attaching: boolean;
  attachable: boolean;
  onAttach: () => void;
  /** A slow clock, for when a pull request last changed. */
  now: number;
};

const SCOPE_HINT = "Scopes the Changes, Files and Terminal panels";

/** The sum of the repos' lines, once the changes were read. */
function totalLines(
  entries: readonly RepoStripEntry[],
): { added: number; removed: number } | undefined {
  if (entries.some((entry) => entry.added === undefined)) return undefined;
  return entries.reduce(
    (sum, entry) => ({
      added: sum.added + (entry.added ?? 0),
      removed: sum.removed + (entry.removed ?? 0),
    }),
    { added: 0, removed: 0 },
  );
}

/** What a repo's button says: the primary mark, its name and mode, its branch and its lines. */
function EntryFace(props: { entry: RepoStripEntry; stacked?: boolean }) {
  const repo = () => props.entry.repo;
  return (
    <>
      <Show when={repo().primary}>
        <Icon name="home" class="size-3.5 text-muted" />
      </Show>
      <span data-part="repo-name" class="max-w-[12rem] shrink-0 truncate font-medium text-fg">
        {repo().name}
      </span>
      <Show when={repo().primary}>
        <span class="sr-only">, primary</span>
      </Show>
      <RepoModeMark mode={repo().mode} />
      <Show when={repo().branch}>
        {(branch) => (
          <span
            class={[
              "min-w-0 truncate font-mono text-xs text-muted",
              props.stacked === true ? "flex-1" : "max-w-[14rem]",
            ]}
            title={branch()}
          >
            {branch()}
          </span>
        )}
      </Show>
      <Show when={props.entry.added !== undefined && (props.entry.files ?? 0) > 0}>
        <Lines added={props.entry.added ?? 0} removed={props.entry.removed ?? 0} />
      </Show>
    </>
  );
}

/** The issues of a repo the session is linked to, as small chips leading to their page. */
function IssueChips(props: { issues: readonly WorkLink[] }) {
  return (
    <For each={props.issues} keyed={(issue) => issue.number}>
      {(issue) => (
        <a
          href={workItemPath(issue().repo_id, "issue", issue().number)}
          data-part="strip-issue"
          class="inline-flex min-h-11 shrink-0 items-center gap-1 rounded px-1.5 font-mono text-xs text-muted -outline-offset-2 hover:bg-sunken hover:text-fg lg:min-h-0 lg:py-1"
          title={linkWords(issue())}
          aria-label={linkWords(issue())}
        >
          <Icon name="issue" class="size-3" />
          {`#${issue().number}`}
        </a>
      )}
    </For>
  );
}

const choiceClass =
  "flex min-h-11 min-w-0 items-center gap-1.5 rounded px-2 text-sm -outline-offset-2 hover:bg-sunken aria-pressed:bg-accent-soft aria-pressed:text-fg lg:min-h-0 lg:py-1";

/** "All repos" and one entry per repo; `stacked` lays them out as a list (the phone's sheet). */
function Entries(props: StripProps & { stacked: boolean; onChosen?: () => void }) {
  const total = () => totalLines(props.entries);
  function choose(repo: SessionRepo | undefined): void {
    props.onScope(repo !== undefined && repo.id === props.scope ? undefined : repo);
    props.onChosen?.();
  }
  const item = (children: JSX.Element) => (
    <li
      class={[
        // The chosen entry's edge turns violet too, so the choice does not rest on the fill alone.
        "flex min-w-0 items-center gap-1 rounded border border-line has-[[aria-pressed=true]]:border-accent",
        props.stacked ? "pr-2" : "shrink-0 pr-1.5",
      ]}
    >
      {children}
    </li>
  );
  return (
    <ul
      aria-label="Repos"
      class={props.stacked ? "flex flex-col gap-1.5 p-3" : "flex min-w-0 items-center gap-1.5"}
    >
      {item(
        <button
          type="button"
          class={[choiceClass, { "flex-1": props.stacked }]}
          aria-pressed={props.scope === undefined ? "true" : "false"}
          title={SCOPE_HINT}
          onClick={() => choose(undefined)}
        >
          <span class="font-medium">All repos</span>
          {/* A string: a number child that starts at 0 broke its text node on update (Solid 2.0.4). */}
          <span class="text-xs text-muted">{String(props.entries.length)}</span>
          <Show when={total()}>
            {(lines) => (
              <Show when={lines().added + lines().removed > 0}>
                <Lines added={lines().added} removed={lines().removed} />
              </Show>
            )}
          </Show>
        </button>,
      )}
      <For each={props.entries} keyed={(entry) => entry.repo.id}>
        {(entry) =>
          item(
            <>
              <button
                type="button"
                class={[choiceClass, { "flex-1": props.stacked }]}
                aria-pressed={props.scope === entry().repo.id ? "true" : "false"}
                title={`${entry().repo.path}\n${SCOPE_HINT}`}
                onClick={() => choose(entry().repo)}
              >
                <EntryFace entry={entry()} stacked={props.stacked} />
              </button>
              <Show when={entry().pullRequest}>
                {(pullRequest) => (
                  <PullRequestChip
                    pullRequest={pullRequest()}
                    repo={entry().repo.name}
                    repoId={entry().repo.repo_id}
                    now={props.now}
                  />
                )}
              </Show>
              <IssueChips issues={entry().issues} />
            </>,
          )
        }
      </For>
    </ul>
  );
}

function AttachButton(props: { attaching: boolean; attachable: boolean; onAttach: () => void }) {
  return (
    <button
      type="button"
      class="btn btn-ghost shrink-0 gap-1 px-2 text-sm lg:min-h-0 lg:py-1"
      aria-expanded={props.attaching ? "true" : "false"}
      title={
        props.attachable
          ? "Add a repo to this session"
          : "A repo can be attached while the session is running, waiting or in review"
      }
      disabled={!props.attachable}
      onClick={() => props.onAttach()}
    >
      <Icon name="plus" class="size-3.5" />
      Attach repo
    </button>
  );
}

/**
 * The repos of the session, one entry each: name, primary mark, mode,
 * branch, lines and pull request. Choosing one scopes the Changes, Files and
 * Terminal panels to it; All repos shows everything. On a phone the strip
 * folds into one control that names the scope and opens the list as a sheet.
 */
export function RepoStrip(props: StripProps) {
  const wide = createMediaQuery(WIDE_QUERY);
  const scoped = () => props.entries.find((entry) => entry.repo.id === props.scope);
  const attach = () => (
    <AttachButton
      attaching={props.attaching}
      attachable={props.attachable}
      onAttach={props.onAttach}
    />
  );
  return (
    <Switch>
      {/* One repo or none: there is nothing to scope to, so nothing to choose. */}
      <Match when={props.entries.length < 2}>
        <div
          role="group"
          aria-label="Repos of this session"
          class="flex min-w-0 items-center gap-1.5 py-1"
        >
          <Show
            when={props.entries[0]}
            fallback={<span class="text-sm text-muted">No repo attached</span>}
          >
            {(entry) => (
              <ul aria-label="Repos" class="flex min-w-0">
                <li class="flex min-w-0 items-center gap-1 rounded border border-line pr-1.5">
                  <span class="flex min-h-11 min-w-0 items-center gap-1.5 px-2 text-sm lg:min-h-0 lg:py-1">
                    <EntryFace entry={entry()} />
                  </span>
                  <Show when={entry().pullRequest}>
                    {(pullRequest) => (
                      <PullRequestChip
                        pullRequest={pullRequest()}
                        repo={entry().repo.name}
                        repoId={entry().repo.repo_id}
                        now={props.now}
                      />
                    )}
                  </Show>
                  <IssueChips issues={entry().issues} />
                </li>
              </ul>
            )}
          </Show>
          {attach()}
        </div>
      </Match>
      <Match when={wide()}>
        <div
          role="group"
          aria-label="Repos of this session"
          class="flex min-w-0 items-center gap-1.5 overflow-x-auto py-1 [scrollbar-width:thin]"
        >
          <Entries {...props} stacked={false} />
          {attach()}
        </div>
      </Match>
      <Match when={true}>
        <Popover
          label="Repos"
          triggerClass="flex min-h-11 min-w-0 items-center gap-1.5 text-sm"
          title={SCOPE_HINT}
          trigger={
            <>
              <Icon name="repo" class="size-4 text-muted" />
              <Show
                when={scoped()}
                fallback={
                  <span>
                    <span class="font-medium">All repos</span>{" "}
                    <span class="text-xs text-muted">{String(props.entries.length)}</span>
                  </span>
                }
              >
                {(entry) => (
                  <span class="flex min-w-0 items-center gap-1.5">
                    <EntryFace entry={entry()} />
                  </span>
                )}
              </Show>
              <Icon name="chevronDown" class="size-3.5 text-muted" />
            </>
          }
        >
          {(close) => (
            <>
              <Entries {...props} stacked={true} onChosen={close} />
              <div class="border-t border-line p-2">
                <AttachButton
                  attaching={props.attaching}
                  attachable={props.attachable}
                  onAttach={() => {
                    close();
                    props.onAttach();
                  }}
                />
              </div>
            </>
          )}
        </Popover>
      </Match>
    </Switch>
  );
}
