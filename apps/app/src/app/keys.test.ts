import { describe, expect, it } from "vite-plus/test";
import type { Address } from "./address";
import { isTyping, keyAction, keysFor, keysOf, sendKeys, SHORTCUTS, type Shortcut } from "./keys";

const press = (
  code: string,
  modifiers: { alt?: boolean; ctrl?: boolean; meta?: boolean } = {},
) => ({
  code,
  altKey: modifiers.alt ?? false,
  ctrlKey: modifiers.ctrl ?? false,
  metaKey: modifiers.meta ?? false,
  shiftKey: false,
});
const inbox: Address = { view: "inbox" };
const task: Address = { view: "task", task: "s1", tool: "flow", panel: "files" };

describe("keyAction", () => {
  it("opens a new task on ALT N and search on CTRL K", () => {
    expect(keyAction(press("KeyN", { alt: true }), inbox)).toEqual({ go: "/new" });
    expect(keyAction(press("KeyK", { ctrl: true }), inbox)).toEqual({ go: "/search" });
    expect(keyAction(press("KeyK", { meta: true }), inbox)).toEqual({ go: "/search" });
  });

  it("opens the home terminal on ALT H, from a task too, while ALT T stays the task's", () => {
    expect(keyAction(press("KeyH", { alt: true }), inbox)).toEqual({ go: "/terminal" });
    expect(keyAction(press("KeyH", { alt: true }), task)).toEqual({ go: "/terminal" });
    expect(keysFor("home")).toBe("ALT H");
    expect(SHORTCUTS.find((one) => one.id === "home")?.action).toBe("Home terminal");
  });

  it("shows or hides the panels on ALT E and ALT A", () => {
    expect(keyAction(press("KeyE", { alt: true }), inbox)).toEqual({ toggle: "left" });
    expect(keyAction(press("KeyA", { alt: true }), inbox)).toEqual({ toggle: "right" });
  });

  it("opens a task's tools on ALT C, S and T, keeping its panel (Changes shows its list)", () => {
    expect(keyAction(press("KeyC", { alt: true }), task)).toEqual({
      go: "/tasks/s1/changes?panel=changes",
    });
    expect(keyAction(press("KeyT", { alt: true }), task)).toEqual({
      go: "/tasks/s1/terminal?panel=files",
    });
    expect(keyAction(press("KeyC", { alt: true }), inbox)).toBeUndefined();
  });

  it("leaves other keys alone", () => {
    expect(keyAction(press("KeyN"), inbox)).toBeUndefined();
    expect(keyAction(press("KeyN", { alt: true, ctrl: true }), inbox)).toBeUndefined();
  });
});

describe("the shortcut table", () => {
  it("has one entry per key, each written in the tooltips' words", () => {
    const keys = SHORTCUTS.map((one) => keysOf(one));
    expect(new Set(keys).size).toBe(keys.length);
    expect(keysFor("search")).toBe("CTRL K");
    expect(keysFor("new")).toBe("ALT N");
    expect(keysFor("terminal")).toBe("ALT T");
  });

  it("is written with the Mac's own signs on a Mac, where Option is the Alt key", () => {
    const find = (id: string) => SHORTCUTS.find((one) => one.id === id) as Shortcut;
    expect(keysOf(find("search"), true)).toBe("⌘ K");
    expect(keysOf(find("new"), true)).toBe("⌥ N");
    expect(sendKeys(true)).toBe("⌘ ENTER");
    expect(sendKeys(false)).toBe("CTRL ENTER");
    // Option N types a dead key on a Mac: the press is known by its place, not by its letter.
    const option = { ...press("KeyN", { alt: true }), key: "Dead" };
    expect(keyAction(option, inbox)).toEqual({ go: "/new" });
  });

  it("is what the handler runs: every entry fires from its own keys", () => {
    for (const shortcut of SHORTCUTS) {
      const event = press(shortcut.code, { alt: shortcut.alt, ctrl: shortcut.ctrl });
      expect(keyAction(event, task)).toEqual(shortcut.run(task));
    }
  });
});

// The table is readonly for the app; the test adds a plain key to see that the guard holds.
const SHORTCUTS_FOR_TEST = SHORTCUTS as Shortcut[];

describe("typing in a field", () => {
  const field = (tag: string) => {
    const element = document.createElement(tag);
    document.body.append(element);
    return element;
  };

  it("knows a field from the rest of the page", () => {
    expect(isTyping(field("input"))).toBe(true);
    expect(isTyping(field("textarea"))).toBe(true);
    expect(isTyping(field("div"))).toBe(false);
    expect(isTyping(null)).toBe(false);
  });

  it("lets a shortcut with a modifier fire in a field", () => {
    const event = { ...press("KeyK", { ctrl: true }), target: field("input") };
    expect(keyAction(event, inbox)).toEqual({ go: "/search" });
  });

  it("never lets a plain key fire in a field, and lets it fire outside one", () => {
    const plain: Shortcut = {
      id: "search",
      action: "Plain",
      code: "Slash",
      run: () => ({ go: "/search" }),
    };
    SHORTCUTS_FOR_TEST.push(plain);
    try {
      expect(keyAction({ ...press("Slash"), target: field("input") }, inbox)).toBeUndefined();
      expect(keyAction({ ...press("Slash"), target: field("div") }, inbox)).toEqual({
        go: "/search",
      });
    } finally {
      SHORTCUTS_FOR_TEST.pop();
    }
  });
});
