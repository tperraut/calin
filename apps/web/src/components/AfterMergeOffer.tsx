import { createEffect, createMemo, createSignal, For, Show, untrack, useContext } from "solid-js";
import type { PullRequestDetail } from "@calin/client/gen/PullRequestDetail";
import type { WorktreeInfo } from "@calin/client/gen/WorktreeInfo";
import {
  afterMergeOffer,
  type AfterMergeChoice,
  type AfterMergeOffer as Offer,
} from "../lib/afterMerge";
import { counted } from "../lib/format";
import { createRequest } from "../lib/request";
import { AppContext } from "../state/app";
import { afterMergeDismissed, dismissAfterMerge } from "../state/afterMerge";

/** One choice: its box, ticked by default only when safe, and why when it is not. */
function Choice(props: {
  choice: AfterMergeChoice;
  label: string;
  value: boolean;
  onChange: (ticked: boolean) => void;
}) {
  return (
    <Show when={props.choice.offered}>
      <label class="flex min-h-11 items-start gap-2 lg:min-h-8">
        <input
          type="checkbox"
          class="mt-0.5 size-4 shrink-0 accent-accent"
          checked={props.value}
          onChange={(event) => props.onChange(event.currentTarget.checked)}
        />
        <span class="flex flex-col">
          <span>{props.label}</span>
          <Show when={props.choice.why}>
            {(why) => <span class="text-xs text-muted">{why()}</span>}
          </Show>
        </span>
      </label>
    </Show>
  );
}

/**
 * What Calin proposes once a session's pull requests are merged: delete its worktrees, archive
 * it, either or both. It never does it on its own (GitHub work spec, section 3, "After a merge").
 */
export function AfterMergeOffer(props: {
  offer: Offer;
  /** The session's title, when the offer is not on its own page. */
  title?: string;
  onDone?: () => void;
}) {
  const app = useContext(AppContext);
  // Seeded once: a refreshed offer must never tick again what the reader unticked.
  const [remove, setRemove] = createSignal(untrack(() => props.offer.deleteWorktrees.ticked));
  const [archive, setArchive] = createSignal(untrack(() => props.offer.archive.ticked));
  const [done, setDone] = createSignal<string>();
  const act = createRequest(async () => {
    const said: string[] = [];
    if (remove() && props.offer.deleteWorktrees.offered) {
      // The confirmed route, with its own token: branches stay, nothing unsaved is discarded.
      const result = await app.removeWorktrees({
        worktrees: props.offer.worktrees.map((one) => ({
          session_id: one.session_id,
          session_repo_id: one.session_repo_id,
        })),
      });
      if (result.refused.length > 0) throw new Error(result.refused[0].reason);
      said.push(`Deleted ${counted(result.removed.length, "worktree", "worktrees")}.`);
    }
    if (archive() && props.offer.archive.offered) {
      await app.setArchived(props.offer.sessionId, true);
      said.push("Archived the session.");
    }
    setDone(said.join(" "));
    props.onDone?.();
  });
  const words = () => counted(props.offer.worktrees.length, "worktree", "worktrees");
  return (
    <section
      aria-label="After the merge"
      data-part="after-merge"
      class="flex flex-col gap-2 rounded-md border border-line bg-sunken px-3 py-2 text-sm"
    >
      <Show
        when={done() === undefined}
        fallback={
          <p role="status" class="text-tone-success">
            {done()}
          </p>
        }
      >
        <p class="font-medium">
          Merged
          <Show when={props.title}>{(title) => <>: {title()}</>}</Show>. Clean up?
        </p>
        <Choice
          choice={props.offer.deleteWorktrees}
          label={`Delete the ${words()} (the branches stay)`}
          value={remove()}
          onChange={setRemove}
        />
        <Choice
          choice={props.offer.archive}
          label="Archive the session"
          value={archive()}
          onChange={setArchive}
        />
        <div class="flex flex-wrap items-center gap-2">
          <button
            type="button"
            class="btn"
            disabled={act.busy() || !(remove() || archive())}
            onClick={() => void act.run()}
          >
            {act.busy() ? "Working…" : "Do it"}
          </button>
          <button
            type="button"
            class="btn btn-ghost"
            onClick={() => dismissAfterMerge(props.offer.sessionId)}
          >
            Not now
          </button>
        </div>
        <Show when={act.error()}>
          {(message) => (
            <p role="alert" class="text-tone-danger">
              {message()}
            </p>
          )}
        </Show>
      </Show>
    </section>
  );
}

/**
 * On a merged pull request's page, right after the merge from Calin or once the poll saw it: the
 * offer for each session linked to it (GitHub work spec, section 3, "After a merge").
 */
export function PullRequestAfterMerge(props: { detail: PullRequestDetail }) {
  const app = useContext(AppContext);
  const [trees, setTrees] = createSignal<WorktreeInfo[]>([]);
  const pull = () => props.detail.pull_request;
  const read = (): void => {
    app.listWorktrees().then(setTrees, () => setTrees([]));
  };
  createEffect(
    () => (pull().state === "merged" && pull().sessions.length > 0 ? pull().url : ""),
    (url) => {
      if (url !== "") read();
    },
  );
  const offers = createMemo(() => {
    if (pull().state !== "merged") return [];
    const now = { repo_id: pull().repo_id, number: pull().number, url: pull().url };
    return pull().sessions.flatMap((linked) => {
      const listed = app.sessions().find((one) => one.id === linked.session_id);
      const session = listed ?? { id: linked.session_id, status: linked.status, pull_requests: [] };
      const offer = afterMergeOffer(session, trees(), afterMergeDismissed(), now);
      return offer ? [{ offer, title: linked.title }] : [];
    });
  });
  return (
    <For each={offers()} keyed={(one) => one.offer.sessionId}>
      {(one) => <AfterMergeOffer offer={one().offer} title={one().title} onDone={read} />}
    </For>
  );
}
