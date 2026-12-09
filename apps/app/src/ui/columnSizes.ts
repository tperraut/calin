import { COLUMN_WIDTH } from "../app/ui";
import { clampSize } from "./clamp";

const { min: MIN, max: MAX } = COLUMN_WIDTH;

/** A column as the width rule sees it: its saved-size key and its first width in px, or `"fluid"`. */
export type SizedColumn = { id: string; width: number | "fluid" };

/** The width of a column in px, from the saved sizes or else its first width; `"fluid"` has none. */
export function widthOf(
  column: SizedColumn,
  stored: Readonly<Record<string, number>>,
): number | "fluid" {
  return column.width === "fluid"
    ? "fluid"
    : clampSize(stored[column.id] ?? column.width, MIN, MAX);
}

/**
 * Moves the border between column `index` and the one after it by `delta` px (to the right when
 * positive) and returns the new saved sizes. Only the column on the left of the border changes
 * size, as in a spreadsheet: to the right it widens and the columns after it move, to the left it
 * narrows and they follow. The fluid column takes up the difference, and past its minimum the
 * table is wider than its card and scrolls. The fluid column has no size of its own: the border
 * on its right sizes the column after it. Sizes of other columns are kept.
 */
export function moveBorder(
  columns: readonly SizedColumn[],
  stored: Readonly<Record<string, number>>,
  index: number,
  delta: number,
): Record<string, number> {
  const left = columns[index];
  const right = columns[index + 1];
  if (left === undefined || right === undefined) return { ...stored };
  const a = widthOf(left, stored);
  const b = widthOf(right, stored);
  const next = { ...stored };
  if (a !== "fluid") {
    // The column on the left of the border follows the pointer, within its own limits. No other
    // column changes size: the ones after it move with the border.
    next[left.id] = clampSize(a + Math.round(delta), MIN, MAX);
  } else if (b !== "fluid") {
    // The fluid column has no size to set: its right border sizes the column after it.
    next[right.id] = clampSize(b - Math.round(delta), MIN, MAX);
  }
  return next;
}
