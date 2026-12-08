import type { JSX } from "@solidjs/web";
import { Button } from "./Button";
import { Dialog } from "./Dialog";

/**
 * A file or a page at full size: a header that stays (its name and where it comes from, then the
 * actions and Close) over a body that scrolls. The whole screen on a phone. The Artifacts tool
 * and the Agents page both read their files in it.
 */
export function FullSizeDialog(props: {
  open: boolean;
  /** For screen readers. */
  label: string;
  onClose: () => void;
  title: JSX.Element;
  /** After the title, small and muted: kind, source, path. */
  meta?: JSX.Element;
  /** Before Close: the editor buttons, a toggle. */
  actions?: JSX.Element;
  children: JSX.Element;
}) {
  return (
    <Dialog
      open={props.open}
      label={props.label}
      onClose={props.onClose}
      fill
      class="h-full max-w-6xl!"
    >
      <div class="flex flex-none flex-wrap items-center gap-2">
        <span class="min-w-0 font-semibold break-words">{props.title}</span>
        {props.meta}
        <span class="flex-1" />
        {props.actions}
        <Button onClick={() => props.onClose()}>Close</Button>
      </div>
      <div class="flex min-h-0 flex-1 flex-col overflow-y-auto">{props.children}</div>
    </Dialog>
  );
}
