import type { GcloudLogin } from "@calin/client/gen/GcloudLogin";
import type { GcloudStatus } from "@calin/client/gen/GcloudStatus";
import { describe, expect, it, vi } from "vite-plus/test";
import { mountApp, PHONE, until } from "../test/app";
import { find } from "../test/render";

const URL = "https://accounts.google.com/o/oauth2/auth?x=1";

const status = (patch: Partial<GcloudStatus> = {}): GcloudStatus => ({
  installed: true,
  account: null,
  signed_in: false,
  login: null,
  ...patch,
});
const waiting = (patch: Partial<GcloudLogin> = {}): GcloudLogin => ({
  state: "waiting",
  url: URL,
  needs_code: false,
  problem: null,
  ...patch,
});

const button = (host: HTMLElement) =>
  host.querySelector<HTMLButtonElement>('[data-part="gcloud"] button');
const panel = () => document.querySelector<HTMLElement>('[data-part="gcloud-panel"]');

describe("the Google Cloud button", () => {
  it("is on the left of the status bar, after the task counts, and only when gcloud is installed", async () => {
    const absent = await mountApp("/", {
      api: { getGcloud: () => Promise.resolve(status({ installed: false })) },
    });
    expect(button(absent.host)).toBeNull();

    const { host } = await mountApp("/", { api: { getGcloud: () => Promise.resolve(status()) } });
    await until(() => button(host) !== null);
    const shown = find(host, 'footer [data-part="gcloud"]');
    expect(shown.parentElement?.firstElementChild).not.toBe(shown);
    expect(shown.closest("footer > div:first-child")).not.toBeNull();
    expect(find(shown, "button").getAttribute("aria-label")).toBe("Sign in to Google Cloud");
    expect(shown.querySelector('[data-part="gcloud-warning"]')).not.toBeNull();
  });

  it("starts the sign-in when signed out", async () => {
    const startGcloudLogin = vi.fn(() => Promise.resolve(status({ login: waiting() })));
    const { host } = await mountApp("/", {
      api: { getGcloud: () => Promise.resolve(status()), startGcloudLogin },
    });
    await until(() => button(host) !== null);
    button(host)?.click();
    await until(() => panel() !== null);
    expect(startGcloudLogin).toHaveBeenCalledWith({ remote: false });
    expect(panel()?.textContent).toContain("Waiting for the Google sign-in…");
    const link = find<HTMLAnchorElement>(document.body, '[data-part="gcloud-panel"] a');
    expect(link.textContent).toBe("Open the sign-in page");
    expect(link.getAttribute("href")).toBe(URL);
    expect(link.getAttribute("target")).toBe("_blank");
    expect(link.getAttribute("rel")).toBe("noopener noreferrer");
    expect(panel()?.querySelector("input")).toBeNull();
  });

  it("shows no link for a page that is not Google's, and cancels", async () => {
    const cancelGcloudLogin = vi.fn(() => Promise.resolve(status()));
    const { host } = await mountApp("/", {
      api: {
        getGcloud: () =>
          Promise.resolve(status({ login: waiting({ url: "https://evil.example/" }) })),
        cancelGcloudLogin,
      },
    });
    await until(() => panel() !== null);
    expect(panel()?.querySelector("a")).toBeNull();
    const cancel = [...(panel()?.querySelectorAll("button") ?? [])].find(
      (candidate) => candidate.textContent?.trim() === "Cancel",
    );
    cancel?.click();
    await until(() => cancelGcloudLogin.mock.calls.length === 1);
    await until(() => panel() === null);
    expect(button(host)).not.toBeNull();
  });

  it("takes the verification code of a remote sign-in", async () => {
    const sendGcloudLoginCode = vi.fn(() => Promise.resolve(status({ login: waiting() })));
    await mountApp("/", {
      api: {
        getGcloud: () => Promise.resolve(status({ login: waiting({ needs_code: true }) })),
        sendGcloudLoginCode,
      },
    });
    await until(() => panel()?.querySelector("input") != null);
    const input = find<HTMLInputElement>(document.body, 'input[aria-label="Verification code"]');
    input.value = "4/abc";
    input.dispatchEvent(new Event("input", { bubbles: true }));
    await until(() => input.value === "4/abc");
    find<HTMLFormElement>(document.body, '[data-part="gcloud-panel"] form').requestSubmit();
    await until(() => sendGcloudLoginCode.mock.calls.length === 1);
    expect(sendGcloudLoginCode).toHaveBeenCalledWith({ code: "4/abc" });
  });

  it("says who is signed in, and starts nothing, when signed in", async () => {
    const startGcloudLogin = vi.fn();
    const { host, data } = await mountApp("/", {
      api: {
        getGcloud: () => Promise.resolve(status({ account: "dev@example.com", signed_in: true })),
        startGcloudLogin,
      },
    });
    await until(() => button(host) !== null);
    const shown = find(host, 'footer [data-part="gcloud"]');
    expect(find(shown, "button").getAttribute("aria-label")).toBe(
      "Google Cloud: signed in as dev@example.com",
    );
    expect(shown.querySelector('[data-part="gcloud-warning"]')).toBeNull();
    button(host)?.click();
    await until(() => data.toasts.list().length === 1);
    expect(data.toasts.list()[0]?.text).toBe("Google Cloud is signed in as dev@example.com");
    expect(startGcloudLogin).not.toHaveBeenCalled();
  });

  it("is on the phone's home screen, next to the home terminal", async () => {
    const { host } = await mountApp("/", {
      width: PHONE,
      api: { getGcloud: () => Promise.resolve(status()) },
    });
    await until(() => button(host) !== null);
    const shown = find(host, '[data-part="gcloud"]');
    expect(host.querySelector("footer")).toBeNull();
    expect(shown.nextElementSibling?.textContent).toContain("Home terminal");
  });
});

describe("the Google Cloud check of Doctor", () => {
  it("offers to sign in when signed out", async () => {
    const startGcloudLogin = vi.fn(() => Promise.resolve(status({ login: waiting() })));
    const { host } = await mountApp("/settings/doctor", {
      width: PHONE,
      api: { getGcloud: () => Promise.resolve(status()), startGcloudLogin },
    });
    await until(() => host.textContent?.includes("gcloud auth login") === true);
    const sign = [...host.querySelectorAll("button")].find(
      (candidate) => candidate.textContent?.trim() === "Sign in",
    );
    sign?.click();
    await until(() => startGcloudLogin.mock.calls.length === 1);
    await until(() => panel() !== null);
  });
});
