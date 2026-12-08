import type { SystemMemory } from "@calin/client/gen/SystemMemory";
import { fakeApi } from "@calin/client/testing/fixtures";
import { afterEach, describe, expect, it, vi } from "vite-plus/test";
import { createMemory, MEMORY_REFRESH_MS, memoryText, memoryTip, webMemoryBytes } from "./memory";

const MB = 1024 * 1024;
const server: SystemMemory = {
  server_bytes: 142 * MB,
  children_bytes: 1.2 * 1024 * MB,
  children_count: 5,
};

describe("the memory of this page", () => {
  it("reads the JavaScript heap where the browser has it (Chromium)", async () => {
    const perf = { memory: { usedJSHeapSize: 85 * MB } } as unknown as Performance;
    expect(await webMemoryBytes(perf, false)).toBe(85 * MB);
  });

  it("says nothing where the browser has nothing, and never throws", async () => {
    expect(await webMemoryBytes({} as Performance, false)).toBeUndefined();
    const broken = {
      get memory(): never {
        throw new Error("blocked");
      },
    } as unknown as Performance;
    expect(await webMemoryBytes(broken, false)).toBeUndefined();
  });

  it("uses the whole-page measure only when the page is cross-origin isolated", async () => {
    const measure = vi.fn(() => Promise.resolve({ bytes: 300 * MB }));
    const perf = {
      memory: { usedJSHeapSize: 85 * MB },
      measureUserAgentSpecificMemory: measure,
    } as unknown as Performance;
    expect(await webMemoryBytes(perf, false)).toBe(85 * MB);
    expect(measure).not.toHaveBeenCalled();
    expect(await webMemoryBytes(perf, true)).toBe(300 * MB);
    const failing = {
      memory: { usedJSHeapSize: 85 * MB },
      measureUserAgentSpecificMemory: () => Promise.reject(new Error("no")),
    } as unknown as Performance;
    expect(await webMemoryBytes(failing, true)).toBe(85 * MB);
  });
});

describe("the memory line", () => {
  it("names both numbers, or the server alone", () => {
    expect(memoryText(85 * MB, server, false)).toBe("web 85.0 MB · server 142.0 MB");
    expect(memoryText(undefined, server, false)).toBe("server 142.0 MB");
    expect(memoryText(85 * MB, undefined, false)).toBe("web 85.0 MB");
    expect(memoryText(undefined, undefined, false)).toBeUndefined();
  });

  it("drops the labels and the repeated unit when short", () => {
    expect(memoryText(85 * MB, server, true)).toBe("85.0 · 142.0 MB");
    expect(memoryText(85 * MB, { ...server, server_bytes: 2048 * MB }, true)).toBe(
      "85.0 MB · 2.0 GB",
    );
    expect(memoryText(undefined, server, true)).toBe("142.0 MB");
  });

  it("explains each number in full words, and says when the browser reports nothing", () => {
    const tip = memoryTip(85 * MB, server);
    expect(tip).toContain(
      "Memory used by this page (JavaScript heap, as the browser reports it): 85.0 MB",
    );
    expect(tip).toContain("Memory used by the Calin server process (resident memory): 142.0 MB");
    expect(tip).toContain("Processes Calin started (agents, terminals, git): 1.2 GB, 5 processes");
    expect(memoryTip(undefined, { ...server, children_count: 1 })).toContain(
      "This browser does not report the memory of a page.",
    );
    expect(memoryTip(undefined, { ...server, children_count: 1 })).toContain("1 process");
    expect(
      memoryTip(undefined, { server_bytes: 1, children_bytes: null, children_count: null }),
    ).not.toContain("Processes Calin started");
  });
});

describe("the memory store", () => {
  afterEach(() => {
    vi.useRealTimers();
    Object.defineProperty(document, "hidden", { configurable: true, value: false });
  });

  const hide = (hidden: boolean) => {
    Object.defineProperty(document, "hidden", { configurable: true, value: hidden });
    document.dispatchEvent(new Event("visibilitychange"));
  };

  it("reads at once, then every ten seconds, and stops", async () => {
    vi.useFakeTimers();
    const getSystemMemory = vi.fn(() => Promise.resolve(server));
    const store = createMemory(fakeApi({ getSystemMemory }), () => Promise.resolve(85 * MB));
    const stop = store.start();
    await vi.advanceTimersByTimeAsync(0);
    expect(store.server()).toEqual(server);
    expect(store.web()).toBe(85 * MB);
    await vi.advanceTimersByTimeAsync(MEMORY_REFRESH_MS);
    expect(getSystemMemory).toHaveBeenCalledTimes(2);
    stop();
    await vi.advanceTimersByTimeAsync(MEMORY_REFRESH_MS * 3);
    expect(getSystemMemory).toHaveBeenCalledTimes(2);
  });

  it("shows no web number where the browser has none", async () => {
    const store = createMemory(fakeApi({ getSystemMemory: () => Promise.resolve(server) }), () =>
      Promise.resolve(undefined),
    );
    await store.refresh();
    expect(store.web()).toBeUndefined();
    expect(store.server()).toEqual(server);
  });

  it("pauses while the tab is hidden and reads again when it shows", async () => {
    vi.useFakeTimers();
    const getSystemMemory = vi.fn(() => Promise.resolve(server));
    const store = createMemory(fakeApi({ getSystemMemory }), () => Promise.resolve(1));
    const stop = store.start();
    await vi.advanceTimersByTimeAsync(0);
    hide(true);
    await vi.advanceTimersByTimeAsync(MEMORY_REFRESH_MS * 3);
    expect(getSystemMemory).toHaveBeenCalledTimes(1);
    hide(false);
    await vi.advanceTimersByTimeAsync(0);
    expect(getSystemMemory).toHaveBeenCalledTimes(2);
    stop();
  });

  it("keeps the last value when a read fails", async () => {
    const getSystemMemory = vi
      .fn<() => Promise<SystemMemory>>()
      .mockResolvedValueOnce(server)
      .mockRejectedValueOnce(new Error("offline"));
    const readWeb = vi
      .fn<() => Promise<number | undefined>>()
      .mockResolvedValueOnce(85 * MB)
      .mockRejectedValueOnce(new Error("blocked"));
    const store = createMemory(fakeApi({ getSystemMemory }), readWeb);
    await store.refresh();
    await store.refresh();
    expect(store.server()).toEqual(server);
    expect(store.web()).toBe(85 * MB);
  });
});
