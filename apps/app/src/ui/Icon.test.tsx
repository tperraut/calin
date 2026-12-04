import { describe, expect, it } from "vite-plus/test";
import { find, mount } from "../test/render";
import { Icon } from "./Icon";

describe("Icon", () => {
  it("is decoration unless it has a label", () => {
    const svg = find(
      mount(() => <Icon name="search" />),
      "svg",
    );
    expect(svg.getAttribute("aria-hidden")).toBe("true");
    expect(svg.getAttribute("role")).toBeNull();
    expect(svg.getAttribute("width")).toBe("16");
    expect(svg.getAttribute("fill")).toBe("currentColor");
  });

  it("is a named image with a label", () => {
    const svg = find(
      mount(() => <Icon name="done" label="Done" size={20} />),
      "svg",
    );
    expect(svg.getAttribute("role")).toBe("img");
    expect(svg.getAttribute("aria-label")).toBe("Done");
    expect(svg.getAttribute("height")).toBe("20");
  });

  it("draws a brand mark in its own colour", () => {
    const svg = find(
      mount(() => <Icon name="vscode" />),
      "svg",
    );
    expect(svg.getAttribute("viewBox")).toBe("0 0 24 24");
    expect(svg.getAttribute("fill")).toBe("#23a9f2");
  });
});
