import { Portal } from "@solidjs/web";
import type { JSX } from "@solidjs/web";
import { createSignal, onSettled } from "solid-js";
import { place, viewportSize, type Placement } from "./place";

export type FloatingProps = {
  anchor: HTMLElement;
  placement: Placement;
  class?: string;
  role?: "tooltip" | "dialog";
  label?: string;
  ref?: (element: HTMLDivElement) => void;
  /** The pointer enters or leaves the box (a card that stays while the mouse is on it). */
  onPointerEnter?: () => void;
  onPointerLeave?: () => void;
  children: JSX.Element;
};

/**
 * A box over the page next to `anchor`: tooltips and popovers. It is measured on screen,
 * then placed so it stays inside the window (place.ts), again when its size changes; it never
 * scrolls with the page under it.
 */
export function Floating(props: FloatingProps) {
  const [position, setPosition] = createSignal<{ left: number; top: number } | null>(null);
  let box: HTMLDivElement | undefined;
  onSettled(() => {
    if (!box) return;
    const floating = box;
    const settle = () => {
      setPosition(
        place(
          props.anchor.getBoundingClientRect(),
          floating.getBoundingClientRect(),
          props.placement,
          viewportSize(),
        ),
      );
    };
    settle();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(settle);
    observer.observe(floating, { box: "border-box" });
    return () => observer.disconnect();
  });
  return (
    <Portal>
      <div
        ref={(element) => {
          box = element;
          props.ref?.(element);
        }}
        role={props.role}
        aria-label={props.label}
        onPointerEnter={() => props.onPointerEnter?.()}
        onPointerLeave={() => props.onPointerLeave?.()}
        class={["fixed z-50", props.class]}
        style={{
          left: `${position()?.left ?? 0}px`,
          top: `${position()?.top ?? 0}px`,
          visibility: position() === null ? "hidden" : "visible",
        }}
      >
        {props.children}
      </div>
    </Portal>
  );
}
