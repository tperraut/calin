import { describe, expect, it, vi } from "vite-plus/test";
import { makeBrowserStatus } from "../testing/fixtures";
import { pairIfFirst } from "./pairing";

describe("pairIfFirst", () => {
  it("pairs the first browser of a local server", async () => {
    const pairBrowser = vi.fn(() => Promise.resolve());
    const getBrowser = () => Promise.resolve(makeBrowserStatus({ paired: false, first: true }));
    expect(await pairIfFirst({ getBrowser, pairBrowser })).toBe(true);
    expect(pairBrowser).toHaveBeenCalledWith();
  });

  it("leaves a browser alone once another one paired", async () => {
    const pairBrowser = vi.fn(() => Promise.resolve());
    const getBrowser = () => Promise.resolve(makeBrowserStatus({ paired: false }));
    expect(await pairIfFirst({ getBrowser, pairBrowser })).toBe(false);
    expect(pairBrowser).not.toHaveBeenCalled();
  });

  it("says no when the server cannot be asked", async () => {
    const getBrowser = () => Promise.reject(new Error("offline"));
    expect(await pairIfFirst({ getBrowser, pairBrowser: vi.fn() })).toBe(false);
  });
});
