import type { JSX } from "@solidjs/web";
import {
  createContext,
  createMemo,
  createSignal,
  flush,
  For,
  onCleanup,
  Show,
  useContext,
} from "solid-js";
import { AppDataContext } from "../app/data";
import { FormFactorContext } from "../app/formFactor";
import { COLUMN_WIDTH } from "../app/ui";
import { clampSize } from "./clamp";
import {
  DRAG_THRESHOLD,
  dropBoundary,
  edgeSpeed,
  effectiveOrder,
  moveBefore,
  moveBy,
  sameOrder,
} from "./columnOrder";
import { moveBorder } from "./columnSizes";
import type { TableOrder } from "./sort";
import { SortBy, type SortChoice } from "./SortBy";
import { Splitter } from "./Splitter";

/**
 * A column of a table. `width` is its first width in px, or `"fluid"` for the one column that
 * takes what the others leave. `id` names it in the saved sizes and order (default: its title).
 */
export type GridColumn = {
  head: string;
  width: number | "fluid";
  id?: string;
  /** Its header orders the table, when the table is given an `order`. */
  sortable?: boolean;
  /** Classes of every cell of this column (its text, its layout). */
  cellClass?: string;
};
/** A fluid column never shrinks below this, in px; the others stay within `COLUMN_WIDTH`. */
const FLUID_MIN = 220;
const { min: MIN, max: MAX } = COLUMN_WIDTH;
/**
 * Every cell has `px-3` on both sides, so no text touches a line and the first column's margin
 * is every column's. A column's width is the width of its content; its track is that plus the
 * two paddings, in px.
 */
const CELL_PADDING = 24;

/** The id a column is known by (its saved size and order, its sort, its cell): `column.id`, else its title. */
export const idOf = (column: GridColumn, index: number): string =>
  column.id ?? (column.head === "" ? `column-${index}` : column.head);
const nameOf = (column: GridColumn): string => column.head || "Action";

/** A column with its id, as the table lays it out: the same object for as long as the table lives. */
type Entry = { id: string; column: GridColumn };

/** The sortable columns as a phone's "Sort by" lists them; `undefined` when one choice is no choice. */
export function sortChoices(columns: readonly GridColumn[]): SortChoice[] | undefined {
  const choices = columns.flatMap((column, index) =>
    column.sortable === true ? [{ id: idOf(column, index), label: column.head }] : [],
  );
  return choices.length > 1 ? choices : undefined;
}

/**
 * A bordered card for a table on the desk. It draws the header row from `columns` and gives every
 * `GridRow` the same ordered list of columns: the user drags a header's label to move its column
 * (or presses Alt and an arrow key on its sort button), drags the border between two headers to
 * size one, and both are kept per `table` (the key they are saved under). `bare` leaves out the
 * border, for a table inside a card of its own. A table wider than its card scrolls inside it.
 */
export function Grid(props: {
  label: string;
  table: string;
  /** The columns in their default order; the user's order is applied on top of it. */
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
  const entries = createMemo<readonly Entry[]>(() =>
    props.columns.map((column, index) => ({ id: idOf(column, index), column })),
  );
  const defaults = () => entries().map((entry) => entry.id);
  // The one ordered list every part of the table follows: header, rows, widths, separators.
  const ordered = createMemo<readonly Entry[]>(() => {
    const byId = new Map(entries().map((entry) => [entry.id, entry]));
    return effectiveOrder(defaults(), ui.columnOrder(props.table)).flatMap((id) => {
      const entry = byId.get(id);
      return entry === undefined ? [] : [entry];
    });
  });
  const orderedIds = () => ordered().map((entry) => entry.id);
  const direction = (entry: Entry): "asc" | "desc" | undefined =>
    props.order?.sort()?.column === entry.id ? props.order.sort()?.direction : undefined;
  const width = (entry: Entry): number | "fluid" =>
    entry.column.width === "fluid"
      ? "fluid"
      : clampSize(ui.columnWidths(props.table)[entry.id] ?? entry.column.width, MIN, MAX);
  const template = () =>
    ordered()
      .map((entry) => {
        const size = width(entry);
        return size === "fluid"
          ? `minmax(${(props.fluidMin ?? FLUID_MIN) + CELL_PADDING}px,1fr)`
          : `${size + CELL_PADDING}px`;
      })
      .join(" ");
  const minimum = () =>
    ordered().reduce<number>((total, entry) => {
      const size = width(entry);
      return total + CELL_PADDING + (size === "fluid" ? (props.fluidMin ?? FLUID_MIN) : size);
    }, 0);
  const sizable = () => ordered().map((entry) => ({ id: entry.id, width: entry.column.width }));
  // The border after the column at `index` (in the order shown) moves the boundary between it and
  // the next. The splitter reports the width of the fixed column it sizes: the left one, or the
  // right one when the left one is the fluid column (so a drag to the right shrinks it).
  const border = (index: number) => {
    const left = ordered()[index];
    const right = ordered()[index + 1];
    if (left === undefined || right === undefined) return undefined;
    const a = width(left);
    const b = width(right);
    const label = `Resize ${nameOf(left.column)} and ${nameOf(right.column)}`;
    const move = (delta: number) => {
      const next = moveBorder(sizable(), ui.columnWidths(props.table), index, delta);
      for (const id of [left.id, right.id])
        if (next[id] !== ui.columnWidths(props.table)[id])
          ui.setColumnWidth(props.table, id, next[id]);
    };
    const reset = () => {
      ui.setColumnWidth(props.table, left.id, undefined);
      ui.setColumnWidth(props.table, right.id, undefined);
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

  // Something differs from the defaults: the order, or a width other than the first one.
  const customised = () =>
    !sameOrder(orderedIds(), defaults()) ||
    entries().some((entry) => {
      const stored = ui.columnWidths(props.table)[entry.id];
      return (
        entry.column.width !== "fluid" && stored !== undefined && stored !== entry.column.width
      );
    });

  const [announcement, setAnnouncement] = createSignal("");
  /** Keeps `next` as the order (the default order is kept as no order) and says where `id` is now. */
  const place = (id: string, next: readonly string[]) => {
    const column = ordered().find((entry) => entry.id === id)?.column;
    const at = `position ${next.indexOf(id) + 1} of ${next.length}`;
    if (column === undefined) return;
    if (sameOrder(next, orderedIds())) {
      setAnnouncement(`${nameOf(column)} stays at ${at}`);
      return;
    }
    ui.setColumnOrder(props.table, sameOrder(next, defaults()) ? undefined : next);
    setAnnouncement(`${nameOf(column)} moved to ${at}`);
  };

  // A press on a header's label becomes a drag after `DRAG_THRESHOLD` px; until then it is a
  // click. Window listeners follow the pointer wherever it goes; the cell captures it once the
  // drag starts, so the click that ends a drag can be recognised and swallowed.
  type Press = {
    id: string;
    x: number;
    scroll: number;
    pointerId: number;
    active: boolean;
    /** The header cells and the header row in the table's own coordinates, measured at the start. */
    cells: { left: number; right: number }[];
    rowLeft: number;
  };
  let press: Press | undefined;
  let pointerX = 0;
  let frame = 0;
  let swallowClick = false;
  let scroller: HTMLDivElement | undefined;
  let headerRow: HTMLDivElement | undefined;
  const cells = new Map<string, HTMLElement>();
  const [drag, setDrag] = createSignal<{ id: string; shift: number; bar: number } | undefined>();
  let boundary = 0;

  const aim = () => {
    if (press === undefined || !press.active || scroller === undefined) return;
    const scrolled = scroller.scrollLeft;
    boundary = dropBoundary(pointerX + scrolled, press.cells);
    const edge =
      boundary < press.cells.length ? press.cells[boundary].left : press.cells.at(-1)!.right;
    setDrag({
      id: press.id,
      shift: pointerX - press.x + (scrolled - press.scroll),
      bar: edge - press.rowLeft,
    });
  };
  const scrollNearEdge = () => {
    frame = 0;
    if (press?.active !== true || scroller === undefined) return;
    const box = scroller.getBoundingClientRect();
    const speed =
      scroller.scrollWidth > scroller.clientWidth ? edgeSpeed(pointerX, box.left, box.right) : 0;
    if (speed !== 0) {
      scroller.scrollLeft += speed;
      aim();
    }
    frame = requestAnimationFrame(scrollNearEdge);
  };
  const end = () => {
    window.removeEventListener("pointermove", onMove);
    window.removeEventListener("pointerup", onUp);
    window.removeEventListener("pointercancel", end);
    window.removeEventListener("keydown", onKey);
    if (frame !== 0) cancelAnimationFrame(frame);
    frame = 0;
    press = undefined;
    setDrag(undefined);
  };
  const start = () => {
    if (press === undefined || scroller === undefined || headerRow === undefined) return;
    const scrolled = scroller.scrollLeft;
    press.active = true;
    press.scroll = scrolled;
    press.cells = orderedIds().map((id) => {
      const box = cells.get(id)?.getBoundingClientRect();
      return { left: (box?.left ?? 0) + scrolled, right: (box?.right ?? 0) + scrolled };
    });
    press.rowLeft = headerRow.getBoundingClientRect().left + scrolled;
    swallowClick = true;
    try {
      cells.get(press.id)?.setPointerCapture?.(press.pointerId);
    } catch {
      // A pointer that is gone cannot be captured; the window listeners still follow it.
    }
    if (typeof requestAnimationFrame === "function") frame = requestAnimationFrame(scrollNearEdge);
  };
  function onMove(event: MouseEvent) {
    pointerX = event.clientX;
    if (press === undefined) return;
    if (!press.active) {
      if (Math.abs(event.clientX - press.x) < DRAG_THRESHOLD) return;
      start();
    }
    aim();
  }
  function onUp(event: MouseEvent) {
    const dropped = press;
    // Letting go above or below the header row cancels, as Escape does.
    const row = headerRow?.getBoundingClientRect();
    const inside = row !== undefined && event.clientY >= row.top && event.clientY <= row.bottom;
    if (dropped?.active === true && inside)
      place(dropped.id, moveBefore(orderedIds(), dropped.id, boundary));
    end();
  }
  function onKey(event: KeyboardEvent) {
    if (event.key === "Escape") end();
  }
  const pressOn = (event: PointerEvent, entry: Entry) => {
    if (event.button !== 0 || press !== undefined) return;
    swallowClick = false;
    pointerX = event.clientX;
    press = {
      id: entry.id,
      x: event.clientX,
      scroll: 0,
      pointerId: event.pointerId,
      active: false,
      cells: [],
      rowLeft: 0,
    };
    window.addEventListener("pointermove", onMove);
    window.addEventListener("pointerup", onUp);
    window.addEventListener("pointercancel", end);
    window.addEventListener("keydown", onKey);
  };
  onCleanup(end);

  return (
    <div class="group/grid relative min-w-0">
      <div
        role="table"
        aria-label={props.label}
        ref={(element: HTMLDivElement) => (scroller = element)}
        style={{ "--grid-columns": template(), "--grid-min": `${minimum()}px` }}
        class={[
          "overflow-x-auto",
          props.bare === true ? "" : "rounded-box border border-line bg-card",
        ]}
      >
        <div
          role="row"
          ref={(element: HTMLDivElement) => (headerRow = element)}
          class="relative hidden items-center py-2 text-caption uppercase text-muted desk:grid desk:min-w-(--grid-min) desk:grid-cols-(--grid-columns)"
        >
          <For each={ordered()}>
            {(entry) => (
              <div
                role="presentation"
                data-column={entry.id}
                ref={(element: HTMLElement) => {
                  cells.set(entry.id, element);
                  // The click that ends a drag is swallowed before it reaches the sort button.
                  element.addEventListener(
                    "click",
                    (event) => {
                      if (!swallowClick) return;
                      swallowClick = false;
                      event.preventDefault();
                      event.stopPropagation();
                    },
                    true,
                  );
                }}
                class={[
                  "min-w-0 cursor-grab touch-pan-y select-none break-words px-3",
                  drag()?.id === entry.id
                    ? "relative z-20 cursor-grabbing bg-selected text-text outline outline-1 -outline-offset-1 outline-accent"
                    : "",
                ]}
                style={
                  drag()?.id === entry.id
                    ? { transform: `translateX(${drag()!.shift}px)` }
                    : undefined
                }
                onPointerDown={(event) => pressOn(event, entry)}
              >
                <Show
                  when={entry.column.sortable === true && props.order !== undefined}
                  fallback={<div role="columnheader">{entry.column.head}</div>}
                >
                  <div
                    role="columnheader"
                    aria-sort={
                      { asc: "ascending", desc: "descending", none: "none" }[
                        direction(entry) ?? "none"
                      ] as "ascending" | "descending" | "none"
                    }
                  >
                    <button
                      type="button"
                      class="cursor-[inherit] text-left uppercase hover:text-text"
                      onClick={() => props.order?.onSort(entry.id)}
                      onKeyDown={(event) => {
                        swallowClick = false;
                        if (!event.altKey || !["ArrowLeft", "ArrowRight"].includes(event.key))
                          return;
                        event.preventDefault();
                        const button = event.currentTarget;
                        place(
                          entry.id,
                          moveBy(orderedIds(), entry.id, event.key === "ArrowRight" ? 1 : -1),
                        );
                        // The cell moves in the DOM; it keeps the focus only if put back after it.
                        flush();
                        button.focus();
                      }}
                    >
                      {entry.column.head}
                      <Show when={direction(entry)}>
                        {(way) => <span aria-hidden="true"> {way() === "asc" ? "↑" : "↓"}</span>}
                      </Show>
                    </button>
                  </div>
                </Show>
              </div>
            )}
          </For>
          {/* The separators sit in the overlay the rows' lines use, so they share its geometry. */}
          <RowLines
            columns={ordered().length}
            at={(index) => (
              <Show when={border(index)}>
                {(one) => (
                  // `right-[0.5px]`: the splitter's 1 px line is centred on its box, this puts it
                  // on the same 1 px as a row's line, which ends at the cell's right edge.
                  <div class="pointer-events-auto absolute inset-y-0 right-[0.5px] flex">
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
            )}
          />
          <Show when={drag()}>
            {(now) => (
              <span
                aria-hidden="true"
                data-drop-marker
                class="pointer-events-none absolute inset-y-0 z-30 -ml-px w-0.5 bg-accent"
                style={{ left: `${now().bar}px` }}
              />
            )}
          </Show>
        </div>
        <Show when={!desk() && props.order !== undefined && sortChoices(props.columns)}>
          {(choices) => <SortBy choices={choices()} order={props.order!} />}
        </Show>
        {/* Every second child gets the stripe: a row, or a row with what unfolds under it. */}
        <div role="rowgroup" class="desk:[&>:nth-of-type(even)]:bg-stripe">
          <GridOrder value={ordered}>{props.children}</GridOrder>
        </div>
      </div>
      {/* Outside the scrolling part, so it stays in the corner of a table that scrolls sideways. */}
      <button
        type="button"
        aria-label="Reset columns"
        title="Reset columns"
        disabled={!customised()}
        onClick={() => ui.resetColumns(props.table)}
        class="absolute right-1 top-1 z-30 hidden size-6 cursor-pointer items-center justify-center rounded-small bg-card text-muted opacity-0 hover:bg-selected hover:text-text focus-visible:opacity-100 disabled:invisible group-focus-within/grid:opacity-100 group-hover/grid:opacity-100 desk:flex"
      >
        <svg aria-hidden="true" width="16" height="16" viewBox="0 0 24 24" fill="currentColor">
          <path d="M12 5V2L8 6l4 4V7c3.31 0 6 2.69 6 6 0 2.97-2.17 5.43-5 5.91v2.02c3.95-.49 7-3.85 7-7.93 0-4.42-3.58-8-8-8zm-6 8c0-1.65.67-3.15 1.76-4.24L6.34 7.34C4.9 8.79 4 10.79 4 13c0 4.08 3.05 7.44 7 7.93v-2.02c-2.83-.48-5-2.94-5-5.91z" />
        </svg>
      </button>
      <div role="status" aria-live="polite" aria-atomic="true" class="sr-only">
        {announcement()}
      </div>
    </div>
  );
}

/** The columns of the table around, in the order shown: what its rows lay their cells out by. */
const GridOrder = createContext<() => readonly Entry[]>(() => []);

/**
 * The lines between the columns of a row: one 1 px line on the right edge of each column but the
 * last, quieter than the header's. Put it in a row that has `relative` and the grid's column
 * template; it only shows from the desk up. It reaches over the row's top border, so the line
 * runs on from the header. `at` draws something else on that edge (the header's splitters); the
 * header and the rows both use this, so their lines share one template and one position.
 */
function RowLines(props: { at?: (index: number) => JSX.Element; columns?: number }) {
  const count = useContext(GridOrder);
  return (
    <span
      // Plain lines are decoration; what `at` draws (the splitters) must stay in the tree.
      aria-hidden={props.at === undefined ? "true" : undefined}
      class={[
        "pointer-events-none absolute bottom-0 left-0 right-0 hidden grid-cols-(--grid-columns) desk:grid",
        props.at === undefined ? "-top-px" : "top-0",
      ]}
    >
      <For
        each={Array.from(
          { length: Math.max(0, (props.columns ?? count().length) - 1) },
          (_, at) => at,
        )}
      >
        {(index) => (
          <span class="relative">
            {props.at?.(index) ?? (
              <span data-line class="absolute inset-y-0 right-0 w-px bg-divider" />
            )}
          </span>
        )}
      </For>
    </span>
  );
}

/** What a row has for a column: the content, or a function that makes it when the column is shown. */
export type CellContent = JSX.Element | (() => JSX.Element);
/** The content of a cell; a function is called here, so what it reads is tracked by the cell. */
export const content = (cell: CellContent): JSX.Element =>
  typeof cell === "function" ? cell() : cell;

/**
 * One row of a table. `cells` holds the content of each column by its id (the column's `id`, or
 * its header text); the row lays them out in the order the table shows, so a column the user moved
 * moves in every row. A column with no entry gets an empty cell, and an entry for a column the
 * table does not have (a conditional one, left out) is ignored. An entry may be a function, which
 * is called only if its column is shown. `phone` draws the row on a phone instead, where the
 * columns are gone; `children` come after the cells (a note that spans the row).
 */
export function GridRow(props: {
  cells: Readonly<Record<string, CellContent>>;
  phone?: () => JSX.Element;
  children?: JSX.Element;
}) {
  const { desk } = useContext(FormFactorContext);
  const columns = useContext(GridOrder);
  // The caller builds `cells` once for its row; reading it here once keeps its elements.
  const cells = props.cells;
  return (
    <Show when={props.phone === undefined || desk()} fallback={props.phone?.()}>
      <div
        role="row"
        class="relative grid min-w-(--grid-min) grid-cols-(--grid-columns) items-center border-t border-line py-2"
      >
        <For each={columns()}>
          {(entry) => <Cell class={entry.column.cellClass}>{content(cells[entry.id])}</Cell>}
        </For>
        {props.children}
        <RowLines />
      </div>
    </Show>
  );
}

/** One cell. */
function Cell(props: { class?: string; children?: JSX.Element }) {
  return (
    <div role="cell" class={["min-w-0 break-words px-3", props.class]}>
      {props.children}
    </div>
  );
}
