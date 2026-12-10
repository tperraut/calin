import { createSignal, flush } from "solid-js";
import { describe, expect, it } from "vite-plus/test";
import { find, mount } from "../test/render";
import { Splitter } from "./Splitter";

const DEFAULT = 280;

function mountSplitter(grows: 1 | -1 = 1, axis?: "x" | "y") {
  const [width, setWidth] = createSignal(DEFAULT);
  const host = mount(() => (
    <Splitter
      label="Left panel"
      value={width()}
      min={200}
      max={400}
      grows={grows}
      axis={axis}
      onChange={setWidth}
      onReset={() => setWidth(DEFAULT)}
    />
  ));
  const bar = find(host, '[role="separator"]');
  const pointer = (type: string, at: number) =>
    bar.dispatchEvent(
      new MouseEvent(type, {
        clientX: axis === "y" ? 0 : at,
        clientY: axis === "y" ? at : 0,
        button: 0,
        bubbles: true,
      }),
    );
  const key = (name: string, shiftKey = false) => {
    bar.dispatchEvent(new KeyboardEvent("keydown", { key: name, shiftKey, bubbles: true }));
    flush();
  };
  return { bar, key, pointer, width };
}

describe("Splitter", () => {
  it("is a vertical separator that reports its size", () => {
    const { bar } = mountSplitter();
    expect(bar.getAttribute("aria-orientation")).toBe("vertical");
    expect(bar.getAttribute("aria-label")).toBe("Left panel");
    expect(bar.getAttribute("aria-valuenow")).toBe("280");
    expect(bar.getAttribute("aria-valuemin")).toBe("200");
    expect(bar.getAttribute("aria-valuemax")).toBe("400");
    expect(bar.tabIndex).toBe(0);
  });

  it("follows a drag and stops at its limits", () => {
    const { bar, pointer, width } = mountSplitter();
    pointer("pointerdown", 100);
    pointer("pointermove", 140);
    flush();
    expect(width()).toBe(320);
    expect(bar.getAttribute("aria-valuenow")).toBe("320");
    pointer("pointermove", 900);
    flush();
    expect(width()).toBe(400);
    pointer("pointermove", -900);
    flush();
    expect(width()).toBe(200);
    pointer("pointerup", -900);
    pointer("pointermove", 100);
    flush();
    expect(width()).toBe(200);
  });

  it("grows the other way when it sizes what is on its right", () => {
    const { pointer, width } = mountSplitter(-1);
    pointer("pointerdown", 500);
    pointer("pointermove", 460);
    flush();
    expect(width()).toBe(320);
  });

  it("moves with the arrow keys, Shift and Home and End", () => {
    const { key, width } = mountSplitter();
    key("ArrowRight");
    expect(width()).toBe(296);
    key("ArrowLeft", true);
    expect(width()).toBe(232);
    key("End");
    expect(width()).toBe(400);
    key("Home");
    expect(width()).toBe(200);
  });

  it("goes back to the default on a double click", () => {
    const { bar, key, width } = mountSplitter();
    key("ArrowRight");
    bar.dispatchEvent(new MouseEvent("dblclick", { bubbles: true }));
    flush();
    expect(width()).toBe(DEFAULT);
  });

  describe("on the y axis", () => {
    it("is a horizontal separator with a row cursor", () => {
      const { bar } = mountSplitter(-1, "y");
      expect(bar.getAttribute("aria-orientation")).toBe("horizontal");
      expect(bar.className).toContain("cursor-row-resize");
      expect(bar.getAttribute("aria-valuenow")).toBe("280");
    });

    it("follows a vertical drag: up grows what is below the bar", () => {
      const { pointer, width } = mountSplitter(-1, "y");
      pointer("pointerdown", 500);
      pointer("pointermove", 460);
      flush();
      expect(width()).toBe(320);
      pointer("pointermove", 540);
      flush();
      expect(width()).toBe(240);
      pointer("pointermove", -900);
      flush();
      expect(width()).toBe(400);
    });

    it("moves with ArrowUp and ArrowDown, Shift, Home and End", () => {
      const { key, width } = mountSplitter(-1, "y");
      key("ArrowUp");
      expect(width()).toBe(296);
      key("ArrowDown", true);
      expect(width()).toBe(232);
      key("ArrowRight");
      expect(width()).toBe(232);
      key("End");
      expect(width()).toBe(400);
      key("Home");
      expect(width()).toBe(200);
    });

    it("goes back to the default on a double click", () => {
      const { bar, key, width } = mountSplitter(-1, "y");
      key("ArrowUp");
      bar.dispatchEvent(new MouseEvent("dblclick", { bubbles: true }));
      flush();
      expect(width()).toBe(DEFAULT);
    });
  });
});
