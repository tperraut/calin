import { createSignal } from "solid-js";
import { describe, expect, it, vi } from "vite-plus/test";
import { mount, settle } from "../test/render";
import { ConfirmDialog } from "./Dialog";

const button = (label: string) =>
  [...document.querySelectorAll("button")].find((one) => one.textContent?.trim() === label);

describe("ConfirmDialog", () => {
  it("names the question, and runs the action only on its button", async () => {
    const onConfirm = vi.fn();
    const onClose = vi.fn();
    mount(() => (
      <ConfirmDialog
        open
        title="Delete this?"
        confirm="Delete it"
        onConfirm={onConfirm}
        onClose={onClose}
      >
        <p>It cannot be undone.</p>
      </ConfirmDialog>
    ));
    await settle();
    const dialog = document.querySelector('[role="dialog"]')!;
    expect(dialog.getAttribute("aria-label")).toBe("Delete this?");
    expect(dialog.textContent).toContain("It cannot be undone.");
    button("Cancel")!.click();
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(onConfirm).not.toHaveBeenCalled();
    button("Delete it")!.click();
    expect(onConfirm).toHaveBeenCalledTimes(1);
  });

  it("waits while busy: no button and no Escape closes it, and says why it failed", async () => {
    const onClose = vi.fn();
    const [busy, setBusy] = createSignal(true);
    mount(() => (
      <ConfirmDialog
        open
        title="Delete this?"
        confirm="Delete it"
        busy={busy()}
        problem="refused by the server"
        onConfirm={() => undefined}
        onClose={onClose}
      >
        <p>Text</p>
      </ConfirmDialog>
    ));
    await settle();
    expect(button("Cancel")!.disabled).toBe(true);
    expect(button("Delete it")!.disabled).toBe(true);
    document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" }));
    expect(onClose).not.toHaveBeenCalled();
    expect(document.querySelector('[role="alert"]')!.textContent).toBe("refused by the server");
    setBusy(false);
    await settle();
    document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" }));
    expect(onClose).toHaveBeenCalledTimes(1);
  });
});
