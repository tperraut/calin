import type { SystemMemory } from "@calin/client/gen/SystemMemory";
import { fakeApi } from "@calin/client/testing/fixtures";
import { afterEach, describe, expect, it, vi } from "vite-plus/test";
import {
  createMemory,
  MEMORY_REFRESH_MS,
  cpuText,
  diskSpace,
  memorySpace,
  readingsOf,
  readingsText,
  spaceText,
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
  disk_free_bytes: 846 * GB,
  disk_total_bytes: 929 * GB,
  calin_disk: { worktrees_bytes: 18 * GB, tasks_bytes: 32 * GB, database_bytes: 162 * MB },
};

describe("the use of the machine as text", () => {
  const text = (space: ReturnType<typeof memorySpace>, short: boolean) =>
    space && spaceText(space, short);

  it("gives the machine's memory in use, its total and the share in use", () => {
    expect(text(memorySpace(use), false)).toBe("10.0 GB / 46.8 GB (21%)");
  });

  it("gives the disk's space left, its size and the share in use", () => {
    expect(text(diskSpace(use), false)).toBe("846 GB / 929 GB (9%)");
    expect(diskSpace({ ...use, disk_free_bytes: 0 })?.percent).toBe(100);
  });

  it("drops a unit that the total repeats when short", () => {
    expect(text(memorySpace(use), true)).toBe("10.0 / 46.8 GB (21%)");
    expect(text(diskSpace({ ...use, disk_free_bytes: 500 * MB }), true)).toBe(
      "500 MB / 929 GB (100%)",
    );
  });

  it("gives nothing where a size is not known", () => {
    expect(memorySpace({ ...use, machine_total_bytes: null })).toBeUndefined();
    expect(memorySpace({ ...use, machine_used_bytes: null })).toBeUndefined();
    expect(diskSpace({ ...use, disk_free_bytes: null })).toBeUndefined();
    expect(diskSpace({ ...use, disk_total_bytes: 0 })).toBeUndefined();
  });

  it("gives the processor's share, 0 included, or nothing where it is not known", () => {
    expect(cpuText(use)).toBe("23%");
    expect(cpuText({ ...use, cpu_percent: 0 })).toBe("0%");
    expect(cpuText({ ...use, cpu_percent: null })).toBeUndefined();
  });

  it("explains each number by resource, Calin's memory with the machine's", () => {
    expect(readingsText(readingsOf(use))).toBe(
      "Processor: 23% in use, All cores together. " +
        "Memory: 21% in use, 10.0 GB used of 46.8 GB, Used by Calin: 6.7 GB, Server: 142 MB, " +
        "Agents, terminals, git (94 processes): 6.6 GB. " +
        "Disk: 9% in use, 846 GB free of 929 GB, Used by Calin (estimate): 50.2 GB, " +
        "Worktrees: 18.0 GB, Task files, temporary ones included: 32.0 GB, Database: 162 MB.",
    );
    expect(readingsText(readingsOf({ ...use, children_count: 1 }))).toContain("(1 process)");
  });

  it("shows Calin's memory alone for an older server, whose answer has no machine fields", () => {
    const old = JSON.parse(
      `{"server_bytes":${142 * MB},"children_bytes":${158 * MB},"children_count":2}`,
    ) as SystemMemory;
    expect(readingsText(readingsOf(old))).toBe(
      "Memory: Used by Calin: 300 MB, Server: 142 MB, " +
        "Agents, terminals, git (2 processes): 158 MB.",
    );
  });

  it("leaves out Calin's disk space until the server has measured it", () => {
    expect(readingsText(readingsOf({ ...use, calin_disk: null }))).toMatch(
      /Disk: 9% in use, 846 GB free of 929 GB\.$/,
    );
  });

  it("leaves out what the server could not read", () => {
    const unread: SystemMemory = {
      server_bytes: 142 * MB,
      children_bytes: null,
      children_count: null,
      machine_used_bytes: null,
      machine_total_bytes: null,
      cpu_percent: null,
      disk_free_bytes: null,
      disk_total_bytes: null,
      calin_disk: null,
    };
    expect(readingsText(readingsOf(unread))).toBe("Memory: Used by Calin: 142 MB.");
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
