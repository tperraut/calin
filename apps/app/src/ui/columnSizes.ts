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
 * positive) and returns the new saved sizes. The left column grows by what the right one loses,
 * so two fixed columns keep their total; the move stops where either leaves its limits and never
 * reaches a third column. The fluid column has no size of its own: next to it, only the fixed
 * column changes, and the fluid one takes up the difference. Sizes of other columns are kept.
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
  if (a !== "fluid" && b !== "fluid") {
    const move = clampSize(
      Math.round(delta),
      Math.max(MIN - a, b - MAX),
      Math.min(MAX - a, b - MIN),
    );
    next[left.id] = a + move;
    next[right.id] = b - move;
  } else if (a === "fluid" && b !== "fluid") {
    next[right.id] = clampSize(b - Math.round(delta), MIN, MAX);
  } else if (a !== "fluid") {
    next[left.id] = clampSize(a + Math.round(delta), MIN, MAX);
  }
  return next;
}
