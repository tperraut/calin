import { describe, expect, it } from "vite-plus/test";
import {
  bindingsOf,
  chordOf,
  commandFor,
  COMMANDS,
  conflicts,
  firesIn,
  fuzzyScore,
  isChord,
  keyLabel,
  overridesFrom,
  placeOf,
  withKey,
  type KeyEventLike,
} from "./shortcuts";

const press = (key: string, code: string, change: Partial<KeyEventLike> = {}): KeyEventLike => ({
  key,
  code,
  ctrlKey: false,
  metaKey: false,
  altKey: false,
  shiftKey: false,
  ...change,
});

describe("chords", () => {
  it("are read from the physical key, with Mod for Ctrl or Cmd", () => {
    expect(chordOf(press("k", "KeyK", { ctrlKey: true }), false)).toBe("Mod+K");
    expect(chordOf(press("k", "KeyK", { metaKey: true }), true)).toBe("Mod+K");
    // Alt+N on a Mac types a symbol; the chord still names N.
    expect(chordOf(press("˜", "KeyN", { altKey: true }), true)).toBe("Alt+N");
    expect(chordOf(press("ArrowDown", "ArrowDown", { altKey: true, shiftKey: true }), false)).toBe(
      "Alt+Shift+ArrowDown",
    );
    expect(chordOf(press("1", "Digit1", { altKey: true }), false)).toBe("Alt+1");
    expect(chordOf(press("Control", "ControlLeft", { ctrlKey: true }), false)).toBeUndefined();
    expect(chordOf(press("Enter", "Enter", { ctrlKey: true, metaKey: true }), false)).toBe(
      "Mod+Meta+Enter",
    );
  });

  it("are read on a Mac with Option, whatever character Option types", () => {
    // What Safari and Chrome on macOS send for Option+P, Option+Shift+P, Option+1, Option+,.
    expect(chordOf(press("π", "KeyP", { altKey: true }), true)).toBe("Alt+P");
    expect(chordOf(press("∏", "KeyP", { altKey: true, shiftKey: true }), true)).toBe("Alt+Shift+P");
    expect(chordOf(press("¡", "Digit1", { altKey: true }), true)).toBe("Alt+1");
    expect(chordOf(press("≤", "Comma", { altKey: true }), true)).toBe("Alt+Comma");
    // Option+E and Option+N start an accent: a dead key, still named by its place.
    expect(chordOf(press("Dead", "KeyE", { altKey: true }), true)).toBe("Alt+E");
    // The defaults fire: Option+N is New session, Option+A allows.
    const defaults = bindingsOf({});
    expect(commandFor(chordOf(press("Dead", "KeyN", { altKey: true }), true) ?? "", defaults)).toBe(
      "new-session",
    );
    expect(commandFor(chordOf(press("å", "KeyA", { altKey: true }), true) ?? "", defaults)).toBe(
      "allow-permission",
    );
  });

  it("follow the layout when it prints a plain letter: the key marked A is A on AZERTY", () => {
    // AZERTY: the key marked A sits where QWERTY has Q, and digits need Shift.
    expect(chordOf(press("a", "KeyQ", { altKey: true }), false)).toBe("Alt+A");
    expect(chordOf(press("&", "Digit1", { altKey: true }), false)).toBe("Alt+1");
    expect(chordOf(press(",", "KeyM", { altKey: true }), false)).toBe("Alt+Comma");
  });

  it("are spelled as the reader knows them", () => {
    expect(keyLabel("Alt+P", true)).toBe("⌥P");
    expect(keyLabel("Alt+Shift+ArrowUp", true)).toBe("⌥⇧↑");
    expect(keyLabel("Alt+P", false)).toBe("Alt+P");
    expect(keyLabel("Mod+K", false)).toBe("Ctrl+K");
    expect(keyLabel("Mod+K", true)).toBe("⌘K");
    expect(keyLabel("Alt+Shift+ArrowDown", false)).toBe("Alt+Shift+↓");
    expect(keyLabel("Alt+Comma", true)).toBe("⌥,");
    expect(withKey("Send", "Mod+Enter", false)).toBe("Send (Ctrl+Enter)");
    expect(withKey("Send", null, false)).toBe("Send");
  });

  it("are checked when read back from storage", () => {
    expect(isChord("Mod+Alt+K")).toBe(true);
    expect(isChord("Alt+Mod+K")).toBe(false);
    expect(isChord("Mod+")).toBe(false);
    expect(isChord("Shift")).toBe(false);
    expect(
      overridesFrom({ palette: "Mod+P", send: null, nope: "Alt+X", "new-session": "x+y" }),
    ).toEqual({ palette: "Mod+P", send: null });
    expect(overridesFrom("junk")).toEqual({});
  });
});

describe("bindings", () => {
  it("are the defaults with the reader's changes, and say where they clash", () => {
    const defaults = bindingsOf({});
    expect(defaults.palette).toBe("Mod+K");
    expect(defaults["fold-sidebar"]).toBe("Mod+B");
    expect(conflicts(defaults).size).toBe(0);
    const changed = bindingsOf({ palette: "Mod+B", send: null });
    expect(changed.send).toBeNull();
    expect([...conflicts(changed)]).toEqual([["Mod+B", ["palette", "fold-sidebar"]]]);
    expect(commandFor("Mod+B", changed)).toBe("palette");
    expect(commandFor("Alt+Z", changed)).toBeUndefined();
    expect(new Set(COMMANDS.map((command) => command.id)).size).toBe(COMMANDS.length);
  });
});

describe("where a key fires", () => {
  it("never as typing, and never what the shell owns", () => {
    const field = document.createElement("textarea");
    const terminal = document.createElement("div");
    terminal.className = "xterm";
    const inTerminal = document.createElement("textarea");
    terminal.append(inTerminal);
    expect([placeOf(field), placeOf(inTerminal), placeOf(document.body), placeOf(null)]).toEqual([
      "typing",
      "terminal",
      "page",
      "page",
    ]);
    const bare = press("k", "KeyK");
    expect(firesIn("page", "K", bare)).toBe(true);
    expect(firesIn("typing", "K", bare)).toBe(false);
    const ctrlB = press("b", "KeyB", { ctrlKey: true });
    expect(firesIn("typing", "Mod+B", ctrlB)).toBe(true);
    expect(firesIn("terminal", "Mod+B", ctrlB)).toBe(false);
    expect(firesIn("terminal", "Alt+N", press("n", "KeyN", { altKey: true }))).toBe(false);
    expect(firesIn("terminal", "Mod+K", press("k", "KeyK", { metaKey: true }))).toBe(true);
    // A field keeps its own undo; the page's undo runs everywhere else.
    const ctrlZ = press("z", "KeyZ", { ctrlKey: true });
    expect(firesIn("typing", "Mod+Z", ctrlZ, true)).toBe(false);
    expect(firesIn("page", "Mod+Z", ctrlZ, true)).toBe(true);
    const altShift = press("ArrowDown", "ArrowDown", { altKey: true, shiftKey: true });
    expect(firesIn("terminal", "Alt+Shift+ArrowDown", altShift)).toBe(true);
  });
});

describe("fuzzyScore", () => {
  it("ranks a substring first, then letters in order, and refuses the rest", () => {
    const sub = fuzzyScore("set", "Open Settings") ?? 0;
    const spread = fuzzyScore("ops", "Open Settings") ?? 0;
    expect(sub).toBeGreaterThan(spread);
    expect(spread).toBeGreaterThan(0);
    expect(fuzzyScore("zz", "Open Settings")).toBeUndefined();
    expect(fuzzyScore("", "anything")).toBe(0);
  });
});
