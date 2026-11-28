/** How far one arrow key moves an edge, in pixels. */
const KEY_STEP = 24;

/**
 * The width a key on an edge asks for; undefined leaves the key to the
 * browser. `side` is the side of the pane the edge is on: on its left, moving
 * the edge left makes the pane wider; on its right, moving it right does.
 */
export function keyedWidth(
  key: string,
  current: number,
  limits: { min: number; max: number; side: "left" | "right" },
): number | undefined {
  const step = limits.side === "left" ? KEY_STEP : -KEY_STEP;
  return new Map([
    ["ArrowLeft", current + step],
    ["ArrowRight", current - step],
    ["Home", limits.min],
    ["End", limits.max],
  ]).get(key);
}

/**
 * The edge of a pane: dragged, or moved with the arrow keys, Home and End, it
 * resizes the pane. A separator the keyboard reaches, that says how wide the
 * pane is. `onResize` gets the asked width (the owner clamps it) and whether
 * to remember it; a drag is remembered once let go (`onRelease`).
 */
export function ResizeEdge(props: {
  label: string;
  side: "left" | "right";
  width: number;
  min: number;
  /** The widest the pane may be now; undefined until it was measured. */
  max: number | undefined;
  pane: () => HTMLElement | undefined;
  onResize: (next: number, persist: boolean) => void;
  onRelease: () => void;
}) {
  let dragging = false;

  function onKeyDown(event: KeyboardEvent): void {
    // What the pane measures, which the stylesheet may hold under the width asked for.
    const measured = props.pane()?.offsetWidth ?? 0;
    const next = keyedWidth(event.key, measured > 0 ? measured : props.width, {
      min: props.min,
      max: props.max ?? props.min,
      side: props.side,
    });
    if (next === undefined) return;
    props.onResize(next, true);
    event.preventDefault();
  }

  function onPointerMove(event: PointerEvent): void {
    const pane = props.pane();
    if (!dragging || !pane) return;
    const box = pane.getBoundingClientRect();
    props.onResize(
      props.side === "left" ? box.right - event.clientX : event.clientX - box.left,
      false,
    );
  }

  function onPointerUp(): void {
    if (!dragging) return;
    dragging = false;
    props.onRelease();
  }

  return (
    <div
      role="separator"
      aria-orientation="vertical"
      aria-label={props.label}
      aria-valuemin={props.min}
      aria-valuemax={props.max}
      aria-valuenow={props.width}
      aria-valuetext={`${Math.round(props.width)} pixels wide`}
      tabindex="0"
      class={[
        "w-1.5 shrink-0 cursor-col-resize touch-none border-line bg-bg -outline-offset-2 hover:bg-line",
        props.side === "left" ? "border-l" : "border-r",
      ]}
      onKeyDown={onKeyDown}
      onPointerDown={(event) => {
        dragging = true;
        event.currentTarget.setPointerCapture(event.pointerId);
        event.preventDefault();
      }}
      onPointerMove={onPointerMove}
      onPointerUp={onPointerUp}
      onPointerCancel={() => {
        dragging = false;
      }}
    />
  );
}
