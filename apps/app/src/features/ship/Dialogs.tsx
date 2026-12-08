import { For } from "solid-js";
import { ConfirmDialog } from "../../ui/Dialog";
import type { Ship } from "./useShip";

/** The confirmation of deleting a task's worktrees: it names them, and says what stays. */
export function DeleteDialog(props: {
  open: boolean;
  ship: Ship;
  repos: readonly string[];
  onClose: () => void;
}) {
  return (
    <ConfirmDialog
      open={props.open}
      title={
        props.repos.length === 1 ? "Delete 1 worktree?" : `Delete ${props.repos.length} worktrees?`
      }
      confirm={
        props.repos.length === 1
          ? "Delete the worktree"
          : `Delete the ${props.repos.length} worktrees`
      }
      busy={props.ship.busy()}
      problem={props.ship.problem()}
      onConfirm={() => void props.ship.deleteWorktrees().then((ok) => ok && props.onClose())}
      onClose={props.onClose}
    >
      <p class="m-0 text-muted">
        The folders of this task are removed from this machine. The branches and the pull requests
        stay. A worktree with changes that are not pushed is refused.
      </p>
      <ul class="m-0 flex list-none flex-col gap-1 p-0">
        <For each={props.repos}>{(name) => <li class="font-code text-mono">{name}</li>}</For>
      </ul>
    </ConfirmDialog>
  );
}
