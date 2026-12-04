import { describe, expect, it } from "vite-plus/test";
import { EDGE, GAP, place } from "./place";

const viewport = { width: 400, height: 300 };
const size = { width: 100, height: 20 };

describe("place", () => {
  it("puts a box below its anchor, left edges aligned", () => {
    const anchor = { left: 50, top: 40, width: 24, height: 24 };
    expect(place(anchor, size, "below", viewport)).toEqual({ left: 50, top: 64 + GAP });
  });

  it("flips above when the bottom of the window has no room", () => {
    const anchor = { left: 50, top: 270, width: 24, height: 24 };
    expect(place(anchor, size, "below", viewport).top).toBe(270 - GAP - 20);
  });

  it("keeps the box off the right edge", () => {
    const anchor = { left: 380, top: 40, width: 16, height: 16 };
    expect(place(anchor, size, "below", viewport).left).toBe(400 - EDGE - 100);
  });

  it("keeps the box off the left edge", () => {
    const anchor = { left: 0, top: 40, width: 16, height: 16 };
    expect(place(anchor, size, "below", viewport).left).toBe(EDGE);
  });

  it("opens to the right of its anchor, tops aligned", () => {
    const anchor = { left: 8, top: 100, width: 264, height: 60 };
    expect(place(anchor, size, "right", viewport)).toEqual({ left: 272 + GAP, top: 100 });
  });

  it("opens to the left when the right has no room", () => {
    const anchor = { left: 250, top: 100, width: 100, height: 60 };
    expect(place(anchor, size, "right", viewport).left).toBe(250 - GAP - 100);
  });
});
