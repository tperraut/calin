import { describe, expect, it } from "vite-plus/test";
import { find, mount } from "../test/render";
import { ProgressRing, ringColor } from "./ProgressRing";

describe("ProgressRing", () => {
  it("writes the percentage inside and names itself", () => {
    const host = mount(() => <ProgressRing value={0.124} label="5 hour limit: 12% used" />);
    expect(find(host, "svg").getAttribute("role")).toBe("img");
    expect(find(host, "svg").getAttribute("aria-label")).toBe("5 hour limit: 12% used");
    expect(find(host, "text").textContent).toBe("12");
  });

  it("draws the share as the dash of the second circle and clamps out-of-range values", () => {
    const dash = (value: number) => {
      const host = mount(() => <ProgressRing value={value} label="x" />);
      const [first, second] = [...host.querySelectorAll("circle")];
      expect(first.getAttribute("stroke-dasharray")).toBeNull();
      return second.getAttribute("stroke-dasharray")?.split(" ").map(Number) ?? [];
    };
    const [half, full] = dash(0.5);
    expect(half).toBeCloseTo(full / 2);
    expect(dash(3)[0]).toBeCloseTo(full);
    expect(dash(-1)[0]).toBe(0);
  });

  it("is the accent, question from 80% and error when refused", () => {
    expect(ringColor(0.79)).toBe("var(--c-accent)");
    expect(ringColor(0.8)).toBe("var(--c-state-question)");
    expect(ringColor(0.3, true)).toBe("var(--c-state-error)");
    const host = mount(() => <ProgressRing value={0.9} label="x" />);
    expect([...host.querySelectorAll("circle")][1].getAttribute("stroke")).toBe(
      "var(--c-state-question)",
    );
  });
});
