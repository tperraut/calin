import { describe, expect, it } from "vite-plus/test";
import { ariaKeys } from "../ui/keyNames";
import type { Address } from "./address";
import {
  comboOf,
  isModifierPress,
  isTyping,
  keyAction,
  keysFor,
  keysOf,
  readChanges,
  refusalOf,
  sendKeys,
  SHORTCUTS,
  shortcutsWith,
  type Shortcut,
  type ShortcutId,
} from "./keys";

type Modifiers = { alt?: boolean; ctrl?: boolean; meta?: boolean; shift?: boolean };
const press = (code: string, modifiers: Modifiers = {}) => ({
  code,
  key: "",
  altKey: modifiers.alt ?? false,
  ctrlKey: modifiers.ctrl ?? false,
  metaKey: modifiers.meta ?? false,
  shiftKey: modifiers.shift ?? false,
});
const savePress = (code: string, key: string) => ({ ...press(code, { ctrl: true }), key });
const altGr = (code: string) => ({
  ...press(code, { ctrl: true, alt: true }),
  getModifierState: (name: string) => name === "AltGraph",
});
const inbox: Address = { view: "inbox" };
const task: Address = { view: "task", task: "s1", tool: "flow", panel: "files" };
const byId = (id: ShortcutId) => SHORTCUTS.find((one) => one.id === id) as Shortcut;

describe("keyAction", () => {
  it("opens a new task on CTRL J (⌘ J) and search on CTRL K", () => {
    expect(keyAction(press("KeyJ", { ctrl: true }), inbox, SHORTCUTS)).toEqual({ go: "/new" });
    expect(keyAction(press("KeyJ", { meta: true }), inbox, SHORTCUTS)).toEqual({ go: "/new" });
    expect(keyAction(press("KeyK", { ctrl: true }), inbox, SHORTCUTS)).toEqual({ go: "/search" });
    expect(keyAction(press("KeyK", { meta: true }), inbox, SHORTCUTS)).toEqual({ go: "/search" });
  });

  it("leaves Option N alone: it types ~ on a Mac", () => {
    expect(keyAction(press("KeyN", { alt: true }), inbox, SHORTCUTS)).toBeUndefined();
  });

  it("opens the home terminal on ALT H, from a task too, while ALT T stays the task's", () => {
    expect(keyAction(press("KeyH", { alt: true }), inbox, SHORTCUTS)).toEqual({ go: "/terminal" });
    expect(keyAction(press("KeyH", { alt: true }), task, SHORTCUTS)).toEqual({ go: "/terminal" });
    expect(keysFor("home", SHORTCUTS)).toBe("ALT H");
    expect(byId("home").action).toBe("Home terminal");
  });

  it("shows or hides the panels on ALT E and ALT A", () => {
    expect(keyAction(press("KeyE", { alt: true }), inbox, SHORTCUTS)).toEqual({ toggle: "left" });
    expect(keyAction(press("KeyA", { alt: true }), inbox, SHORTCUTS)).toEqual({ toggle: "right" });
  });

  it("opens a task's tools on ALT C, S and T, keeping its panel (Changes shows its list)", () => {
    expect(keyAction(press("KeyC", { alt: true }), task, SHORTCUTS)).toEqual({
      go: "/tasks/s1/changes?panel=changes",
    });
    expect(keyAction(press("KeyT", { alt: true }), task, SHORTCUTS)).toEqual({
      go: "/tasks/s1/terminal?panel=files",
    });
    expect(keyAction(press("KeyC", { alt: true }), inbox, SHORTCUTS)).toBeUndefined();
  });

  it("needs exactly the modifiers of the shortcut", () => {
    expect(keyAction(press("KeyJ"), inbox, SHORTCUTS)).toBeUndefined();
    expect(keyAction(press("KeyJ", { alt: true, ctrl: true }), inbox, SHORTCUTS)).toBeUndefined();
    expect(keyAction(press("KeyJ", { ctrl: true, shift: true }), inbox, SHORTCUTS)).toBeUndefined();
  });

  it("follows a changed key, Shift included, and frees the old one", () => {
    const changed = shortcutsWith({ new: { code: "Digit7", ctrl: true, alt: true, shift: true } });
    const keys = press("Digit7", { ctrl: true, alt: true, shift: true });
    expect(keyAction(keys, inbox, changed)).toEqual({ go: "/new" });
    expect(keyAction({ ...keys, shiftKey: false }, inbox, changed)).toBeUndefined();
    expect(keyAction(press("KeyJ", { ctrl: true }), inbox, changed)).toBeUndefined();
    expect(keyAction(press("KeyK", { ctrl: true }), inbox, changed)).toEqual({ go: "/search" });
  });
});

describe("presses that are never a shortcut", () => {
  it("leaves a save press alone, whatever key prints S, imported keys included", () => {
    const dvorak = shortcutsWith(readChanges({ new: { code: "Semicolon", ctrl: true } }));
    expect(keyAction(savePress("Semicolon", "s"), inbox, dvorak)).toBeUndefined();
    expect(keyAction(savePress("Semicolon", ";"), inbox, dvorak)).toEqual({ go: "/new" });
  });

  it("leaves AltGr alone: it types a character", () => {
    const changed = shortcutsWith({ new: { code: "KeyQ", ctrl: true, alt: true } });
    expect(keyAction(altGr("KeyQ"), inbox, changed, false)).toBeUndefined();
    expect(keyAction(altGr("KeyQ"), inbox, changed, true)).toEqual({ go: "/new" });
    const plain = { ...altGr("KeyQ"), getModifierState: () => false };
    expect(keyAction(plain, inbox, changed, false)).toEqual({ go: "/new" });
  });
});

describe("the shortcut table", () => {
  it("has one entry per key, each written in the tooltips' words", () => {
    const keys = SHORTCUTS.map((one) => keysOf(one));
    expect(new Set(keys).size).toBe(keys.length);
    expect(keysFor("search", SHORTCUTS)).toBe("CTRL K");
    expect(keysFor("new", SHORTCUTS)).toBe("CTRL J");
    expect(keysFor("terminal", SHORTCUTS)).toBe("ALT T");
  });

  it("is written with the Mac's own signs on a Mac, where Option is the Alt key", () => {
    expect(keysOf(byId("search"), true)).toBe("⌘ K");
    expect(keysOf(byId("home"), true)).toBe("⌥ H");
    expect(keysOf({ code: "KeyP", ctrl: true, alt: true, shift: true }, true)).toBe("⌘ ⌥ ⇧ P");
    expect(sendKeys(true)).toBe("⌘ ENTER");
    expect(sendKeys(false)).toBe("CTRL ENTER");
    // Option E types a dead key on a Mac: the press is known by its place, not by its letter.
    const option = { ...press("KeyE", { alt: true }), key: "Dead" };
    expect(keyAction(option, inbox, SHORTCUTS)).toEqual({ toggle: "left" });
  });

  it("is what the handler runs: every entry fires from its own keys", () => {
    for (const shortcut of SHORTCUTS) {
      const event = press(shortcut.code, { alt: shortcut.alt, ctrl: shortcut.ctrl });
      expect(keyAction(event, task, SHORTCUTS)).toEqual(shortcut.run(task));
    }
  });
});

describe("how keys are written", () => {
  it.each([
    ["Digit1", "CTRL SHIFT 1", "Control+Shift+1"],
    ["Numpad1", "CTRL SHIFT NUM1", "Control+Shift+1"],
    ["NumpadAdd", "CTRL SHIFT NUM+", "Control+Shift+Plus"],
    ["ArrowUp", "CTRL SHIFT ↑", "Control+Shift+ArrowUp"],
    ["ArrowLeft", "CTRL SHIFT ←", "Control+Shift+ArrowLeft"],
    ["Comma", "CTRL SHIFT ,", "Control+Shift+,"],
    ["Slash", "CTRL SHIFT /", "Control+Shift+/"],
    ["BracketLeft", "CTRL SHIFT [", "Control+Shift+["],
    ["Backquote", "CTRL SHIFT `", "Control+Shift+`"],
    ["Space", "CTRL SHIFT SPACE", "Control+Shift+Space"],
    ["PageDown", "CTRL SHIFT PAGEDOWN", "Control+Shift+PageDown"],
    ["F5", "CTRL SHIFT F5", "Control+Shift+F5"],
    ["KeyP", "CTRL SHIFT P", "Control+Shift+P"],
  ])("writes %s as %s, and as %s for a screen reader", (code, label, aria) => {
    const keys = keysOf({ code, ctrl: true, shift: true }, false);
    expect(keys).toBe(label);
    expect(ariaKeys(keys)).toBe(aria);
  });

  it("names the Mac's signs for a screen reader", () => {
    expect(ariaKeys(keysOf({ code: "KeyP", ctrl: true, alt: true, shift: true }, true))).toBe(
      "Meta+Alt+Shift+P",
    );
  });
});

describe("reading a press", () => {
  it("keeps the key and its modifiers, ⌘ and Ctrl being one", () => {
    expect(comboOf(press("KeyP", { meta: true }))).toEqual({ code: "KeyP", ctrl: true });
    expect(comboOf(press("KeyP", { alt: true, shift: true }))).toEqual({
      code: "KeyP",
      alt: true,
      shift: true,
    });
  });

  it("knows a modifier pressed alone", () => {
    for (const code of ["ControlLeft", "MetaRight", "AltLeft", "ShiftRight", "CapsLock", "Fn", ""])
      expect(isModifierPress({ code })).toBe(true);
    expect(isModifierPress({ code: "KeyP" })).toBe(false);
  });
});

describe("keys that are refused", () => {
  it("refuses keys without Ctrl or Alt", () => {
    expect(refusalOf("new", { code: "KeyP" }, SHORTCUTS)).toContain("CTRL or ALT");
    expect(refusalOf("new", { code: "KeyP", shift: true }, SHORTCUTS)).toContain("CTRL or ALT");
  });

  it("refuses the keys of another shortcut, and names it", () => {
    expect(refusalOf("new", { code: "KeyK", ctrl: true }, SHORTCUTS)).toBe(
      "CTRL K is already used by Search.",
    );
    const moved = shortcutsWith({ search: { code: "KeyP", ctrl: true } });
    expect(refusalOf("new", { code: "KeyK", ctrl: true }, moved)).toBeUndefined();
    expect(refusalOf("new", { code: "KeyP", ctrl: true }, moved)).toContain("Search");
  });

  it("refuses the keys that save and send, but not CTRL SHIFT S", () => {
    expect(refusalOf("new", { code: "KeyS", ctrl: true }, SHORTCUTS)).toContain("saves");
    expect(refusalOf("new", { code: "Enter", ctrl: true }, SHORTCUTS)).toContain("sends");
    // The message box sends with any Enter pressed with Ctrl.
    expect(refusalOf("new", { code: "Enter", ctrl: true, shift: true }, SHORTCUTS)).toContain(
      "sends",
    );
    expect(refusalOf("new", { code: "NumpadEnter", ctrl: true }, SHORTCUTS)).toContain("sends");
    expect(refusalOf("new", { code: "KeyS", ctrl: true, shift: true }, SHORTCUTS)).toBeUndefined();
  });

  it("refuses a key it cannot name", () => {
    expect(refusalOf("new", { code: "MediaPlayPause", ctrl: true }, SHORTCUTS)).toContain("key");
    expect(refusalOf("new", { code: "F12", ctrl: true }, SHORTCUTS)).toBeUndefined();
    expect(keysOf({ code: "constructor", ctrl: true }, false)).toBe("CTRL constructor");
    expect(ariaKeys("CTRL constructor")).toBe("Control+constructor");
  });

  it("takes a shortcut's own keys again", () => {
    expect(refusalOf("new", { code: "KeyJ", ctrl: true }, SHORTCUTS)).toBeUndefined();
  });
});

describe("reading stored changes", () => {
  const distinct = (stored: unknown) => {
    const keys = shortcutsWith(readChanges(stored)).map((one) => keysOf(one));
    expect(new Set(keys).size).toBe(SHORTCUTS.length);
  };

  it("keeps what is well formed", () => {
    const stored = { new: { code: "KeyP", ctrl: true, shift: true } };
    expect(readChanges(stored)).toEqual(stored);
  });

  it.each([
    ["not an object", ["x"]],
    ["nothing", null],
    ["an unknown action", { nope: { code: "KeyP", ctrl: true } }],
    ["no key", { new: { ctrl: true } }],
    ["a key that is not text", { new: { code: 7, ctrl: true } }],
    ["a key with a strange name", { new: { code: "Key P\n", ctrl: true } }],
    ["a key by its letter alone", { new: { code: "K", ctrl: true } }],
    ["the name of an object's own property", { new: { code: "constructor", ctrl: true } }],
    ["a key that Calin cannot name", { new: { code: "MediaPlayPause", ctrl: true } }],
    ["a modifier as the key", { new: { code: "ShiftLeft", ctrl: true } }],
    ["a modifier that is not yes or no", { new: { code: "KeyP", ctrl: "yes" } }],
    ["no modifier", { new: { code: "KeyP" } }],
    ["the save keys", { new: { code: "KeyS", ctrl: true } }],
    ["the default keys", { new: { code: "KeyJ", ctrl: true } }],
    ["the keys of another shortcut", { new: { code: "KeyK", ctrl: true } }],
  ])("drops %s", (_name, stored) => {
    expect(readChanges(stored)).toEqual({});
  });

  it("keeps two shortcuts that swapped their keys", () => {
    const swapped = { search: { code: "KeyJ", ctrl: true }, new: { code: "KeyK", ctrl: true } };
    expect(readChanges(swapped)).toEqual(swapped);
    distinct(swapped);
  });

  it("never leaves two actions on one key", () => {
    const same = { code: "KeyP", ctrl: true };
    expect(readChanges({ search: same, new: same })).toEqual({ search: same });
    // Search's own change is bad, so it goes back to CTRL K, which New task then cannot have,
    // which gives CTRL J back to New task, which Home terminal then cannot have.
    const chain = {
      search: { code: "KeyS", ctrl: true },
      new: { code: "KeyK", ctrl: true },
      home: { code: "KeyJ", ctrl: true },
    };
    expect(readChanges(chain)).toEqual({});
    distinct({ search: same, new: same });
    distinct(chain);
  });
});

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
    expect(keyAction(event, inbox, SHORTCUTS)).toEqual({ go: "/search" });
  });

  it("never lets a plain key fire in a field, and lets it fire outside one", () => {
    const plain: Shortcut = {
      id: "search",
      action: "Plain",
      code: "Slash",
      run: () => ({ go: "/search" }),
    };
    expect(keyAction({ ...press("Slash"), target: field("input") }, inbox, [plain])).toBe(
      undefined,
    );
    expect(keyAction({ ...press("Slash"), target: field("div") }, inbox, [plain])).toEqual({
      go: "/search",
    });
  });
});
