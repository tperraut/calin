import { describe, expect, it, vi } from "vite-plus/test";
import { makeBrowserStatus } from "../testing/fixtures";
import { createApi, HttpError, type FetchLike } from "./http";

// Confirmed actions (GitHub work spec, section 7): a token first, then the action with it.

const json = (body: unknown, status = 200): Response =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });

const HEADER = "x-calin-confirm";

function setup(answer: (path: string, init?: RequestInit) => Response) {
  let issued = 0;
  const fetchFn = vi.fn<FetchLike>((input, init) => {
    if (input.endsWith("/confirmations")) {
      issued += 1;
      return Promise.resolve(json({ token: `t${issued}`, expires_at: 0 }, 201));
    }
    return Promise.resolve(answer(input, init));
  });
  const calls = () =>
    fetchFn.mock.calls.map(([input, init]) => {
      const headers = (init?.headers ?? {}) as Record<string, string>;
      return [init?.method, input, init?.body, headers[HEADER]];
    });
  return { api: createApi(fetchFn), calls };
}

const none = () => new Response(null, { status: 204 });

describe("confirmed actions", () => {
  it("asks for a token bound to each action, then sends the action with it", async () => {
    const { api, calls } = setup((path) =>
      path.endsWith("/comments")
        ? json({ author: null, body: "hi", created_at: 1, url: null }, 201)
        : none(),
    );
    await api.commentWork("api", "issue", 4, "hi");
    await api.setIssueState("api", 4, "closed");
    await api.markReady("api", 6);
    await api.requestReview("api", 6, "octocat");
    await api.rerunFailed("api", 9005);
    await api.moveProjectItem("item 1", "done");
    await api.addToProject({ repo_id: "api", kind: "issue", number: 3 });
    await api.forgetAttachment("a1");
    await api.deleteAttachment("s1", "a2");
    expect(calls()).toEqual([
      [
        "POST",
        "/api/v1/confirmations",
        '{"action":"comment","repo_id":"api","kind":"issue","number":4}',
        undefined,
      ],
      ["POST", "/api/v1/repos/api/issues/4/comments", '{"body":"hi"}', "t1"],
      [
        "POST",
        "/api/v1/confirmations",
        '{"action":"issue_state","repo_id":"api","number":4,"state":"closed"}',
        undefined,
      ],
      ["POST", "/api/v1/repos/api/issues/4/state", '{"state":"closed"}', "t2"],
      [
        "POST",
        "/api/v1/confirmations",
        '{"action":"mark_ready","repo_id":"api","number":6}',
        undefined,
      ],
      ["POST", "/api/v1/repos/api/pull-requests/6/ready", undefined, "t3"],
      [
        "POST",
        "/api/v1/confirmations",
        '{"action":"request_review","repo_id":"api","number":6,"reviewer":"octocat"}',
        undefined,
      ],
      ["POST", "/api/v1/repos/api/pull-requests/6/reviewers", '{"reviewer":"octocat"}', "t4"],
      [
        "POST",
        "/api/v1/confirmations",
        '{"action":"rerun","repo_id":"api","run_id":9005}',
        undefined,
      ],
      ["POST", "/api/v1/repos/api/runs/9005/rerun", undefined, "t5"],
      [
        "POST",
        "/api/v1/confirmations",
        '{"action":"project_move","item_id":"item 1","status_id":"done"}',
        undefined,
      ],
      ["POST", "/api/v1/project/items/item%201/status", '{"status_id":"done"}', "t6"],
      [
        "POST",
        "/api/v1/confirmations",
        '{"action":"project_add","repo_id":"api","kind":"issue","number":3}',
        undefined,
      ],
      ["POST", "/api/v1/project/items", '{"repo_id":"api","kind":"issue","number":3}', "t7"],
      [
        "POST",
        "/api/v1/confirmations",
        '{"action":"forget_attachment","attachment_id":"a1"}',
        undefined,
      ],
      ["DELETE", "/api/v1/attachments/a1", undefined, "t8"],
      [
        "POST",
        "/api/v1/confirmations",
        '{"action":"delete_attachment","session_id":"s1","attachment_id":"a2"}',
        undefined,
      ],
      ["DELETE", "/api/v1/sessions/s1/attachments/a2", undefined, "t9"],
    ]);
  });

  it("binds worktree removal and workflow saving to every choice made", async () => {
    const { api, calls } = setup((path) =>
      path.endsWith("/remove")
        ? json({ removed: [], refused: [] })
        : json({ id: "try", path: ".calin/workflows/try.yaml", created: true, commit: null }),
    );
    const worktrees = [{ session_id: "s1", session_repo_id: "r1" }];
    await api.removeWorktrees({ worktrees, discard_unsaved: true });
    await api.saveWorkflow("try", { yaml: "version: 1\n" });
    const sent = calls().filter(([, path]) => path === "/api/v1/confirmations");
    expect(sent.map(([, , body]) => JSON.parse(body as string))).toEqual([
      { action: "remove_worktrees", worktrees, discard_unsaved: true, delete_attachments: false },
      { action: "save_workflow", workflow_id: "try", commit: false },
    ]);
  });

  it("merges with the token the dialog got, and asks for none itself", async () => {
    const { api, calls } = setup(none);
    const head_sha = "a".repeat(40);
    await api.mergePullRequest("api", 7, { method: "squash", confirm: 7, head_sha }, "dialog");
    expect(calls()).toEqual([
      [
        "POST",
        "/api/v1/repos/api/pull-requests/7/merge",
        JSON.stringify({ method: "squash", confirm: 7, head_sha }),
        "dialog",
      ],
    ]);
  });

  it("stops at a refused confirmation and sends nothing", async () => {
    const fetchFn = vi.fn<FetchLike>(() =>
      Promise.resolve(json({ error: "this browser is not paired with Calin" }, 403)),
    );
    const api = createApi(fetchFn);
    const failure = await api.markReady("api", 6).catch((error: unknown) => error);
    expect(failure).toBeInstanceOf(HttpError);
    expect((failure as HttpError).status).toBe(403);
    expect(fetchFn).toHaveBeenCalledTimes(1);
  });

  it("keeps the key a pairing gives and sends it with every request after", async () => {
    localStorage.clear();
    const key = "K".repeat(43);
    const fetchFn = vi.fn<FetchLike>((input) => {
      if (input.endsWith("/browser")) {
        return Promise.resolve(json(makeBrowserStatus({ paired: false, first: true })));
      }
      if (input.endsWith("/browser/pair")) return Promise.resolve(json({ key }, 201));
      return Promise.resolve(json({ code: "ABCD2345", expires_at: 1 }, 201));
    });
    const api = createApi(fetchFn);
    await expect(api.getBrowser()).resolves.toEqual(
      makeBrowserStatus({ paired: false, first: true }),
    );
    await api.pairBrowser();
    await api.pairBrowser("abcd-2345");
    await expect(api.newPairingCode()).resolves.toEqual({ code: "ABCD2345", expires_at: 1 });
    const sent = fetchFn.mock.calls.map(([input, init]) => {
      const headers = (init?.headers ?? {}) as Record<string, string>;
      return [init?.method, input, init?.body, headers["x-calin-browser-key"]];
    });
    expect(sent).toEqual([
      ["GET", "/api/v1/browser", undefined, undefined],
      ["POST", "/api/v1/browser/pair", "{}", undefined],
      ["POST", "/api/v1/browser/pair", '{"code":"abcd-2345"}', key],
      ["POST", "/api/v1/browser/codes", undefined, key],
    ]);
    localStorage.clear();
  });

  it("lists and revokes paired browsers, and forgets the key only when it revoked itself", async () => {
    localStorage.clear();
    const key = "K".repeat(43);
    localStorage.setItem("calin.browserKey.v1", JSON.stringify(key));
    const fetchFn = vi.fn<FetchLike>((_input, init) =>
      Promise.resolve(init?.method === "GET" ? json([]) : new Response(null, { status: 204 })),
    );
    const api = createApi(fetchFn);
    await expect(api.listBrowsers()).resolves.toEqual([]);
    await api.revokeBrowser("other id");
    expect(localStorage.getItem("calin.browserKey.v1")).toBe(JSON.stringify(key));
    await api.revokeBrowser("mine", true);
    expect(localStorage.getItem("calin.browserKey.v1")).toBeNull();
    const sent = fetchFn.mock.calls.map(([input, init]) => {
      const headers = (init?.headers ?? {}) as Record<string, string>;
      return [init?.method, input, headers["x-calin-browser-key"]];
    });
    expect(sent).toEqual([
      ["GET", "/api/v1/browsers", key],
      ["DELETE", "/api/v1/browsers/other%20id", key],
      ["DELETE", "/api/v1/browsers/mine", key],
    ]);
  });

  it("keeps the key when the revocation was refused", async () => {
    localStorage.clear();
    localStorage.setItem("calin.browserKey.v1", JSON.stringify("K".repeat(43)));
    const api = createApi(() =>
      Promise.resolve(json({ error: "this is the only paired browser" }, 409)),
    );
    await expect(api.revokeBrowser("mine", true)).rejects.toBeInstanceOf(HttpError);
    expect(localStorage.getItem("calin.browserKey.v1")).not.toBeNull();
    localStorage.clear();
  });
});
