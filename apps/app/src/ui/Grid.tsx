import type { JSX } from "@solidjs/web";
import { For, Show, useContext } from "solid-js";
import { AppDataContext } from "../app/data";
import { FormFactorContext } from "../app/formFactor";
import { COLUMN_WIDTH } from "../app/ui";
import { clampSize } from "./clamp";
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
  // The border after column `index` moves with the column that sits on its side of the fluid
  // one: the column on its left before the fluid column, the one on its right from there on (the
  // fluid column takes up the change). So the fluid column has no border of its own to size it.
  const sized = (
    index: number,
  ): { column: GridColumn; id: string; size: number; grows: 1 | -1 } | undefined => {
    const fluid = props.columns.findIndex((column) => column.width === "fluid");
    const after = fluid !== -1 && index >= fluid;
    const at = after ? index + 1 : index;
    const target = props.columns[at];
    if (target === undefined || index === props.columns.length - 1) return undefined;
    const size = width(target, at);
    return size === "fluid"
      ? undefined
      : { column: target, id: idOf(target, at), size, grows: after ? -1 : 1 };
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
              <Show when={sized(index())}>
                {(target) => (
                  <div class="absolute inset-y-0 -right-1.5 flex">
                    <Splitter
                      label={`${target().column.head || "Action"} column`}
                      value={target().size}
                      min={MIN}
                      max={MAX}
                      grows={target().grows}
                      onChange={(size) => ui.setColumnWidth(props.table, target().id, size)}
                      onReset={() => ui.setColumnWidth(props.table, target().id, undefined)}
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
      {props.children}
    </div>
  );
}

/** The class of a row that follows its table's columns, from the desk up; `Grid` sets the variables. */
export const GRID_ROW = "desk:min-w-(--grid-min) desk:grid-cols-(--grid-columns)";

/** One row of a table on the desk. */
export function GridRow(props: { children: JSX.Element }) {
  return (
    <div
      role="row"
      class="grid min-w-(--grid-min) grid-cols-(--grid-columns) items-center gap-2 border-t border-line px-3 py-2"
    >
      {props.children}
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
