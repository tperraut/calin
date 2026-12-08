import { describe, expect, it } from "vite-plus/test";
import {
  dropBoundary,
  edgeSpeed,
  effectiveOrder,
  moveBefore,
  moveBy,
  sameOrder,
} from "./columnOrder";

const DEFAULT = ["Repo", "Priority", "Issue", "State", "Action"];

describe("effectiveOrder", () => {
  it("is the default order with nothing saved", () => {
    expect(effectiveOrder(DEFAULT, [])).toEqual(DEFAULT);
  });

  it("follows the saved order", () => {
    expect(effectiveOrder(DEFAULT, ["Action", "State", "Issue", "Priority", "Repo"])).toEqual([
      "Action",
      "State",
      "Issue",
      "Priority",
      "Repo",
    ]);
  });

  it("drops saved ids that no longer exist and repeated ones", () => {
    expect(
      effectiveOrder(DEFAULT, ["Gone", "State", "Repo", "State", "Priority", "Issue", "Action"]),
    ).toEqual(["State", "Repo", "Priority", "Issue", "Action"]);
  });

  it("puts a column the saved list lacks after its default predecessor", () => {
    // Priority appears only when a project is readable: it comes back right after Repo.
    expect(effectiveOrder(DEFAULT, ["State", "Repo", "Issue", "Action"])).toEqual([
      "State",
      "Repo",
      "Priority",
      "Issue",
      "Action",
    ]);
  });

  it("puts a new first column first, and several new ones in their default order", () => {
    expect(effectiveOrder(["A", "B", "C", "D"], ["D", "C"])).toEqual(["A", "B", "D", "C"]);
    expect(effectiveOrder(["A", "B", "C", "D"], ["C", "D"])).toEqual(["A", "B", "C", "D"]);
    expect(effectiveOrder(["A", "B", "C"], ["C", "A"])).toEqual(["C", "A", "B"]);
  });

  it("handles a column that disappears and comes back", () => {
    const moved = ["Action", "Repo", "Issue", "State"];
    expect(effectiveOrder(DEFAULT, moved)).toEqual([
      "Action",
      "Repo",
      "Priority",
      "Issue",
      "State",
    ]);
    expect(
      effectiveOrder(
        DEFAULT.filter((id) => id !== "Priority"),
        moved,
      ),
    ).toEqual(moved);
  });
});

describe("moveBefore", () => {
  const order = ["a", "b", "c", "d"];
  it("moves a column forward and backward", () => {
    expect(moveBefore(order, "a", 3)).toEqual(["b", "c", "a", "d"]);
    expect(moveBefore(order, "d", 1)).toEqual(["a", "d", "b", "c"]);
    expect(moveBefore(order, "b", 0)).toEqual(["b", "a", "c", "d"]);
    expect(moveBefore(order, "b", 4)).toEqual(["a", "c", "d", "b"]);
  });
  it("leaves the list alone when the column stays", () => {
    expect(moveBefore(order, "b", 1)).toEqual(order);
    expect(moveBefore(order, "b", 2)).toEqual(order);
    expect(moveBefore(order, "gone", 0)).toEqual(order);
  });
  it("clamps a boundary outside the list", () => {
    expect(moveBefore(order, "a", 99)).toEqual(["b", "c", "d", "a"]);
    expect(moveBefore(order, "d", -3)).toEqual(["d", "a", "b", "c"]);
  });
});

describe("moveBy", () => {
  it("moves one place and stops at the ends", () => {
    expect(moveBy(["a", "b", "c"], "b", 1)).toEqual(["a", "c", "b"]);
    expect(moveBy(["a", "b", "c"], "b", -1)).toEqual(["b", "a", "c"]);
    expect(moveBy(["a", "b", "c"], "a", -1)).toEqual(["a", "b", "c"]);
    expect(moveBy(["a", "b", "c"], "c", 1)).toEqual(["a", "b", "c"]);
  });
});

describe("dropBoundary", () => {
  const rects = [
    { left: 0, right: 100 },
    { left: 100, right: 200 },
    { left: 200, right: 400 },
  ];
  it("is the boundary before the first cell whose middle is right of the pointer", () => {
    expect(dropBoundary(-20, rects)).toBe(0);
    expect(dropBoundary(49, rects)).toBe(0);
    expect(dropBoundary(51, rects)).toBe(1);
    expect(dropBoundary(149, rects)).toBe(1);
    expect(dropBoundary(151, rects)).toBe(2);
    expect(dropBoundary(299, rects)).toBe(2);
    expect(dropBoundary(301, rects)).toBe(3);
    expect(dropBoundary(9000, rects)).toBe(3);
  });
});

describe("edgeSpeed", () => {
  it("scrolls toward the edge the pointer is near, faster the closer it is", () => {
    expect(edgeSpeed(500, 0, 1000)).toBe(0);
    expect(edgeSpeed(47, 0, 1000)).toBe(-1);
    expect(edgeSpeed(0, 0, 1000)).toBe(-20);
    expect(edgeSpeed(-300, 0, 1000)).toBe(-20);
    expect(edgeSpeed(953, 0, 1000)).toBe(1);
    expect(edgeSpeed(1200, 0, 1000)).toBe(20);
  });
});

describe("sameOrder", () => {
  it("compares ids in place", () => {
    expect(sameOrder(["a", "b"], ["a", "b"])).toBe(true);
    expect(sameOrder(["a", "b"], ["b", "a"])).toBe(false);
    expect(sameOrder(["a"], ["a", "b"])).toBe(false);
  });
});
