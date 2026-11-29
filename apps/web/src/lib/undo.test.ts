import { describe, expect, it } from "vite-plus/test";
import { noUndo, recorded, redone, undone, UNDO_LIMIT } from "./undo";

describe("undo", () => {
  it("steps back and forward, and a new edit forgets what was undone", () => {
    let undo = recorded(recorded(noUndo<number>(), 1), 2);
    const back = undone(undo, 3);
    expect(back?.value).toBe(2);
    undo = back?.undo ?? noUndo();
    const forward = redone(undo, 2);
    expect(forward?.value).toBe(3);
    expect(forward?.undo).toEqual({ past: [1, 2], future: [] });
    expect(recorded(undo, 2).future).toEqual([]);
  });

  it("has nothing to give at either end, and keeps a bounded past", () => {
    expect(undone(noUndo<number>(), 1)).toBeUndefined();
    expect(redone(noUndo<number>(), 1)).toBeUndefined();
    let undo = noUndo<number>();
    for (let n = 0; n < UNDO_LIMIT + 5; n += 1) undo = recorded(undo, n);
    expect(undo.past.length).toBe(UNDO_LIMIT);
    expect(undo.past[0]).toBe(5);
  });
});
