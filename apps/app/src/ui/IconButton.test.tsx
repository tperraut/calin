import { flush } from "solid-js";
import { describe, expect, it, vi } from "vite-plus/test";
import { find, mount } from "../test/render";
import { IconButton } from "./IconButton";

describe("IconButton", () => {
  it("has an accessible name, its shortcut and a tooltip that says both", () => {
    const onClick = vi.fn();
    const host = mount(() => (
      <IconButton icon="newTask" label="New task" shortcut="ALT N" onClick={onClick} />
    ));
    const button = find(host, "button");
    expect(button.getAttribute("aria-label")).toBe("New task");
    expect(button.getAttribute("aria-keyshortcuts")).toBe("Alt+N");
    button.dispatchEvent(new PointerEvent("pointerover", { bubbles: true, pointerType: "mouse" }));
    flush();
    expect(document.querySelector('[role="tooltip"]')?.textContent).toBe("New task · ALT N");
    button.click();
    expect(onClick).toHaveBeenCalledTimes(1);
  });

  it("is a link when it opens an address", () => {
    const host = mount(() => <IconButton icon="search" label="Search" href="/search" />);
    const link = find<HTMLAnchorElement>(host, "a");
    expect(link.getAttribute("href")).toBe("/search");
    expect(link.getAttribute("aria-label")).toBe("Search");
    expect(link.getAttribute("target")).toBeNull();
  });

  it("opens a link out of the app in a new tab", () => {
    const host = mount(() => (
      <IconButton
        icon="openExternal"
        label="Open on GitHub"
        href="https://github.com/a/b"
        external
      />
    ));
    const link = find<HTMLAnchorElement>(host, "a");
    expect(link.getAttribute("target")).toBe("_blank");
    expect(link.getAttribute("rel")).toBe("noopener noreferrer");
  });

  it("says when it is pressed", () => {
    const host = mount(() => <IconButton icon="pin" label="Unpin" pressed />);
    expect(find(host, "button").getAttribute("aria-pressed")).toBe("true");
  });

  it("keeps its tooltip but does not act when disabled", () => {
    const onClick = vi.fn();
    const host = mount(() => (
      <IconButton icon="pin" label="Pin to the top" disabled onClick={onClick} />
    ));
    const button = find(host, "button");
    expect(button.getAttribute("aria-disabled")).toBe("true");
    button.click();
    expect(onClick).not.toHaveBeenCalled();
    button.dispatchEvent(new PointerEvent("pointerover", { bubbles: true, pointerType: "mouse" }));
    flush();
    expect(document.querySelector('[role="tooltip"]')?.textContent).toBe("Pin to the top");
  });

  it("draws a brand mark in the disabled colour, not its own, and keeps its tooltip", () => {
    const host = mount(() => (
      <IconButton
        icon="vscode"
        label="Open in VS Code"
        tooltip="Open in VS Code: not available yet"
        disabled
      />
    ));
    expect(find(host, "svg").getAttribute("fill")).toBe("currentColor");
    const live = mount(() => <IconButton icon="vscode" label="Open in VS Code" />);
    expect(find(live, "svg").getAttribute("fill")).toBe("#23a9f2");
    find(host, "button").dispatchEvent(
      new PointerEvent("pointerover", { bubbles: true, pointerType: "mouse" }),
    );
    flush();
    expect(document.querySelector('[role="tooltip"]')?.textContent).toBe(
      "Open in VS Code: not available yet",
    );
  });
  it("is 44 px at least on a phone", () => {
    const host = mount(() => <IconButton icon="archive" label="Archive" />);
    expect(find(host, "button").className).toContain("min-h-11 min-w-11");
  });

  it("shows a count after its icon", () => {
    const host = mount(() => (
      <IconButton icon="repo" label="Repos" tooltip="Repos and worktrees">
        3
      </IconButton>
    ));
    expect(find(host, "button").textContent).toBe("3");
  });
});
