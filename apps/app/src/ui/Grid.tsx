import type { JSX } from "@solidjs/web";
import { createContext, For, Show, useContext } from "solid-js";
import { AppDataContext } from "../app/data";
import { FormFactorContext } from "../app/formFactor";
import { COLUMN_WIDTH } from "../app/ui";
import { clampSize } from "./clamp";
import { moveBorder } from "./columnSizes";
import type { TableOrder } from "./sort";
import { SortBy, type SortChoice } from "./SortBy";
import { Splitter } from "./Splitter";

/**
 * A column of a table. `width` is its first width in px, or `"fluid"` for the one column that
 * takes what the others leave. `id` names it in the saved sizes (default: its title).
 */
export type GridColumn = {
  head: string;
  width: number | "fluid";
  id?: string;
  /** Its header orders the table, when the table is given an `order`. */
  sortable?: boolean;
};
/** A fluid column never shrinks below this, in px; the others stay within `COLUMN_WIDTH`. */
const FLUID_MIN = 220;
const { min: MIN, max: MAX } = COLUMN_WIDTH;
/** The gap between cells (`gap-2`) and the row's side padding (`px-3` twice), in px. */
const GAP = 8;
const PADDING = 24;

const idOf = (column: GridColumn, index: number): string =>
  column.id ?? (column.head === "" ? `column-${index}` : column.head);

/** The sortable columns as a phone's "Sort by" lists them; `undefined` when one choice is no choice. */
export function sortChoices(columns: readonly GridColumn[]): SortChoice[] | undefined {
  const choices = columns.flatMap((column, index) =>
    column.sortable === true ? [{ id: idOf(column, index), label: column.head }] : [],
  );
  return choices.length > 1 ? choices : undefined;
}

/**
 * A bordered card for a table on the desk. It draws the header row from `columns` and gives every
 * `GridRow` its column template; the user drags the border between two headers to size a column,
 * and the sizes are kept per `table` (the key they are saved under). `bare` leaves out the border,
 * for a table inside a card of its own. A table wider than its card scrolls inside the card.
 */
export function Grid(props: {
  label: string;
  table: string;
  columns: readonly GridColumn[];
  bare?: boolean;
  /** Least width of the fluid column in px (default 220); a narrow place may ask for less. */
  fluidMin?: number;
  /**
   * The order of the rows, shown on the header of its column and changed by a click on the
   * header of a sortable column. The caller orders the rows; on a phone, where the headers are
   * gone, "Sort by" above the cards does the same.
   */
  order?: TableOrder;
  children: JSX.Element;
}) {
  const { ui } = useContext(AppDataContext);
  const { desk } = useContext(FormFactorContext);
  const direction = (column: GridColumn, index: number): "asc" | "desc" | undefined =>
    props.order?.sort()?.column === idOf(column, index) ? props.order.sort()?.direction : undefined;
  const width = (column: GridColumn, index: number): number | "fluid" =>
    column.width === "fluid"
      ? "fluid"
      : clampSize(ui.columnWidths(props.table)[idOf(column, index)] ?? column.width, MIN, MAX);
  const template = () =>
    props.columns
      .map((column, index) => {
        const size = width(column, index);
        return size === "fluid" ? `minmax(${props.fluidMin ?? FLUID_MIN}px,1fr)` : `${size}px`;
      })
      .join(" ");
  const minimum = () =>
    props.columns.reduce<number>(
      (total, column, index) => {
        const size = width(column, index);
        return total + (size === "fluid" ? (props.fluidMin ?? FLUID_MIN) : size);
      },
      PADDING + GAP * (props.columns.length - 1),
    );
  const sizable = () =>
    props.columns.map((column, index) => ({ id: idOf(column, index), width: column.width }));
  // The border after column `index` moves the boundary between that column and the next. The
  // splitter reports the width of the fixed column it sizes: the left one, or the right one when
  // the left one is the fluid column (so a drag to the right shrinks it).
  const border = (index: number) => {
    const left = props.columns[index];
    const right = props.columns[index + 1];
    if (left === undefined || right === undefined) return undefined;
    const a = width(left, index);
    const b = width(right, index + 1);
    const label = `Resize ${left.head || "Action"} and ${right.head || "Action"}`;
    const move = (delta: number) => {
      const next = moveBorder(sizable(), ui.columnWidths(props.table), index, delta);
      for (const id of [idOf(left, index), idOf(right, index + 1)])
        if (next[id] !== ui.columnWidths(props.table)[id])
          ui.setColumnWidth(props.table, id, next[id]);
    };
    const reset = () => {
      ui.setColumnWidth(props.table, idOf(left, index), undefined);
      ui.setColumnWidth(props.table, idOf(right, index + 1), undefined);
    };
    if (a === "fluid" && b === "fluid") return undefined;
    if (a === "fluid" || b === "fluid") {
      const fixed = a === "fluid" ? (b as number) : a;
      return {
        label,
        reset,
        value: fixed,
        min: MIN,
        max: MAX,
        grows: (a === "fluid" ? -1 : 1) as 1 | -1,
        onChange: (size: number) => move(a === "fluid" ? fixed - size : size - fixed),
      };
    }
    // Two fixed columns share a total, so the left one's limits are narrower than a column's.
    return {
      label,
      reset,
      value: a,
      min: Math.max(MIN, a + b - MAX),
      max: Math.min(MAX, a + b - MIN),
      grows: 1 as const,
      onChange: (size: number) => move(size - a),
    };
  };
  return (
    <div
      role="table"
      aria-label={props.label}
      style={{ "--grid-columns": template(), "--grid-min": `${minimum()}px` }}
      class={[
        "overflow-x-auto",
        props.bare === true ? "" : "rounded-box border border-line bg-card",
      ]}
    >
      <div
        role="row"
        class="hidden items-center gap-2 px-3 py-2 text-caption uppercase text-muted desk:grid desk:min-w-(--grid-min) desk:grid-cols-(--grid-columns)"
      >
        <For each={props.columns}>
          {(column, index) => (
            // The separator is a sibling of the header, so it does not become part of its name.
            <div role="presentation" class="relative min-w-0 break-words">
              <Show
                when={column.sortable === true && props.order !== undefined}
                fallback={<div role="columnheader">{column.head}</div>}
              >
                <div
                  role="columnheader"
                  aria-sort={
                    { asc: "ascending", desc: "descending", none: "none" }[
                      direction(column, index()) ?? "none"
                    ] as "ascending" | "descending" | "none"
                  }
                >
                  <button
                    type="button"
                    class="cursor-pointer text-left uppercase hover:text-text"
                    onClick={() => props.order?.onSort(idOf(column, index()))}
                  >
                    {column.head}
                    <Show when={direction(column, index())}>
                      {(way) => <span aria-hidden="true"> {way() === "asc" ? "↑" : "↓"}</span>}
                    </Show>
                  </button>
                </div>
              </Show>
              <Show when={border(index())}>
                {(one) => (
                  // On the middle of the gap to the next column, over the header's full height.
                  <div class="absolute -inset-y-2 -right-1 flex">
                    <Splitter
                      line
                      label={one().label}
                      value={one().value}
                      min={one().min}
                      max={one().max}
                      grows={one().grows}
                      onChange={(size) => one().onChange(size)}
                      onReset={() => one().reset()}
                    />
                  </div>
                )}
              </Show>
            </div>
          )}
        </For>
      </div>
      <Show when={!desk() && props.order !== undefined && sortChoices(props.columns)}>
        {(choices) => <SortBy choices={choices()} order={props.order!} />}
      </Show>
      {/* Every second child gets the stripe: a row, or a row with what unfolds under it. */}
      <div role="rowgroup" class="desk:[&>:nth-of-type(even)]:bg-stripe">
        <GridColumns value={() => props.columns.length}>{props.children}</GridColumns>
      </div>
    </div>
  );
}

/** How many columns the table around has, for the lines in its rows. */
const GridColumns = createContext<() => number>(() => 0);

/**
 * The lines between the columns of a row, in the middle of the gaps and quieter than the
 * header's. Put it in a row that has `relative` and the grid's column template; it only shows
 * from the desk up.
 */
export function RowLines() {
  const count = useContext(GridColumns);
  return (
    <span
      aria-hidden="true"
      class="pointer-events-none absolute inset-y-0 left-3 right-3 hidden grid-cols-(--grid-columns) gap-2 desk:grid"
    >
      <For each={Array.from({ length: Math.max(0, count() - 1) }, (_, at) => at)}>
        {() => (
          <span class="relative after:absolute after:inset-y-0 after:-right-1 after:w-px after:bg-divider" />
        )}
      </For>
    </span>
  );
}

/** The class of a row that follows its table's columns, from the desk up; `Grid` sets the variables. */
export const GRID_ROW = "desk:min-w-(--grid-min) desk:grid-cols-(--grid-columns)";

/** One row of a table on the desk. */
export function GridRow(props: { children: JSX.Element }) {
  return (
    <div
      role="row"
      class="relative grid min-w-(--grid-min) grid-cols-(--grid-columns) items-center gap-2 border-t border-line px-3 py-2"
    >
      {props.children}
      <RowLines />
    </div>
  );
}

/** One cell. */
export function Cell(props: { class?: string; children?: JSX.Element }) {
  return (
    <div role="cell" class={["min-w-0 break-words", props.class]}>
      {props.children}
    </div>
  );
}
