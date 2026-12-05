import type { Api } from "@calin/client/api/http";
import type { BrowserStatus } from "@calin/client/gen/BrowserStatus";
import { makeBrowserStatus } from "@calin/client/testing/fixtures";
import { flush } from "solid-js";
import { describe, expect, it, vi } from "vite-plus/test";
import { mountApp, PHONE, until } from "../../test/app";
import { find, settle } from "../../test/render";

const PAIRED: BrowserStatus = makeBrowserStatus();
const NOT_PAIRED: BrowserStatus = makeBrowserStatus({ paired: false });
const CODE = "ABCD2345";

const button = (host: HTMLElement, name: string): HTMLButtonElement => {
  const found = [...host.querySelectorAll("button")].find(
    (one) => one.textContent?.trim() === name,
  );
  if (found === undefined) throw new Error(`no button ${name}`);
  return found;
};
const click = async (element: HTMLElement) => {
  element.click();
  flush();
  await settle();
};
const type = (input: HTMLInputElement, text: string) => {
  input.value = text;
  input.dispatchEvent(new Event("input", { bubbles: true }));
  flush();
};
const codeField = (host: HTMLElement) =>
  find<HTMLInputElement>(host, 'input[aria-label="Pairing code"]');

describe("Settings, This browser, in a paired browser", () => {
  const made = (minutes = 10) => ({ code: CODE, expires_at: Date.now() + minutes * 60_000 });

  it("makes a code only when asked, and shows it as a QR code, a link and text", async () => {
    const newPairingCode = vi.fn(() => Promise.resolve(made()));
    const { host } = await mountApp("/settings/browser", { api: { newPairingCode } });
    await until(() => host.textContent?.includes("Make a pairing link") === true);
    expect(host.textContent).toContain("Paired.");
    expect(newPairingCode).not.toHaveBeenCalled();

    await click(button(host, "Make a pairing link"));
    expect(newPairingCode).toHaveBeenCalledOnce();
    const link = `${window.location.origin}/pair#code=${CODE}`;
    expect(find(host, '[data-part="pairing-link"]').textContent).toBe(link);
    expect(find(host, '[data-part="pairing-code"]').textContent).toBe("ABCD-2345");
    const qr = find(host, 'svg[data-part="pairing-qr"]');
    expect(qr.getAttribute("role")).toBe("img");
    expect(qr.querySelector("path")?.getAttribute("d")).toMatch(/^M\d+ \d+h1v1h-1z/);
    expect(host.textContent).toContain("in 10 min");
    // The authorised devices are listed now: the page no longer says they cannot be.
    expect(host.textContent).toContain("Authorised devices");
    expect(host.textContent).not.toContain("not available yet");
  });

  it("copies the link", async () => {
    const writeText = vi.fn(() => Promise.resolve());
    Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
    try {
      const { host } = await mountApp("/settings/browser", {
        api: { newPairingCode: () => Promise.resolve(made()) },
      });
      await until(() => host.textContent?.includes("Make a pairing link") === true);
      await click(button(host, "Make a pairing link"));
      await click(button(host, "Copy link"));
      await until(() => host.textContent?.includes("Copied.") === true);
      expect(writeText).toHaveBeenCalledWith(`${window.location.origin}/pair#code=${CODE}`);
    } finally {
      Reflect.deleteProperty(navigator, "clipboard");
    }
  });

  it("says when the code expired, and makes a new one", async () => {
    const newPairingCode = vi
      .fn<Api["newPairingCode"]>()
      .mockResolvedValueOnce({ code: CODE, expires_at: Date.now() - 1 })
      .mockResolvedValueOnce(made());
    const { host } = await mountApp("/settings/browser", { api: { newPairingCode } });
    await until(() => host.textContent?.includes("Make a pairing link") === true);
    await click(button(host, "Make a pairing link"));
    expect(host.textContent).toContain("The last code expired.");
    expect(host.querySelector('[data-part="pairing-code"]')).toBeNull();
    await click(button(host, "Make a pairing link"));
    expect(find(host, '[data-part="pairing-code"]').textContent).toBe("ABCD-2345");
  });

  it("works on a phone, with the same parts", async () => {
    const { host } = await mountApp("/settings/browser", {
      width: PHONE,
      api: { newPairingCode: () => Promise.resolve(made()) },
    });
    await until(() => host.textContent?.includes("Make a pairing link") === true);
    await click(button(host, "Make a pairing link"));
    find(host, 'svg[data-part="pairing-qr"]');
    find(host, '[data-part="pairing-link"]');
  });
});

describe("Settings, This browser, in a browser that is not paired", () => {
  it("says so, and pairs with a typed code", async () => {
    let status = NOT_PAIRED;
    const pairBrowser = vi.fn((_code?: string) => {
      status = PAIRED;
      return Promise.resolve();
    });
    const { host, socket } = await mountApp("/settings/browser", {
      api: { getBrowser: () => Promise.resolve(status), pairBrowser },
    });
    await until(() => host.textContent?.includes("Not paired.") === true);
    expect(button(host, "Pair this browser").disabled).toBe(true);
    type(codeField(host), " abcd-2345 ");
    await click(button(host, "Pair this browser"));
    expect(pairBrowser).toHaveBeenCalledWith("abcd-2345");
    expect(socket.reconnects).toBe(1);
    await until(() => host.textContent?.includes("Make a pairing link") === true);
  });

  it("shows the server's refusal of a wrong code", async () => {
    const pairBrowser = vi.fn(() =>
      Promise.reject(new Error("the pairing code is wrong or expired")),
    );
    const { host, socket } = await mountApp("/settings/browser", {
      api: { getBrowser: () => Promise.resolve(NOT_PAIRED), pairBrowser },
    });
    await until(() => host.textContent?.includes("Not paired.") === true);
    type(codeField(host), "WRONGWRO");
    await click(button(host, "Pair this browser"));
    expect(find(host, '[role="alert"]').textContent).toContain("wrong or expired");
    expect(socket.reconnects).toBe(0);
  });
});

describe("/pair", () => {
  it("takes the code out of the address, and pairs only when Pair is pressed", async () => {
    const pairBrowser = vi.fn((_code?: string) => Promise.resolve());
    const { host } = await mountApp(`/pair#code=${CODE}`, {
      api: { getBrowser: () => Promise.resolve(NOT_PAIRED), pairBrowser },
    });
    await until(() => host.textContent?.includes("With Calin at") === true);
    expect(window.location.hash).toBe("");
    expect(window.location.pathname).toBe("/pair");
    expect(codeField(host).value).toBe(CODE);
    expect(pairBrowser).not.toHaveBeenCalled();

    await click(button(host, "Pair this browser"));
    expect(pairBrowser).toHaveBeenCalledWith(CODE);
    await until(() => window.location.pathname === "/");
  });

  it("asks for a code when the link has none, or one that is not a code", async () => {
    const { host } = await mountApp("/pair#code=Call%20this%20number", {
      api: { getBrowser: () => Promise.resolve(NOT_PAIRED) },
    });
    await until(() => host.textContent?.includes("Get a code") === true);
    expect(codeField(host).value).toBe("");
    expect(window.location.hash).toBe("");
  });

  it("leaves a browser that is paired already as it is", async () => {
    const pairBrowser = vi.fn(() => Promise.resolve());
    const { host } = await mountApp(`/pair#code=${CODE}`, {
      width: PHONE,
      api: { getBrowser: () => Promise.resolve(PAIRED), pairBrowser },
    });
    await until(() => host.textContent?.includes("paired with Calin already") === true);
    expect(host.querySelector('input[aria-label="Pairing code"]')).toBeNull();
    expect(pairBrowser).not.toHaveBeenCalled();
  });
});
