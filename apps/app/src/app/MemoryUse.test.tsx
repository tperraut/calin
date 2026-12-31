import type { SystemMemory } from "@calin/client/gen/SystemMemory";
import { describe, expect, it } from "vite-plus/test";
import { mountApp, PHONE, until } from "../test/app";
import { find } from "../test/render";
import { readingsOf, readingsText } from "./memory";

const MB = 1024 * 1024;
const GB = 1024 * MB;
const use: SystemMemory = {
  server_bytes: 142 * MB,
  children_bytes: 6.7 * GB - 142 * MB,
  children_count: 94,
  machine_used_bytes: 10 * GB,
  machine_total_bytes: 46.8 * GB,
  cpu_percent: 23,
  disk_free_bytes: 846 * GB,
  disk_total_bytes: 929 * GB,
  calin_disk: { worktrees_bytes: 18 * GB, tasks_bytes: 32 * GB, database_bytes: 162 * MB },
};

const memory = { getSystemMemory: () => Promise.resolve(use) };

const item = (host: HTMLElement) => host.querySelector<HTMLElement>("footer [data-memory]");

describe("the use of the machine in the status bar", () => {
  it("shows the processor, the memory, then the disk, and names them for a screen reader", async () => {
    const { host } = await mountApp("/", { api: memory });
    await until(() => item(host) !== null);
    const shown = find(host, "footer [data-memory]");
    expect(shown.textContent).toContain("23%·10.0 GB / 46.8 GB (21%)");
    expect(shown.textContent).toContain("·846 GB / 929 GB (9%)");
    expect(
      [...shown.querySelectorAll<SVGElement>("[data-icon]")].map((i) => i.dataset.icon),
    ).toEqual(["cpu", "memory", "disk"]);
    expect(shown.getAttribute("aria-label")).toBe(readingsText(readingsOf(use)));
  });

  it("has a tooltip with one block per resource, its bar as long as its share", async () => {
    const { host } = await mountApp("/", { api: memory });
    await until(() => item(host) !== null);
    find(host, "footer [data-memory]").dispatchEvent(
      new PointerEvent("pointerover", { bubbles: true, pointerType: "mouse" }),
    );
    await until(() => document.querySelector('[role="tooltip"]') !== null);
    const blocks = [...document.querySelectorAll<HTMLElement>('[role="tooltip"] [data-reading]')];
    expect(blocks.map((block) => block.dataset.reading)).toEqual(["cpu", "memory", "disk"]);
    expect(
      blocks.map((block) => block.querySelector<HTMLElement>("[data-bar]")?.style.width),
    ).toEqual(["23%", "21%", "9%"]);
    expect(blocks[1]?.textContent).toContain("Used by Calin6.7 GB");
    expect(blocks[2]?.textContent).toContain("846 GB free of 929 GB");
    expect(blocks[2]?.textContent).toContain("Used by Calin (estimate)50.2 GB");
    expect(blocks[2]?.textContent).toContain("Worktrees18.0 GB");
  });

  it("opens its tooltip on keyboard focus", async () => {
    const { host } = await mountApp("/", { api: memory });
    await until(() => item(host) !== null);
    const shown = find(host, "footer [data-memory]");
    expect(shown.tabIndex).toBe(0);
    shown.focus();
    await until(() => document.querySelector('[role="tooltip"] [data-reading]') !== null);
  });

  it("leaves the disk out where its space is not known", async () => {
    const { host } = await mountApp("/", {
      api: { getSystemMemory: () => Promise.resolve({ ...use, disk_free_bytes: null }) },
    });
    await until(() => item(host) !== null);
    expect(find(host, "footer [data-memory]").querySelector('[data-icon="disk"]')).toBeNull();
  });

  it("shows the memory alone where the processor's use is not known", async () => {
    const { host } = await mountApp("/", {
      api: { getSystemMemory: () => Promise.resolve({ ...use, cpu_percent: null }) },
    });
    await until(() => item(host) !== null);
    const shown = find(host, "footer [data-memory]");
    expect(shown.querySelector('[data-icon="cpu"]')).toBeNull();
    expect(shown.textContent).toContain("10.0 GB / 46.8 GB (21%)");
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

describe("the machine row of Doctor", () => {
  it.each([
    ["desk", undefined],
    ["phone", PHONE],
  ])("lists every resource (%s)", async (_, width) => {
    const { host } = await mountApp("/settings/doctor", { width, api: memory });
    await until(() => host.querySelector("[data-memory-row]") !== null);
    const row = find(host, "[data-memory-row]");
    for (const text of ["10.0 GB used of 46.8 GB", "Used by Calin6.7 GB", "846 GB free of 929 GB"])
      expect(row.textContent).toContain(text);
  });

  it("has no row before the first read", async () => {
    const { host } = await mountApp("/settings/doctor", { width: PHONE });
    expect(host.querySelector("[data-memory-row]")).toBeNull();
  });
});
