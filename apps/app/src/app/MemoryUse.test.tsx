import type { SystemMemory } from "@calin/client/gen/SystemMemory";
import { describe, expect, it } from "vite-plus/test";
import { mountApp, PHONE, until } from "../test/app";
import { find } from "../test/render";
import { memoryTip } from "./memory";

const MB = 1024 * 1024;
const GB = 1024 * MB;
const use: SystemMemory = {
  server_bytes: 142 * MB,
  children_bytes: 6.7 * GB - 142 * MB,
  children_count: 94,
  machine_used_bytes: 10 * GB,
  machine_total_bytes: 46.8 * GB,
  cpu_percent: 23,
};

const memory = { getSystemMemory: () => Promise.resolve(use) };

const item = (host: HTMLElement) => host.querySelector<HTMLElement>("footer [data-memory]");

describe("the use of the machine in the status bar", () => {
  it("shows the processor, then the memory, and explains them in full words", async () => {
    const { host } = await mountApp("/", { api: memory });
    await until(() => item(host) !== null);
    const shown = find(host, "footer [data-memory]");
    expect(shown.textContent).toContain("23%·6.7 GB / 10.0 GB / 46.8 GB (21%)");
    expect(
      [...shown.querySelectorAll<SVGElement>("[data-icon]")].map((i) => i.dataset.icon),
    ).toEqual(["cpu", "memory"]);
    expect(shown.getAttribute("aria-label")).toBe(memoryTip(use));
  });

  it("shows the memory alone where the processor's use is not known", async () => {
    const { host } = await mountApp("/", {
      api: { getSystemMemory: () => Promise.resolve({ ...use, cpu_percent: null }) },
    });
    await until(() => item(host) !== null);
    const shown = find(host, "footer [data-memory]");
    expect(shown.querySelector('[data-icon="cpu"]')).toBeNull();
    expect(shown.textContent).toContain("6.7 GB / 10.0 GB / 46.8 GB (21%)");
  });

  it("is on the right, before the day's cost", async () => {
    const { host } = await mountApp("/", { api: memory });
    await until(() => item(host) !== null);
    const cost = find(host, "footer a[data-usage-cost]");
    const shown = find(host, "footer [data-memory]");
    expect(shown.compareDocumentPosition(cost) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(shown.closest("footer > div:last-child")).toBe(cost.closest("footer > div:last-child"));
  });

  it("shows nothing, and no alert, while the server's answer fails", async () => {
    const { host } = await mountApp("/");
    expect(item(host)).toBeNull();
    expect(host.querySelector('[role="alert"]')).toBeNull();
  });
});

describe("the processor and memory row of Doctor", () => {
  it.each([
    ["desk", undefined],
    ["phone", PHONE],
  ])("lists every number in full words (%s)", async (_, width) => {
    const { host } = await mountApp("/settings/doctor", { width, api: memory });
    await until(() => host.querySelector("[data-memory-row]") !== null);
    const row = find(host, "[data-memory-row]");
    expect(row.textContent).toContain("Processor and memory");
    expect(row.textContent).toContain(memoryTip(use));
  });

  it("has no row before the first read", async () => {
    const { host } = await mountApp("/settings/doctor", { width: PHONE });
    expect(host.querySelector("[data-memory-row]")).toBeNull();
  });
});
