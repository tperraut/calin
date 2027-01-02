import { describe, expect, it } from "vite-plus/test";
import { iconDrawing, iconNames, materialNames, pathOf, RUNNER_BRANDS } from "./icons";

describe("the icon set", () => {
  it("has a drawing for every name", () => {
    for (const name of iconNames) expect(iconDrawing(name).d.length, name).toBeGreaterThan(20);
  });

  it("maps the task states to their Material Symbols", () => {
    expect([
      materialNames.question,
      materialNames.permission,
      materialNames.error,
      materialNames.review,
      materialNames.silent,
      materialNames.working,
      materialNames.waiting,
      materialNames.done,
    ]).toEqual([
      "help",
      "lock",
      "cancel",
      "visibility",
      "volume_off",
      "play_circle",
      "hourglass_top",
      "check_circle",
    ]);
  });

  it("has the refresh icon and the brand marks of Claude and OpenAI, drawn in 24x24", () => {
    expect(materialNames.refreshUsage).toBe("refresh");
    expect(iconNames).toContain("claude");
    expect(iconNames).toContain("openai");
    expect(iconDrawing("claude")).toMatchObject({ viewBox: "0 0 24 24", fill: "#d97757" });
    expect(iconDrawing("openai")).toMatchObject({ viewBox: "0 0 24 24", fill: "var(--c-text)" });
    expect(RUNNER_BRANDS).toEqual({ claude: "claude", codex: "openai" });
  });

  it("has the GitHub mark in the text colour, and keeps `github` for the pull request symbol", () => {
    expect(iconDrawing("githubMark")).toMatchObject({ viewBox: "0 0 24 24", fill: "currentColor" });
    expect(materialNames.github).toBe("pull_request");
    expect(materialNames.openInPage).toBe("arrow_outward");
  });

  it("reads every path of an SVG file", () => {
    expect(pathOf('<svg><path d="M0 0h1"/><path d="M2 2h1"/></svg>')).toBe("M0 0h1 M2 2h1");
  });
});
