import type { Api } from "@calin/client/api/http";
import type { BrowserStatus } from "@calin/client/gen/BrowserStatus";
import { makeBrowserStatus } from "@calin/client/testing/fixtures";
import type { PairedBrowserInfo } from "@calin/client/gen/PairedBrowserInfo";
import { flush } from "solid-js";
import { describe, expect, it, vi } from "vite-plus/test";
import { mountApp, PHONE, until } from "../../test/app";
import { find, settle } from "../../test/render";

const PAIRED: BrowserStatus = makeBrowserStatus();
const NOT_PAIRED: BrowserStatus = makeBrowserStatus({ paired: false });
const FIREFOX = "Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0";
const SAFARI =
  "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1";

const mine: PairedBrowserInfo = {
  id: "mine",
  paired_with: "first",
  user_agent: FIREFOX,
  paired_at: Date.now() - 3 * 86_400_000,
  last_seen_at: Date.now(),
  current: true,
};
const phone: PairedBrowserInfo = {
  id: "phone",
  paired_with: "code",
  user_agent: SAFARI,
  paired_at: Date.now() - 3_600_000,
  last_seen_at: Date.now() - 600_000,
  current: false,
};

const click = async (element: HTMLElement) => {
  element.click();
  flush();
  await settle();
};
const buttonNamed = (host: ParentNode, name: string): HTMLButtonElement => {
  const found = [...host.querySelectorAll("button")].find(
    (one) => one.getAttribute("aria-label") === name || one.textContent?.trim() === name,
  );
  if (found === undefined) throw new Error(`no button ${name}`);
  return found;
};
const dialog = () => find(document.body, '[role="dialog"]');
const rows = (host: HTMLElement) => [...host.querySelectorAll('[data-part="device"]')];

describe("Authorised devices, in local mode", () => {
  it("lists the paired browsers, this one tagged, and revokes another after asking", async () => {
    let listed = [mine, phone];
    const revokeBrowser = vi.fn<Api["revokeBrowser"]>((id) => {
      listed = listed.filter((one) => one.id !== id);
      return Promise.resolve();
    });
    const { host } = await mountApp("/settings/browser", {
      api: { listBrowsers: () => Promise.resolve(listed), revokeBrowser },
    });
    await until(() => rows(host).length === 2);
    const [first, second] = rows(host);
    expect(first.textContent).toContain("Firefox on Linux");
    expect(first.textContent).toContain("This browser");
    expect(first.textContent).toContain("First browser, no code");
    expect(first.textContent).toContain("Paired 3 d ago");
    expect(second.textContent).toContain("Safari on iOS");
    expect(second.textContent).toContain("Paired with a code");
    expect(second.textContent).toContain("Last seen 10 min ago");
    expect(second.textContent).not.toContain("This browser");
    // Nothing that is not an id.
    expect(second.getAttribute("data-device-id")).toBe("phone");

    await click(buttonNamed(second, "Revoke Safari on iOS"));
    expect(dialog().getAttribute("aria-label")).toBe("Revoke “Safari on iOS”?");
    expect(dialog().textContent).toContain("at once");
    expect(revokeBrowser).not.toHaveBeenCalled();
    await click(buttonNamed(dialog(), "Revoke the browser"));
    expect(revokeBrowser).toHaveBeenCalledWith("phone", false);
    await until(() => rows(host).length === 1);
    expect(document.querySelector('[role="dialog"]')).toBeNull();
  });

  it("keeps the only paired browser, and says why", async () => {
    const revokeBrowser = vi.fn(() => Promise.resolve());
    const { host } = await mountApp("/settings/browser", {
      api: { listBrowsers: () => Promise.resolve([mine]), revokeBrowser },
    });
    await until(() => rows(host).length === 1);
    const revoke = buttonNamed(host, "Revoke this browser");
    expect(revoke.getAttribute("aria-disabled")).toBe("true");
    await click(revoke);
    expect(document.querySelector('[role="dialog"]')).toBeNull();
    expect(revokeBrowser).not.toHaveBeenCalled();
    expect(host.textContent).toContain("delete browsers.json");
  });

  it("revokes this browser after a sharper warning, then shows it is not paired", async () => {
    let status = PAIRED;
    const revokeBrowser = vi.fn<Api["revokeBrowser"]>(() => {
      status = NOT_PAIRED;
      return Promise.resolve();
    });
    const { host } = await mountApp("/settings/browser", {
      api: {
        getBrowser: () => Promise.resolve(status),
        listBrowsers: () => Promise.resolve([mine, phone]),
        revokeBrowser,
      },
    });
    await until(() => rows(host).length === 2);
    await click(buttonNamed(host, "Revoke this browser"));
    expect(dialog().getAttribute("aria-label")).toBe("Revoke this browser?");
    expect(dialog().textContent).toContain("until it pairs again");
    await click(buttonNamed(dialog(), "Revoke this browser"));
    expect(revokeBrowser).toHaveBeenCalledWith("mine", true);
    await until(() => host.textContent?.includes("Not paired.") === true);
    expect(rows(host)).toEqual([]);
  });

  it("shows the server's refusal in the dialog, and revokes nothing", async () => {
    const revokeBrowser = vi.fn(() =>
      Promise.reject(new Error("this is the only paired browser: pair another one")),
    );
    const { host } = await mountApp("/settings/browser", {
      api: { listBrowsers: () => Promise.resolve([mine, phone]), revokeBrowser },
    });
    await until(() => rows(host).length === 2);
    await click(buttonNamed(host, "Revoke Safari on iOS"));
    await click(buttonNamed(dialog(), "Revoke the browser"));
    await until(() => dialog().textContent?.includes("Not revoked") === true);
    expect(rows(host)).toHaveLength(2);
  });

  it("fits a phone", async () => {
    const { host } = await mountApp("/settings/browser", {
      width: PHONE,
      api: { listBrowsers: () => Promise.resolve([mine, phone]) },
    });
    await until(() => rows(host).length === 2);
    expect(buttonNamed(host, "Revoke Safari on iOS").className).toContain("min-h-11");
  });
});

describe("Authorised devices, in public mode", () => {
  const signedIn = {
    me: () =>
      Promise.resolve({
        mode: "public" as const,
        identity: "alice@example.com",
        device_token: false,
      }),
    getBrowser: () => Promise.resolve(makeBrowserStatus({ public: true, paired: false })),
    listAuthSessions: () =>
      Promise.resolve([
        {
          id: "s1",
          user_agent: FIREFOX,
          created_at: Date.now(),
          last_used_at: Date.now(),
          current: true,
        },
        {
          id: "s2",
          user_agent: SAFARI,
          created_at: Date.now(),
          last_used_at: Date.now(),
          current: false,
        },
      ]),
  };

  it("lists sessions and tokens, revokes each kind, and signs this browser out", async () => {
    let tokens = [{ id: "t1", name: "Laptop CLI", created_at: Date.now(), last_used_at: null }];
    const revokeDeviceToken = vi.fn((id: string) => {
      tokens = tokens.filter((one) => one.id !== id);
      return Promise.resolve();
    });
    const revokeAuthSession = vi.fn(() => Promise.resolve());
    const logout = vi.fn(() => Promise.resolve());
    const { host } = await mountApp("/settings/browser", {
      api: {
        ...signedIn,
        listDeviceTokens: () => Promise.resolve(tokens),
        revokeDeviceToken,
        revokeAuthSession,
        logout,
      },
    });
    await until(() => rows(host).length === 3);
    expect(rows(host).map((row) => row.getAttribute("data-device-id"))).toEqual(["s1", "s2", "t1"]);
    expect(rows(host)[2].textContent).toContain("Never used");

    await click(buttonNamed(host, "Revoke the token Laptop CLI"));
    await click(buttonNamed(dialog(), "Revoke the token"));
    expect(revokeDeviceToken).toHaveBeenCalledWith("t1");
    await until(() => rows(host).length === 2);

    await click(buttonNamed(host, "Sign out Safari on iOS"));
    await click(buttonNamed(dialog(), "Sign out the browser"));
    expect(revokeAuthSession).toHaveBeenCalledWith("s2");

    await click(buttonNamed(host, "Sign out this browser"));
    expect(dialog().textContent).toContain("Sign in again");
    await click(buttonNamed(dialog(), "Sign out"));
    expect(logout).toHaveBeenCalledOnce();
    expect(revokeAuthSession).toHaveBeenCalledTimes(1);
  });

  it("creates a device token and shows its secret once", async () => {
    const createDeviceToken = vi.fn<Api["createDeviceToken"]>((body) =>
      Promise.resolve({
        token: "calin_secretvalue",
        info: { id: "t2", name: body.name, created_at: Date.now(), last_used_at: null },
      }),
    );
    const { host } = await mountApp("/settings/browser", {
      api: { ...signedIn, listDeviceTokens: () => Promise.resolve([]), createDeviceToken },
    });
    await until(() => rows(host).length === 2);
    const name = find<HTMLInputElement>(host, 'input[aria-label="Name of the new token"]');
    await click(buttonNamed(host, "Create token"));
    expect(host.textContent).toContain("Give the token a name.");
    expect(createDeviceToken).not.toHaveBeenCalled();
    name.value = " CI runner ";
    name.dispatchEvent(new Event("input", { bubbles: true }));
    flush();
    await click(buttonNamed(host, "Create token"));
    expect(createDeviceToken).toHaveBeenCalledWith({ name: "CI runner" });
    const shown = find(host, '[aria-label="New device token"]');
    expect(shown.textContent).toContain("calin_secretvalue");
    expect(shown.textContent).toContain("only time");
    await click(buttonNamed(shown, "Done"));
    expect(host.textContent).not.toContain("calin_secretvalue");
  });
});
