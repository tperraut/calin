import { For, Show } from "solid-js";
import { Button } from "../../ui/Button";
import { IconButton } from "../../ui/IconButton";
import type { OpenShell } from "./shells";

/** The tabs of the shells of one worktree; none while there is only one shell. */
export function ShellTabs(props: {
  shells: readonly OpenShell[];
  shown: number | undefined;
  onPick: (shell: OpenShell) => void;
  onClose: (key: number) => void;
}) {
  return (
    <Show when={props.shells.length > 1}>
      <div role="tablist" aria-label="Terminals" class="flex flex-wrap gap-2 px-4 pb-2">
        <For each={props.shells}>
          {(shell, at) => (
            <span class="inline-flex items-center gap-1">
              <Button
                size="small"
                selected={shell.key === props.shown}
                onClick={() => props.onPick(shell)}
              >
                Terminal {at() + 1}
              </Button>
              <IconButton
                icon="close"
                size={14}
                label={`Close terminal ${at() + 1}`}
                onClick={() => props.onClose(shell.key)}
              />
            </span>
          )}
        </For>
      </div>
    </Show>
  );
}
