import { makeSettings } from "@calin/client/testing/fixtures";
import { afterEach, describe, expect, it, vi } from "vite-plus/test";
import { mountApp, PHONE, until } from "../../test/app";
import { find, settle } from "../../test/render";
import { opened } from "./fakeShells";
import { forgetHomeShells } from "./HomeTerminalPage";

vi.mock("@calin/client/api/terminal", async () => ({
  createTerminalOpener: (await import("./fakeShells")).fakeOpener,
}));
vi.mock("./xterm", async () => ({
  createTerminalView: (await import("./fakeShells")).fakeView,
}));

afterEach(() => {
  forgetHomeShells();
  opened.length = 0;
});

const withHome = (home_repo: string | null) => ({
  getSettings: () => Promise.resolve(makeSettings({ home_repo })),
});

const button = (host: HTMLElement, name: string) =>
  [...host.querySelectorAll<HTMLButtonElement>("main button")].find(
    (element) => element.textContent === name,
  ) as HTMLButtonElement;

describe("the home terminal", () => {
  it("starts a shell that belongs to no task, in the page of its own", async () => {
    const { host } = await mountApp("/terminal", { api: withHome("/home/me/home") });
    await until(() => opened.length > 0);
    expect(opened[0].request).toEqual({ cols: 100, rows: 30 });
    expect(find(host, "main").textContent).toContain("/home/me/home");
    expect(find(host, "main").textContent).toContain("Starting a shell…");
  });

  it("is opened by a button of the status bar and by ALT H, from any screen", async () => {
    const { host } = await mountApp("/settings/doctor", { api: withHome("/home/me/home") });
    const link = find(host, 'footer a[aria-label="Home terminal"]');
    expect(link.getAttribute("href")).toBe("/terminal");
    expect(link.getAttribute("aria-keyshortcuts")).toBe("Alt+H");
    link.click();
    await until(() => window.location.pathname === "/terminal");
    await until(() => opened.length > 0);

    find(host, 'a[aria-label="Search"]').click();
    await until(() => window.location.pathname === "/search");
    document.dispatchEvent(new KeyboardEvent("keydown", { code: "KeyH", altKey: true }));
    await until(() => window.location.pathname === "/terminal");
  });

  it("keeps the same shell when the user leaves the page and comes back", async () => {
    const { host } = await mountApp("/terminal", { api: withHome("/home/me/home") });
    await until(() => opened.length > 0);
    find(host, 'a[aria-label="Search"]').click();
    await until(() => window.location.pathname === "/search");
    expect(opened[0].closed).toBe(false);
    find(host, 'footer a[aria-label="Home terminal"]').click();
    await until(() => find(host, "main").textContent?.includes("/home/me/home") === true);
    expect(opened).toHaveLength(1);
    expect(find(host, 'main [role="group"][aria-label="Terminal"]')).toBeDefined();
  });

  it("opens more shells and closes one, like the task's tool", async () => {
    const { host } = await mountApp("/terminal", { api: withHome("/home/me/home") });
    await until(() => opened.length > 0);
    button(host, "+ New terminal").click();
    await until(() => opened.length === 2);
    expect(button(host, "Terminal 2").getAttribute("aria-pressed")).toBe("true");
    find(host, 'button[aria-label="Close terminal 2"]').click();
    await settle();
    expect(opened[1].closed).toBe(true);
    expect(opened[0].closed).toBe(false);
  });

  it("says so, with a link to Settings, when there is no home repo", async () => {
    const { host } = await mountApp("/terminal", { api: withHome(null) });
    await until(() => find(host, "main").textContent?.includes("No home repo is set") === true);
    expect(find(host, "main a").getAttribute("href")).toBe("/settings/projects");
    expect(opened).toHaveLength(0);
  });

  it("is reached from the phone's inbox, and works there", async () => {
    const { host } = await mountApp("/", { api: withHome("/home/me/home"), width: PHONE });
    const link = find(host, 'main a[href="/terminal"]');
    expect(link.textContent).toContain("Home terminal");
    link.click();
    await until(() => opened.length > 0);
    expect(find(host, "header h1").textContent).toBe("Home terminal");
  });
});
