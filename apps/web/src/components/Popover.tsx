import type { JSX } from "@solidjs/web";
import { createSignal, createUniqueId, flush, onCleanup, Show } from "solid-js";
import { createMediaQuery, WIDE_QUERY } from "../lib/media";
import { Icon } from "./Icon";

const GAP = 4;
const MARGIN = 8;
/** How long the pointer rests on the button before a preview opens, and how long it may be away. */
export const PREVIEW_DELAY_MS = 350;
export const PREVIEW_LEAVE_MS = 200;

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

/** Puts the dialog where `placement` says, under its button. */
function placeUnder(dialog: HTMLElement, button: HTMLElement): void {
  const spot = placement(
    button.getBoundingClientRect(),
    { width: dialog.offsetWidth, height: dialog.offsetHeight },
    { width: innerWidth, height: innerHeight },
  );
  dialog.style.top = `${spot.top}px`;
  dialog.style.left = `${spot.left}px`;
}

/** The content's first control, unless it asked for one (autofocus); Close when it has none. */
function focusFirst(dialog: HTMLElement): void {
  const body = dialog.querySelector<HTMLElement>('[data-part="popover-body"]');
  const wanted = body?.querySelector<HTMLElement>("[autofocus]");
  (
    wanted ??
    body?.querySelector<HTMLElement>(focusable) ??
    dialog.querySelector<HTMLElement>(focusable)
  )?.focus();
}

/** What a preview needs of its popover. */
type PreviewHost = {
  /** Previews are wanted and the screen is wide. */
  enabled: () => boolean;
  isOpen: () => boolean;
  button: () => HTMLButtonElement | undefined;
  dialog: () => HTMLDialogElement | undefined;
  /** Mounts the content and places the dialog, already shown. */
  mount: () => void;
  /** Closes it and gives the focus back to the button. */
  close: () => void;
  /** Closes it, the focus left where it is. */
  hide: () => void;
};

/**
 * A popover opened without taking the focus (not modal): on a resting
 * pointer or when the keyboard reaches its button; it stays open while the
 * pointer is over the button or the panel, and Escape, a click elsewhere or
 * the focus leaving both ends it.
 */
class Preview {
  private timer: ReturnType<typeof setTimeout> | undefined;
  /** Set between a press on the button and the focus it gives: that focus is not the keyboard's. */
  private pressed = false;
  /** Set while the focus moves for the popover itself, which must not open it again. */
  private returning = false;
  private readonly shown: () => boolean;
  private readonly setShown: (value: boolean) => void;

  private readonly host: PreviewHost;

  constructor(host: PreviewHost) {
    this.host = host;
    const [shown, setShown] = createSignal(false);
    this.shown = shown;
    this.setShown = setShown;
  }

  /** True while the popover is open as a preview. */
  readonly active = (): boolean => this.shown();

  /** Moves the focus without that counting as the keyboard reaching the button. */
  quietly(move: () => void): void {
    this.returning = true;
    move();
    this.returning = false;
  }

  readonly open = (): void => {
    clearTimeout(this.timer);
    const dialog = this.host.dialog();
    if (!this.host.enabled() || this.host.isOpen() || !dialog) return;
    // `show()` moves the focus into the dialog; a preview gives it back at once.
    const before = document.activeElement;
    this.host.mount();
    this.quietly(() => {
      if (before instanceof HTMLElement && before !== document.body) before.focus();
      else if (document.activeElement instanceof HTMLElement) document.activeElement.blur();
    });
    this.setShown(true);
    document.addEventListener("pointerdown", this.onOutside, true);
    document.addEventListener("keydown", this.onEscape, true);
  };

  /** Forgets the preview, whatever closes the dialog. */
  stop(): void {
    clearTimeout(this.timer);
    if (!this.shown()) return;
    this.setShown(false);
    document.removeEventListener("pointerdown", this.onOutside, true);
    document.removeEventListener("keydown", this.onEscape, true);
  }

  /** Ends a preview; the focus goes back to the button only when it was inside. */
  readonly end = (): void => {
    if (!this.shown()) return;
    const inside = this.host.dialog()?.contains(document.activeElement) === true;
    this.stop();
    if (inside) this.host.close();
    else this.host.hide();
  };

  private within(target: EventTarget | null): boolean {
    if (!(target instanceof Node)) return false;
    return (
      this.host.button()?.contains(target) === true || this.host.dialog()?.contains(target) === true
    );
  }

  private readonly onOutside = (event: PointerEvent): void => {
    if (!this.within(event.target)) this.end();
  };

  private readonly onEscape = (event: KeyboardEvent): void => {
    if (event.key !== "Escape") return;
    event.preventDefault();
    event.stopPropagation();
    this.end();
  };

  private later(run: () => void, ms: number): void {
    clearTimeout(this.timer);
    this.timer = setTimeout(run, ms);
  }

  // The pointer: a mouse resting on the button opens it; leaving both button and panel closes it.
  readonly onPointerEnter = (event: PointerEvent): void => {
    if (event.pointerType !== "mouse" || !this.host.enabled()) return;
    if (this.shown()) clearTimeout(this.timer);
    else if (!this.host.isOpen()) this.later(this.open, PREVIEW_DELAY_MS);
  };

  readonly onPointerLeave = (event: PointerEvent): void => {
    if (event.pointerType !== "mouse") return;
    if (this.shown()) this.later(this.end, PREVIEW_LEAVE_MS);
    else if (!this.host.isOpen()) clearTimeout(this.timer);
  };

  readonly onPointerDown = (): void => {
    this.pressed = true;
  };

  // The keyboard: reaching the button opens it; leaving button and panel closes it.
  readonly onFocus = (): void => {
    const byKeyboard = !this.pressed && !this.returning;
    this.pressed = false;
    if (byKeyboard) this.open();
  };

  readonly onFocusOut = (event: FocusEvent): void => {
    if (this.shown() && !this.within(event.relatedTarget)) this.end();
  };
}

/**
 * A button that opens a small dialog of choices: under the button on a wide
 * screen, as a sheet from the bottom on a phone. Modal while open: the focus
 * stays inside, Escape or a tap outside closes it, and the focus goes back
 * to the button. The content is mounted while open only; `close` ends it.
 *
 * With `preview`, on a wide screen it also opens as a {@link Preview}. A click
 * on the button makes a preview the usual modal one.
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
  /** Also opens as a preview on hover and keyboard focus (wide screens only). */
  preview?: boolean;
  /** Called each time it opens, before its content mounts: to load what it shows. */
  onOpen?: () => void;
  children: (close: () => void) => JSX.Element;
}) {
  const wideScreen = createMediaQuery(WIDE_QUERY);
  const [open, setOpen] = createSignal(false);
  const dialogId = createUniqueId();
  let button: HTMLButtonElement | undefined;
  let dialog: HTMLDialogElement | undefined;
  /** Set while a preview becomes the modal dialog. */
  let swapping = false;

  function place(): void {
    if (dialog && button && wideScreen()) placeUnder(dialog, button);
  }

  function mount(): void {
    if (!open()) props.onOpen?.();
    setOpen(true);
    // The content mounts with the next update; it must be there to be placed and focused.
    flush();
  }

  function hide(): void {
    if (dialog?.open) dialog.close();
    setOpen(false);
  }

  function close(): void {
    preview.stop();
    hide();
    preview.quietly(() => button?.focus());
  }

  const preview = new Preview({
    enabled: () => props.preview === true && wideScreen(),
    isOpen: open,
    button: () => button,
    dialog: () => dialog,
    mount: () => {
      mount();
      dialog?.show();
      place();
    },
    close,
    hide,
  });

  function show(): void {
    const wasPreview = preview.active();
    preview.stop();
    mount();
    if (!dialog) return;
    if (wasPreview && dialog.open) {
      // Its `close` event comes later and must not end the modal that replaces it.
      swapping = true;
      dialog.close();
    }
    if (!dialog.open) dialog.showModal();
    place();
    focusFirst(dialog);
  }

  onCleanup(() => preview.stop());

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
        // A click on a preview makes it the modal one, focus inside.
        onClick={() => (open() && !preview.active() ? close() : show())}
        onPointerDown={preview.onPointerDown}
        onPointerEnter={preview.onPointerEnter}
        onPointerLeave={preview.onPointerLeave}
        onFocus={preview.onFocus}
        onFocusOut={preview.onFocusOut}
      >
        {props.trigger}
      </button>
      <dialog
        ref={(element) => (dialog = element)}
        id={dialogId}
        aria-label={props.label}
        class={[
          // `z-40`: a preview is not in the top layer and must still float over the page.
          "z-40 m-0 overflow-y-auto overscroll-contain border border-line bg-surface p-0 text-fg shadow-lg",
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
          } else if (event.key === "Tab" && dialog && !preview.active()) {
            keepTabInside(event, dialog);
          }
        }}
        // A click on the dialog itself, not its content, landed on the backdrop.
        onClick={(event) => {
          if (event.target === dialog) close();
        }}
        onClose={() => {
          if (swapping) swapping = false;
          else if (open() && !preview.active()) close();
        }}
        onPointerEnter={preview.onPointerEnter}
        onPointerLeave={preview.onPointerLeave}
        onFocusOut={preview.onFocusOut}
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
