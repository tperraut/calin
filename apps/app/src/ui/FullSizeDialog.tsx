import type { JSX } from "@solidjs/web";
import { Dialog } from "./Dialog";
import { IconButton } from "./IconButton";

/**
 * A file or a page at full size: a header that stays (its name and where it comes from, then the
 * actions and a cross that closes) over a body that scrolls. The whole screen on a phone. The
 * Artifacts tool, the Agents page and the pull request preview all read their pages in it.
 */
export function FullSizeDialog(props: {
  open: boolean;
  /** For screen readers. */
  label: string;
  onClose: () => void;
  title: JSX.Element;
  /** After the title, small and muted: kind, source, path. */
  meta?: JSX.Element;
  /**
   * Before the cross: the editor buttons, a toggle. They are direct items of the header's
   * wrapping row, so one may take a line of its own (`order-last w-full`) or add lines under it.
   */
  actions?: JSX.Element;
  /** A row of tabs under the header, in place while the body scrolls. */
  tabs?: JSX.Element;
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
        <div class="flex min-w-32 flex-1 basis-0 flex-wrap items-center gap-2">
          <div class="min-w-0 font-semibold break-words">{props.title}</div>
          {props.meta}
        </div>
        {props.actions}
        <IconButton icon="close" label="Close" onClick={() => props.onClose()} />
      </div>
      {props.tabs}
      <div class="flex min-h-0 flex-1 flex-col overflow-y-auto">{props.children}</div>
    </Dialog>
  );
}
