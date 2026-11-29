import { describe, expect, it } from "vite-plus/test";
import { clampSidebarWidth, nextThemeChoice, SIDEBAR_MAX, SIDEBAR_MIN } from "./sidebar";

describe("the sidebar's width", () => {
  it("stays between its limits, in whole pixels", () => {
    expect(clampSidebarWidth(100)).toBe(SIDEBAR_MIN);
    expect(clampSidebarWidth(2000)).toBe(SIDEBAR_MAX);
    expect(clampSidebarWidth(300.4)).toBe(300);
  });
});

describe("the theme button", () => {
  it("goes System, Light, Dark and round again", () => {
    expect(nextThemeChoice("system")).toBe("light");
    expect(nextThemeChoice("light")).toBe("dark");
    expect(nextThemeChoice("dark")).toBe("system");
  });
});
