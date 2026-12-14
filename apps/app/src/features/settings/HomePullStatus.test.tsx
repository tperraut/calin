// The home repo's pull in Settings > Projects and repos (workspace spec, section 8).
import type { Api } from "@calin/client/api/http";
import type { HomePull } from "@calin/client/gen/HomePull";
import type { Settings } from "@calin/client/gen/Settings";
import {
  makeBrowserStatus,
  makeHomePull,
  makeRepo,
  mockRunnerInfo,
} from "@calin/client/testing/fixtures";
import { flush } from "solid-js";
import { afterEach, describe, expect, it, vi } from "vite-plus/test";
import { mountApp, PHONE, until } from "../../test/app";
import { settle } from "../../test/render";

const MINUTE = 60_000;

const settings = (patch: Partial<Settings> = {}): Settings => ({
  home_repo: "/home/me/home",
  scan_roots: [],
  clone_root: null,
  max_parallel: 4,
  default_runner: null,
  default_models: {},
  default_efforts: {},
  default_permission_mode: "autonomous",
  github_refresh_minutes: 5,
  roles: [{ name: "planner", instructions: "Plan it.", description: "", hint: "" }],
  worktree_retention: undefined,
  fallback: { enabled: false, order: [] },
  ...patch,
});

/** A pull that ended well 5 minutes ago, the next due in 4. */
const lately = (patch: Partial<HomePull> = {}): HomePull =>
  makeHomePull({
    last_attempt_at: Date.now() - 5 * MINUTE,
    last_pulled_at: Date.now() - 5 * MINUTE,
    next_at: Date.now() + 4 * MINUTE + 10_000,
    ...patch,
  });

const server = (patch: Partial<Api> = {}): Partial<Api> => ({
  getSettings: () => Promise.resolve(settings()),
  getBrowser: () => Promise.resolve(makeBrowserStatus()),
  listRunners: () => Promise.resolve([mockRunnerInfo]),
  listRepos: () => Promise.resolve([makeRepo("api")]),
  homePull: () => Promise.resolve(lately()),
  ...patch,
});

const button = (host: HTMLElement, name: string): HTMLButtonElement | undefined =>
  [...host.querySelectorAll("button")].find((one) => one.textContent?.trim() === name);
const click = async (element: HTMLElement | undefined) => {
  element?.click();
  flush();
  await settle();
};
const card = (host: HTMLElement): string =>
  host.querySelector('section[aria-label="Where Calin looks"]')?.textContent ?? "";

afterEach(() => {
  vi.useRealTimers();
});

describe("The home repo's pull", () => {
  it("shows when it was last pulled, the short hash in the code font, and when the next is due", async () => {
    const { host } = await mountApp("/settings/projects", { api: server() });
    await until(() => card(host).includes("Last pull:"));
    expect(card(host)).toContain("Last pull: 5 min ago · a1b2c3d");
    const hash = [...host.querySelectorAll("code")].find((one) => one.textContent === "a1b2c3d");
    expect(hash?.className).toContain("font-code");
    // The exact date is on hover.
    const when = host.querySelector<HTMLElement>("span[title^='20']");
    expect(when?.title).toMatch(/^\d{4}-\d{2}-\d{2} \d{2}:\d{2}$/);
    expect(card(host)).toContain("Next pull: in 4 min");
    // A good pull has no outcome line of its own.
    expect(card(host)).not.toMatch(/Conflict|Failed|Nothing to pull/);
  });

  it.each([
    ["conflict", "Conflict: rebase stopped in README.md", true],
    ["failed", "Failed: could not reach the remote", true],
    ["nothing_to_pull", "Nothing to pull: no upstream branch", false],
  ] as const)("says how a %s pull ended", async (kind, words, red) => {
    const message = words.slice(words.indexOf(": ") + 2);
    const { host } = await mountApp("/settings/projects", {
      api: server({
        homePull: () => Promise.resolve(lately({ outcome: { kind, message } })),
      }),
    });
    await until(() => card(host).includes(words));
    const line = [...host.querySelectorAll("span")].find((one) => one.textContent === words);
    expect(line?.className.includes("text-error")).toBe(red);
  });

  it("says no pull happened yet, and keeps the next time off when the pull is off", async () => {
    const { host } = await mountApp("/settings/projects", {
      api: server({
        homePull: () =>
          Promise.resolve(
            makeHomePull({
              enabled: false,
              last_attempt_at: null,
              last_pulled_at: null,
              head: null,
              outcome: null,
              next_at: null,
            }),
          ),
      }),
    });
    await until(() => card(host).includes("Last pull:"));
    expect(card(host)).toContain("Last pull: not yet");
    expect(card(host)).not.toContain("Next pull");
  });

  it("pulls now, greys the button while it runs, and shows the new status", async () => {
    let finish: (pull: HomePull) => void = () => undefined;
    const pullHome = vi.fn<Api["pullHome"]>(
      () =>
        new Promise<HomePull>((resolve) => {
          finish = resolve;
        }),
    );
    const { host } = await mountApp("/settings/projects", { api: server({ pullHome }) });
    await until(() => button(host, "Pull now") !== undefined);
    await click(button(host, "Pull now"));
    expect(pullHome).toHaveBeenCalledOnce();
    expect(button(host, "Pulling…")?.disabled).toBe(true);
    finish(lately({ head: "9f8e7d6", last_pulled_at: Date.now() }));
    await until(() => button(host, "Pull now") !== undefined);
    expect(card(host)).toContain("Last pull: just now · 9f8e7d6");
  });

  it("says why Pull now failed", async () => {
    const pullHome = () => Promise.reject(new Error("this browser is not paired"));
    const { host } = await mountApp("/settings/projects", { api: server({ pullHome }) });
    await until(() => button(host, "Pull now") !== undefined);
    await click(button(host, "Pull now"));
    await until(() => card(host).includes("Not pulled: this browser is not paired"));
    expect(button(host, "Pull now")?.disabled).toBe(false);
  });

  it("is on unless the setting says off, and saves the choice", async () => {
    const putSettings = vi.fn((body: Settings) => Promise.resolve(body));
    const { host } = await mountApp("/settings/projects", { api: server({ putSettings }) });
    await until(() => host.querySelector('input[type="checkbox"]') !== null);
    const box = host.querySelector<HTMLInputElement>('input[type="checkbox"]');
    expect(box?.checked).toBe(true);
    expect(host.textContent).toContain("Pull the home repo automatically");
    box?.click();
    flush();
    await settle();
    await click(button(host, "Save"));
    expect(putSettings).toHaveBeenCalledOnce();
    expect(putSettings.mock.calls[0]?.[0].home_pull).toBe(false);
  });

  it("reads the status again every minute while the page is open", async () => {
    vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
    const homePull = vi.fn<Api["homePull"]>(() => Promise.resolve(lately()));
    const { host } = await mountApp("/settings/projects", { api: server({ homePull }) });
    await until(() => card(host).includes("Last pull:"));
    const reads = homePull.mock.calls.length;
    vi.advanceTimersByTime(MINUTE);
    await settle();
    expect(homePull.mock.calls.length).toBe(reads + 1);
  });

  it("shows nothing of it without a home repo", async () => {
    const homePull = vi.fn<Api["homePull"]>(() => Promise.resolve(lately()));
    const { host } = await mountApp("/settings/projects", {
      api: server({ homePull, getSettings: () => Promise.resolve(settings({ home_repo: null })) }),
    });
    await until(() => card(host).includes("None yet."));
    expect(host.textContent).not.toContain("Last pull");
    expect(button(host, "Pull now")).toBeUndefined();
    expect(host.textContent).not.toContain("Pull the home repo automatically");
    expect(homePull).not.toHaveBeenCalled();
  });

  it("fits a phone: the status stacks and the button is a touch target", async () => {
    const { host } = await mountApp("/settings/projects", { api: server(), width: PHONE });
    await until(() => button(host, "Pull now") !== undefined);
    expect(button(host, "Pull now")?.className).toContain("min-h-11");
  });
});
