import { describe, expect, it } from "vite-plus/test";
import {
  clampSidebarWidth,
  isFoldShortcut,
  nextThemeChoice,
  SIDEBAR_MAX,
  SIDEBAR_MIN,
} from "./sidebar";

describe("the sidebar's width", () => {
  it("stays between its limits, in whole pixels", () => {
    expect(clampSidebarWidth(100)).toBe(SIDEBAR_MIN);
    expect(clampSidebarWidth(2000)).toBe(SIDEBAR_MAX);
    expect(clampSidebarWidth(300.4)).toBe(300);
  });
});

describe("the fold shortcut", () => {
  const key = (patch: Partial<Parameters<typeof isFoldShortcut>[0]> = {}) => ({
    key: "b",
    ctrlKey: false,
    metaKey: false,
    altKey: false,
    shiftKey: false,
    target: null,
    ...patch,
  });

  it("is Ctrl+B, and Cmd+B on a Mac", () => {
    expect(isFoldShortcut(key({ ctrlKey: true }), false)).toBe(true);
    expect(isFoldShortcut(key({ key: "B", ctrlKey: true }), false)).toBe(true);
    expect(isFoldShortcut(key({ metaKey: true }), true)).toBe(true);
    expect(isFoldShortcut(key({ ctrlKey: true }), true)).toBe(false);
    expect(isFoldShortcut(key({ metaKey: true }), false)).toBe(false);
  });

  it("is not B alone, nor with another modifier", () => {
    expect(isFoldShortcut(key(), false)).toBe(false);
    expect(isFoldShortcut(key({ ctrlKey: true, shiftKey: true }), false)).toBe(false);
    expect(isFoldShortcut(key({ ctrlKey: true, altKey: true }), false)).toBe(false);
    expect(isFoldShortcut(key({ key: "n", ctrlKey: true }), false)).toBe(false);
  });

  it("leaves Ctrl+B to a terminal, where the shell reads it", () => {
    const terminal = document.createElement("div");
    terminal.className = "xterm";
    const input = document.createElement("textarea");
    terminal.append(input);
    expect(isFoldShortcut(key({ ctrlKey: true, target: input }), false)).toBe(false);
    expect(isFoldShortcut(key({ ctrlKey: true, target: document.body }), false)).toBe(true);
  });
});

describe("the theme button", () => {
  it("goes System, Light, Dark and round again", () => {
    expect(nextThemeChoice("system")).toBe("light");
    expect(nextThemeChoice("light")).toBe("dark");
    expect(nextThemeChoice("dark")).toBe("system");
  });
});
