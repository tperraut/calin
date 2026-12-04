/** Where a floating box goes next to its anchor: below, above, or to its right. */
export type Placement = "below" | "above" | "right";

export type Box = { left: number; top: number; width: number; height: number };
export type Size = { width: number; height: number };

/** Nothing touches an edge of the window: a floating box keeps this far from it. */
export const EDGE = 8;
/** The gap between an anchor and its floating box. */
export const GAP = 4;

const clamp = (value: number, low: number, high: number): number =>
  Math.max(low, Math.min(value, Math.max(low, high)));

/**
 * The top-left corner of a box of `size` placed at `placement` of `anchor`, inside `viewport`.
 * Below flips above (and above below) when only the other side has room; every placement is
 * then clamped so the box stays `EDGE` px inside the window.
 */
export function place(anchor: Box, size: Size, placement: Placement, viewport: Size) {
  if (placement === "right") {
    const fitsRight = anchor.left + anchor.width + GAP + size.width <= viewport.width - EDGE;
    const left = fitsRight ? anchor.left + anchor.width + GAP : anchor.left - GAP - size.width;
    return {
      left: clamp(left, EDGE, viewport.width - EDGE - size.width),
      top: clamp(anchor.top, EDGE, viewport.height - EDGE - size.height),
    };
  }
  const below = anchor.top + anchor.height + GAP;
  const above = anchor.top - GAP - size.height;
  const roomBelow = below + size.height <= viewport.height - EDGE;
  const roomAbove = above >= EDGE;
  const top =
    placement === "below"
      ? roomBelow || !roomAbove
        ? below
        : above
      : roomAbove || !roomBelow
        ? above
        : below;
  return {
    left: clamp(anchor.left, EDGE, viewport.width - EDGE - size.width),
    top: clamp(top, EDGE, viewport.height - EDGE - size.height),
  };
}

/** The window's size, as `place` takes it. */
export const viewportSize = (): Size => ({
  width: document.documentElement.clientWidth || window.innerWidth,
  height: document.documentElement.clientHeight || window.innerHeight,
});
