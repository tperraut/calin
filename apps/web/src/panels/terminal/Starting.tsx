import { Show } from "solid-js";
import { scopedRepos } from "../../state/sessionRepos";
import type { PanelProps } from "../registry";

/** Says that a shell is on its way. Over the terminal, not above it: a line that comes and goes would resize the grid. */
export function ShellStarting(props: { slow: boolean }) {
  return (
    <p
      role="status"
      class="absolute top-1 right-3 z-10 rounded border border-line bg-bg px-2 py-0.5 text-xs text-muted"
    >
      {props.slow ? "Starting a shell… Its start-up files are still running." : "Starting a shell…"}
    </p>
  );
}

/**
 * The Terminal panel while its code and xterm.js load: the empty terminal, already starting.
 * It lives outside the panel's chunk so it shows on the click, whatever the network does.
 * With several repos in scope the panel will first ask where, so it starts nothing yet.
 */
export function TerminalLoading(props: PanelProps) {
  return (
    <div class="flex min-h-0 min-w-0 flex-1 flex-col">
      <div class="min-h-11 border-b border-line bg-surface" />
      <div class="relative min-h-0 flex-1 bg-surface">
        <Show when={scopedRepos(props.store.repos(), props.scope).length <= 1}>
          <ShellStarting slow={false} />
        </Show>
      </div>
    </div>
  );
}
