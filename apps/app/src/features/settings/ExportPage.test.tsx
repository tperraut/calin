import type { Api } from "@calin/client/api/http";
import type { Settings } from "@calin/client/gen/Settings";
import { badRequest, makeBrowserStatus } from "@calin/client/testing/fixtures";
import { flush } from "solid-js";
import { describe, expect, it, vi } from "vite-plus/test";
import { mountApp, PHONE, until } from "../../test/app";
import { find, settle } from "../../test/render";

const settings = (patch: Partial<Settings> = {}): Settings => ({
  home_repo: "/home/a/home",
  scan_roots: ["/home/a/code"],
  clone_root: null,
  max_parallel: 4,
  default_runner: null,
  default_models: {},
  default_efforts: {},
  default_permission_mode: "autonomous",
  github_refresh_minutes: 5,
  roles: [{ name: "planner", instructions: "Plan it.", description: "", hint: "" }],
  fallback: { enabled: false, order: [] },
  ...patch,
});

const server = (patch: Partial<Api> = {}): Partial<Api> => ({
  getSettings: () => Promise.resolve(settings()),
  getBrowser: () => Promise.resolve(makeBrowserStatus()),
  ...patch,
});

const button = (host: HTMLElement, name: string): HTMLButtonElement => {
  const found = [...host.querySelectorAll("button")].find(
    (one) => one.textContent?.trim() === name,
  );
  if (found === undefined) throw new Error(`no button ${name}`);
  return found;
};
const box = (host: HTMLElement, label: string): HTMLInputElement => {
  const found = [...host.querySelectorAll("label")].find((one) =>
    one.textContent?.trim().startsWith(label),
  );
  const input = found?.querySelector("input");
  if (input === null || input === undefined) throw new Error(`no box ${label}`);
  return input;
};
/** The Import card: the Export card has check boxes of the same names. */
const importing = (host: HTMLElement) => find(host, 'section[aria-label="Import"]');
const click = async (element: HTMLElement) => {
  element.click();
  flush();
  await settle();
};

/** Picks a file as the user would: the input's files, then its change event. */
async function pick(host: HTMLElement, text: string): Promise<void> {
  const input = find<HTMLInputElement>(host, 'input[type="file"]');
  const file = new File([text], "calin-config.json", { type: "application/json" });
  Object.defineProperty(input, "files", { value: [file], configurable: true });
  input.dispatchEvent(new Event("change", { bubbles: true }));
  await until(
    () =>
      host.textContent?.includes("Nothing changes until you apply") === true ||
      host.querySelector('[role="alert"]') !== null,
  );
}

const fileOf = (parts: Record<string, unknown>) =>
  JSON.stringify({
    calin_config: 1,
    exported_at: "2026-12-01T09:00:00.000Z",
    app_version: "1.2.3",
    ...parts,
  });

describe("Export and import page", () => {
  it("downloads one file with the checked parts", async () => {
    const blobs: Blob[] = [];
    vi.spyOn(URL, "createObjectURL").mockImplementation((blob) => {
      blobs.push(blob as Blob);
      return "blob:x";
    });
    vi.spyOn(URL, "revokeObjectURL").mockImplementation(() => undefined);
    vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (
      this: HTMLAnchorElement,
    ) {
      expect(this.download).toMatch(/^calin-config-\d{4}-\d{2}-\d{2}\.json$/);
    });
    localStorage.setItem(
      "calin.app.ui.v1",
      JSON.stringify({
        columns: { issues: { title: 420 } },
        drafts: { a: "secret thought" },
        openTasks: ["s1"],
      }),
    );
    const { host } = await mountApp("/settings/export", { api: server() });
    await click(box(host, "This browser's layout"));
    await click(button(host, "Export the configuration"));
    expect(blobs).toHaveLength(1);
    const file = JSON.parse(await blobs[0]!.text()) as Record<string, unknown>;
    expect(file).toMatchObject({ calin_config: 1, app_version: "9.9.9" });
    expect(file).not.toHaveProperty("interface");
    expect(file.server).toEqual(JSON.parse(JSON.stringify(settings())));
    expect(host.textContent).toContain("Saved as calin-config-");
  });

  it("exports the layout without the working state", async () => {
    const blobs: Blob[] = [];
    vi.spyOn(URL, "createObjectURL").mockImplementation((blob) => {
      blobs.push(blob as Blob);
      return "blob:x";
    });
    vi.spyOn(URL, "revokeObjectURL").mockImplementation(() => undefined);
    vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => undefined);
    localStorage.setItem(
      "calin.app.ui.v1",
      JSON.stringify({
        columns: { issues: { title: 420 } },
        columnOrder: { issues: ["Updated", "Issue"] },
        drafts: { a: "secret thought" },
        openTasks: ["s1"],
      }),
    );
    const { host } = await mountApp("/settings/export", { api: server() });
    await click(box(host, "This server's settings"));
    await click(button(host, "Export the configuration"));
    const text = await blobs[0]!.text();
    expect(JSON.parse(text).interface.columns).toEqual({ issues: { title: 420 } });
    expect(JSON.parse(text).interface.columnOrder).toEqual({ issues: ["Updated", "Issue"] });
    expect(text).not.toContain("secret thought");
    expect(text).not.toContain("openTasks");
    expect(JSON.parse(text)).not.toHaveProperty("server");
  });

  it("refuses a wrong file, broken JSON and a newer version, and changes nothing", async () => {
    const putSettings = vi.fn((body: Settings) => Promise.resolve(body));
    const { host } = await mountApp("/settings/export", { api: server({ putSettings }) });
    for (const [text, said] of [
      ["{nope", "not valid JSON"],
      [JSON.stringify({ hello: 1 }), "not a Calin configuration"],
      [
        fileOf({ calin_config: 9, server: {} }).replace('"calin_config":1', '"calin_config":9'),
        "version 9",
      ],
    ] as const) {
      await pick(host, text);
      expect(find(host, '[role="alert"]').textContent).toContain(said);
      expect(find(host, '[role="alert"]').textContent).toContain("Nothing was changed.");
    }
    expect(putSettings).not.toHaveBeenCalled();
    expect(localStorage.getItem("calin.app.ui.v1")).toBeNull();
  });

  it("previews the differences, applies the checked ones live, and keeps the working state", async () => {
    localStorage.setItem(
      "calin.app.ui.v1",
      JSON.stringify({
        openTasks: ["s1"],
        drafts: { a: "keep me" },
        columns: { issues: { title: 100 } },
      }),
    );
    const putSettings = vi.fn((body: Settings) => Promise.resolve(body));
    const { host, data } = await mountApp("/settings/export", { api: server({ putSettings }) });
    await until(() => host.textContent?.includes("Export the configuration") === true);
    await pick(
      host,
      fileOf({
        interface: {
          columns: { issues: { title: 500 } },
          columnOrder: { issues: ["Updated", "Issue"] },
          shortcuts: { new: { code: "KeyP", alt: true }, search: { code: "KeyP", alt: true } },
          openTasks: ["zzz"],
        },
        server: { max_parallel: 2, home_repo: "/other/home", device_token: "x" },
      }),
    );
    const text = host.textContent ?? "";
    expect(text).toContain("Column order: 1 entry");
    expect(text).toContain("Exported 2026-12-01T09:00:00.000Z by Calin 1.2.3");
    expect(text).toContain("Column widths: 1 entry");
    expect(text).toContain("Changed shortcuts: 1 entry");
    expect(text).toContain("Tasks at once");
    expect(text).toContain("4 → 2");
    expect(text).toContain("a path on the machine that exported it");
    expect(box(host, "The paths on this machine").checked).toBe(false);
    expect(box(importing(host), "This browser's layout").checked).toBe(true);
    await click(button(host, "Apply"));
    expect(putSettings).toHaveBeenCalledOnce();
    // Only the checked setting changed: the path stayed what the server had.
    expect(putSettings.mock.calls[0]?.[0]).toEqual({ ...settings(), max_parallel: 2 });
    expect(data.ui.columnWidths("issues")).toEqual({ title: 500 });
    expect(data.ui.columnOrder("issues")).toEqual(["Updated", "Issue"]);
    // Two actions on one key in the file: the first of the table has it.
    const keys = (name: string) =>
      find(host, `a[aria-label="${name}"]`).getAttribute("aria-keyshortcuts");
    expect([keys("Search"), keys("New task")]).toEqual(["Alt+P", "Control+J"]);
    const kept = JSON.parse(localStorage.getItem("calin.app.ui.v1") ?? "{}");
    // The file's working state (`openTasks`, what an older build kept for its tabs) is not applied.
    expect(kept.openTasks).toBeUndefined();
    expect(kept.drafts).toEqual({ a: "keep me" });
    expect(host.textContent).toContain("layout is applied");
    expect(host.textContent).toContain("settings are saved");
  });

  it("sends the paths too when they are checked", async () => {
    const putSettings = vi.fn((body: Settings) => Promise.resolve(body));
    const { host } = await mountApp("/settings/export", { api: server({ putSettings }) });
    await until(() => host.textContent?.includes("Export the configuration") === true);
    await pick(host, fileOf({ server: { max_parallel: 2, home_repo: "/other/home" } }));
    await click(box(host, "The paths on this machine"));
    await click(box(importing(host), "This server's settings"));
    await click(button(host, "Apply"));
    expect(putSettings.mock.calls[0]?.[0]).toEqual({ ...settings(), home_repo: "/other/home" });
  });

  it("shows the server's refusal in place and leaves this browser as it was", async () => {
    const putSettings = vi.fn(() => Promise.reject(badRequest("max_parallel must be at least 1")));
    const { host, data } = await mountApp("/settings/export", { api: server({ putSettings }) });
    await until(() => host.textContent?.includes("Export the configuration") === true);
    await pick(
      host,
      fileOf({ interface: { columns: { issues: { title: 500 } } }, server: { max_parallel: 0 } }),
    );
    await click(button(host, "Apply"));
    expect(find(host, '[role="alert"]').textContent).toContain("max_parallel must be at least 1");
    expect(data.ui.columnWidths("issues")).toEqual({});
  });

  it("explains a browser that is not paired, and does not send", async () => {
    const putSettings = vi.fn((body: Settings) => Promise.resolve(body));
    const { host } = await mountApp("/settings/export", {
      api: server({
        putSettings,
        getBrowser: () => Promise.resolve(makeBrowserStatus({ paired: false })),
      }),
    });
    await until(() => host.textContent?.includes("Export the configuration") === true);
    await pick(host, fileOf({ server: { max_parallel: 2 } }));
    expect(host.textContent).toContain("not paired with Calin");
    expect(box(importing(host), "This server's settings").disabled).toBe(true);
    await click(button(host, "Apply"));
    expect(putSettings).not.toHaveBeenCalled();
  });

  it("works on a phone", async () => {
    const { host } = await mountApp("/settings/export", { api: server(), width: PHONE });
    expect(host.textContent).toContain("Export the configuration");
    expect(find(host, 'input[type="file"]').getAttribute("accept")).toContain("application/json");
  });
});
