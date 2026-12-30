import type { Api } from "@calin/client/api/http";
import { badRequest, makeHealth, makeUpdateStatus } from "@calin/client/testing/fixtures";
import type { AvailableUpdate } from "@calin/client/gen/AvailableUpdate";
import type { UpdateStatus } from "@calin/client/gen/UpdateStatus";
import { flush } from "solid-js";
import { describe, expect, it, vi } from "vite-plus/test";
import { mountApp, PHONE } from "../../test/app";
import { find, settle } from "../../test/render";

const available: AvailableUpdate = {
  version: "1.1.0",
  notes:
    '## Features\n\n- A <b>new</b> thing ![x](https://example.com/x.png)\n- <em>old</em> &lt;b> <a href="javascript:bad()">no</a> <script>bad()</script>\n',
  url: "https://github.com/tperraut/calin/releases/tag/v1.1.0",
  manual: null,
};
const offering = (patch: Partial<UpdateStatus> = {}, api: Partial<Api> = {}): Partial<Api> => ({
  health: () => Promise.resolve(makeHealth({ version: "1.0.0" })),
  getUpdate: () => Promise.resolve(makeUpdateStatus({ available, ...patch })),
  ...api,
});
const buttonIn = (root: ParentNode, text: string) =>
  [...root.querySelectorAll("button")].find((one) => one.textContent === text);
const press = async (button: HTMLButtonElement | undefined) => {
  if (button === undefined) throw new Error("no such button");
  button.click();
  flush();
  await settle();
};
const opener = '[aria-label="New calin version 1.1.0 available !"]';
const dialog = () => find(document, '[role="dialog"]');
async function open(api: Partial<Api>, width?: number) {
  const app = await mountApp("/settings", { api, width });
  await press(find<HTMLButtonElement>(app.host, `button${opener}`));
  return app;
}

describe("the Update button", () => {
  it.each([true, false])("follows Google Cloud in the status bar (%s)", async (installed) => {
    const getGcloud = () =>
      Promise.resolve({ installed, signed_in: false, account: null, login: null });
    const { host } = await mountApp("/settings", { api: offering({}, { getGcloud }) });
    expect(find(host, "nav > header").textContent).toBe("Calin - v1.0.0");
    const shown = [...find(host, "footer > div").querySelectorAll("button")];
    const names = shown.map((one) => one.getAttribute("aria-label"));
    const last = "New calin version 1.1.0 available !";
    expect(names.slice(installed ? -2 : -1)).toEqual(
      installed ? ["Sign in to Google Cloud", last] : [last],
    );
    expect(names.includes("Sign in to Google Cloud")).toBe(installed);
    expect(find(host, `footer ${opener} [data-part="update-badge"]`)).not.toBeNull();
  });

  it("is not there without one, and a build that is no release says dev", async () => {
    const { host } = await mountApp("/settings", {
      api: { health: () => Promise.resolve(makeHealth({ version: "dev" })) },
    });
    expect(find(host, "nav > header a").textContent).toBe("Calin - dev");
    expect(host.querySelector(opener)).toBeNull();
  });

  it("is in the phone's top bar", async () => {
    const { host } = await mountApp("/settings", { api: offering(), width: PHONE });
    expect(host.querySelector(`header ${opener}`)).not.toBeNull();
  });
});

describe("the update's dialog", () => {
  it("names both versions and shows the notes with their HTML, and nothing unsafe", async () => {
    await open(offering());
    const text = dialog().textContent;
    expect(text).toContain("Update Calin to 1.1.0");
    expect(text).toContain("Version 1.0.0 runs now.");
    const notes = find(dialog(), '[aria-label="Release notes"]');
    expect(find(notes, "h3").textContent).toBe("Features");
    expect(find(notes, "b").textContent).toBe("new");
    expect(find(notes, "em").textContent).toBe("old");
    expect(notes.textContent).toContain("old <b> no");
    expect(notes.querySelector('img, script, a[href^="javascript:"]')).toBeNull();
    expect(text).not.toContain("running.");
  });

  it("warns about the tasks that run, and follows their number", async () => {
    let running = 2;
    const app = await open(
      offering(
        {},
        {
          getUpdate: () => Promise.resolve(makeUpdateStatus({ available, running_tasks: running })),
        },
      ),
    );
    expect(dialog().textContent).toContain("2 tasks are still running.");
    running = 1;
    await app.data.updates.refresh();
    await settle();
    expect(dialog().textContent).toContain("1 task is still running.");
    expect(dialog().textContent).toContain("it can show as failed");
  });

  it("applies nothing on Cancel, and the version it named on Update", async () => {
    const applyUpdate = vi.fn(() => Promise.resolve());
    let phase: UpdateStatus["phase"] = null;
    const app = await open(
      offering(
        {},
        {
          applyUpdate,
          getUpdate: () => Promise.resolve(makeUpdateStatus({ available, phase })),
        },
      ),
    );
    await press(buttonIn(dialog(), "Cancel"));
    expect(document.querySelector('[role="dialog"]')).toBeNull();
    expect(applyUpdate).not.toHaveBeenCalled();
    await press(find<HTMLButtonElement>(app.host, `button${opener}`));
    phase = "downloading";
    await press(buttonIn(dialog(), "Update"));
    expect(applyUpdate).toHaveBeenCalledExactlyOnceWith("1.1.0");
    expect(document.querySelector('[role="dialog"]')).toBeNull();
    expect(document.querySelector("dialog[open]")).not.toBeNull();
  });

  it("stays open with the server's refusal, and the way to pair", async () => {
    const refused = badRequest("This browser is not paired with Calin.");
    await open(offering({}, { applyUpdate: () => Promise.reject(refused) }));
    await press(buttonIn(dialog(), "Update"));
    const alert = find(dialog(), '[role="alert"]');
    expect(alert.textContent).toContain("This browser is not paired with Calin.");
    expect(find(alert, "a").getAttribute("href")).toBe("/settings/browser");
    expect(buttonIn(dialog(), "Update")?.disabled).toBe(false);
  });

  it("gives the reason and the commands instead of Update when Calin cannot do it", async () => {
    const manual = { reason: "Its folder is read-only.", commands: ["cd /opt", "sudo mv a b"] };
    await open(offering({ available: { ...available, manual } }));
    expect(dialog().textContent).toContain("Its folder is read-only.");
    expect(find(dialog(), "pre").textContent).toBe("cd /optsudo mv a b");
    expect(dialog().querySelector('[aria-label="Copy code"]')).not.toBeNull();
    expect(buttonIn(dialog(), "Update")).toBeUndefined();
    expect(buttonIn(dialog(), "Close")).toBeDefined();
  });

  it("shows no command when there is none, and how the last update failed", async () => {
    const manual = { reason: "Its file was not found.", commands: [] };
    const failure = { version: "1.1.0", message: "exit status 1", went_back: true };
    await open(offering({ available: { ...available, manual }, failure }));
    expect(dialog().querySelector("pre")).toBeNull();
    expect(dialog().textContent).toContain("Calin 1.1.0 did not start. Version 1.0.0 is back.");
    expect(dialog().textContent).toContain("exit status 1");
  });
});
