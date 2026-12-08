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
  it("widens the left column by what the right one loses", () => {
    expect(moveBorder(fixed, {}, 0, 30)).toEqual({ A: 130, B: 170 });
    expect(moveBorder(fixed, {}, 0, -30)).toEqual({ A: 70, B: 230 });
  });

  it("leaves the third column and the other saved sizes alone", () => {
    const next = moveBorder(fixed, { C: 310, Z: 50 }, 1, 20);
    expect(next).toEqual({ B: 220, C: 290, Z: 50 });
  });

  it("stops where the left column reaches its minimum", () => {
    expect(moveBorder(fixed, {}, 0, -500)).toEqual({ A: min, B: 300 - min });
  });

  it("keeps widening the left column once the right one is at its minimum", () => {
    // The right column gives what it has (200 - min); the left one takes the rest of the move.
    expect(moveBorder(fixed, {}, 0, 500)).toEqual({ A: 600, B: min });
    expect(moveBorder(fixed, {}, 0, 5000)).toEqual({ A: max, B: min });
  });

  it("keeps narrowing the left column once the right one is at its maximum", () => {
    // The case that stopped a column from shrinking: its neighbour could not take more.
    const wide: SizedColumn[] = [
      { id: "State", width: 160 },
      { id: "CI", width: max - 10 },
    ];
    expect(moveBorder(wide, {}, 0, -100)).toEqual({ State: 60, CI: max });
    expect(moveBorder(wide, {}, 0, -5000)).toEqual({ State: min, CI: max });
  });

  it("keeps the total of the two columns while the right one is within its limits", () => {
    for (const delta of [-68, -17, 0, 5, 64, 168]) {
      const next = moveBorder(fixed, {}, 1, delta);
      expect((next.B ?? 0) + (next.C ?? 0)).toBe(500);
    }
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
    expect(moveBorder(fixed, { A: 150, B: 100 }, 0, 10)).toEqual({ A: 160, B: 90 });
    expect(moveBorder(fixed, { A: 5, B: 5000 }, 0, 10)).toEqual({ A: min + 10, B: max - 10 });
  });

  it("does nothing past the last column", () => {
    expect(moveBorder(fixed, { A: 150 }, 2, 40)).toEqual({ A: 150 });
  });
});
