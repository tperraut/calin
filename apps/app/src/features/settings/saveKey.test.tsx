import type { Api } from "@calin/client/api/http";
import type { Settings } from "@calin/client/gen/Settings";
import {
  deferred,
  makeBrowserStatus,
  makeHomePull,
  makeRepo,
  makeSettings,
} from "@calin/client/testing/fixtures";
import { flush } from "solid-js";
import { describe, expect, it, vi } from "vite-plus/test";
import { mountApp, until } from "../../test/app";
import { find, settle } from "../../test/render";

const REPO = { ...makeRepo("api"), declared: true, default_branch: "main" };
const server = (patch: Partial<Api> = {}): Partial<Api> => ({
  getSettings: () => Promise.resolve(makeSettings({ home_repo: "/home/me/home" })),
  getBrowser: () => Promise.resolve(makeBrowserStatus()),
  listRunners: () => Promise.resolve([]),
  listRepos: () => Promise.resolve([REPO]),
  listRepoBranches: () => Promise.resolve(["main", "next"]),
  listRepoProposals: () => Promise.resolve([]),
  homePull: () => Promise.resolve(makeHomePull()),
  previewCron: () => Promise.resolve({ text: "Every day", next: [1], problem: null }),
  ...patch,
});

const button = (host: ParentNode, name: string): HTMLButtonElement => {
  const found = [...host.querySelectorAll("button")].find(
    (one) => (one.getAttribute("aria-label") ?? one.textContent?.trim()) === name,
  );
  if (found === undefined) throw new Error(`no button ${name}`);
  return found;
};
const click = async (element: HTMLElement) => {
  element.click();
  flush();
  await settle();
};
const type = (input: HTMLInputElement | HTMLTextAreaElement, text: string) => {
  input.focus();
  input.value = text;
  input.dispatchEvent(new Event("input", { bubbles: true }));
  flush();
};
/** Presses Ctrl+S (or what `init` makes of it) where the focus is; the answer is the event. */
const save = async (init: KeyboardEventInit = {}) => {
  const event = new KeyboardEvent("keydown", {
    key: "s",
    code: "KeyS",
    ctrlKey: true,
    bubbles: true,
    cancelable: true,
    ...init,
  });
  (document.activeElement ?? document.body).dispatchEvent(event);
  flush();
  await settle();
  return event;
};
const stored = () => vi.fn((body: Settings) => Promise.resolve(body));

describe("Ctrl+S in the settings", () => {
  it("saves the settings, with ⌘ too, and says its keys on the button", async () => {
    const putSettings = stored();
    const { host } = await mountApp("/settings/behaviour", { api: server({ putSettings }) });
    await until(() => host.textContent?.includes("Default permissions") === true);
    expect(button(host, "Save").getAttribute("aria-keyshortcuts")).toBe("Control+S");
    await click(button(host, "Ask"));
    expect((await save()).defaultPrevented).toBe(true);
    expect(putSettings.mock.calls[0]?.[0].default_permission_mode).toBe("ask");
    await click(button(host, "Autonomous"));
    await save({ ctrlKey: false, metaKey: true });
    expect(putSettings).toHaveBeenCalledTimes(2);
  });

  it("saves while the user types in a field", async () => {
    const putSettings = stored();
    const { host } = await mountApp("/settings/behaviour", { api: server({ putSettings }) });
    await until(() => host.querySelector('main input[inputmode="numeric"]') !== null);
    type(find<HTMLInputElement>(host, 'main input[inputmode="numeric"]'), "9");
    await save();
    expect(putSettings).toHaveBeenCalledOnce();
  });

  it("does nothing when Save is disabled, but keeps the browser's own dialog away", async () => {
    const putSettings = stored();
    const { host } = await mountApp("/settings/behaviour", { api: server({ putSettings }) });
    await until(() => host.textContent?.includes("Default permissions") === true);
    expect(button(host, "Save").disabled).toBe(true);
    expect((await save()).defaultPrevented).toBe(true);
    expect(putSettings).not.toHaveBeenCalled();
  });

  it("does not save twice while a save runs, nor on a repeated key", async () => {
    const answer = deferred<Settings>();
    const putSettings = vi.fn(() => answer.promise);
    const { host } = await mountApp("/settings/behaviour", { api: server({ putSettings }) });
    await until(() => host.textContent?.includes("Default permissions") === true);
    await click(button(host, "Ask"));
    await save({ repeat: true });
    expect(putSettings).not.toHaveBeenCalled();
    await save();
    await save();
    expect(putSettings).toHaveBeenCalledOnce();
  });

  it("leaves other keys alone", async () => {
    const putSettings = stored();
    const { host } = await mountApp("/settings/behaviour", { api: server({ putSettings }) });
    await until(() => host.textContent?.includes("Default permissions") === true);
    await click(button(host, "Ask"));
    for (const init of [
      { ctrlKey: false },
      { shiftKey: true },
      { altKey: true },
      { key: "o", code: "KeyS" },
    ])
      expect((await save(init)).defaultPrevented).toBe(false);
    expect(putSettings).not.toHaveBeenCalled();
    // The key that prints S on a Dvorak keyboard, and the S key of a Cyrillic one.
    await save({ key: "s", code: "Semicolon" });
    expect(putSettings).toHaveBeenCalledOnce();
    await click(button(host, "Autonomous"));
    await save({ key: "ы", code: "KeyS" });
    expect(putSettings).toHaveBeenCalledTimes(2);
  });

  it("saves the notifications", async () => {
    const preferences = { waiting: true, review: true, failed: true, merged: false };
    const putPushPreferences = vi.fn((body: typeof preferences) => Promise.resolve(body));
    const { host } = await mountApp("/settings/notifications", {
      api: server({
        getPushPreferences: () => Promise.resolve(preferences),
        listPushSubscriptions: () => Promise.resolve([]),
        putPushPreferences,
      }),
    });
    await until(() => host.querySelector('main input[type="checkbox"]') !== null);
    await save();
    expect(putPushPreferences).not.toHaveBeenCalled();
    await click(find(host, 'main input[type="checkbox"]'));
    await save();
    expect(putPushPreferences).toHaveBeenCalledWith({ ...preferences, waiting: false });
  });

  describe("with several Save buttons on the page", () => {
    const projects = async (repo = REPO) => {
      const putSettings = stored();
      const setRepoSettings = vi.fn(() => new Promise<never>(() => undefined));
      const setDefaultBranch = vi.fn(() => new Promise<never>(() => undefined));
      const { host } = await mountApp("/settings/projects", {
        api: server({
          putSettings,
          setRepoSettings,
          setDefaultBranch,
          listRepos: () => Promise.resolve([repo]),
        }),
      });
      await until(() => host.querySelector('button[aria-label="Edit api"]') !== null);
      await click(find(host, 'main input[type="checkbox"]'));
      return { host, putSettings, setRepoSettings, setDefaultBranch };
    };

    it("saves the repo when the focus is in their form, else the page's settings", async () => {
      const { host, putSettings, setRepoSettings } = await projects();
      await click(button(host, "Edit api"));
      type(find<HTMLInputElement>(host, 'input[aria-label="Set-up of api"]'), "make setup");
      await save();
      expect(setRepoSettings).toHaveBeenCalledOnce();
      expect(putSettings).not.toHaveBeenCalled();
      // Its Save is disabled while it runs: the page's own must not take the key instead.
      await save();
      expect(putSettings).not.toHaveBeenCalled();
      (document.activeElement as HTMLElement).blur();
      await save();
      expect(putSettings).toHaveBeenCalledOnce();
      expect(setRepoSettings).toHaveBeenCalledOnce();
    });

    it("saves the default branch of a repo not in repos.yaml when the focus is in its form", async () => {
      const { host, putSettings, setDefaultBranch } = await projects({ ...REPO, declared: false });
      await click(find(host, 'button[aria-label="Edit api"]'));
      await until(
        () => host.querySelectorAll('select[aria-label="Default branch of api"] option').length > 2,
      );
      find<HTMLSelectElement>(host, 'select[aria-label="Default branch of api"]').focus();
      await save();
      expect(setDefaultBranch).toHaveBeenCalledWith(REPO.id, "main");
      expect(putSettings).not.toHaveBeenCalled();
    });
  });

  it("saves a scheduled task once it is complete", async () => {
    const createAutomation = vi.fn(() => new Promise<never>(() => undefined));
    const { host } = await mountApp("/settings/scheduled", { api: server({ createAutomation }) });
    await until(() => host.textContent?.includes("+ New scheduled task") === true);
    await click(button(host, "+ New scheduled task"));
    type(find<HTMLInputElement>(host, 'input[aria-label="Name of the scheduled task"]'), "Deps");
    await save();
    expect(createAutomation).not.toHaveBeenCalled();
    type(find<HTMLTextAreaElement>(host, 'textarea[aria-label="Prompt"]'), "Check them");
    await until(() => !button(host, "Create").disabled);
    (document.activeElement as HTMLElement).blur();
    expect((await save()).defaultPrevented).toBe(true);
    expect(createAutomation).not.toHaveBeenCalled();
    find<HTMLElement>(host, 'textarea[aria-label="Prompt"]').focus();
    await save();
    expect(createAutomation).toHaveBeenCalledOnce();
  });

  it("does not save behind a dialog", async () => {
    const putSettings = stored();
    const { host } = await mountApp("/settings/behaviour", { api: server({ putSettings }) });
    await until(() => host.textContent?.includes("Default permissions") === true);
    await click(button(host, "Ask"));
    const dialog = document.createElement("div");
    dialog.setAttribute("aria-modal", "true");
    document.body.append(dialog);
    expect((await save()).defaultPrevented).toBe(true);
    dialog.remove();
    expect(putSettings).not.toHaveBeenCalled();
  });
});
