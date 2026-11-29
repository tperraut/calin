import { describe, expect, it } from "vite-plus/test";
import { paletteKey, ranked, type Entry } from "./CommandPalette";

const entry = (label: string): Entry => ({
  key: label,
  label,
  hint: "",
  kind: "command",
  run: () => {},
});

describe("the command palette", () => {
  it("moves round the results, chooses, closes, and leaves other keys alone", () => {
    expect(paletteKey("ArrowDown", 2, 3)).toEqual({ move: 0 });
    expect(paletteKey("ArrowUp", 0, 3)).toEqual({ move: 2 });
    expect(paletteKey("ArrowDown", 0, 0)).toBeUndefined();
    expect([paletteKey("Enter", 0, 0), paletteKey("Escape", 0, 0)]).toEqual(["choose", "close"]);
    expect(paletteKey("a", 0, 3)).toBeUndefined();
  });

  it("ranks what matches, best first, and drops the rest", () => {
    const found = ranked([entry("Open Usage"), entry("New session"), entry("Settings")], "set");
    expect(found.map((one) => one.label)).toEqual(["Settings"]);
    expect(ranked([entry("New session"), entry("Sessions")], "ses")[0].label).toBe("Sessions");
    expect(ranked([entry("x")], "")).toHaveLength(1);
  });
});
