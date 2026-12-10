import { createSignal } from "solid-js";
import { clampSize } from "./clamp";

/** Pixels one arrow key moves a splitter; with Shift, `BIG_STEP`. */
const STEP = 16;
const BIG_STEP = 64;

/**
 * A draggable divider between two things side by side, as a vertical separator: a panel and the
 * page, two table columns. It sizes one of them, `value` px wide. With `axis="y"` it divides two
 * things one above the other, as a horizontal separator, and `value` is a height. Drag it, or
 * focus it and press the arrow keys (Shift for bigger steps, Home and End for the limits); a
 * double click calls `onReset`, which goes back to the default. The element has no thickness of
 * its own: put it on the border it moves, and its hit area spills over both sides.
 */
export function Splitter(props: {
  /** Names what it sizes: "Left panel", "Repo column". */
  label: string;
  value: number;
  min: number;
  max: number;
  /** `x` (the default) sizes along the width, `y` along the height. */
  axis?: "x" | "y";
  /**
   * Which way a drag toward the end (right, or down) moves the size: `1` grows what is before the
   * separator (on its left, or above it), `-1` what is after it.
   */
  grows: 1 | -1;
  /** Draws the line at rest (a table's column border); by default it shows only on hover, focus or drag. */
  line?: boolean;
  onChange: (size: number) => void;
  onReset: () => void;
}) {
  const [dragging, setDragging] = createSignal(false);
  let from: { at: number; value: number } | undefined;
  const set = (size: number) => props.onChange(clampSize(size, props.min, props.max));
  const along = () => props.axis === "y";
  return (
    <div
      role="separator"
      aria-orientation={along() ? "horizontal" : "vertical"}
      aria-label={props.label}
      aria-valuenow={props.value}
      aria-valuemin={props.min}
      aria-valuemax={props.max}
      tabindex="0"
      class={[
        "group relative z-10 flex-none touch-none outline-none",
        along() ? "h-0 w-full cursor-row-resize" : "w-0 self-stretch cursor-col-resize",
      ]}
      onPointerDown={(event) => {
        if (event.button !== 0) return;
        event.preventDefault();
        from = { at: along() ? event.clientY : event.clientX, value: props.value };
        setDragging(true);
        event.currentTarget.setPointerCapture?.(event.pointerId);
      }}
      onPointerMove={(event) => {
        if (from !== undefined)
          set(from.value + props.grows * ((along() ? event.clientY : event.clientX) - from.at));
      }}
      onPointerUp={() => {
        from = undefined;
        setDragging(false);
      }}
      onPointerCancel={() => {
        from = undefined;
        setDragging(false);
      }}
      onDblClick={props.onReset}
      onKeyDown={(event) => {
        const step = event.shiftKey ? BIG_STEP : STEP;
        if (event.key === (along() ? "ArrowDown" : "ArrowRight"))
          set(props.value + props.grows * step);
        else if (event.key === (along() ? "ArrowUp" : "ArrowLeft"))
          set(props.value - props.grows * step);
        else if (event.key === "Home") set(props.min);
        else if (event.key === "End") set(props.max);
        else return;
        event.preventDefault();
      }}
    >
      <span
        aria-hidden="true"
        class={[
          "absolute flex justify-center group-hover:[&>span]:bg-accent group-focus-visible:[&>span]:bg-accent",
          along() ? "inset-x-0 -top-1 h-2 items-center" : "inset-y-0 -left-1 w-2",
          dragging() ? "[&>span]:bg-accent" : "",
        ]}
      >
        <span
          class={[along() ? "h-px w-full" : "h-full w-px", props.line === true ? "bg-line" : ""]}
        />
      </span>
    </div>
  );
}
