import { AfterMergeOffer } from "../components/AfterMergeOffer";
import { afterMergeOffer, type AfterMergeOffer as Offer } from "../lib/afterMerge";
import { afterMergeDismissed } from "../state/afterMerge";
import {
  createMemo,
  createSignal,
  For,
  Match,
  onSettled,
  Show,
  Switch,
  useContext,
} from "solid-js";
import { SessionStatusBadge } from "../components/Badge";
import { loadFailure, PageLoadFailure } from "../components/PageLoadFailure";
import { PullRequestChip } from "../components/PullRequests";
import type { RemoveWorktreesResult } from "@calin/client/gen/RemoveWorktreesResult";
import type { WorktreeInfo } from "@calin/client/gen/WorktreeInfo";
import { errorMessage } from "../lib/errors";
import { absoluteTime, counted, relativeTime } from "../lib/format";
import {
  isSafe,
  sizesPending,
  unsavedWords,
  viewWorktrees,
  worktreeKey,
  worktreeRepos,
  worktreeSize,
  type WorktreeSort,
} from "../lib/worktrees";
import { sessionPath } from "../panels/registry";
import { AppContext } from "../state/app";

// `/worktrees`: workspace spec, section 2.

type Load =
  | { status: "loading" }
  | { status: "ready"; worktrees: readonly WorktreeInfo[] }
  | { status: "error"; message: string };

/** How often, and how far apart, the list is read again while sizes are measured. */
const SIZE_REREADS = 5;
const SIZE_REREAD_MS = 2000;

const listOf = (load: Load): readonly WorktreeInfo[] | undefined =>
  load.status === "ready" ? load.worktrees : undefined;

const sorts: { value: WorktreeSort; label: string }[] = [
  { value: "activity", label: "Last activity" },
  { value: "size", label: "Size" },
  { value: "repo", label: "Repo" },
];

/** What a worktree holds, in a word and a tone: the reason to keep it or not. */
function SavedState(props: { worktree: WorktreeInfo }) {
  return (
    <Show
      when={unsavedWords(props.worktree)}
      fallback={<span class="text-tone-success">Nothing unsaved</span>}
    >
      {(words) => <span class="text-tone-attention">{words()}</span>}
    </Show>
  );
}

function WorktreeRow(props: {
  worktree: WorktreeInfo;
  now: number;
  selected: boolean;
  onSelect: (selected: boolean) => void;
}) {
  return (
    <li class="flex gap-2 py-3" data-part="worktree">
      <label class="flex min-h-11 min-w-11 shrink-0 items-start justify-center pt-3 lg:pt-2">
        <input
          type="checkbox"
          class="size-4"
          aria-label={`Select ${props.worktree.repo_name} of ${props.worktree.session_title}`}
          checked={props.selected}
          onChange={(event) => props.onSelect(event.currentTarget.checked)}
        />
      </label>
      <div class="flex min-w-0 flex-1 flex-col gap-1">
        <div class="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
          <a
            href={sessionPath(props.worktree.session_id)}
            class="flex min-h-11 min-w-0 items-center font-medium text-accent underline lg:min-h-8"
          >
            <span class="truncate">{props.worktree.session_title}</span>
          </a>
          <SessionStatusBadge status={props.worktree.session_status} />
          <Show when={isSafe(props.worktree)}>
            <span class="rounded-full bg-sunken px-2 py-0.5 text-xs text-tone-success">
              Safe to delete
            </span>
          </Show>
        </div>
        <p class="flex min-w-0 flex-wrap items-center gap-x-2 text-sm">
          <span class="font-medium">{props.worktree.repo_name}</span>
          <span class="min-w-0 truncate font-mono text-xs text-muted">{props.worktree.branch}</span>
        </p>
        <p class="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted">
          <SavedState worktree={props.worktree} />
          <span aria-hidden="true">·</span>
          <span class={props.worktree.size_bytes === null ? "" : "font-mono"}>
            {worktreeSize(props.worktree)}
          </span>
          <span aria-hidden="true">·</span>
          <time
            datetime={new Date(props.worktree.last_activity).toISOString()}
            title={absoluteTime(props.worktree.last_activity)}
          >
            {relativeTime(props.worktree.last_activity, props.now)}
          </time>
        </p>
        <Show
          when={props.worktree.pull_requests.length > 0}
          fallback={<p class="text-xs text-muted">No pull request</p>}
        >
          <div class="flex flex-wrap gap-1.5">
            <For each={props.worktree.pull_requests} keyed={(pull) => pull.number}>
              {(pull) => (
                <PullRequestChip
                  pullRequest={pull()}
                  repo={props.worktree.repo_name}
                  now={props.now}
                />
              )}
            </For>
          </div>
        </Show>
      </div>
    </li>
  );
}

/** Asks before deleting: what goes, and a second, explicit yes when unsaved work goes too. */
function ConfirmRemoval(props: {
  chosen: readonly WorktreeInfo[];
  busy: boolean;
  error: string | undefined;
  onCancel: () => void;
  onConfirm: (discardUnsaved: boolean, deleteAttachments: boolean) => void;
}) {
  const [attachments, setAttachments] = createSignal(false);
  const [understood, setUnderstood] = createSignal(false);
  const unsaved = () => props.chosen.filter((one) => unsavedWords(one) !== undefined);
  const ready = () => !props.busy && (unsaved().length === 0 || understood());
  return (
    <div
      role="group"
      aria-label="Delete worktrees"
      data-part="confirm-removal"
      class="flex flex-col gap-3 rounded-md border border-line bg-sunken p-3 text-sm"
    >
      <p>
        Delete {counted(props.chosen.length, "worktree", "worktrees")}? Each folder goes with
        whatever is in it. The branches stay, and so do the sessions.
      </p>
      <ul class="flex flex-col gap-1">
        <For each={props.chosen} keyed={worktreeKey}>
          {(one) => (
            <li class="flex flex-wrap gap-x-2">
              <span class="font-medium">{one().repo_name}</span>
              <span class="min-w-0 truncate text-muted">{one().session_title}</span>
              <span class={["text-xs text-muted", one().size_bytes !== null && "font-mono"]}>
                {worktreeSize(one())}
              </span>
              <Show when={unsavedWords(one())}>
                {(words) => <span class="text-tone-danger">loses {words()}</span>}
              </Show>
            </li>
          )}
        </For>
      </ul>
      <label class="flex min-h-11 items-center gap-2">
        <input
          type="checkbox"
          class="size-4"
          checked={attachments()}
          onChange={(event) => setAttachments(event.currentTarget.checked)}
        />
        Also delete attachments of these sessions
      </label>
      <Show when={unsaved().length > 0}>
        <label class="flex min-h-11 items-center gap-2 rounded-md border border-tone-danger bg-danger-soft px-2">
          <input
            type="checkbox"
            class="size-4"
            checked={understood()}
            onChange={(event) => setUnderstood(event.currentTarget.checked)}
          />
          Yes, lose the uncommitted files and unpushed commits listed above
        </label>
      </Show>
      <Show when={props.error}>
        {(message) => (
          <p role="alert" class="text-tone-danger">
            {message()}
          </p>
        )}
      </Show>
      <div class="flex justify-end gap-2">
        <button type="button" class="btn" onClick={() => props.onCancel()}>
          Keep
        </button>
        <button
          type="button"
          class="btn text-tone-danger"
          disabled={!ready()}
          onClick={() => props.onConfirm(understood(), attachments())}
        >
          {props.busy
            ? "Deleting…"
            : `Delete ${counted(props.chosen.length, "worktree", "worktrees")}`}
        </button>
      </div>
    </div>
  );
}

function Outcome(props: { result: RemoveWorktreesResult }) {
  return (
    <div role="status" class="flex flex-col gap-1 rounded-md border border-line p-3 text-sm">
      <p>Deleted {counted(props.result.removed.length, "worktree", "worktrees")}.</p>
      <For each={props.result.refused} keyed={(refusal) => worktreeKey(refusal.worktree)}>
        {(refusal) => <p class="text-tone-danger">Kept one: {refusal().reason}</p>}
      </For>
    </div>
  );
}

/** True while sizes are still measured and the list was not read again too often already. */
const rereadFor = (worktrees: readonly WorktreeInfo[], done: number): boolean =>
  sizesPending(worktrees) && done < SIZE_REREADS;

/** `set` with `key` in it or out of it. */
export function toggled(set: ReadonlySet<string>, key: string, on: boolean): ReadonlySet<string> {
  const next = new Set(set);
  if (on) next.add(key);
  else next.delete(key);
  return next;
}

/** The repo filter, the sort and "safe to delete only". */
function FilterBar(props: {
  all: readonly WorktreeInfo[];
  repo: string | undefined;
  sort: WorktreeSort;
  safeOnly: boolean;
  onRepo: (repo: string | undefined) => void;
  onSort: (sort: WorktreeSort) => void;
  onSafeOnly: (on: boolean) => void;
}) {
  return (
    <div
      class="flex flex-wrap items-center gap-2 text-sm"
      role="group"
      aria-label="Filter and sort"
    >
      <label class="flex items-center gap-1.5">
        <span class="whitespace-nowrap text-muted">Repo</span>
        <select
          class="field min-h-11 px-2"
          value={props.repo ?? ""}
          onChange={(event) => props.onRepo(event.currentTarget.value || undefined)}
        >
          <option value="">All repos</option>
          <For each={worktreeRepos(props.all)} keyed={(one) => one.id}>
            {(one) => <option value={one().id}>{one().name}</option>}
          </For>
        </select>
      </label>
      <label class="flex items-center gap-1.5">
        <span class="whitespace-nowrap text-muted">Sort by</span>
        <select
          class="field min-h-11 px-2"
          value={props.sort}
          onChange={(event) => props.onSort(event.currentTarget.value as WorktreeSort)}
        >
          <For each={sorts}>{(one) => <option value={one.value}>{one.label}</option>}</For>
        </select>
      </label>
      <label class="flex min-h-11 items-center gap-2">
        <input
          type="checkbox"
          class="size-4"
          checked={props.safeOnly}
          onChange={(event) => props.onSafeOnly(event.currentTarget.checked)}
        />
        Safe to delete only
      </label>
    </div>
  );
}

/** "Select all shown", and Delete with how many are chosen. */
function SelectionBar(props: {
  shown: number;
  chosen: number;
  all: boolean;
  confirming: boolean;
  onAll: (on: boolean) => void;
  onDelete: () => void;
}) {
  return (
    <div class="flex flex-wrap items-center justify-between gap-2 border-b border-line pb-2">
      <label class="flex min-h-11 items-center gap-2 text-sm">
        <input
          type="checkbox"
          class="size-4"
          checked={props.all}
          onChange={(event) => props.onAll(event.currentTarget.checked)}
        />
        Select all shown ({props.shown})
      </label>
      <button
        type="button"
        class="btn"
        disabled={props.chosen === 0 || props.confirming}
        aria-expanded={props.confirming ? "true" : "false"}
        onClick={() => props.onDelete()}
      >
        Delete {props.chosen > 0 ? counted(props.chosen, "worktree", "worktrees") : "selected"}
      </button>
    </div>
  );
}

/** The worktrees shown, or why none is. */
function WorktreeList(props: {
  shown: readonly WorktreeInfo[];
  now: number;
  selected: ReadonlySet<string>;
  onSelect: (key: string, on: boolean) => void;
  /** The after-merge offer shown under a row: the first of its session's. */
  offerAt?: (worktree: WorktreeInfo) => Offer | undefined;
  onOffered?: () => void;
}) {
  return (
    <Show
      when={props.shown.length > 0}
      fallback={<p class="text-sm text-muted">No worktree matches.</p>}
    >
      <ul class="divide-y divide-line">
        <For each={props.shown} keyed={worktreeKey}>
          {(one) => (
            <>
              <WorktreeRow
                worktree={one()}
                now={props.now}
                selected={props.selected.has(worktreeKey(one()))}
                onSelect={(on) => props.onSelect(worktreeKey(one()), on)}
              />
              <Show when={props.offerAt?.(one())}>
                {(offer) => (
                  <li class="py-2">
                    <AfterMergeOffer
                      offer={offer()}
                      title={one().session_title}
                      onDone={props.onOffered}
                    />
                  </li>
                )}
              </Show>
            </>
          )}
        </For>
      </ul>
    </Show>
  );
}

/** `/worktrees`: every worktree Calin made, with what deleting it would lose. */
export default function WorktreesPage() {
  const app = useContext(AppContext);
  const [load, setLoad] = createSignal<Load>({ status: "loading" });
  const [repo, setRepo] = createSignal<string>();
  const [safeOnly, setSafeOnly] = createSignal(false);
  const [sort, setSort] = createSignal<WorktreeSort>("activity");
  const [selected, setSelected] = createSignal<ReadonlySet<string>>(new Set());
  const [confirming, setConfirming] = createSignal(false);
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal<string>();
  const [result, setResult] = createSignal<RemoveWorktreesResult>();

  let again: ReturnType<typeof setTimeout> | undefined;
  let rereads = 0;
  function read(): void {
    setLoad((current) => (current.status === "ready" ? current : { status: "loading" }));
    app.listWorktrees().then(
      (worktrees) => {
        setLoad({ status: "ready", worktrees });
        // Sizes are measured in the background: read again a few times until they are in.
        if (rereadFor(worktrees, rereads)) {
          rereads += 1;
          again = setTimeout(read, SIZE_REREAD_MS);
        }
      },
      (reason: unknown) => setLoad({ status: "error", message: errorMessage(reason) }),
    );
  }
  onSettled(() => {
    read();
    return () => clearTimeout(again);
  });

  const shown = createMemo(() =>
    viewWorktrees(listOf(load()) ?? [], { repo: repo(), safeOnly: safeOnly(), sort: sort() }),
  );
  const chosen = createMemo(() => shown().filter((one) => selected().has(worktreeKey(one))));
  // After a merge the poll saw: under the first shown row of each session (GitHub work spec, 3).
  const offers = createMemo(() => {
    const all = listOf(load()) ?? [];
    const firsts = new Map<string, string>();
    for (const one of shown())
      if (!firsts.has(one.session_id)) firsts.set(one.session_id, worktreeKey(one));
    const byKey = new Map<string, Offer>();
    for (const [sessionId, key] of firsts) {
      const tree = all.find((one) => one.session_id === sessionId);
      const listed = app.sessions().find((one) => one.id === sessionId);
      const session = listed ?? {
        id: sessionId,
        status: tree?.session_status ?? "done",
        pull_requests: [],
      };
      const offer = afterMergeOffer(session, all, afterMergeDismissed());
      if (offer) byKey.set(key, offer);
    }
    return byKey;
  });
  const offerAt = (one: WorktreeInfo): Offer | undefined => offers().get(worktreeKey(one));
  const select = (key: string, on: boolean) => setSelected((current) => toggled(current, key, on));
  const allShown = () => shown().length > 0 && chosen().length === shown().length;

  async function remove(discardUnsaved: boolean, deleteAttachments: boolean): Promise<void> {
    setBusy(true);
    setError(undefined);
    try {
      const outcome = await app.removeWorktrees({
        worktrees: chosen().map((one) => ({
          session_id: one.session_id,
          session_repo_id: one.session_repo_id,
        })),
        discard_unsaved: discardUnsaved,
        delete_attachments: deleteAttachments,
      });
      setResult(outcome);
      setConfirming(false);
      setSelected(new Set<string>());
      read();
    } catch (reason) {
      setError(errorMessage(reason));
    } finally {
      setBusy(false);
    }
  }

  return (
    <section class="min-h-0 flex-1 overflow-y-auto overscroll-contain">
      <div class="mx-auto flex w-full max-w-3xl flex-col gap-4 px-3 py-3 lg:px-4 lg:py-8">
        <header class="flex items-center gap-2">
          <a href="/settings" aria-label="Back to settings" class="btn btn-ghost px-0 lg:hidden">
            <span aria-hidden="true">←</span>
          </a>
          <h1 class="flex-1 text-xl font-semibold">Worktrees</h1>
        </header>
        <p class="text-sm text-muted">
          Each session works in its own worktree of each repo. Deleting one frees its disk space;
          its branch and the session stay, and the worktree comes back when the session continues.
        </p>
        <Switch>
          <Match when={loadFailure(load())}>
            {(message) => (
              <PageLoadFailure what="The worktrees" message={message()} onRetry={read} />
            )}
          </Match>
          <Match when={load().status === "loading"}>
            <p class="text-sm text-muted">Looking at the worktrees…</p>
          </Match>
          <Match when={listOf(load())?.length === 0}>
            <p class="text-sm" data-part="empty">
              No worktrees on disk.
            </p>
          </Match>
          <Match when={listOf(load())}>
            {(all) => (
              <>
                <FilterBar
                  all={all()}
                  repo={repo()}
                  sort={sort()}
                  safeOnly={safeOnly()}
                  onRepo={setRepo}
                  onSort={setSort}
                  onSafeOnly={setSafeOnly}
                />
                <SelectionBar
                  shown={shown().length}
                  chosen={chosen().length}
                  all={allShown()}
                  confirming={confirming()}
                  onAll={(on) => {
                    for (const one of shown()) select(worktreeKey(one), on);
                  }}
                  onDelete={() => {
                    setResult(undefined);
                    setConfirming(true);
                  }}
                />
                <Show when={confirming() && chosen().length > 0}>
                  <ConfirmRemoval
                    chosen={chosen()}
                    busy={busy()}
                    error={error()}
                    onCancel={() => setConfirming(false)}
                    onConfirm={(discard, attachments) => void remove(discard, attachments)}
                  />
                </Show>
                <Show when={result()}>{(done) => <Outcome result={done()} />}</Show>
                <WorktreeList
                  shown={shown()}
                  now={app.now()}
                  selected={selected()}
                  onSelect={select}
                  offerAt={offerAt}
                  onOffered={read}
                />
              </>
            )}
          </Match>
        </Switch>
      </div>
    </section>
  );
}
