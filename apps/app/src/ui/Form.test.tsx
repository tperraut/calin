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

  it("keeps the focus on the picked button when the page rebuilds its options", () => {
    const [value, setValue] = createSignal("fable");
    const host = mount(() => (
      <Choice
        label="Model"
        value={value()}
        onChange={setValue}
        options={["fable", "opus"].map((id) => ({ value: id, label: id }))}
      />
    ));
    const opus = [...host.querySelectorAll("button")].find((one) => one.textContent === "opus");
    opus?.focus();
    opus?.click();
    flush();
    expect(opus?.getAttribute("aria-pressed")).toBe("true");
    expect(document.activeElement).toBe(opus);
  });

  describe("with folded options", () => {
    const option = (value: string, folded = false) => ({ value, label: value, folded });
    const labels = (host: HTMLElement) =>
      [...find(host, '[role="group"]').querySelectorAll("button")].map((one) => one.textContent);
    const button = (host: HTMLElement, name: string) => {
      const found = [...host.querySelectorAll("button")].find((one) => one.textContent === name);
      if (found === undefined) throw new Error(`no button ${name}`);
      return found;
    };
    const press = (host: HTMLElement, name: string) => {
      button(host, name).focus();
      button(host, name).click();
      flush();
    };

    it("reveals them right after the fold button, where Tab goes next", () => {
      const host = mount(() => (
        <Choice
          label="Model"
          value="opus"
          onChange={() => {}}
          options={[option("opus"), option("old", true), option("older", true)]}
        />
      ));
      expect(labels(host)).toEqual(["opus", "2 more"]);
      press(host, "2 more");
      expect(labels(host)).toEqual(["opus", "2 more", "old", "older"]);
      expect(document.activeElement).toBe(button(host, "2 more"));
      expect(button(host, "2 more").getAttribute("aria-expanded")).toBe("true");
    });

    it("offers the fold only while it hides something, and keeps the focus on the pick", () => {
      const [value, setValue] = createSignal("opus");
      const host = mount(() => (
        <Choice
          label="Model"
          value={value()}
          onChange={setValue}
          options={[option("opus"), option("old", true)]}
        />
      ));
      press(host, "1 more");
      const old = button(host, "old");
      press(host, "old");
      expect(labels(host)).toEqual(["opus", "old"]);
      expect(document.activeElement).toBe(old);
      press(host, "opus");
      expect(labels(host)).toEqual(["opus", "1 more", "old"]);
    });

    it("starts folded again when other options take their place", () => {
      const [family, setFamily] = createSignal("sol");
      const host = mount(() => (
        <Choice
          label="Model"
          value=""
          onChange={() => {}}
          options={[option(`${family()} 2`), option(`${family()} 1`, true)]}
        />
      ));
      press(host, "1 more");
      expect(labels(host)).toEqual(["sol 2", "1 more", "sol 1"]);
      setFamily("luna");
      flush();
      expect(labels(host)).toEqual(["luna 2", "1 more"]);
    });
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
