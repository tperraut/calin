import { describe, expect, it } from "vite-plus/test";
import { createRoot, flush } from "solid-js";
import { nextSort, sorted, useTableSort, type SortKeys, type TableOrder } from "./sort";

type Row = { name: string; at?: number };
const rows: Row[] = [
  { name: "File 10", at: 20 },
  { name: "file 9", at: 10 },
  { name: "File 2" },
  { name: "Beta", at: 30 },
];
const keys: SortKeys<Row> = { Name: (row) => row.name, At: (row) => row.at };
const names = (list: Row[]) => list.map((row) => row.name);

describe("sorted", () => {
  it("keeps the given order with no sort or an unknown column", () => {
    expect(names(sorted(rows, undefined, keys))).toEqual(names(rows));
    expect(names(sorted(rows, { column: "Gone", direction: "asc" }, keys))).toEqual(names(rows));
  });

  it("orders numbers by value either way, and puts an item without the value last in both", () => {
    expect(names(sorted(rows, { column: "At", direction: "asc" }, keys))).toEqual([
      "file 9",
      "File 10",
      "Beta",
      "File 2",
    ]);
    expect(names(sorted(rows, { column: "At", direction: "desc" }, keys))).toEqual([
      "Beta",
      "File 10",
      "file 9",
      "File 2",
    ]);
  });

  it("orders text without regard to case, and the numbers in it by their value", () => {
    expect(names(sorted(rows, { column: "Name", direction: "asc" }, keys))).toEqual([
      "Beta",
      "File 2",
      "file 9",
      "File 10",
    ]);
  });

  it("is stable for equal values and does not change the list it is given", () => {
    const same = [{ name: "x" }, { name: "y" }, { name: "z" }];
    const before = [...same];
    expect(names(sorted(same, { column: "At", direction: "asc" }, keys))).toEqual(["x", "y", "z"]);
    expect(same).toEqual(before);
  });
});

describe("nextSort", () => {
  it("goes from ascending to descending to no order on the clicks on one header", () => {
    const up = nextSort(undefined, "Created");
    expect(up).toEqual({ column: "Created", direction: "asc" });
    const down = nextSort(up, "Created");
    expect(down).toEqual({ column: "Created", direction: "desc" });
    expect(nextSort(down, "Created")).toBeUndefined();
    expect(nextSort(down, "Name")).toEqual({ column: "Name", direction: "asc" });
  });
});

describe("useTableSort", () => {
  it("cycles on clicks, even two in a row, and sets an order outright", () => {
    let order!: TableOrder;
    const dispose = createRoot((stop) => {
      order = useTableSort();
      return stop;
    });
    expect(order.sort()).toBeUndefined();
    order.onSort("A");
    order.onSort("A");
    flush();
    expect(order.sort()).toEqual({ column: "A", direction: "desc" });
    order.set({ column: "B", direction: "asc" });
    flush();
    expect(order.sort()).toEqual({ column: "B", direction: "asc" });
    order.set(undefined);
    flush();
    expect(order.sort()).toBeUndefined();
    dispose();
  });
});
