import { createMemo, createSignal, createUniqueId, For, Show } from "solid-js";
import type { Session } from "@calin/client/gen/Session";
import { absoluteTime, relativeTime, runnerLabel } from "../lib/format";
import { sessionPath } from "../panels/registry";
import { createRequest } from "../lib/request";
import { costWords } from "../lib/sessionUse";
import {
  childrenShownByDefault,
  nestSessions,
  nodeUsage,
  SESSION_SORTS,
  sortNodes,
  type SessionNode,
  type SessionSort,
} from "../state/sessionsList";
import { SessionStatusBadge } from "./Badge";
import { Icon } from "./Icon";
import { SessionOrigin, SessionRepoChips } from "./SessionChips";
import { SessionPullsChip, type LoadPullRequests } from "./SessionPullRequests";

/** Brings an archived session back into the list, from its own row (workspace spec, section 5). */
export type Unarchive = (sessionId: string) => Promise<void>;

/** Beside an archived row's link, since links do not nest; says so when the server refuses. */
function UnarchiveButton(props: { session: Session; unarchive: Unarchive }) {
  const request = createRequest(() => props.unarchive(props.session.id));
  return (
    <button
      type="button"
      class="flex min-h-11 shrink-0 items-center justify-center border-l border-line px-3 text-xs font-medium -outline-offset-2 hover:bg-sunken"
      aria-label={`Unarchive ${props.session.title}`}
      title={request.error() ?? "Bring this session back into the list"}
      disabled={request.busy()}
      onClick={() => void request.run()}
    >
      {request.busy() ? "Unarchiving…" : request.error() ? "Retry" : "Unarchive"}
    </button>
  );
}

/** A row's estimated cost when the list is ordered by it, or its tokens when none was reported. */
const useWords = (node: SessionNode): string => costWords(nodeUsage(node)) ?? "nothing yet";

function SessionLink(props: { session: Session; now: number; child: boolean; use?: string }) {
  return (
    // The router marks the open session: aria-current on its own address, data-active
    // on its panels' as well. The focus ring is drawn inside the row because the
    // scrolling list clips what is outside.
    <a
      href={sessionPath(props.session.id)}
      class="flex min-h-11 min-w-0 flex-1 flex-col gap-1 px-3 py-2.5 -outline-offset-2 hover:bg-sunken data-active:bg-accent-soft"
    >
      <span class="flex items-center justify-between gap-2">
        <span class="truncate font-medium">{props.session.title}</span>
        <SessionStatusBadge status={props.session.status} />
      </span>
      <span class="flex min-w-0 items-center gap-2 text-xs text-muted">
        <SessionRepoChips repos={props.session.attached_repos} class="flex-1 overflow-hidden" />
        {/* It may shrink, its runner truncating: a row with Unarchive beside it is narrower. */}
        <span class="ml-auto flex min-w-0 items-center gap-2 whitespace-nowrap">
          <Show when={props.session.archived === true}>
            <span data-part="archived">Archived</span>
            <span aria-hidden="true">·</span>
          </Show>
          <Show when={props.child}>
            <span data-part="child">Child</span>
            <span aria-hidden="true">·</span>
          </Show>
          {/* Ordered by cost, the cost takes the runner's place: the repos keep their room. */}
          <Show
            when={props.use}
            fallback={
              <span data-part="runner" class="max-w-40 truncate font-mono">
                {runnerLabel(props.session)}
              </span>
            }
          >
            {(use) => (
              <span data-part="share" class="font-mono">
                {use()}
              </span>
            )}
          </Show>
          <span aria-hidden="true">·</span>
          <time
            datetime={new Date(props.session.created_at).toISOString()}
            title={absoluteTime(props.session.created_at)}
          >
            {relativeTime(props.session.created_at, props.now)}
          </time>
        </span>
      </span>
      {/* api.rs, "The queue": a root session that is queued waits for a free slot. */}
      <Show when={props.session.status === "queued" && !props.child}>
        <span data-part="queued" class="min-w-0 truncate text-xs font-medium text-muted">
          Queued: waiting for a free slot
        </span>
      </Show>
      {/* Its pull requests are the chip beside the row (GitHub work spec, section 4). */}
      <Show when={props.session.linked_issues.length > 0}>
        <span data-part="linked-issues" class="flex flex-wrap gap-x-2 text-xs font-medium">
          {/* Issues linked by hand; the one it started from has its own chip beside the row. */}
          <For each={props.session.linked_issues}>
            {(issue) => (
              <span
                data-part="linked-issue"
                class="inline-flex items-center gap-0.5 text-muted"
                title={`Issue #${issue.number}: ${issue.title}`}
              >
                <Icon name="issue" class="size-3" />
                <span class="font-mono">#{issue.number}</span>
                <span class="sr-only">, linked issue: {issue.title}</span>
              </span>
            )}
          </For>
        </span>
      </Show>
    </a>
  );
}

function SessionRows(props: {
  nodes: readonly SessionNode[];
  now: number;
  openId: string | undefined;
  child: boolean;
  /** What the reader chose per parent; absent until they do. */
  chosen: ReadonlyMap<string, boolean>;
  onToggle: (id: string, shown: boolean) => void;
  sort: SessionSort;
  loadPullRequests?: LoadPullRequests;
  onUnarchive?: Unarchive;
}) {
  const shown = (node: SessionNode): boolean =>
    props.chosen.get(node.session.id) ?? childrenShownByDefault(node, props.openId);
  return (
    <For each={props.nodes} keyed={(node) => node.session.id}>
      {(node) => (
        <li>
          <div class="flex items-stretch">
            <SessionLink
              session={node().session}
              now={props.now}
              child={props.child}
              use={props.sort === "cost" ? useWords(node()) : undefined}
            />
            {/* Links of their own, beside the row's: links do not nest. */}
            <SessionOrigin session={node().session} />
            <SessionPullsChip node={node()} load={props.loadPullRequests} />
            <Show when={node().session.archived === true && props.onUnarchive}>
              {(unarchive) => <UnarchiveButton session={node().session} unarchive={unarchive()} />}
            </Show>
            <Show when={node().children.length > 0}>
              <button
                type="button"
                class="flex min-h-11 min-w-11 shrink-0 items-center justify-center gap-1 border-l border-line px-2 text-xs text-muted -outline-offset-2 hover:bg-sunken"
                aria-expanded={shown(node()) ? "true" : "false"}
                aria-label={`Child sessions of ${node().session.title}`}
                title={shown(node()) ? "Hide the child sessions" : "Show the child sessions"}
                onClick={() => props.onToggle(node().session.id, !shown(node()))}
              >
                <span
                  aria-hidden="true"
                  class={["transition-transform", { "rotate-90": shown(node()) }]}
                >
                  ▸
                </span>
                {node().children.length}
              </button>
            </Show>
          </div>
          <Show when={node().children.length > 0 && shown(node())}>
            <ul
              aria-label={`Child sessions of ${node().session.title}`}
              class="ml-4 divide-y divide-line border-t border-l border-line"
            >
              <SessionRows
                nodes={node().children}
                now={props.now}
                openId={props.openId}
                child={true}
                chosen={props.chosen}
                onToggle={props.onToggle}
                sort={props.sort}
                loadPullRequests={props.loadPullRequests}
                onUnarchive={props.onUnarchive}
              />
            </ul>
          </Show>
        </li>
      )}
    </For>
  );
}

/**
 * The sessions as links, those needing the reader first, then in the order
 * given, with the sessions an agent
 * dispatched nested under the one that dispatched them. A parent's children
 * are folded away once all of them are settled; the reader can always toggle.
 * `now` drives the relative times; `openId` is the session on screen, if any.
 */
export function SessionList(props: {
  sessions: readonly Session[];
  now: number;
  openId?: string;
  sort?: SessionSort;
  /** Reads the pull requests a row's chip lists; without it the chip only counts them. */
  loadPullRequests?: LoadPullRequests;
  /** Gives each archived row an Unarchive button. */
  onUnarchive?: Unarchive;
}) {
  const sort = (): SessionSort => props.sort ?? "needs-you";
  const nodes = createMemo(() => sortNodes(nestSessions(props.sessions), sort()));
  const [chosen, setChosen] = createSignal<ReadonlyMap<string, boolean>>(new Map());
  return (
    <ul class="divide-y divide-line">
      <SessionRows
        nodes={nodes()}
        now={props.now}
        openId={props.openId}
        child={false}
        chosen={chosen()}
        onToggle={(id, shown) => setChosen((all) => new Map(all).set(id, shown))}
        sort={sort()}
        loadPullRequests={props.loadPullRequests}
        onUnarchive={props.onUnarchive}
      />
    </ul>
  );
}

/** How the list is ordered, as a compact select above it. */
export function SessionSortControl(props: {
  value: SessionSort;
  onChange: (sort: SessionSort) => void;
}) {
  const id = createUniqueId();
  return (
    <div class="flex items-center gap-2 border-b border-line px-3 text-xs">
      <label for={id} class="shrink-0 text-muted">
        Order
      </label>
      <select
        id={id}
        class="field h-11 min-w-0 flex-1 border-transparent bg-transparent px-1 lg:h-8"
        onChange={(event) => props.onChange(event.currentTarget.value as SessionSort)}
      >
        <For each={SESSION_SORTS}>
          {(sort) => (
            <option value={sort.value} selected={sort.value === props.value}>
              {sort.label}
            </option>
          )}
        </For>
      </select>
    </div>
  );
}
