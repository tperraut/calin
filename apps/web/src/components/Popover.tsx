import type { JSX } from "@solidjs/web";
import { createSignal, createUniqueId, flush, Show } from "solid-js";
import { createMediaQuery, WIDE_QUERY } from "../lib/media";
import { Icon } from "./Icon";

const GAP = 4;
const MARGIN = 8;

type Box = { top: number; left: number; bottom: number; width: number; height: number };

/**
 * Where a popover goes on a wide screen: under its button, left edges
 * aligned, moved in from the window's edges; above the button when there is
 * no room under it. Pure.
 */
export function placement(
  button: Box,
  size: { width: number; height: number },
  window: { width: number; height: number },
): { top: number; left: number } {
  const left = Math.max(MARGIN, Math.min(button.left, window.width - size.width - MARGIN));
  const below = button.bottom + GAP;
  const fitsBelow = below + size.height <= window.height - MARGIN;
  const top = fitsBelow ? below : Math.max(MARGIN, button.top - GAP - size.height);
  return { top, left };
}

const focusable =
  'a[href], button:not(:disabled), input:not(:disabled), select:not(:disabled), textarea:not(:disabled), [tabindex]:not([tabindex="-1"])';

/** Tab from the last control goes to the first, Shift+Tab from the first to the last. */
function keepTabInside(event: KeyboardEvent, dialog: HTMLElement): void {
  const controls = [...dialog.querySelectorAll<HTMLElement>(focusable)].filter(
    (element) => !element.closest("[hidden]"),
  );
  const first = controls.at(0);
  const last = controls.at(-1);
  if (!first || !last) return;
  const active = document.activeElement;
  if (event.shiftKey && active === first) {
    last.focus();
    event.preventDefault();
  } else if (!event.shiftKey && active === last) {
    first.focus();
    event.preventDefault();
  }
}

/**
 * A button that opens a small dialog of choices: under the button on a wide
 * screen, as a sheet from the bottom on a phone. Modal while open: the focus
 * stays inside, Escape or a tap outside closes it, and the focus goes back
 * to the button. The content is mounted while open only; `close` ends it.
 */
export function Popover(props: {
  /** The dialog's name; also the button's when `triggerLabel` is absent. */
  label: string;
  /** What the button shows. */
  trigger: JSX.Element;
  /** The button's accessible name, when its text alone would not say what it opens. */
  triggerLabel?: string;
  triggerClass?: string;
  title?: string;
  disabled?: boolean;
  /** Wider than the button's default, for a list such as the repo picker. */
  wide?: boolean;
  /**
   * Keeps the content in the page while closed (a closed dialog shows nothing
   * and takes no focus), so a form's fields and their state outlive the popover.
   */
  keepMounted?: boolean;
  children: (close: () => void) => JSX.Element;
}) {
  const wideScreen = createMediaQuery(WIDE_QUERY);
  const [open, setOpen] = createSignal(false);
  const dialogId = createUniqueId();
  let button: HTMLButtonElement | undefined;
  let dialog: HTMLDialogElement | undefined;

  function place(): void {
    if (!dialog || !button || !wideScreen()) return;
    const spot = placement(
      button.getBoundingClientRect(),
      { width: dialog.offsetWidth, height: dialog.offsetHeight },
      { width: innerWidth, height: innerHeight },
    );
    dialog.style.top = `${spot.top}px`;
    dialog.style.left = `${spot.left}px`;
  }

  function show(): void {
    setOpen(true);
    // The content mounts with the next update; it must be there to be placed and focused.
    flush();
    if (!dialog) return;
    if (!dialog.open) dialog.showModal();
    place();
    // The content's first control, unless it asked for one (autofocus); Close when it has none.
    const body = dialog.querySelector<HTMLElement>('[data-part="popover-body"]');
    const wanted = body?.querySelector<HTMLElement>("[autofocus]");
    (
      wanted ??
      body?.querySelector<HTMLElement>(focusable) ??
      dialog.querySelector<HTMLElement>(focusable)
    )?.focus();
  }

  function close(): void {
    if (dialog?.open) dialog.close();
    setOpen(false);
    button?.focus();
  }

  return (
    <>
      <button
        type="button"
        ref={(element) => (button = element)}
        class={props.triggerClass}
        title={props.title}
        aria-label={props.triggerLabel}
        aria-haspopup="dialog"
        aria-expanded={open() ? "true" : "false"}
        aria-controls={dialogId}
        disabled={props.disabled === true}
        onClick={() => (open() ? close() : show())}
      >
        {props.trigger}
      </button>
      <dialog
        ref={(element) => (dialog = element)}
        id={dialogId}
        aria-label={props.label}
        class={[
          "m-0 overflow-y-auto overscroll-contain border border-line bg-surface p-0 text-fg shadow-lg",
          // A phone: a sheet along the bottom, its controls in the thumb's reach.
          "fixed inset-x-0 top-auto bottom-0 max-h-[85dvh] w-full max-w-none rounded-t-lg backdrop:bg-black/50",
          // A desk: a panel under the button, placed by `place`.
          "lg:inset-auto lg:max-h-[calc(100dvh-1rem)] lg:rounded-md lg:backdrop:bg-transparent",
          props.wide === true ? "lg:w-[28rem] lg:max-w-[calc(100vw-1rem)]" : "lg:w-72",
        ]}
        onKeyDown={(event) => {
          if (event.key === "Escape") {
            event.preventDefault();
            close();
          } else if (event.key === "Tab" && dialog) keepTabInside(event, dialog);
        }}
        // A click on the dialog itself, not its content, landed on the backdrop.
        onClick={(event) => {
          if (event.target === dialog) close();
        }}
        onClose={() => {
          if (open()) close();
        }}
      >
        <Show when={open() || props.keepMounted === true}>
          <div class="flex items-center justify-between gap-2 border-b border-line pl-3">
            <span class="text-sm font-medium">{props.label}</span>
            <button
              type="button"
              class="btn btn-ghost px-0"
              aria-label="Close"
              title="Close (Escape)"
              onClick={close}
            >
              <Icon name="close" />
            </button>
          </div>
          <div data-part="popover-body" class="pb-safe">
            {props.children(close)}
          </div>
        </Show>
      </dialog>
    </>
  );
}
