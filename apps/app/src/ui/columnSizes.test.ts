import { describe, expect, it } from "vite-plus/test";
import { COLUMN_WIDTH } from "../app/ui";
import { moveBorder, type SizedColumn } from "./columnSizes";

const { min, max } = COLUMN_WIDTH;
const fixed: SizedColumn[] = [
  { id: "A", width: 100 },
  { id: "B", width: 200 },
  { id: "C", width: 300 },
];

describe("moveBorder", () => {
  it("sizes the column on the left of the border and no other: the ones after it only move", () => {
    // To the right, the left column widens and pushes the others; to the left, it narrows.
    expect(moveBorder(fixed, {}, 0, 30)).toEqual({ A: 130 });
    expect(moveBorder(fixed, {}, 0, -30)).toEqual({ A: 70 });
    // Whatever the size of the next one.
    for (const delta of [-68, -17, 5, 64, 168]) {
      const next = moveBorder(fixed, { C: 310 }, 1, delta);
      expect(next).toEqual({ B: 200 + delta, C: 310 });
    }
  });

  it("leaves the other saved sizes alone", () => {
    expect(moveBorder(fixed, { C: 310, Z: 50 }, 1, 20)).toEqual({ B: 220, C: 310, Z: 50 });
  });

  it("stops at the column's own limits, never at a neighbour's", () => {
    expect(moveBorder(fixed, {}, 0, -500)).toEqual({ A: min });
    expect(moveBorder(fixed, {}, 0, 5000)).toEqual({ A: max });
    // The next column at its smallest or largest width changes nothing.
    expect(moveBorder(fixed, { B: min }, 0, 500)).toEqual({ A: 600, B: min });
    expect(moveBorder(fixed, { B: max }, 0, -50)).toEqual({ A: 50, B: max });
  });

  it("sizes only the right column when the fluid one is on the left", () => {
    const columns: SizedColumn[] = [
      { id: "F", width: "fluid" },
      { id: "B", width: 100 },
      fixed[2]!,
    ];
    expect(moveBorder(columns, {}, 0, 40)).toEqual({ B: 60 });
    expect(moveBorder(columns, {}, 0, -40)).toEqual({ B: 140 });
    expect(moveBorder(columns, {}, 0, 500)).toEqual({ B: min });
    expect(moveBorder(columns, {}, 0, -5000)).toEqual({ B: max });
  });

  it("sizes only the left column when the fluid one is on the right", () => {
    const columns: SizedColumn[] = [fixed[0]!, { id: "F", width: "fluid" }, fixed[2]!];
    expect(moveBorder(columns, {}, 0, 40)).toEqual({ A: 140 });
    expect(moveBorder(columns, {}, 0, -40)).toEqual({ A: 60 });
    expect(moveBorder(columns, {}, 0, -500)).toEqual({ A: min });
    expect(moveBorder(columns, {}, 0, 5000)).toEqual({ A: max });
  });

  it("honours the sizes kept before, clamped to the limits", () => {
    expect(moveBorder(fixed, { A: 150, B: 100 }, 0, 10)).toEqual({ A: 160, B: 100 });
    expect(moveBorder(fixed, { A: 5, B: 5000 }, 0, 10)).toEqual({ A: min + 10, B: 5000 });
  });

  it("does nothing past the last column", () => {
    expect(moveBorder(fixed, { A: 150 }, 2, 40)).toEqual({ A: 150 });
  });
});
