import { describe, expect, it, vi } from "vite-plus/test";
import { mount } from "../test/render";
import { FullSizeDialog } from "./FullSizeDialog";

describe("FullSizeDialog", () => {
  it("closes with a cross that has a label, and keeps the header out of the scrolling body", () => {
    const onClose = vi.fn();
    mount(() => (
      <FullSizeDialog open label="A page" title="notes.md" meta="Agent file" onClose={onClose}>
        <p>Body</p>
      </FullSizeDialog>
    ));
    const dialog = document.querySelector<HTMLElement>('[role="dialog"]')!;
    const cross = dialog.querySelector<HTMLButtonElement>('button[aria-label="Close"]')!;
    expect(cross.textContent).toBe("");
    expect(cross.querySelector('svg[data-icon="close"]')).not.toBeNull();
    const body = [...dialog.querySelectorAll("div")].find((one) => one.textContent === "Body");
    expect(body?.className).toContain("overflow-y-auto");
    expect(body?.contains(cross)).toBe(false);
    cross.click();
    expect(onClose).toHaveBeenCalledTimes(1);
  });
});
