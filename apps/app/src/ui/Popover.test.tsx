import { createSignal, flush } from "solid-js";
import { describe, expect, it } from "vite-plus/test";
import { mount } from "../test/render";
import { Dialog } from "./Dialog";
import { Popover } from "./Popover";

const card = () => document.querySelector<HTMLElement>('[role="dialog"]');

describe("Popover", () => {
  function setup() {
    const anchor = document.createElement("button");
    document.body.append(anchor);
    const [open, setOpen] = createSignal(true);
    mount(() => (
      <Popover
        open={open()}
        anchor={anchor}
        placement="right"
        label="Task details"
        onClose={() => setOpen(false)}
      >
        <p>details</p>
      </Popover>
    ));
    return { anchor, open };
  }

  it("shows its card next to the anchor", () => {
    setup();
    expect(card()?.getAttribute("aria-label")).toBe("Task details");
    expect(card()?.textContent).toBe("details");
  });

  it("closes on Escape", () => {
    const { open } = setup();
    document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" }));
    flush();
    expect(open()).toBe(false);
    expect(card()).toBeNull();
  });

  it("closes on a press outside, not on one inside", () => {
    const { open } = setup();
    card()?.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true }));
    flush();
    expect(open()).toBe(true);
    document.body.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true }));
    flush();
    expect(open()).toBe(false);
  });
});

describe("Dialog", () => {
  function setup() {
    const [open, setOpen] = createSignal(true);
    mount(() => (
      <Dialog open={open()} label="Archive this task?" onClose={() => setOpen(false)}>
        <button type="button">Archive</button>
      </Dialog>
    ));
    return { open };
  }

  it("is modal, named, and takes the focus", () => {
    setup();
    expect(card()?.getAttribute("aria-modal")).toBe("true");
    expect(card()?.getAttribute("aria-label")).toBe("Archive this task?");
    expect(document.activeElement?.textContent).toBe("Archive");
  });

  it("closes on Escape", () => {
    const { open } = setup();
    document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" }));
    flush();
    expect(open()).toBe(false);
  });

  it("closes on a press on the dimmed page, not on the card", () => {
    const { open } = setup();
    card()?.click();
    flush();
    expect(open()).toBe(true);
    card()?.parentElement?.click();
    flush();
    expect(open()).toBe(false);
  });
});
