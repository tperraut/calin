import { describe, expect, it, vi } from "vite-plus/test";
import type { SystemMemory } from "../gen/SystemMemory";
import { createApi, type FetchLike } from "./http";

describe("http api: system", () => {
  it("reads the memory use from GET /system/memory", async () => {
    const memory: SystemMemory = {
      server_bytes: 1000,
      children_bytes: 50,
      children_count: 2,
      machine_used_bytes: 3000,
      machine_total_bytes: 9000,
      cpu_percent: 23,
    };
    const fetchFn = vi.fn<FetchLike>(() =>
      Promise.resolve(
        new Response(JSON.stringify(memory), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        }),
      ),
    );
    expect(await createApi(fetchFn).getSystemMemory()).toEqual(memory);
    expect(fetchFn.mock.calls.map(([input, init]) => [init?.method, input])).toEqual([
      ["GET", "/api/v1/system/memory"],
    ]);
  });
});
