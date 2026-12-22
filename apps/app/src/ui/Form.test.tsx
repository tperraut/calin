import { createSignal, flush } from "solid-js";
import { describe, expect, it, vi } from "vite-plus/test";
import { find, mount } from "../test/render";
import { Failure } from "./Failure";
import { Card, Choice, Field, Page } from "./Form";

describe("Page, Card and Field", () => {
  it("shows the title on a desk only, the lead, and the cards", () => {
    const host = mount(() => (
      <Page title="New task" lead="One box.">
        <Card title="Planner" count="mock">
          <Field label="Tool" hint="Its runner.">
            <span>Claude Code</span>
          </Field>
        </Card>
      </Page>
    ));
    expect(find(host, "h1").className).toMatch(/\bhidden\b.*\bdesk:block\b/);
    expect(host.textContent).toContain("One box.");
    expect(find(host, 'section[aria-label="Planner"]').textContent).toContain("mock");
    expect(host.textContent).toContain("Its runner.");
  });
});

describe("Choice", () => {
  it("marks the chosen option, reports a pick and keeps a disabled option off", () => {
    const onChange = vi.fn();
    const host = mount(() => (
      <Choice
        label="Effort"
        value="high"
        onChange={onChange}
        options={[
          { value: "low", label: "low" },
          { value: "high", label: "high" },
          { value: "xhigh", label: "xhigh", disabled: true },
        ]}
      />
    ));
    const buttons = [...host.querySelectorAll("button")];
    expect(buttons.map((button) => button.getAttribute("aria-pressed"))).toEqual([
      "false",
      "true",
      "false",
    ]);
    buttons[0]?.click();
    buttons[2]?.click();
    flush();
    expect(onChange).toHaveBeenCalledTimes(1);
    expect(onChange).toHaveBeenCalledWith("low");
  });
});

describe("Choice with older options", () => {
  it("keeps the focus on the picked button when the page rebuilds its options", () => {
    const [value, setValue] = createSignal("fable");
    const host = mount(() => (
      <Choice
        label="Model"
        value={value()}
        onChange={setValue}
        options={["fable", "opus"].map((id) => ({ value: id, label: id }))}
        older={["fable-old"].map((id) => ({ value: id, label: id }))}
      />
    ));
    const opus = [...host.querySelectorAll("button")].find((one) => one.textContent === "opus");
    opus?.focus();
    opus?.click();
    flush();
    expect(opus?.getAttribute("aria-pressed")).toBe("true");
    expect(document.activeElement).toBe(opus);
  });

  it("offers the fold only while it hides something, and keeps the focus when it goes", () => {
    const [value, setValue] = createSignal("opus");
    const host = mount(() => (
      <Choice
        label="Model"
        value={value()}
        onChange={setValue}
        options={[{ value: "opus", label: "opus" }]}
        older={[{ value: "opus-old", label: "opus-old" }]}
      />
    ));
    const button = (name: string) =>
      [...host.querySelectorAll("button")].find((one) => one.textContent?.trim() === name);
    host.querySelector<HTMLButtonElement>("[aria-expanded]")?.click();
    flush();
    const old = button("opus-old");
    old?.focus();
    old?.click();
    flush();
    expect(host.querySelector("[aria-expanded]")).toBeNull();
    expect(document.activeElement).toBe(old);
    button("opus")?.click();
    flush();
    expect(host.querySelector("[aria-expanded]")).not.toBeNull();
  });
});

describe("Choice as radios", () => {
  it("is a radiogroup of radios that carry the chosen one in aria-checked", () => {
    const onChange = vi.fn();
    const host = mount(() => (
      <Choice
        radio
        label="Schedule"
        value="b"
        onChange={onChange}
        options={[
          { value: "a", label: "A" },
          { value: "b", label: "B" },
        ]}
      />
    ));
    expect(find(host, '[role="radiogroup"]').getAttribute("aria-label")).toBe("Schedule");
    const radios = [...host.querySelectorAll('[role="radio"]')];
    expect(radios.map((one) => one.getAttribute("aria-checked"))).toEqual(["false", "true"]);
    expect(radios.map((one) => one.getAttribute("aria-pressed"))).toEqual([null, null]);
    (radios[0] as HTMLElement).click();
    expect(onChange).toHaveBeenCalledWith("a");
  });
});

describe("Failure", () => {
  it("says why in an alert, and says nothing without a message", () => {
    expect(
      find(
        mount(() => <Failure message="Not paired" />),
        '[role="alert"]',
      ).textContent,
    ).toBe("Not paired");
    expect(mount(() => <Failure message={undefined} />).querySelector('[role="alert"]')).toBeNull();
  });

  it("links the refusal of a browser that is not paired to how to pair it", () => {
    const refused = "this browser is not paired with Calin: pair it in Settings, This browser";
    const link = find<HTMLAnchorElement>(
      mount(() => <Failure message={refused} />),
      '[role="alert"] a',
    );
    expect(link.getAttribute("href")).toBe("/settings/browser");
    expect(mount(() => <Failure message="Not paired" />).querySelector("a")).toBeNull();
  });
});
