import { flush } from "solid-js";
import { afterEach, beforeEach, describe, expect, it, vi } from "vite-plus/test";
import { find, mount } from "../test/render";
import { LONG_PRESS_MS, LONG_PRESS_SHOWN_MS, Tooltip } from "./Tooltip";

const tooltip = () => document.querySelector('[role="tooltip"]');
const pointer = (type: string, pointerType: string) =>
  new PointerEvent(type, { bubbles: true, pointerType, clientX: 10, clientY: 10 });

describe("Tooltip", () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());

  function setup() {
    const onClick = vi.fn();
    const host = mount(() => (
      <Tooltip text="New task · ALT N">
        <button type="button" onClick={onClick}>
          +
        </button>
      </Tooltip>
    ));
    return { button: find(host, "button"), onClick };
  }

  it("shows on mouse hover and hides when the pointer leaves", () => {
    const { button } = setup();
    button.dispatchEvent(pointer("pointerover", "mouse"));
    flush();
    expect(tooltip()?.textContent).toBe("New task · ALT N");
    // A long text wraps at a width instead of one line that runs off the screen.
    expect(tooltip()?.className).toContain("desk:max-w-96");
    expect(tooltip()?.className).not.toContain("whitespace-nowrap");
    button.dispatchEvent(pointer("pointerout", "mouse"));
    flush();
    expect(tooltip()).toBeNull();
  });

  it("shows on keyboard focus", () => {
    const { button } = setup();
    button.focus();
    flush();
    expect(tooltip()).not.toBeNull();
    button.blur();
    flush();
    expect(tooltip()).toBeNull();
  });

  it("shows on a long press and swallows the click that follows", () => {
    const { button, onClick } = setup();
    button.dispatchEvent(pointer("pointerdown", "touch"));
    vi.advanceTimersByTime(LONG_PRESS_MS);
    flush();
    expect(tooltip()).not.toBeNull();
    button.dispatchEvent(pointer("pointerup", "touch"));
    button.click();
    expect(onClick).not.toHaveBeenCalled();
    vi.advanceTimersByTime(LONG_PRESS_SHOWN_MS);
    flush();
    expect(tooltip()).toBeNull();
  });

  it("lets a short tap act and shows nothing", () => {
    const { button, onClick } = setup();
    button.dispatchEvent(pointer("pointerdown", "touch"));
    vi.advanceTimersByTime(LONG_PRESS_MS / 2);
    button.dispatchEvent(pointer("pointerup", "touch"));
    button.click();
    vi.advanceTimersByTime(LONG_PRESS_MS);
    flush();
    expect(onClick).toHaveBeenCalledTimes(1);
    expect(tooltip()).toBeNull();
  });

  it("ignores the hover a finger sends", () => {
    const { button } = setup();
    button.dispatchEvent(pointer("pointerover", "touch"));
    flush();
    expect(tooltip()).toBeNull();
  });
});
