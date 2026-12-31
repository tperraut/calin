import { describe, expect, it, vi } from "vite-plus/test";
import { makeUpdateStatus } from "../testing/fixtures";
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
      disk_free_bytes: 5000,
      disk_total_bytes: 8000,
      calin_disk: { worktrees_bytes: 300, tasks_bytes: 200, database_bytes: 100 },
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

  it("reads and asks for the update status, and applies the version it was given a token for", async () => {
    const status = makeUpdateStatus({ running_tasks: 2 });
    const answer = (body: unknown, code: number) =>
      new Response(body === undefined ? null : JSON.stringify(body), { status: code });
    const fetchFn = vi.fn<FetchLike>((input, init) => {
      if (input.endsWith("/confirmations")) return Promise.resolve(answer({ token: "t1" }, 201));
      const applies = input.endsWith("/update") && init?.method === "POST";
      return Promise.resolve(applies ? answer(undefined, 202) : answer(status, 200));
    });
    const api = createApi(fetchFn);
    expect(await api.getUpdate()).toEqual(status);
    expect(await api.checkForUpdate()).toEqual(status);
    await api.applyUpdate("1.1.0");
    expect(
      fetchFn.mock.calls.map(([input, init]) => [
        init?.method,
        input,
        init?.body,
        (init?.headers as Record<string, string> | undefined)?.["x-calin-confirm"],
      ]),
    ).toEqual([
      ["GET", "/api/v1/update", undefined, undefined],
      ["POST", "/api/v1/update/check", undefined, undefined],
      ["POST", "/api/v1/confirmations", '{"action":"update","version":"1.1.0"}', undefined],
      ["POST", "/api/v1/update", '{"version":"1.1.0"}', "t1"],
    ]);
  });
});
