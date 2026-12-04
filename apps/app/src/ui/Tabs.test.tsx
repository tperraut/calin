import { flush } from "solid-js";
import { describe, expect, it, vi } from "vite-plus/test";
import { find, mount } from "../test/render";
import { Tabs } from "./Tabs";

describe("Tabs", () => {
  it("marks the open text tab and reports a choice", () => {
    const onSelect = vi.fn();
    const host = mount(() => (
      <Tabs
        label="Task details"
        selected="info"
        onSelect={onSelect}
        items={[
          { id: "info", label: "Info" },
          { id: "files", label: "Files" },
        ]}
      />
    ));
    const tabs = host.querySelectorAll<HTMLElement>('[role="tab"]');
    expect(tabs[0].getAttribute("aria-selected")).toBe("true");
    expect(tabs[1].getAttribute("aria-selected")).toBe("false");
    expect(tabs[1].tabIndex).toBe(-1);
    tabs[1].click();
    expect(onSelect).toHaveBeenCalledWith("files");
  });

  it("names icon tabs and gives each a tooltip", () => {
    const host = mount(() => (
      <Tabs
        label="Task tools"
        selected="flow"
        items={[
          { id: "flow", label: "Flow", icon: "flow", href: "/tasks/t/flow" },
          {
            id: "changes",
            label: "Changes",
            icon: "changes",
            tooltip: "Changes · ALT C",
            href: "/tasks/t/changes",
          },
        ]}
      />
    ));
    const changes = find(host, 'a[href="/tasks/t/changes"]');
    expect(changes.getAttribute("aria-label")).toBe("Changes");
    changes.dispatchEvent(new PointerEvent("pointerover", { bubbles: true, pointerType: "mouse" }));
    flush();
    expect(document.querySelector('[role="tooltip"]')?.textContent).toBe("Changes · ALT C");
  });

  it("moves focus with the arrow keys", () => {
    const host = mount(() => (
      <Tabs
        label="Task details"
        selected="info"
        items={[
          { id: "info", label: "Info" },
          { id: "files", label: "Files" },
        ]}
      />
    ));
    const tabs = host.querySelectorAll<HTMLElement>('[role="tab"]');
    tabs[0].focus();
    tabs[0].dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowRight", bubbles: true }));
    expect(document.activeElement).toBe(tabs[1]);
    tabs[1].dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowRight", bubbles: true }));
    expect(document.activeElement).toBe(tabs[0]);
  });
});

describe("Tabs in a narrow box", () => {
  it("wraps its tabs to a second row instead of running past the edge", () => {
    const host = mount(() => (
      <Tabs label="Task details" selected="info" items={[{ id: "info", label: "Info" }]} />
    ));
    expect(find(host, '[role="tablist"]').className).toContain("flex-wrap");
  });
});
