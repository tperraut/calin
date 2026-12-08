import type { SystemMemory } from "@calin/client/gen/SystemMemory";
import { afterEach, describe, expect, it } from "vite-plus/test";
import { mountApp, PHONE, until } from "../test/app";
import { find } from "../test/render";

const MB = 1024 * 1024;
const server: SystemMemory = {
  server_bytes: 142 * MB,
  children_bytes: 1.2 * 1024 * MB,
  children_count: 5,
};
const memory = { getSystemMemory: () => Promise.resolve(server) };

// Chromium's `performance.memory`, which no other browser (and no test DOM) has.
const setHeap = (bytes: number | undefined) =>
  Object.defineProperty(performance, "memory", {
    configurable: true,
    value: bytes === undefined ? undefined : { usedJSHeapSize: bytes },
  });

afterEach(() => setHeap(undefined));

const item = (host: HTMLElement) => host.querySelector<HTMLElement>("footer [data-memory]");

describe("the memory item of the status bar", () => {
  it("shows both numbers and explains them in full words", async () => {
    setHeap(85 * MB);
    const { host } = await mountApp("/", { api: memory });
    await until(() => item(host) !== null);
    const shown = find(host, "footer [data-memory]");
    expect(shown.textContent).toContain("web 85.0 MB · server 142.0 MB");
    expect(shown.textContent).toContain("85.0 · 142.0 MB");
    expect(find(shown, "[data-icon]").dataset.icon).toBe("memory");
    const label = shown.getAttribute("aria-label");
    expect(label).toContain(
      "Memory used by this page (JavaScript heap, as the browser reports it)",
    );
    expect(label).toContain("Memory used by the Calin server process (resident memory)");
    expect(label).toContain("agents, terminals, git): 1.2 GB, 5 processes");
  });

  it("shows the server alone, and says the browser reports nothing, where there is no heap", async () => {
    const { host } = await mountApp("/", { api: memory });
    await until(() => item(host) !== null);
    const shown = find(host, "footer [data-memory]");
    expect(shown.textContent).toContain("server 142.0 MB");
    expect(shown.textContent).not.toContain("web");
    expect(shown.getAttribute("aria-label")).toContain(
      "This browser does not report the memory of a page.",
    );
  });

  it("is on the right, before the day's cost", async () => {
    const { host } = await mountApp("/", { api: memory });
    await until(() => item(host) !== null);
    const cost = find(host, "footer a[data-usage-cost]");
    const shown = find(host, "footer [data-memory]");
    expect(shown.compareDocumentPosition(cost) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(shown.closest("footer > div:last-child")).toBe(cost.closest("footer > div:last-child"));
  });

  it("shows nothing, and no alert, while the server's answer fails and the browser has none", async () => {
    const { host } = await mountApp("/");
    expect(item(host)).toBeNull();
    expect(host.querySelector('[role="alert"]')).toBeNull();
  });
});

describe("the memory row of Doctor", () => {
  it.each([
    ["desk", undefined],
    ["phone", PHONE],
  ])("lists both numbers in full words (%s)", async (_, width) => {
    setHeap(85 * MB);
    const { host } = await mountApp("/settings/doctor", { width, api: memory });
    await until(() => host.querySelector("[data-memory-row]") !== null);
    const row = find(host, "[data-memory-row]");
    expect(row.textContent).toContain("Memory");
    expect(row.textContent).toContain("Memory used by this page (JavaScript heap");
    expect(row.textContent).toContain("Memory used by the Calin server process");
    expect(row.textContent).toContain("142.0 MB");
  });

  it("has no row before the first read", async () => {
    const { host } = await mountApp("/settings/doctor", { width: PHONE });
    expect(host.querySelector("[data-memory-row]")).toBeNull();
  });
});
