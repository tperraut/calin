import { flush } from "solid-js";
import { afterEach, describe, expect, it, vi } from "vite-plus/test";
import { click, find, mount, PHONE, setViewportWidth, unmountAll } from "../test/render";
import { placement, Popover, PREVIEW_DELAY_MS, PREVIEW_LEAVE_MS } from "./Popover";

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

/** A popover that also previews, with a control inside and one outside it. */
function setupPreview() {
  const onOpen = vi.fn();
  const host = mount(() => (
    <div>
      <Popover
        label="Pull requests"
        trigger={<span>5</span>}
        triggerClass="chip"
        preview
        onOpen={onOpen}
      >
        {() => (
          <a href="/work/api/pull/1" data-part="entry">
            One
          </a>
        )}
      </Popover>
      <button type="button" data-part="elsewhere">
        Elsewhere
      </button>
    </div>
  ));
  const trigger = find<HTMLButtonElement>(host, "button.chip");
  const dialog = () => find<HTMLDialogElement>(host, "dialog");
  const elsewhere = find<HTMLButtonElement>(host, '[data-part="elsewhere"]');
  return { host, trigger, dialog, elsewhere, onOpen };
}

const pointer = (target: Element, type: "pointerenter" | "pointerleave" | "pointerdown") => {
  target.dispatchEvent(
    new PointerEvent(type, { pointerType: "mouse", bubbles: type === "pointerdown" }),
  );
  flush();
};

const escape = (target: Element) => {
  target.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
  flush();
};

describe("Popover preview", () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  it("opens after the pointer rests on its button, without taking the focus", () => {
    vi.useFakeTimers();
    const { trigger, dialog, elsewhere, onOpen } = setupPreview();
    elsewhere.focus();
    pointer(trigger, "pointerenter");
    vi.advanceTimersByTime(PREVIEW_DELAY_MS - 1);
    flush();
    expect(dialog().open).toBe(false);
    vi.advanceTimersByTime(1);
    flush();
    expect(dialog().open).toBe(true);
    expect(trigger.getAttribute("aria-expanded")).toBe("true");
    expect(document.activeElement).toBe(elsewhere);
    expect(onOpen).toHaveBeenCalledTimes(1);
  });

  it("does not open when the pointer only passes over", () => {
    vi.useFakeTimers();
    const { trigger, dialog } = setupPreview();
    pointer(trigger, "pointerenter");
    pointer(trigger, "pointerleave");
    vi.advanceTimersByTime(PREVIEW_DELAY_MS * 2);
    flush();
    expect(dialog().open).toBe(false);
  });

  it("stays open while the pointer goes over to it, and closes once it leaves both", () => {
    vi.useFakeTimers();
    const { trigger, dialog } = setupPreview();
    pointer(trigger, "pointerenter");
    vi.advanceTimersByTime(PREVIEW_DELAY_MS);
    flush();
    pointer(trigger, "pointerleave");
    pointer(dialog(), "pointerenter");
    vi.advanceTimersByTime(PREVIEW_LEAVE_MS * 2);
    flush();
    expect(dialog().open).toBe(true);
    pointer(dialog(), "pointerleave");
    vi.advanceTimersByTime(PREVIEW_LEAVE_MS);
    flush();
    expect(dialog().open).toBe(false);
  });

  it("opens when the keyboard reaches its button, and Escape closes it with the focus kept", () => {
    const { trigger, dialog } = setupPreview();
    trigger.focus();
    flush();
    expect(dialog().open).toBe(true);
    expect(document.activeElement).toBe(trigger);
    escape(trigger);
    expect(dialog().open).toBe(false);
    expect(document.activeElement).toBe(trigger);
  });

  it("lets Tab go on into it, and Escape from inside gives the focus back to the button", async () => {
    const { host, trigger, dialog } = setupPreview();
    trigger.focus();
    flush();
    const entry = find<HTMLAnchorElement>(host, '[data-part="entry"]');
    entry.focus();
    flush();
    expect(dialog().open).toBe(true);
    escape(entry);
    await Promise.resolve();
    expect(dialog().open).toBe(false);
    expect(document.activeElement).toBe(trigger);
    // Focus given back is not the keyboard reaching the button: it stays closed.
    expect(dialog().open).toBe(false);
  });

  it("closes when the focus or a click goes elsewhere", () => {
    const { trigger, dialog, elsewhere } = setupPreview();
    trigger.focus();
    flush();
    elsewhere.focus();
    flush();
    expect(dialog().open).toBe(false);
    trigger.focus();
    flush();
    expect(dialog().open).toBe(true);
    pointer(document.body, "pointerdown");
    expect(dialog().open).toBe(false);
  });

  it("does not preview when the button is pressed, and a click opens it as the modal one", async () => {
    const { host, trigger, dialog } = setupPreview();
    pointer(trigger, "pointerdown");
    trigger.focus();
    flush();
    expect(dialog().open).toBe(false);
    await click(trigger);
    expect(dialog().open).toBe(true);
    expect(document.activeElement).toBe(find(host, '[data-part="entry"]'));
  });

  it("becomes the modal one when its preview is clicked", async () => {
    const { trigger, dialog, onOpen } = setupPreview();
    trigger.focus();
    flush();
    await click(trigger);
    await new Promise((done) => setTimeout(done, 0));
    flush();
    expect(dialog().open).toBe(true);
    expect(dialog().contains(document.activeElement)).toBe(true);
    expect(onOpen).toHaveBeenCalledTimes(1);
  });

  it("only opens on a click on a phone", async () => {
    setViewportWidth(PHONE);
    const { trigger, dialog } = setupPreview();
    trigger.focus();
    flush();
    expect(dialog().open).toBe(false);
    await click(trigger);
    expect(dialog().open).toBe(true);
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
