import { TOPIC_SESSIONS } from "@calin/client/api/socket";
import type { UpdateStatus } from "@calin/client/gen/UpdateStatus";
import { makeUpdateStatus } from "@calin/client/testing/fixtures";
import { describe, expect, it, vi } from "vite-plus/test";
import { mountApp, type MountedApp } from "../../test/app";
import { find, settle } from "../../test/render";

const loader = () => document.querySelector("dialog[open]");
const frame = async (app: MountedApp, patch: Partial<UpdateStatus>) => {
  app.socket.emit(TOPIC_SESSIONS, {
    op: "update_changed",
    update: makeUpdateStatus({ version: "dev", ...patch }),
  });
  await settle();
};
const press = (code: string, key: string) => {
  const event = new KeyboardEvent("keydown", {
    code,
    key,
    ctrlKey: key !== "Escape",
    bubbles: true,
    cancelable: true,
  });
  document.body.dispatchEvent(event);
  return event;
};

describe("the loader of an update", () => {
  it("covers the page, says the phase, and goes when the update failed", async () => {
    const app = await mountApp("/settings");
    await frame(app, {});
    expect(loader()).toBeNull();
    await frame(app, { phase: "downloading" });
    const dialog = find(document, "dialog[open]");
    expect(find(dialog, "[role=status]").textContent).toBe("Downloading the new version…");
    await frame(app, { phase: "restarting" });
    expect(find(document, "dialog[open]")).toBe(dialog);
    expect(find(dialog, "[role=status]").textContent).toBe("Restarting Calin…");
    expect(dialog.querySelector("button")).toBeNull();
    await frame(app, {
      failure: { version: "1.1.0", message: "no space left on device", went_back: false },
    });
    expect(loader()).toBeNull();
    const told = find(document, '[data-part="toasts"] [role="alert"]').textContent;
    expect(told).toContain("Calin was not updated to 1.1.0. Version dev still runs, unchanged.");
    expect(told).toContain("no space left on device");
  });

  it("keeps the shortcuts, Escape and the way back from the app", async () => {
    const app = await mountApp("/settings");
    await frame(app, { phase: "downloading" });
    expect(press("KeyK", "k").defaultPrevented).toBe(false);
    await settle();
    expect(window.location.pathname).toBe("/settings");
    expect(press("Escape", "Escape").defaultPrevented).toBe(true);
    find<HTMLDialogElement>(document, "dialog[open]").close();
    expect(loader()).not.toBeNull();
    find<HTMLAnchorElement>(app.host, 'a[href="/search"]').click();
    await settle();
    expect(window.location.pathname).toBe("/settings");
    await frame(app, {});
    press("KeyK", "k");
    await settle();
    expect(window.location.pathname).toBe("/search");
  });

  it("covers the page of an artifact, which has no frame", async () => {
    const app = await mountApp("/tasks/s1/artifacts/view?open=a", {
      api: { getUpdate: () => Promise.resolve(makeUpdateStatus({ phase: "installing" })) },
    });
    await vi.waitFor(() => expect(loader()).not.toBeNull());
    expect(app.socket.subscriberCount(TOPIC_SESSIONS)).toBe(1);
  });
});
