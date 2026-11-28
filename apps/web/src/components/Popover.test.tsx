import { afterEach, describe, expect, it } from "vite-plus/test";
import { click, find, mount, unmountAll } from "../test/render";
import { placement, Popover } from "./Popover";

afterEach(unmountAll);

function setup() {
  const host = mount(() => (
    <Popover label="Workflow" trigger={<span>Quick</span>} triggerClass="pill">
      {(close) => (
        <div>
          <button type="button" data-part="first">
            One
          </button>
          <button type="button" data-part="done" onClick={close}>
            Done
          </button>
        </div>
      )}
    </Popover>
  ));
  const trigger = find<HTMLButtonElement>(host, "button.pill");
  const dialog = () => host.querySelector("dialog");
  return { host, trigger, dialog };
}

describe("Popover", () => {
  it("is a button that says it opens a dialog, closed at first", () => {
    const { trigger, dialog } = setup();
    expect(trigger.getAttribute("aria-haspopup")).toBe("dialog");
    expect(trigger.getAttribute("aria-expanded")).toBe("false");
    expect(trigger.textContent).toContain("Quick");
    expect(dialog()?.open ?? false).toBe(false);
  });

  it("opens a dialog named after it, with the focus inside", async () => {
    const { trigger, dialog } = setup();
    await click(trigger);
    expect(dialog()?.open).toBe(true);
    expect(dialog()?.getAttribute("aria-label")).toBe("Workflow");
    expect(trigger.getAttribute("aria-expanded")).toBe("true");
    expect(dialog()?.contains(document.activeElement)).toBe(true);
  });

  it("closes on Escape and gives the focus back to its button", async () => {
    const { trigger, dialog } = setup();
    await click(trigger);
    dialog()?.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    await Promise.resolve();
    expect(dialog()?.open ?? false).toBe(false);
    expect(document.activeElement).toBe(trigger);
  });

  it("closes when its content says it is done", async () => {
    const { host, trigger, dialog } = setup();
    await click(trigger);
    await click(find(host, '[data-part="done"]'));
    expect(dialog()?.open ?? false).toBe(false);
    expect(document.activeElement).toBe(trigger);
  });

  it("keeps Tab inside while open", async () => {
    const { host, trigger } = setup();
    await click(trigger);
    const done = find<HTMLButtonElement>(host, '[data-part="done"]');
    done.focus();
    const tab = new KeyboardEvent("keydown", { key: "Tab", bubbles: true, cancelable: true });
    done.dispatchEvent(tab);
    expect(tab.defaultPrevented).toBe(true);
    // Round to the dialog's own first control: its Close button.
    expect(document.activeElement).toBe(find(host, 'dialog button[aria-label="Close"]'));
  });

  it("starts with the focus on the content's first control, and has a Close button", async () => {
    const { host, trigger, dialog } = setup();
    await click(trigger);
    expect(document.activeElement).toBe(find(host, '[data-part="first"]'));
    await click(find(host, 'dialog button[aria-label="Close"]'));
    expect(dialog()?.open ?? false).toBe(false);
    expect(document.activeElement).toBe(trigger);
  });
});

describe("placement", () => {
  const button = { top: 100, left: 50, bottom: 130, width: 80, height: 30 };
  const window = { width: 1000, height: 800 };

  it("goes under its button, left edges aligned", () => {
    expect(placement(button, { width: 200, height: 100 }, window)).toEqual({ top: 134, left: 50 });
  });

  it("stays inside the window on the right", () => {
    const right = { ...button, left: 900 };
    expect(placement(right, { width: 200, height: 100 }, window).left).toBe(792);
  });

  it("goes above its button when there is no room under it", () => {
    const low = { ...button, top: 700, bottom: 730 };
    expect(placement(low, { width: 200, height: 150 }, window).top).toBe(546);
  });
});
