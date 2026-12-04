import { describe, expect, it, vi } from "vite-plus/test";
import { find, mount } from "../test/render";
import { Button } from "./Button";
import { Chip } from "./Chip";
import { CiTag } from "./CiTag";

describe("Button", () => {
  it("acts on a click", () => {
    const onClick = vi.fn();
    const host = mount(() => <Button onClick={onClick}>Start</Button>);
    find(host, "button").click();
    expect(onClick).toHaveBeenCalledTimes(1);
  });

  it("does not act when disabled", () => {
    const onClick = vi.fn();
    const host = mount(() => (
      <Button disabled onClick={onClick}>
        Start
      </Button>
    ));
    find(host, "button").click();
    expect(onClick).not.toHaveBeenCalled();
  });

  it("says which choice is selected", () => {
    const host = mount(() => <Button selected>Autonomous</Button>);
    expect(find(host, "button").getAttribute("aria-pressed")).toBe("true");
  });

  it("is a link to an address of the app when it has one", () => {
    const host = mount(() => <Button href="/new?text=x">Start</Button>);
    expect(find(host, "a").getAttribute("href")).toBe("/new?text=x");
    expect(host.querySelector("button")).toBeNull();
  });

  it("is a disabled button, not a link, when disabled", () => {
    const host = mount(() => (
      <Button href="/new" disabled>
        Start
      </Button>
    ));
    expect(host.querySelector("a")).toBeNull();
    expect(find<HTMLButtonElement>(host, "button").disabled).toBe(true);
  });

  it("fills the primary action with the accent", () => {
    const host = mount(() => <Button variant="primary">Start</Button>);
    expect(find(host, "button").className).toContain("bg-accent");
  });
});

describe("Chip", () => {
  it("colours its text and outline", () => {
    const host = mount(() => <Chip color="var(--c-gh-open)">Open</Chip>);
    const chip = find(host, "span");
    expect(chip.style.color).toBe("var(--c-gh-open)");
    expect(chip.style.borderColor).toBe("var(--c-gh-open)");
  });
});

describe("CiTag", () => {
  it.each([
    ["passing", "✅ CI", "CI passed"],
    ["failing", "❌ CI", "CI failed"],
    ["pending", "⏳ CI", "CI running"],
  ] as const)("shows %s checks as %s", (state, text, label) => {
    const host = mount(() => <CiTag state={state} />);
    expect(host.textContent).toBe(text);
    expect(find(host, '[role="img"]').getAttribute("aria-label")).toBe(label);
  });

  it("shows the mark alone, with the failing check's name, in a table cell", () => {
    const host = mount(() => <CiTag state="failing" compact note="e2e" />);
    expect(host.textContent).toBe("❌e2e");
    expect(find(host, '[role="img"]').getAttribute("aria-label")).toBe("CI failed: e2e");
    expect(host.querySelector(".rounded-chip")).toBeNull();
  });

  it("shows nothing without checks", () => {
    expect(mount(() => <CiTag state="none" />).textContent).toBe("");
  });
});
