import type { JSX } from "@solidjs/web";
import { createSignal, Show } from "solid-js";
import { Floating } from "./Floating";

/** How long a finger rests on a control before its tooltip shows instead of its action. */
export const LONG_PRESS_MS = 450;
/** How long a tooltip opened by a long press stays after the finger lifts. */
export const LONG_PRESS_SHOWN_MS = 1500;
/** A finger that moves farther than this is scrolling, not pressing. */
const MOVE_TOLERANCE = 8;

export type TooltipProps = {
  /** What it says; an element for a text that needs a layout. */
  text: JSX.Element;
  placement?: "below" | "above";
  /** One element: the control the tooltip names. */
  children: JSX.Element;
};

function keyboardFocus(element: Element): boolean {
  try {
    return element.matches(":focus-visible");
  } catch {
    // A browser without the selector: focus from a click shows the tooltip too, which is harmless.
    return true;
  }
}

/**
 * Names a control: on hover and keyboard focus with a mouse or a keyboard, on a long press with
 * a finger. A long press shows the tooltip and does not trigger the control.
 */
export function Tooltip(props: TooltipProps) {
  const [anchor, setAnchor] = createSignal<HTMLElement | null>(null);
  let host: HTMLSpanElement | undefined;
  let press: { timer: ReturnType<typeof setTimeout>; x: number; y: number } | undefined;
  let hideTimer: ReturnType<typeof setTimeout> | undefined;
  // A long press showed the tooltip: the click the finger's lift sends is not the user's.
  let swallowClick = false;

  const control = () => (host?.firstElementChild as HTMLElement | null) ?? null;
  const show = () => {
    clearTimeout(hideTimer);
    setAnchor(control());
  };
  const hide = () => {
    clearTimeout(hideTimer);
    setAnchor(null);
  };
  const endPress = () => {
    if (press) clearTimeout(press.timer);
    press = undefined;
  };

  const onPointerDown = (event: PointerEvent) => {
    if (event.pointerType !== "touch") return;
    endPress();
    swallowClick = false;
    press = {
      x: event.clientX,
      y: event.clientY,
      timer: setTimeout(() => {
        press = undefined;
        swallowClick = true;
        show();
        hideTimer = setTimeout(hide, LONG_PRESS_SHOWN_MS);
      }, LONG_PRESS_MS),
    };
  };
  const onPointerMove = (event: PointerEvent) => {
    if (!press) return;
    if (Math.hypot(event.clientX - press.x, event.clientY - press.y) > MOVE_TOLERANCE) endPress();
  };
  const onClickCapture = (event: MouseEvent) => {
    if (!swallowClick) return;
    swallowClick = false;
    event.preventDefault();
    event.stopPropagation();
  };

  return (
    <span
      ref={(element) => {
        host = element;
        // Capture runs before the app's own (delegated) click handler, so a swallowed click never reaches it.
        element.addEventListener("click", onClickCapture, { capture: true });
      }}
      class="contents"
      onPointerOver={(event) => {
        if (event.pointerType !== "touch") show();
      }}
      onPointerOut={(event) => {
        if (event.pointerType === "touch") return;
        if (!host?.contains(event.relatedTarget as Node | null)) hide();
      }}
      onPointerDown={onPointerDown}
      onPointerMove={onPointerMove}
      onPointerUp={endPress}
      onPointerCancel={endPress}
      onContextMenu={(event) => {
        // The phone's own long-press menu would cover the tooltip.
        if (swallowClick || press) event.preventDefault();
      }}
      onFocusIn={(event) => {
        if (keyboardFocus(event.target as Element)) show();
      }}
      onFocusOut={hide}
      onKeyDown={(event) => {
        if (event.key === "Escape") hide();
      }}
    >
      {props.children}
      <Show when={anchor()}>
        {(shown) => (
          <Floating
            anchor={shown()}
            placement={props.placement ?? "below"}
            role="tooltip"
            class="pointer-events-none max-w-56 rounded-small border border-line bg-raised px-3 py-2 desk:px-2 desk:py-1 text-label text-text shadow-raised desk:w-max desk:max-w-96"
          >
            {props.text}
          </Floating>
        )}
      </Show>
    </span>
  );
}
