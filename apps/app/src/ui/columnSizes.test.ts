import { describe, expect, it } from "vite-plus/test";
import { COLUMN_WIDTH } from "../app/ui";
import { tracksOf, widthOf, type SizedColumn } from "./columnSizes";

const { min, max } = COLUMN_WIDTH;
const columns: SizedColumn[] = [
  { id: "Repo", width: 100 },
  { id: "Title", width: "fluid" },
  { id: "State", width: 60 },
];

describe("widthOf", () => {
  it("is the saved width, else the column's first width, within the limits", () => {
    expect(widthOf(columns[0]!, {})).toBe(100);
    expect(widthOf(columns[0]!, { Repo: 150 })).toBe(150);
    expect(widthOf(columns[0]!, { Repo: 5 })).toBe(min);
    expect(widthOf(columns[0]!, { Repo: 5000 })).toBe(max);
  });

  it("leaves the wide column fluid until the user sizes it, then keeps its width like any other", () => {
    expect(widthOf(columns[1]!, {})).toBe("fluid");
    expect(widthOf(columns[1]!, { Title: 300 })).toBe(300);
    expect(widthOf(columns[1]!, { Title: 5 })).toBe(min);
  });
});

describe("tracksOf", () => {
  const PAD = 24;
  it("gives each sized column its width and its padding, and the fluid one the rest of the row", () => {
    expect(tracksOf(columns, {}, PAD, 160)).toEqual(["124px", "minmax(184px,1fr)", "84px"]);
  });

  it("lets the last column take the rest once the wide one has a width, so the row stays full", () => {
    expect(tracksOf(columns, { Title: 300 }, PAD, 160)).toEqual([
      "124px",
      "324px",
      "minmax(84px,1fr)",
    ]);
  });

  it("is empty for no column", () => {
    expect(tracksOf([], {}, PAD, 160)).toEqual([]);
  });
});
