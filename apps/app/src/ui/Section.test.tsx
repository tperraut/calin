import { createSignal, flush } from "solid-js";
import { describe, expect, it } from "vite-plus/test";
import { find, mount } from "../test/render";
import { Row } from "./Row";
import { Section } from "./Section";
import { SubSection } from "./SubSection";

describe("Section", () => {
  it("folds and unfolds from its title", () => {
    const [open, setOpen] = createSignal(true);
    const host = mount(() => (
      <Section
        title="Current tasks"
        count={7}
        open={open()}
        onToggle={() => setOpen((was) => !was)}
      >
        <p>rows</p>
      </Section>
    ));
    const title = find(host, "button");
    expect(title.textContent).toContain("Current tasks");
    expect(title.textContent).toContain("7");
    expect(title.getAttribute("aria-expanded")).toBe("true");
    expect(host.textContent).toContain("rows");
    title.click();
    flush();
    expect(title.getAttribute("aria-expanded")).toBe("false");
    expect(host.textContent).not.toContain("rows");
    expect(find(title, "svg").getAttribute("data-icon")).toBe("folded");
  });

  it("is always open without a toggle, and its title is not a button", () => {
    const host = mount(() => (
      <Section title="Agent sessions" count="5">
        <p>rows</p>
      </Section>
    ));
    expect(host.querySelector("button")).toBeNull();
    expect(host.textContent).toContain("rows");
  });
});

describe("SubSection", () => {
  it("shows its title, colour point and count, and folds", () => {
    const [open, setOpen] = createSignal(true);
    const host = mount(() => (
      <SubSection
        title="Needs you"
        count={5}
        dot={{ color: "var(--c-state-question)", label: "Something waits for you" }}
        open={open()}
        onToggle={() => setOpen((was) => !was)}
      >
        <p>rows</p>
      </SubSection>
    ));
    const title = find(host, "button");
    expect(find(title, '[role="img"]').getAttribute("aria-label")).toBe("Something waits for you");
    expect(title.textContent).toContain("5");
    title.click();
    flush();
    expect(host.textContent).not.toContain("rows");
  });
});

describe("Row", () => {
  it("is a link that marks the current one", () => {
    const host = mount(() => (
      <Row href="/tasks/a" selected>
        A task
      </Row>
    ));
    const link = find(host, "a");
    expect(link.getAttribute("aria-current")).toBe("page");
    expect(link.className).toContain("bg-selected");
  });

  it("is plain text without an action", () => {
    const host = mount(() => <Row>No change yet</Row>);
    expect(host.querySelector("a, button")).toBeNull();
  });
});
