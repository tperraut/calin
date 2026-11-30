import { describe, expect, it } from "vite-plus/test";
import { recorded } from "./KeyboardSettings";

const key = (init: KeyboardEventInit) => new KeyboardEvent("keydown", init);

describe("recording a shortcut", () => {
  it("takes Option on a Mac as Alt, by the key's place rather than the character it types", () => {
    expect(recorded(key({ key: "π", code: "KeyP", altKey: true }), true)).toEqual({
      chord: "Alt+P",
    });
    expect(recorded(key({ key: "Dead", code: "KeyE", altKey: true }), true)).toEqual({
      chord: "Alt+E",
    });
  });

  it("keeps the old key on Escape, removes it on Backspace, and waits on a modifier alone", () => {
    expect(recorded(key({ key: "Escape", code: "Escape" }), true)).toBe("keep");
    expect(recorded(key({ key: "Backspace", code: "Backspace" }), false)).toEqual({ chord: null });
    expect(recorded(key({ key: "Alt", code: "AltLeft", altKey: true }), true)).toBeUndefined();
  });
});
