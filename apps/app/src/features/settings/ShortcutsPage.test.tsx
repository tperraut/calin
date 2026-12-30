import { makeSession } from "@calin/client/testing/fixtures";
import { flush } from "solid-js";
import { describe, expect, it, vi } from "vite-plus/test";
import { UI_KEY } from "../../app/ui";
import { mountApp, PHONE, until } from "../../test/app";
import { find, settle, unmountAll } from "../../test/render";

type Modifiers = Partial<Pick<KeyboardEvent, "ctrlKey" | "metaKey" | "altKey" | "shiftKey">>;

const press = async (
  target: EventTarget,
  code: string,
  init: Modifiers & KeyboardEventInit = {},
) => {
  const event = new KeyboardEvent("keydown", { code, bubbles: true, cancelable: true, ...init });
  target.dispatchEvent(event);
  flush();
  await settle();
  return event;
};
const open = async (width?: number) => {
  const app = await mountApp("/settings/shortcuts", { width });
  await until(() => app.host.querySelector('[role="table"]') !== null);
  return app;
};
const row = (host: HTMLElement, action: string): HTMLElement => {
  const found = [...host.querySelectorAll<HTMLElement>('[role="row"]')].find((one) =>
    one.textContent?.includes(action),
  );
  if (found === undefined) throw new Error(`no row ${action}`);
  return found;
};
const keysButton = (host: HTMLElement, action: string) =>
  find<HTMLButtonElement>(row(host, action), "button.font-code");
const resetButton = (host: HTMLElement, action: string) =>
  [...row(host, action).querySelectorAll("button")].find((one) => one.textContent === "Reset");
const record = async (host: HTMLElement, action: string) => {
  keysButton(host, action).click();
  flush();
  await settle();
  return keysButton(host, action);
};
const storedChanges = () => JSON.parse(localStorage.getItem(UI_KEY) ?? "{}").shortcuts;

describe("changing a shortcut", () => {
  it("records the next keys, saves them at once, and every place follows without a reload", async () => {
    const { host } = await open();
    const button = await record(host, "New task");
    expect(document.activeElement).toBe(button);
    expect(button.textContent).toContain("Press");
    const event = await press(button, "KeyP", { ctrlKey: true, shiftKey: true });
    expect(event.defaultPrevented).toBe(true);
    expect(keysButton(host, "New task")).toBe(button);
    expect(button.textContent).toBe("CTRL SHIFT P");
    expect(storedChanges()).toEqual({ new: { code: "KeyP", ctrl: true, shift: true } });
    expect(find(host, 'a[aria-label="New task"]').getAttribute("aria-keyshortcuts")).toBe(
      "Control+Shift+P",
    );

    await press(document, "KeyJ", { ctrlKey: true });
    expect(location.pathname).toBe("/settings/shortcuts");
    await press(document, "KeyP", { ctrlKey: true, shiftKey: true });
    await until(() => location.pathname === "/new");
  });

  it("does not run the new keys while they are held, nor lets the browser have them", async () => {
    const { host } = await open();
    const button = await record(host, "New task");
    await press(button, "KeyP", { ctrlKey: true });
    const held = await press(button, "KeyP", { ctrlKey: true, repeat: true });
    expect(held.defaultPrevented).toBe(true);
    expect(location.pathname).toBe("/settings/shortcuts");
    // Changes does nothing outside a task, so only the button can stop its repeats.
    const changes = await record(host, "Changes");
    await press(changes, "KeyG", { ctrlKey: true });
    const repeat = await press(changes, "KeyG", { ctrlKey: true, repeat: true });
    expect(repeat.defaultPrevented).toBe(true);
    expect((await press(changes, "KeyB", { ctrlKey: true })).defaultPrevented).toBe(false);
  });

  it("refuses the keys that save on a Dvorak keyboard", async () => {
    const { host } = await open();
    const button = await record(host, "New task");
    await press(button, "Semicolon", { key: "s", ctrlKey: true });
    expect(find(row(host, "New task"), '[role="alert"]').textContent).toContain("saves");
    expect(storedChanges()).toBeUndefined();
  });

  it("does not record what AltGr types", async () => {
    const { host } = await open();
    const button = await record(host, "New task");
    vi.spyOn(KeyboardEvent.prototype, "getModifierState").mockImplementation(
      (key) => key === "AltGraph",
    );
    await press(button, "KeyQ", { key: "@", ctrlKey: true, altKey: true });
    expect(button.textContent).toContain("Press");
    expect(storedChanges()).toBeUndefined();
  });

  it("forgets a refusal once the shortcuts change", async () => {
    const { host } = await open();
    await press(await record(host, "New task"), "KeyX", { altKey: true });
    await press(await record(host, "Search"), "KeyJ", { ctrlKey: true });
    resetButton(host, "New task")?.click();
    flush();
    expect(row(host, "New task").querySelector('[role="alert"]')).not.toBeNull();
    resetButton(host, "Search")?.click();
    flush();
    expect(row(host, "New task").querySelector('[role="alert"]')).toBeNull();
  });

  it("is still there after a reload, in the search page too", async () => {
    const first = await open();
    await press(await record(first.host, "New task"), "KeyP", { altKey: true });
    unmountAll();
    const { host } = await mountApp("/search");
    await until(() => host.querySelector('[role="option"]') !== null);
    const result = [...host.querySelectorAll('[role="option"]')].find((one) =>
      one.textContent?.includes("New task"),
    );
    expect(result?.textContent).toContain("ALT P");
  });

  it("changes a task tool's tooltip and key", async () => {
    const { host, data } = await mountApp("/tasks/s1/flow", { sessions: [makeSession("s1", 1)] });
    const tab = () => find(host, '[aria-label="Task tools"] a[href*="/changes"]');
    await until(() => host.querySelector('[aria-label="Task tools"]') !== null);
    data.ui.setShortcut("changes", { code: "KeyG", alt: true });
    flush();
    tab().dispatchEvent(new PointerEvent("pointerover", { bubbles: true, pointerType: "mouse" }));
    flush();
    expect(find(document, '[role="tooltip"]').textContent).toBe("Changes · ALT G");
    await press(document, "KeyG", { altKey: true });
    await until(() => location.pathname === "/tasks/s1/changes");
  });

  it("does not run the app's shortcuts while it records", async () => {
    const { host } = await open();
    const button = await record(host, "New task");
    await press(button, "KeyK", { ctrlKey: true });
    await press(button, "KeyE", { altKey: true });
    expect(location.pathname).toBe("/settings/shortcuts");
    expect(host.querySelector("header")).not.toBeNull();
    expect(JSON.parse(localStorage.getItem(UI_KEY) ?? "{}").hidden?.left ?? false).toBe(false);
  });

  it("keeps recording when a modifier is pressed alone, or a key repeats", async () => {
    const { host } = await open();
    const button = await record(host, "New task");
    await press(button, "Enter", { repeat: true });
    await press(button, "ControlLeft", { ctrlKey: true });
    await press(button, "ShiftLeft", { ctrlKey: true, shiftKey: true });
    expect(button.textContent).toContain("Press");
    expect(host.querySelector('[role="alert"]')).toBeNull();
    await press(button, "Digit7", { ctrlKey: true });
    expect(button.textContent).toBe("CTRL 7");
  });

  it.each([
    ["without Ctrl or Alt", "KeyP", {}, "CTRL or ALT"],
    ["of another shortcut", "KeyK", { ctrlKey: true }, "already used by Search"],
    ["that save", "KeyS", { metaKey: true }, "saves"],
    ["that send", "Enter", { ctrlKey: true }, "sends"],
  ])("refuses keys %s, says why, and waits for others", async (_name, code, init, why) => {
    const { host } = await open();
    const button = await record(host, "New task");
    await press(button, code, init);
    expect(find(row(host, "New task"), '[role="alert"]').textContent).toContain(why);
    expect(storedChanges()).toBeUndefined();
    await press(button, "KeyP", { altKey: true });
    expect(button.textContent).toBe("ALT P");
    expect(host.querySelector('[role="alert"]')).toBeNull();
  });

  it("cancels on Escape and when the focus leaves, Tab included", async () => {
    const { host } = await open();
    const button = await record(host, "New task");
    await press(button, "Escape", { key: "Escape" });
    expect(button.textContent).toBe("CTRL J");
    await record(host, "New task");
    const tab = await press(button, "Tab");
    expect(tab.defaultPrevented).toBe(false);
    button.blur();
    flush();
    expect(button.textContent).toBe("CTRL J");
    await press(button, "KeyP", { altKey: true });
    expect(button.textContent).toBe("CTRL J");
  });

  it("resets a changed row, and only a changed row has the button", async () => {
    const { host } = await open();
    expect(resetButton(host, "New task")).toBeUndefined();
    await press(await record(host, "New task"), "KeyP", { altKey: true });
    expect(resetButton(host, "Search")).toBeUndefined();
    expect(resetButton(host, "New task")?.getAttribute("aria-label")).toBe("Reset New task");
    resetButton(host, "New task")?.click();
    flush();
    expect(keysButton(host, "New task").textContent).toBe("CTRL J");
    expect(resetButton(host, "New task")).toBeUndefined();
    expect(document.activeElement).toBe(keysButton(host, "New task"));
    expect(storedChanges()).toEqual({});
  });

  it("does not reset to keys that another shortcut has taken since", async () => {
    const { host } = await open();
    await press(await record(host, "New task"), "KeyP", { altKey: true });
    await press(await record(host, "Search"), "KeyJ", { ctrlKey: true });
    resetButton(host, "New task")?.click();
    flush();
    expect(find(row(host, "New task"), '[role="alert"]').textContent).toContain(
      "already used by Search",
    );
    expect(keysButton(host, "New task").textContent).toBe("ALT P");
  });

  it("works on a phone", async () => {
    const { host } = await open(PHONE);
    await press(await record(host, "New task"), "KeyP", { altKey: true });
    expect(keysButton(host, "New task").textContent).toBe("ALT P");
    expect(resetButton(host, "New task")).toBeDefined();
  });

  it("no longer says that keys cannot be changed", async () => {
    const { host } = await open();
    const text = find(host, "main").textContent;
    expect(text).not.toContain("not available yet");
    expect(text).toContain("kept in this browser");
  });
});
