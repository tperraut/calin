import type { MergeMethod } from "@calin/client/gen/MergeMethod";
import { For, Show } from "solid-js";
import { Button } from "../../ui/Button";
import { Dialog } from "../../ui/Dialog";
import { METHOD_LABEL, type ShipPull } from "./model";
import type { MergeProgress, Ship } from "./useShip";

const PROGRESS_LABEL = (state: MergeProgress | undefined): string => {
  if (state === undefined || state === "waiting") return "Waiting";
  if (state === "running") return "Merging…";
  if (state === "merged") return "✓ Merged";
  return `Failed: ${state.failed}`;
};

/**
 * The confirmation of a merge: it names every pull request in the order they merge, the method and
 * the head commit of each. Nothing merges before the click on its button, and each merge carries
 * its own confirmation bound to its head commit (GitHub work spec, section 7).
 */
export function MergeDialog(props: {
  open: boolean;
  ship: Ship;
  pulls: readonly ShipPull[];
  method: MergeMethod;
  onClose: () => void;
}) {
  const merged = () =>
    props.pulls.length > 0 &&
    props.pulls.every(
      (one) => props.ship.progress().get(`${one.pull.repo_id}#${one.pull.number}`) === "merged",
    );
  const started = () => props.ship.progress().size > 0;
  return (
    <Dialog
      open={props.open}
      label="Merge the pull requests"
      onClose={() => {
        if (!props.ship.busy()) props.onClose();
      }}
    >
      <h2 class="m-0 text-title font-semibold">
        {props.pulls.length === 1
          ? `Merge 1 pull request: ${METHOD_LABEL[props.method]}`
          : `Merge ${props.pulls.length} pull requests: ${METHOD_LABEL[props.method]}`}
      </h2>
      <p class="m-0 text-muted">
        In this order. Every branch is kept. If a head commit moves before its turn, that pull
        request is refused and the next ones are not merged.
      </p>
      <ol class="m-0 flex list-none flex-col gap-2 p-0">
        <For each={props.pulls}>
          {(one, index) => (
            <li class="flex flex-col gap-1 rounded-box border border-line px-3 py-2">
              <span>
                {index() + 1} ·{" "}
                <span class="font-code text-mono">{props.ship.repoName(one.pull)}</span>{" "}
                {one.pull.title} <span class="text-muted">#{one.pull.number}</span>
              </span>
              <span class="text-small text-muted">
                Head {one.detail?.head_sha?.slice(0, 12) ?? "unknown"}
                <Show when={started()}>
                  {" · "}
                  {PROGRESS_LABEL(
                    props.ship.progress().get(`${one.pull.repo_id}#${one.pull.number}`),
                  )}
                </Show>
              </span>
            </li>
          )}
        </For>
      </ol>
      <Show when={props.ship.problem()}>
        {(text) => (
          <p role="alert" class="m-0 text-small whitespace-pre-line text-error">
            {text()}
          </p>
        )}
      </Show>
      <div class="flex flex-wrap justify-end gap-2">
        <Button disabled={props.ship.busy()} onClick={() => props.onClose()}>
          {merged() ? "Close" : "Cancel"}
        </Button>
        <Show when={!merged()}>
          <Button
            variant="primary"
            disabled={props.ship.busy()}
            onClick={() => void props.ship.merge(props.method, props.pulls)}
          >
            {props.pulls.length === 1
              ? "Merge the pull request"
              : `Merge ${props.pulls.length} pull requests`}
          </Button>
        </Show>
      </div>
    </Dialog>
  );
}

/** The confirmation of deleting a task's worktrees: it names them, and says what stays. */
export function DeleteDialog(props: {
  open: boolean;
  ship: Ship;
  repos: readonly string[];
  onClose: () => void;
}) {
  return (
    <Dialog
      open={props.open}
      label="Delete the worktrees"
      onClose={() => {
        if (!props.ship.busy()) props.onClose();
      }}
    >
      <h2 class="m-0 text-title font-semibold">
        {props.repos.length === 1
          ? "Delete 1 worktree?"
          : `Delete ${props.repos.length} worktrees?`}
      </h2>
      <p class="m-0 text-muted">
        The folders of this task are removed from this machine. The branches and the pull requests
        stay. A worktree with changes that are not pushed is refused.
      </p>
      <ul class="m-0 flex list-none flex-col gap-1 p-0">
        <For each={props.repos}>{(name) => <li class="font-code text-mono">{name}</li>}</For>
      </ul>
      <Show when={props.ship.problem()}>
        {(text) => (
          <p role="alert" class="m-0 text-small whitespace-pre-line text-error">
            {text()}
          </p>
        )}
      </Show>
      <div class="flex flex-wrap justify-end gap-2">
        <Button onClick={() => props.onClose()}>Cancel</Button>
        <Button
          variant="primary"
          disabled={props.ship.busy()}
          onClick={() => void props.ship.deleteWorktrees().then((ok) => ok && props.onClose())}
        >
          {props.repos.length === 1
            ? "Delete the worktree"
            : `Delete the ${props.repos.length} worktrees`}
        </Button>
      </div>
    </Dialog>
  );
}
