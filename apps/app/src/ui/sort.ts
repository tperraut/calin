// How a table is ordered by one of its columns: one rule for every table of the app. Pure apart
// from `useTableSort`, which keeps the choice in a signal for as long as the table is on screen.
import { createSignal } from "solid-js";

/** The column a table is ordered by (its header's text), and which way. */
export type Sort = { column: string; direction: "asc" | "desc" };

/** What a click on a column's header makes of the order: ascending, descending, then none. */
export function nextSort(current: Sort | undefined, column: string): Sort | undefined {
  if (current?.column !== column) return { column, direction: "asc" };
  return current.direction === "asc" ? { column, direction: "desc" } : undefined;
}

/** What a row is ordered by in one column; a row without it goes last either way. */
export type SortValue = string | number | undefined;
/** What each sortable column of a table orders its rows by, keyed by the header's text. */
export type SortKeys<T> = Readonly<Record<string, (item: T) => SortValue>>;

/** Numbers by value; text without regard to case, and the numbers in it by their value. */
export const compare = (x: string | number, y: string | number): number =>
  typeof x === "number" && typeof y === "number"
    ? x - y
    : String(x).localeCompare(String(y), undefined, { sensitivity: "base", numeric: true });

/**
 * The items in the order of `sort`, as a new list. With no sort, or a column `keys` does not
 * know, they stay in the order they came in. The sort is stable, so equal values keep that order;
 * an item without the value asked for goes last either way.
 */
export function sorted<T>(items: readonly T[], sort: Sort | undefined, keys: SortKeys<T>): T[] {
  const value = sort === undefined ? undefined : keys[sort.column];
  if (sort === undefined || value === undefined) return [...items];
  const sign = sort.direction === "asc" ? 1 : -1;
  return [...items].sort((a, b) => {
    const [x, y] = [value(a), value(b)];
    if (x === undefined || y === undefined)
      return Number(x === undefined) - Number(y === undefined);
    return compare(x, y) * sign;
  });
}

/** What a table needs to show and change its order: the headers and the phone's "Sort by". */
export type TableOrder = {
  sort: () => Sort | undefined;
  /** A click on a column's header: ascending, descending, then none. */
  onSort: (column: string) => void;
  /** Sets the order outright (a choice in "Sort by"); `undefined` goes back to the first order. */
  set: (sort: Sort | undefined) => void;
};

/** The order of a table that keeps it only while it is on screen. */
export function useTableSort(): TableOrder {
  const [sort, setSort] = createSignal<Sort | undefined>();
  return {
    sort,
    // The next order comes from the current one inside the setter: a read after a set is stale.
    onSort: (column) => setSort((current) => nextSort(current, column)),
    set: (next) => setSort(() => next),
  };
}
