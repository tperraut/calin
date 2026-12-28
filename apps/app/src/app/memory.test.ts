import type { SystemMemory } from "@calin/client/gen/SystemMemory";
import { fakeApi } from "@calin/client/testing/fixtures";
import { afterEach, describe, expect, it, vi } from "vite-plus/test";
import {
  createMemory,
  MEMORY_REFRESH_MS,
  cpuText,
  memoryPercent,
  memoryText,
  memoryTip,
} from "./memory";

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

describe("the use of the machine as text", () => {
  it("gives Calin's memory, the machine's in use, its total and the share in use", () => {
    expect(memoryText(use, false)).toBe("6.7 GB / 10.0 GB / 46.8 GB (21%)");
  });

  it("writes a unit they share once when short", () => {
    expect(memoryText(use, true)).toBe("6.7 / 10.0 / 46.8 GB (21%)");
    expect(memoryText({ ...use, children_bytes: 0 }, true)).toBe(
      "142 MB / 10.0 GB / 46.8 GB (21%)",
    );
  });

  it("gives Calin's memory alone where the machine's is not known", () => {
    expect(memoryText({ ...use, machine_total_bytes: null }, false)).toBe("6.7 GB");
    expect(memoryText({ ...use, machine_used_bytes: null }, true)).toBe("6.7 GB");
  });

  it("gives the share of the machine's memory in use alone, or nothing where it is not known", () => {
    expect(memoryPercent(use)).toBe("21%");
    expect(memoryPercent({ ...use, machine_total_bytes: null })).toBeUndefined();
  });

  it("gives the processor's share, 0 included, or nothing where it is not known", () => {
    expect(cpuText(use)).toBe("23%");
    expect(cpuText({ ...use, cpu_percent: 0 })).toBe("0%");
    expect(cpuText({ ...use, cpu_percent: null })).toBeUndefined();
  });

  it("explains each number in full words", () => {
    expect(memoryTip(use)).toBe(
      "Processor of this machine, all cores together: 23% in use. " +
        "Memory used by Calin and everything it started: 6.7 GB. " +
        "Of it, the server: 142 MB; agents, terminals and git: 6.6 GB, 94 processes. " +
        "Memory in use on this machine, by Calin and everything else: 10.0 GB of 46.8 GB (21%).",
    );
    expect(memoryTip({ ...use, children_count: 1 })).toContain("1 process.");
  });

  it("shows Calin's memory alone for an older server, whose answer has no machine fields", () => {
    const old = JSON.parse(
      `{"server_bytes":${142 * MB},"children_bytes":${158 * MB},"children_count":2}`,
    ) as SystemMemory;
    expect(cpuText(old)).toBeUndefined();
    expect(memoryPercent(old)).toBeUndefined();
    expect(memoryText(old, false)).toBe("300 MB");
    expect(memoryTip(old)).toBe(
      "Memory used by Calin and everything it started: 300 MB. " +
        "Of it, the server: 142 MB; agents, terminals and git: 158 MB, 2 processes.",
    );
  });

  it("leaves out what the server could not read", () => {
    expect(
      memoryTip({
        server_bytes: 142 * MB,
        children_bytes: null,
        children_count: null,
        machine_used_bytes: null,
        machine_total_bytes: null,
        cpu_percent: null,
      }),
    ).toBe("Memory used by Calin and everything it started: 142 MB.");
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
    const getSystemMemory = vi.fn(() => Promise.resolve(use));
    const store = createMemory(fakeApi({ getSystemMemory }));
    const stop = store.start();
    await vi.advanceTimersByTimeAsync(0);
    expect(store.use()).toEqual(use);
    await vi.advanceTimersByTimeAsync(MEMORY_REFRESH_MS);
    expect(getSystemMemory).toHaveBeenCalledTimes(2);
    stop();
    await vi.advanceTimersByTimeAsync(MEMORY_REFRESH_MS * 3);
    expect(getSystemMemory).toHaveBeenCalledTimes(2);
  });

  it("pauses while the tab is hidden and reads again when it shows", async () => {
    vi.useFakeTimers();
    const getSystemMemory = vi.fn(() => Promise.resolve(use));
    const store = createMemory(fakeApi({ getSystemMemory }));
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
      .mockResolvedValueOnce(use)
      .mockRejectedValueOnce(new Error("offline"));
    const store = createMemory(fakeApi({ getSystemMemory }));
    await store.refresh();
    await store.refresh();
    expect(store.use()).toEqual(use);
  });
});
