// The order of a table's columns: pure rules, shared by the header's drag and its keyboard.

/** Pixels a press must move sideways before it is a drag and no longer a click. */
export const DRAG_THRESHOLD = 5;

/**
 * The columns of a table in the order to show them. The saved ids that still exist keep their
 * saved order. A column the saved list does not know (added by a later version, or a conditional
 * one that just appeared) goes right after its nearest default predecessor that is already placed,
 * or first when it has none, so it lands where it would be by default and nothing disappears.
 */
export function effectiveOrder(defaults: readonly string[], saved: readonly string[]): string[] {
  const known = new Set(defaults);
  const order = [...new Set(saved)].filter((id) => known.has(id));
  defaults.forEach((id, index) => {
    if (order.includes(id)) return;
    const before = defaults
      .slice(0, index)
      .reverse()
      .find((other) => order.includes(other));
    order.splice(before === undefined ? 0 : order.indexOf(before) + 1, 0, id);
  });
  return order;
}

/**
 * `order` with `id` moved to the boundary `boundary`: 0 is before the first column and
 * `order.length` after the last, counted before `id` is lifted out. The same list when the column
 * would stay where it is, or is not in the list.
 */
export function moveBefore(order: readonly string[], id: string, boundary: number): string[] {
  const from = order.indexOf(id);
  if (from < 0) return [...order];
  const at = Math.max(0, Math.min(order.length, boundary));
  if (at === from || at === from + 1) return [...order];
  const rest = order.filter((other) => other !== id);
  rest.splice(at > from ? at - 1 : at, 0, id);
  return rest;
}

/** `id` one place left (`-1`) or right (`1`); the same list at either end. */
export const moveBy = (order: readonly string[], id: string, step: -1 | 1): string[] =>
  moveBefore(order, id, order.indexOf(id) + (step === 1 ? 2 : -1));

/**
 * The boundary a pointer at `x` points at, given the header cells' rectangles in order: before the
 * first cell whose middle is to the right of `x`, or after the last cell.
 */
export function dropBoundary(x: number, rects: readonly { left: number; right: number }[]): number {
  const at = rects.findIndex((rect) => x < (rect.left + rect.right) / 2);
  return at < 0 ? rects.length : at;
}

/** Width of the band at each edge of a table where a drag scrolls it, in px, and its top speed per frame. */
const EDGE = 48;
const MAX_SPEED = 20;

/** How far to scroll a table per frame for a drag at `x` in a box from `left` to `right`: negative is left. */
export function edgeSpeed(x: number, left: number, right: number): number {
  const near = (depth: number) => Math.min(MAX_SPEED, Math.ceil((depth / EDGE) * MAX_SPEED));
  if (x < left + EDGE) return -near(left + EDGE - x);
  if (x > right - EDGE) return near(x - (right - EDGE));
  return 0;
}

export const sameOrder = (a: readonly string[], b: readonly string[]): boolean =>
  a.length === b.length && a.every((id, index) => id === b[index]);
