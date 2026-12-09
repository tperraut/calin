import { COLUMN_WIDTH } from "../app/ui";
import { clampSize } from "./clamp";

const { min: MIN, max: MAX } = COLUMN_WIDTH;

/** A column as the width rule sees it: its saved-size key and its first width in px, or `"fluid"`. */
export type SizedColumn = { id: string; width: number | "fluid" };

/**
 * The width of a column in px: the saved one, else its first width. A `"fluid"` column takes
 * the rest of the row until the user sizes it; from then on it has a saved width like any other.
 */
export function widthOf(
  column: SizedColumn,
  stored: Readonly<Record<string, number>>,
): number | "fluid" {
  const saved: number | undefined = stored[column.id];
  if (saved !== undefined) return clampSize(saved, MIN, MAX);
  return column.width === "fluid" ? "fluid" : clampSize(column.width, MIN, MAX);
}

/**
 * The grid tracks of the columns, in order: each sized column is its width and `padding`; a
 * fluid one is at least `fluidMin` and takes the rest of the row. When no column is fluid any
 * more, the last one takes the rest, so the row still fills its card.
 */
export function tracksOf(
  columns: readonly SizedColumn[],
  stored: Readonly<Record<string, number>>,
  padding: number,
  fluidMin: number,
): string[] {
  const sizes = columns.map((column) => widthOf(column, stored));
  const anyFluid = sizes.includes("fluid");
  return sizes.map((size, at) => {
    if (size === "fluid") return `minmax(${fluidMin + padding}px,1fr)`;
    const last = !anyFluid && at === sizes.length - 1;
    return last ? `minmax(${size + padding}px,1fr)` : `${size + padding}px`;
  });
}
