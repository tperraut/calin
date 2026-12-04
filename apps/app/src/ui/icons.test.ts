import { describe, expect, it } from "vite-plus/test";
import { iconDrawing, iconNames, materialNames, pathOf } from "./icons";

describe("the icon set", () => {
  it("has a drawing for every name", () => {
    for (const name of iconNames) expect(iconDrawing(name).d.length, name).toBeGreaterThan(20);
  });

  it("maps the six task states to their Material Symbols", () => {
    expect([
      materialNames.question,
      materialNames.permission,
      materialNames.error,
      materialNames.review,
      materialNames.working,
      materialNames.done,
    ]).toEqual(["help", "lock", "cancel", "visibility", "play_circle", "check_circle"]);
  });

  it("reads every path of an SVG file", () => {
    expect(pathOf('<svg><path d="M0 0h1"/><path d="M2 2h1"/></svg>')).toBe("M0 0h1 M2 2h1");
  });
});
