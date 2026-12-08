import { createSignal } from "solid-js";
import { clampSize } from "./clamp";

/** Pixels one arrow key moves a splitter; with Shift, `BIG_STEP`. */
const STEP = 16;
const BIG_STEP = 64;

/**
 * A draggable divider between two things side by side, as a vertical separator: a panel and the
 * page, two table columns. It sizes one of them, `value` px wide. Drag it, or focus it and press
 * the arrow keys (Shift for bigger steps, Home and End for the limits); a double click calls
 * `onReset`, which goes back to the default. The element has no width of its own: put it on the border it moves, and its hit
 * area spills over both sides.
 */
export function Splitter(props: {
  /** Names what it sizes: "Left panel", "Repo column". */
  label: string;
  value: number;
  min: number;
  max: number;
  /** Which way a drag to the right moves the size: `1` grows what is on its left, `-1` what is on its right. */
  grows: 1 | -1;
  /** Draws the line at rest (a table's column border); by default it shows only on hover, focus or drag. */
  line?: boolean;
  onChange: (width: number) => void;
  onReset: () => void;
}) {
  const [dragging, setDragging] = createSignal(false);
  let from: { x: number; value: number } | undefined;
  const set = (width: number) => props.onChange(clampSize(width, props.min, props.max));
  return (
    <div
      role="separator"
      aria-orientation="vertical"
      aria-label={props.label}
      aria-valuenow={props.value}
      aria-valuemin={props.min}
      aria-valuemax={props.max}
      tabindex="0"
      class="group relative z-10 w-0 self-stretch flex-none touch-none cursor-col-resize outline-none"
      onPointerDown={(event) => {
        if (event.button !== 0) return;
        event.preventDefault();
        from = { x: event.clientX, value: props.value };
        setDragging(true);
        event.currentTarget.setPointerCapture?.(event.pointerId);
      }}
      onPointerMove={(event) => {
        if (from !== undefined) set(from.value + props.grows * (event.clientX - from.x));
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
        if (event.key === "ArrowRight") set(props.value + props.grows * step);
        else if (event.key === "ArrowLeft") set(props.value - props.grows * step);
        else if (event.key === "Home") set(props.min);
        else if (event.key === "End") set(props.max);
        else return;
        event.preventDefault();
      }}
    >
      <span
        aria-hidden="true"
        class={[
          "absolute inset-y-0 -left-1 flex w-2 justify-center group-hover:[&>span]:bg-accent group-focus-visible:[&>span]:bg-accent",
          dragging() ? "[&>span]:bg-accent" : "",
        ]}
      >
        <span class={["h-full w-px", props.line === true ? "bg-line" : ""]} />
      </span>
    </div>
  );
}
