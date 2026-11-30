import { flush } from "solid-js";
import { afterEach, describe, expect, it, vi } from "vite-plus/test";
import {
  binding,
  dispatchKey,
  handled,
  isCommandKey,
  onCommand,
  rebind,
  resetAllBindings,
  resetBinding,
  runCommand,
  titleWithKey,
} from "./shortcuts";

afterEach(() => {
  resetAllBindings();
  flush();
});

function keydown(target: Element, init: KeyboardEventInit): KeyboardEvent {
  const event = new KeyboardEvent("keydown", { bubbles: true, cancelable: true, ...init });
  Object.defineProperty(event, "target", { value: target });
  dispatchKey(event);
  return event;
}

describe("the shortcut dispatcher", () => {
  it("runs the newest handler of the command bound to the chord, where it may fire", () => {
    const older = vi.fn();
    const newer = vi.fn();
    const undoOlder = onCommand("palette", older);
    const undoNewer = onCommand("palette", newer);
    const page = document.body;
    const event = keydown(page, { key: "k", code: "KeyK", ctrlKey: true });
    expect(event.defaultPrevented).toBe(true);
    expect([older.mock.calls.length, newer.mock.calls.length]).toEqual([0, 1]);
    undoNewer();
    expect(runCommand("palette")).toBe(true);
    expect(older).toHaveBeenCalledTimes(1);
    undoOlder();
    expect(handled("palette")).toBe(false);
    expect(runCommand("palette")).toBe(false);
  });

  it("leaves bare keys to fields and the shell's keys to the terminal", () => {
    const fold = vi.fn();
    const undo = onCommand("fold-sidebar", fold);
    const terminal = document.createElement("div");
    terminal.className = "xterm";
    const inside = document.createElement("textarea");
    terminal.append(inside);
    const ctrlB = { key: "b", code: "KeyB", ctrlKey: true };
    expect(keydown(inside, ctrlB).defaultPrevented).toBe(false);
    expect(fold).not.toHaveBeenCalled();
    keydown(document.createElement("textarea"), ctrlB);
    expect(fold).toHaveBeenCalledTimes(1);
    undo();
  });

  it("follows a rebinding, which is kept, and can be reset", () => {
    const run = vi.fn();
    const undo = onCommand("new-session", run);
    rebind("new-session", "Alt+J");
    flush();
    expect(binding("new-session")).toBe("Alt+J");
    expect(localStorage.getItem("calin.shortcuts.v1")).toContain("Alt+J");
    keydown(document.body, { key: "n", code: "KeyN", altKey: true });
    expect(run).not.toHaveBeenCalled();
    keydown(document.body, { key: "j", code: "KeyJ", altKey: true });
    expect(run).toHaveBeenCalledTimes(1);
    expect(titleWithKey("New session", "new-session")).toBe("New session (Alt+J)");
    resetBinding("new-session");
    flush();
    expect(binding("new-session")).toBe("Alt+N");
    rebind("send", null);
    flush();
    expect(
      isCommandKey(
        {
          key: "Enter",
          code: "Enter",
          ctrlKey: true,
          metaKey: false,
          altKey: false,
          shiftKey: false,
        },
        "send",
      ),
    ).toBe(false);
    undo();
  });
});

describe("on a Mac", () => {
  it("runs an Option shortcut whatever character Option types, and labels it ⌥", () => {
    const platform = vi.spyOn(navigator, "platform", "get").mockReturnValue("MacIntel");
    const open = vi.fn();
    const undo = onCommand("open-work", open);
    // Option+W types "∑" on a US Mac keyboard.
    const event = keydown(document.body, { key: "∑", code: "KeyW", altKey: true });
    expect(open).toHaveBeenCalledTimes(1);
    expect(event.defaultPrevented).toBe(true);
    expect(titleWithKey("Open Work", "open-work")).toBe("Open Work (⌥W)");
    undo();
    platform.mockRestore();
  });
});
