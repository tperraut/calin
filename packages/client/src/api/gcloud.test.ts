import { describe, expect, it, vi } from "vite-plus/test";
import type { GcloudStatus } from "../gen/GcloudStatus";
import { createApi, type FetchLike } from "./http";

const status: GcloudStatus = {
  installed: true,
  account: null,
  signed_in: false,
  login: { state: "waiting", url: null, needs_code: true, problem: null },
};

function answering() {
  return vi.fn<FetchLike>(() =>
    Promise.resolve(
      new Response(JSON.stringify(status), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      }),
    ),
  );
}

describe("http api: gcloud", () => {
  it("reads the status and starts, answers and stops a sign-in", async () => {
    const fetchFn = answering();
    const api = createApi(fetchFn);
    expect(await api.getGcloud()).toEqual(status);
    expect(await api.startGcloudLogin({ remote: true })).toEqual(status);
    expect(await api.sendGcloudLoginCode({ code: "4/abc" })).toEqual(status);
    expect(await api.cancelGcloudLogin()).toEqual(status);
    expect(fetchFn.mock.calls.map(([input, init]) => [init?.method, input, init?.body])).toEqual([
      ["GET", "/api/v1/gcloud", undefined],
      ["POST", "/api/v1/gcloud/login", JSON.stringify({ remote: true })],
      ["POST", "/api/v1/gcloud/login/code", JSON.stringify({ code: "4/abc" })],
      ["DELETE", "/api/v1/gcloud/login", undefined],
    ]);
  });
});
