import type { ChoiceColor } from "@calin/client/gen/ChoiceColor";
import { describe, expect, it } from "vite-plus/test";
import { find, mount } from "../../test/render";
import { ChoiceChip } from "./Chips";
import { CHOICE_COLOR } from "./model";

const NAMES: readonly ChoiceColor[] = [
  "gray",
  "blue",
  "green",
  "yellow",
  "orange",
  "red",
  "pink",
  "purple",
];

describe("ChoiceChip", () => {
  it("is a chip in the colour token of each of GitHub's eight names, tinted", () => {
    for (const color of NAMES) {
      const host = mount(() => <ChoiceChip choice={{ name: "High", color }} />);
      const chip = find(host, "span");
      expect(chip.textContent).toBe("High");
      expect(chip.style.color).toBe(`var(--c-choice-${color})`);
      expect(CHOICE_COLOR[color]).toBe(`var(--c-choice-${color})`);
      expect(chip.className).toContain("border");
    }
  });

  it("is the neutral chip when the choice has no colour", () => {
    const host = mount(() => <ChoiceChip choice={{ name: "High" }} />);
    const chip = find(host, "span");
    expect(chip.textContent).toBe("High");
    expect(chip.getAttribute("style")).toBeNull();
    expect(chip.className).toContain("text-muted");
  });

  it("is muted text, not a chip, when there is no value", () => {
    const host = mount(() => <ChoiceChip />);
    const text = find(host, "span");
    expect(text.textContent).toBe("None");
    expect(text.className).not.toContain("border");
  });
});
