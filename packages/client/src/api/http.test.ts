import { describe, expect, it, vi } from "vite-plus/test";
import type { Health } from "../gen/Health";
import type { RepoSet } from "../gen/RepoSet";
import type { Settings } from "../gen/Settings";
import {
  makeDetail,
  makeMissingRepo,
  makeRepo,
  makeSession,
  makeSessionRepo,
  makeHealth,
  makeHomePull,
} from "../testing/fixtures";
import { makeGraph, makeTimeline } from "../testing/orchestration";
import { specGraph, workflowInfo } from "../testing/workflows";
import type { WorkflowRun } from "../gen/WorkflowRun";
import type { WithdrawnMessage } from "../gen/WithdrawnMessage";
import { artifactUrl, createApi, HttpError, type FetchLike } from "./http";

const json = (body: unknown, status = 200): Response =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });

function setup(respond: FetchLike) {
  const fetchFn = vi.fn<FetchLike>(respond);
  return { api: createApi(fetchFn), fetchFn };
}

async function failureOf(promise: Promise<unknown>): Promise<HttpError> {
  try {
    await promise;
  } catch (error) {
    if (error instanceof HttpError) return error;
    throw error;
  }
  throw new Error("the request was expected to fail");
}

describe("http api", () => {
  it("requests a GitHub attachment separately and preserves the image bytes", async () => {
    const bytes = new Uint8Array([0x89, 0x50, 0x4e, 0x47]);
    const { api, fetchFn } = setup(() =>
      Promise.resolve(new Response(bytes, { headers: { "Content-Type": "image/png" } })),
    );
    const { signal } = new AbortController();
    const image = await api.getGitHubAttachment("asset/id", signal);
    expect(fetchFn).toHaveBeenCalledWith(
      "/api/v1/github/attachments/asset%2Fid",
      expect.objectContaining({
        method: "GET",
        signal,
        headers: expect.objectContaining({ Accept: "image/*" }),
      }),
    );
    expect(image.type).toBe("image/png");
    expect(new Uint8Array(await image.arrayBuffer())).toEqual(bytes);
  });

  it("returns an idle choice before sending, then includes the confirmed sequence", async () => {
    const { api, fetchFn } = setup((_, init) =>
      Promise.resolve(
        init?.body === '{"text":"go","idle":"check"}'
          ? json({ after_seq: 5 })
          : new Response(null, { status: 202 }),
      ),
    );
    await expect(api.sendMessage("s", { text: "go" })).resolves.toEqual({ after_seq: 5 });
    await expect(
      api.sendMessage("s", { text: "go", idle: { resume: 5 } }),
    ).resolves.toBeUndefined();
    expect(fetchFn.mock.calls[1]?.[1]?.body).toBe('{"text":"go","idle":{"resume":5}}');
  });

  it("takes back a queued message and gets what the box restores", async () => {
    const back: WithdrawnMessage = { text: "hi", attachments: [] };
    const { api, fetchFn } = setup(() => Promise.resolve(json(back)));
    await expect(api.withdrawMessage("s 1", "e/1")).resolves.toEqual(back);
    const calls = fetchFn.mock.calls.map(([input, init]) => [init?.method, input, init?.body]);
    expect(calls).toEqual([["POST", "/api/v1/sessions/s%201/inputs/e%2F1/withdraw", undefined]]);
  });

  it("calls every route of the table with its method, path and body", async () => {
    const health: Health = makeHealth({ version: "0.1.0", dry_run: false });
    const detail = makeDetail(makeSession("s 1"));
    const { api, fetchFn } = setup((input, init) => {
      if (input.endsWith("/health")) return Promise.resolve(json(health));
      if (input.endsWith("/sessions") && init?.method === "GET") {
        return Promise.resolve(json([detail.session]));
      }
      if (input.endsWith("/sessions")) return Promise.resolve(json(detail, 201));
      if (init?.method === "GET") return Promise.resolve(json(detail));
      return Promise.resolve(new Response(null, { status: 202 }));
    });

    await expect(api.health()).resolves.toEqual(health);
    await expect(api.listSessions()).resolves.toEqual([detail.session]);
    await expect(api.createSession({ prompt: "go", repos: [] })).resolves.toEqual(detail);
    await expect(api.getSession("s 1")).resolves.toEqual(detail);
    await expect(api.sendMessage("s 1", { text: "hi" })).resolves.toBeUndefined();
    await expect(api.stopSession("s 1")).resolves.toBeUndefined();

    const calls = fetchFn.mock.calls.map(([input, init]) => [init?.method, input, init?.body]);
    expect(calls).toEqual([
      ["GET", "/api/v1/health", undefined],
      ["GET", "/api/v1/sessions", undefined],
      ["POST", "/api/v1/sessions", '{"prompt":"go","repos":[]}'],
      ["GET", "/api/v1/sessions/s%201", undefined],
      ["POST", "/api/v1/sessions/s%201/messages", '{"text":"hi","idle":"check"}'],
      ["POST", "/api/v1/sessions/s%201/stop", undefined],
    ]);
  });

  it("asks for a session's pull requests to be looked at, answered with no body", async () => {
    const { api, fetchFn } = setup(() => Promise.resolve(new Response(null, { status: 202 })));

    await expect(api.refreshPullRequests("s 1")).resolves.toBeUndefined();

    const calls = fetchFn.mock.calls.map(([input, init]) => [init?.method, input, init?.body]);
    expect(calls).toEqual([["POST", "/api/v1/sessions/s%201/pull-requests/refresh", undefined]]);
  });

  it("gives the server's reason when a refresh is refused", async () => {
    const { api } = setup(() => Promise.resolve(json({ error: "session not found" }, 404)));
    const missing = await failureOf(api.refreshPullRequests("nope"));
    expect([missing.status, missing.message]).toEqual([404, "session not found"]);
  });

  it("surfaces the server's own message from an ApiError", async () => {
    const { api } = setup(() => Promise.resolve(json({ error: "prompt must not be blank" }, 400)));
    const error = await failureOf(api.createSession({ prompt: " ", repos: [] }));
    expect(error.message).toBe("prompt must not be blank");
    expect(error.status).toBe(400);
    expect(error.fromServer).toBe(true);
    expect(error.unreachable).toBe(false);
  });

  it("keeps the status of a 404 and a 409", async () => {
    const { api } = setup((input) =>
      Promise.resolve(
        input.endsWith("/stop")
          ? json({ error: "session is already done" }, 409)
          : json({ error: "unknown session" }, 404),
      ),
    );
    expect((await failureOf(api.getSession("nope"))).status).toBe(404);
    const conflict = await failureOf(api.stopSession("s1"));
    expect(conflict.status).toBe(409);
    expect(conflict.message).toBe("session is already done");
  });

  it("reports a network failure as an unreachable server", async () => {
    const { api } = setup(() => Promise.reject(new TypeError("Failed to fetch")));
    const error = await failureOf(api.health());
    expect(error.message).toBe("Cannot reach the server");
    expect(error.status).toBe(0);
    expect(error.unreachable).toBe(true);
  });

  it("reports a proxy error without an ApiError body as an unreachable server", async () => {
    // What `vp dev` answers while `make dev-server` is not running.
    const { api } = setup(() => Promise.resolve(new Response("", { status: 500 })));
    const error = await failureOf(api.health());
    expect(error.message).toBe("Cannot reach the server");
    expect(error.unreachable).toBe(true);
  });

  it("does not mistake a server-side failure with an ApiError for an outage", async () => {
    const { api } = setup(() => Promise.resolve(json({ error: "database is locked" }, 500)));
    const error = await failureOf(api.health());
    expect(error.message).toBe("database is locked");
    expect(error.unreachable).toBe(false);
  });

  it("words a JSON refusal that is not an ApiError by its status", async () => {
    const { api } = setup(() => Promise.resolve(json({ detail: "nope" }, 418)));
    const error = await failureOf(api.health());
    expect(error.message).toBe("HTTP 418");
    expect(error.status).toBe(418);
    expect(error.fromServer).toBe(false);
  });

  it("uses the browser's fetch under /api/v1, asking for JSON and sending JSON only with a body", async () => {
    const fetchFn = vi.fn<FetchLike>(() => Promise.resolve(json([])));
    vi.stubGlobal("fetch", fetchFn);
    try {
      const api = createApi();
      await api.listSessions();
      await api.registerRepo({ path: "/src/a" });
    } finally {
      vi.unstubAllGlobals();
    }
    expect(fetchFn.mock.calls).toEqual([
      ["/api/v1/sessions", { method: "GET", headers: { Accept: "application/json" } }],
      [
        "/api/v1/repos",
        {
          method: "POST",
          headers: { Accept: "application/json", "Content-Type": "application/json" },
          body: JSON.stringify({ path: "/src/a" }),
        },
      ],
    ]);
  });

  it("rejects a success that is not JSON", async () => {
    const { api } = setup(() => Promise.resolve(new Response("<!doctype html>", { status: 200 })));
    const error = await failureOf(api.health());
    expect(error.message).toBe("Unexpected response from the server");
  });

  it("calls the repo, interrupt and permission routes with their method, path and body", async () => {
    const repo = makeRepo("api");
    const { api, fetchFn } = setup((input, init) => {
      if (input.endsWith("/repos") && init?.method === "GET") return Promise.resolve(json([repo]));
      if (input.endsWith("/repos")) return Promise.resolve(json(repo, 201));
      if (init?.method === "DELETE") return Promise.resolve(new Response(null, { status: 204 }));
      return Promise.resolve(new Response(null, { status: 202 }));
    });

    await expect(api.listRepos()).resolves.toEqual([repo]);
    await expect(api.registerRepo({ path: "/code/api", name: "api" })).resolves.toEqual(repo);
    await expect(api.removeRepo("r 1")).resolves.toBeUndefined();
    await expect(api.interruptSession("s 1")).resolves.toBeUndefined();
    await expect(api.setPinned("s 1", true)).resolves.toBeUndefined();
    await expect(api.setPinned("s 1", false)).resolves.toBeUndefined();
    await expect(
      api.resolvePermission("s 1", "p/1", { decision: "deny", message: "Not on main." }),
    ).resolves.toBeUndefined();
    await expect(
      api.resolvePermission("s 1", "p2", { decision: "allow" }),
    ).resolves.toBeUndefined();

    const calls = fetchFn.mock.calls.map(([input, init]) => [init?.method, input, init?.body]);
    expect(calls).toEqual([
      ["GET", "/api/v1/repos", undefined],
      ["POST", "/api/v1/repos", '{"path":"/code/api","name":"api"}'],
      ["DELETE", "/api/v1/repos/r%201", undefined],
      ["POST", "/api/v1/sessions/s%201/interrupt", undefined],
      ["POST", "/api/v1/sessions/s%201/pin", undefined],
      ["POST", "/api/v1/sessions/s%201/unpin", undefined],
      [
        "POST",
        "/api/v1/sessions/s%201/permissions/p%2F1",
        '{"decision":"deny","message":"Not on main."}',
      ],
      ["POST", "/api/v1/sessions/s%201/permissions/p2", '{"decision":"allow"}'],
    ]);
  });

  it("calls the settings, catalog and attach routes with their method, path and body", async () => {
    const settings: Settings = {
      home_repo: "/code/home",
      scan_roots: ["/code"],
      clone_root: null,
      max_parallel: null,
      default_runner: null,
      default_models: {},
      fallback: { enabled: false, order: [] },
    };
    const repos = [makeRepo("home", { home: true }), makeMissingRepo("web")];
    const sets: RepoSet[] = [{ name: "storefront", repo_ids: ["api", "web"] }];
    const attached = makeSessionRepo("web", { session_id: "s 1" });
    const { api, fetchFn } = setup((input) => {
      if (input.endsWith("/settings")) return Promise.resolve(json(settings));
      if (input.endsWith("/repos/refresh")) return Promise.resolve(json(repos));
      if (input.endsWith("/clone")) return Promise.resolve(new Response(null, { status: 202 }));
      if (input.endsWith("/branches")) return Promise.resolve(json(["dev", "main"]));
      if (input.includes("/default-branch")) return Promise.resolve(json(repos));
      if (input.endsWith("/repo-sets")) return Promise.resolve(json(sets));
      return Promise.resolve(json(attached, 201));
    });

    await expect(api.getSettings()).resolves.toEqual(settings);
    await expect(api.putSettings(settings)).resolves.toEqual(settings);
    await expect(api.refreshRepos()).resolves.toEqual(repos);
    await expect(api.cloneRepo("r/1")).resolves.toBeUndefined();
    await expect(api.listRepoSets()).resolves.toEqual(sets);
    await expect(api.listRepoBranches("r/1")).resolves.toEqual(["dev", "main"]);
    await expect(api.setDefaultBranch("r/1", "dev")).resolves.toEqual(repos);
    await expect(api.refreshDefaultBranch("r/1")).resolves.toEqual(repos);
    await expect(api.attachRepo("s 1", { repo_id: "web", mode: "read" })).resolves.toEqual(
      attached,
    );

    const calls = fetchFn.mock.calls.map(([input, init]) => [init?.method, input, init?.body]);
    expect(calls).toEqual([
      ["GET", "/api/v1/settings", undefined],
      [
        "PUT",
        "/api/v1/settings",
        '{"home_repo":"/code/home","scan_roots":["/code"],"clone_root":null,"max_parallel":null,"default_runner":null,"default_models":{},"fallback":{"enabled":false,"order":[]}}',
      ],
      ["POST", "/api/v1/repos/refresh", undefined],
      ["POST", "/api/v1/repos/r%2F1/clone", undefined],
      ["GET", "/api/v1/repo-sets", undefined],
      ["GET", "/api/v1/repos/r%2F1/branches", undefined],
      ["PUT", "/api/v1/repos/r%2F1/default-branch", JSON.stringify({ branch: "dev" })],
      ["POST", "/api/v1/repos/r%2F1/default-branch/refresh", undefined],
      ["POST", "/api/v1/sessions/s%201/repos", '{"repo_id":"web","mode":"read"}'],
    ]);
  });

  it("reads the home repo's pull and pulls it now", async () => {
    const pull = makeHomePull({ head: "0f1e2d3" });
    const { api, fetchFn } = setup(() => Promise.resolve(json(pull)));

    await expect(api.homePull()).resolves.toEqual(pull);
    await expect(api.pullHome()).resolves.toEqual(pull);

    const calls = fetchFn.mock.calls.map(([input, init]) => [init?.method, input, init?.body]);
    expect(calls).toEqual([
      ["GET", "/api/v1/home/pull", undefined],
      ["POST", "/api/v1/home/pull", undefined],
    ]);
  });

  it("surfaces the server's message when a settings, clone or attach route refuses", async () => {
    const answers: Record<string, [number, string]> = {
      "PUT /api/v1/settings": [400, "home_repo: /tmp/x is not the root of a git work tree"],
      "POST /api/v1/repos/web/clone": [409, "web has no url to clone from"],
      "DELETE /api/v1/repos/web": [409, "web is declared by the home repo"],
      "POST /api/v1/sessions/s1/repos": [409, "web is already attached"],
    };
    const { api } = setup((input, init) => {
      const [status, error] = answers[`${init?.method} ${input}`] ?? [500, "unexpected"];
      return Promise.resolve(json({ error }, status));
    });
    const refused = [
      await failureOf(
        api.putSettings({
          home_repo: "/tmp/x",
          scan_roots: [],
          clone_root: null,
          max_parallel: null,
          default_runner: null,
          default_models: {},
          fallback: { enabled: false, order: [] },
        }),
      ),
      await failureOf(api.cloneRepo("web")),
      await failureOf(api.removeRepo("web")),
      await failureOf(api.attachRepo("s1", { repo_id: "web" })),
    ];
    expect(refused.map((error) => [error.status, error.message, error.fromServer])).toEqual([
      [400, "home_repo: /tmp/x is not the root of a git work tree", true],
      [409, "web has no url to clone from", true],
      [409, "web is declared by the home repo", true],
      [409, "web is already attached", true],
    ]);
  });

  it("surfaces the server's message when a new route refuses", async () => {
    const answers: Record<string, [number, string]> = {
      "POST /api/v1/repos": [409, "a repo named api is already registered"],
      "DELETE /api/v1/repos/r1": [409, "api is attached to a session that is still open"],
      "POST /api/v1/sessions/s1/interrupt": [409, "session is not running"],
      "POST /api/v1/sessions/s1/permissions/p1": [409, "request was already answered"],
      "POST /api/v1/sessions/s1/permissions/nope": [404, "unknown request"],
    };
    const { api } = setup((input, init) => {
      const [status, error] = answers[`${init?.method} ${input}`] ?? [500, "unexpected call"];
      return Promise.resolve(json({ error }, status));
    });

    const failures = await Promise.all([
      failureOf(api.registerRepo({ path: "/code/api" })),
      failureOf(api.removeRepo("r1")),
      failureOf(api.interruptSession("s1")),
      failureOf(api.resolvePermission("s1", "p1", { decision: "allow" })),
      failureOf(api.resolvePermission("s1", "nope", { decision: "allow" })),
    ]);
    expect(failures.map((error) => [error.status, error.message, error.fromServer])).toEqual([
      [409, "a repo named api is already registered", true],
      [409, "api is attached to a session that is still open", true],
      [409, "session is not running", true],
      [409, "request was already answered", true],
      [404, "unknown request", true],
    ]);
  });

  it("sets a manual check by step and id and reports a stale check", async () => {
    const { api, fetchFn } = setup(() => Promise.resolve(new Response(null, { status: 204 })));
    const item = { step: "Review", id: "pdf", done: true };
    await expect(api.setTodo("s 1", item)).resolves.toBeUndefined();
    expect(fetchFn).toHaveBeenCalledWith(
      "/api/v1/sessions/s%201/todo",
      expect.objectContaining({ method: "PUT", body: JSON.stringify(item) }),
    );
    fetchFn.mockResolvedValueOnce(json({ error: "step changed" }, 409));
    await expect(api.setTodo("s 1", { ...item, done: false })).rejects.toMatchObject({
      status: 409,
      message: "step changed",
    });
  });

  it("requests a recent conversation by default and the full history on demand", async () => {
    const snapshot = {
      head_seq: 0,
      recent_from: 1,
      events: [],
      has_older: false,
      prompts: 0,
      questions: 0,
    };
    const { api, fetchFn } = setup(() => Promise.resolve(json(snapshot)));
    await expect(api.getConversation("s 1")).resolves.toEqual(snapshot);
    await expect(api.getConversation("s 1", true)).resolves.toEqual(snapshot);
    expect(fetchFn.mock.calls.map(([url]) => url)).toEqual([
      "/api/v1/sessions/s%201/conversation",
      "/api/v1/sessions/s%201/conversation?full=true",
    ]);
  });

  it("reads a team, renames a task, sets an effort and resumes on another runner", async () => {
    const { api, fetchFn } = setup((_input, init) =>
      Promise.resolve(
        init?.method === "GET"
          ? json([])
          : new Response(null, { status: init?.method === "POST" ? 202 : 204 }),
      ),
    );

    await expect(api.getTeam("s 1")).resolves.toEqual([]);
    await expect(api.renameSession("s 1", "New title")).resolves.toBeUndefined();
    await expect(api.setModel("s 1", "opus")).resolves.toBeUndefined();
    await expect(api.setModel("s 1", null)).resolves.toBeUndefined();
    await expect(api.setEffort("s 1", "xhigh")).resolves.toBeUndefined();
    await expect(api.setEffort("s 1", null)).resolves.toBeUndefined();
    await expect(api.setAutoResume("s 1", false)).resolves.toBeUndefined();
    await expect(api.setAdvisor("s 1", true)).resolves.toBeUndefined();
    await expect(api.resumeSession("s 1")).resolves.toBeUndefined();
    await expect(
      api.resumeSession("s 1", { runner: "codex", model: "gpt-6" }),
    ).resolves.toBeUndefined();

    const calls = fetchFn.mock.calls.map(([input, init]) => [init?.method, input, init?.body]);
    expect(calls).toEqual([
      ["GET", "/api/v1/sessions/s%201/team", undefined],
      ["PUT", "/api/v1/sessions/s%201/title", '{"title":"New title"}'],
      ["PUT", "/api/v1/sessions/s%201/model", '{"model":"opus"}'],
      ["PUT", "/api/v1/sessions/s%201/model", '{"model":null}'],
      ["PUT", "/api/v1/sessions/s%201/effort", '{"effort":"xhigh"}'],
      ["PUT", "/api/v1/sessions/s%201/effort", '{"effort":null}'],
      ["PUT", "/api/v1/sessions/s%201/auto-resume", '{"enabled":false}'],
      ["PUT", "/api/v1/sessions/s%201/advisor", '{"enabled":true}'],
      ["POST", "/api/v1/sessions/s%201/resume", undefined],
      ["POST", "/api/v1/sessions/s%201/resume", '{"runner":"codex","model":"gpt-6"}'],
    ]);
  });

  it("answers a question and reads the graph and the timeline of a session's tree", async () => {
    const graph = makeGraph();
    const timeline = makeTimeline();
    const { api, fetchFn } = setup((input, init) => {
      if (init?.method === "POST") return Promise.resolve(new Response(null, { status: 202 }));
      return Promise.resolve(json(input.includes("/graph") ? graph : timeline));
    });

    await expect(api.answerQuestion("s 1", "q/1", { answer: "Header" })).resolves.toBeUndefined();
    await expect(api.getGraph("s 1")).resolves.toEqual(graph);
    // `at` is Unix milliseconds, sent whole.
    await expect(api.getGraph("s 1", 1_800_000_012_345.6)).resolves.toEqual(graph);
    await expect(api.getTimeline("s 1")).resolves.toEqual(timeline);

    const calls = fetchFn.mock.calls.map(([input, init]) => [init?.method, input, init?.body]);
    expect(calls).toEqual([
      ["POST", "/api/v1/sessions/s%201/questions/q%2F1", '{"answer":"Header"}'],
      ["GET", "/api/v1/sessions/s%201/graph", undefined],
      ["GET", "/api/v1/sessions/s%201/graph?at=1800000012346", undefined],
      ["GET", "/api/v1/sessions/s%201/timeline", undefined],
    ]);
  });

  it("gives the server's reason when a question cannot be answered or a graph cannot be read", async () => {
    const { api } = setup((input) =>
      Promise.resolve(
        input.includes("/questions/")
          ? json({ error: "question was already answered" }, 409)
          : json({ error: "session not found" }, 404),
      ),
    );
    const failures = await Promise.all([
      failureOf(api.answerQuestion("s1", "q1", { answer: "x" })),
      failureOf(api.getGraph("nope")),
      failureOf(api.getTimeline("nope")),
    ]);
    expect(failures.map((error) => [error.status, error.message, error.fromServer])).toEqual([
      [409, "question was already answered", true],
      [404, "session not found", true],
      [404, "session not found", true],
    ]);
  });

  it("lists the workflows and reads a session's run", async () => {
    const workflows = [workflowInfo("quick", { builtin: true }), workflowInfo("itr")];
    const run: WorkflowRun = {
      workflow_id: "itr",
      name: "Implement",
      graph: specGraph(),
      nodes: [],
      taken: [],
      status: "running",
      reason: null,
      budget_usd: 5,
      cost_usd: 0.5,
    };
    const { api, fetchFn } = setup((input) =>
      Promise.resolve(json(input.endsWith("/workflows") ? workflows : run)),
    );
    await expect(api.listWorkflows()).resolves.toEqual(workflows);
    await expect(api.getWorkflow("s 1")).resolves.toEqual(run);
    expect(fetchFn.mock.calls.map(([input, init]) => [init?.method, input])).toEqual([
      ["GET", "/api/v1/workflows"],
      ["GET", "/api/v1/sessions/s%201/workflow"],
    ]);
  });

  it("takes the server's 404 for a session's workflow as no run, and anything else as a failure", async () => {
    const notFound = setup(() => Promise.resolve(json({ error: "no workflow" }, 404)));
    await expect(notFound.api.getWorkflow("s1")).resolves.toBeNull();

    const refused = setup(() => Promise.resolve(json({ error: "session is gone" }, 409)));
    const conflict = await failureOf(refused.api.getWorkflow("s1"));
    expect([conflict.status, conflict.message]).toEqual([409, "session is gone"]);

    // A 404 from something in front of Calin is not the server's answer.
    const proxy = setup(() => Promise.resolve(new Response("Not Found", { status: 404 })));
    const lost = await failureOf(proxy.api.getWorkflow("s1"));
    expect([lost.status, lost.fromServer]).toEqual([404, false]);

    const listing = setup(() => Promise.resolve(json({ error: "home repo unreadable" }, 400)));
    expect((await failureOf(listing.api.listWorkflows())).message).toBe("home repo unreadable");
  });

  it("reports a bad path as the server words it", async () => {
    const { api } = setup(() =>
      Promise.resolve(json({ error: "/tmp/nope is not the root of a git work tree" }, 400)),
    );
    const error = await failureOf(api.registerRepo({ path: "/tmp/nope" }));
    expect(error.status).toBe(400);
    expect(error.message).toBe("/tmp/nope is not the root of a git work tree");
  });

  describe("workspace routes", () => {
    const content = {
      path: "src/main.rs",
      text: "fn main() {}\n",
      binary: false,
      too_large: false,
      size: 13,
      hash: "h1",
    };
    it("lists artifacts and reads one as text, a path being one query value", async () => {
      const { api, fetchFn } = setup((input) =>
        Promise.resolve(input.includes("/file") ? new Response("# plan\n") : json([])),
      );

      await expect(api.listArtifacts("s 1")).resolves.toEqual([]);
      await expect(api.readArtifactText("s 1", "sr/1", "docs/a b.md")).resolves.toBe("# plan\n");
      // No repo: the session's work folder.
      await api.readArtifactText("s 1", undefined, "plan.md");

      expect(fetchFn.mock.calls.map(([input]) => input)).toEqual([
        "/api/v1/sessions/s%201/artifacts",
        "/api/v1/sessions/s%201/artifacts/file?repo=sr%2F1&path=docs%2Fa%20b.md",
        "/api/v1/sessions/s%201/artifacts/file?path=plan.md",
      ]);
      expect(artifactUrl("s", "r", "a.html")).toBe(
        "/api/v1/sessions/s/artifacts/file?repo=r&path=a.html",
      );
    });

    it("encodes comparison targets separately for the list and the open file", async () => {
      const { api, fetchFn } = setup(() => Promise.resolve(json([])));
      const targets = { "sr/1": "release/a+b&c", sr2: "dev" };
      await api.getChanges("s 1", targets);
      await api.getDiff("s 1", "sr/1", "a b", targets["sr/1"]);
      await api.listBranches("s 1", "sr/1");
      expect(fetchFn.mock.calls.map(([url]) => url)).toEqual([
        `/api/v1/sessions/s%201/changes?targets=${encodeURIComponent(JSON.stringify(targets))}`,
        "/api/v1/sessions/s%201/repos/sr%2F1/diff?path=a%20b&target=release%2Fa%2Bb%26c",
        "/api/v1/sessions/s%201/repos/sr%2F1/branches",
      ]);
    });

    it("calls changes, diff, tree and file with their method, path and body", async () => {
      const { api, fetchFn } = setup((input) =>
        Promise.resolve(json(input.includes("/file") ? content : [])),
      );

      await expect(api.getChanges("s 1")).resolves.toEqual([]);
      await api.getDiff("s 1", "sr/1", "src/main.rs");
      await api.listTree("s 1", "sr1", "");
      await api.listTree("s 1", "sr1", "src/api");
      await expect(api.readFile("s 1", "sr1", "src/main.rs")).resolves.toEqual(content);
      await expect(
        api.writeFile("s 1", "sr1", "src/main.rs", { text: "x", expected_hash: "h1" }),
      ).resolves.toEqual(content);
      await api.writeFile("s 1", "sr1", "notes.txt", { text: "" });

      const calls = fetchFn.mock.calls.map(([input, init]) => [init?.method, input, init?.body]);
      expect(calls).toEqual([
        ["GET", "/api/v1/sessions/s%201/changes", undefined],
        ["GET", "/api/v1/sessions/s%201/repos/sr%2F1/diff?path=src%2Fmain.rs", undefined],
        // proto/api.go: an absent `path` lists the root.
        ["GET", "/api/v1/sessions/s%201/repos/sr1/tree", undefined],
        ["GET", "/api/v1/sessions/s%201/repos/sr1/tree?path=src%2Fapi", undefined],
        ["GET", "/api/v1/sessions/s%201/repos/sr1/file?path=src%2Fmain.rs", undefined],
        [
          "PUT",
          "/api/v1/sessions/s%201/repos/sr1/file?path=src%2Fmain.rs",
          '{"text":"x","expected_hash":"h1"}',
        ],
        // Creating a file: no `expected_hash` at all.
        ["PUT", "/api/v1/sessions/s%201/repos/sr1/file?path=notes.txt", '{"text":""}'],
      ]);
      expect(fetchFn.mock.calls[5][1]?.headers).toMatchObject({
        "Content-Type": "application/json",
      });
    });

    it.each([
      "a file with spaces.txt",
      "notes#1.md",
      "what?.txt",
      "100%.txt",
      "50%25 off.txt",
      "a&b=c.txt",
      "a+b.txt",
      "dossier/été/naïve—文件.txt",
      "line\nbreak.txt",
      "tab\there.txt",
      "back\\slash.txt",
    ])("sends the path %j as one query value that decodes back to itself", async (path) => {
      const { api, fetchFn } = setup(() => Promise.resolve(json(content)));
      await api.readFile("s1", "sr1", path);
      await api.getDiff("s1", "sr1", path);
      await api.listTree("s1", "sr1", path);
      await api.writeFile("s1", "sr1", path, { text: "" });

      for (const [input] of fetchFn.mock.calls) {
        const url = new URL(input, "http://calin.test");
        // Exactly one parameter, and nothing of the path leaked into the address or a fragment.
        expect([...url.searchParams.keys()]).toEqual(["path"]);
        expect(url.searchParams.get("path")).toBe(path);
        expect(url.hash).toBe("");
        expect(url.pathname).toMatch(/^\/api\/v1\/sessions\/s1\/repos\/sr1\/(file|diff|tree)$/);
        expect(input).not.toMatch(/[\s#]/);
      }
    });

    it("surfaces the server's message and status when a workspace route refuses", async () => {
      const answers: Record<string, [number, string]> = {
        "GET /api/v1/sessions/s1/changes": [404, "unknown session"],
        "GET /api/v1/sessions/s1/repos/sr1/diff?path=..%2Fsecret": [400, "path leaves the repo"],
        "GET /api/v1/sessions/s1/repos/sr1/tree?path=nope": [404, "nope is not a directory"],
        "GET /api/v1/sessions/s1/repos/sr1/file?path=.git%2Fconfig": [400, ".git is never read"],
        "PUT /api/v1/sessions/s1/repos/sr1/file?path=a.txt": [409, "a.txt changed on disk"],
      };
      const { api } = setup((input, init) => {
        const [status, error] = answers[`${init?.method} ${input}`] ?? [500, "unexpected call"];
        return Promise.resolve(json({ error }, status));
      });

      const failures = await Promise.all([
        failureOf(api.getChanges("s1")),
        failureOf(api.getDiff("s1", "sr1", "../secret")),
        failureOf(api.listTree("s1", "sr1", "nope")),
        failureOf(api.readFile("s1", "sr1", ".git/config")),
        failureOf(api.writeFile("s1", "sr1", "a.txt", { text: "x", expected_hash: "old" })),
      ]);
      expect(failures.map((error) => [error.status, error.message, error.fromServer])).toEqual([
        [404, "unknown session", true],
        [400, "path leaves the repo", true],
        [404, "nope is not a directory", true],
        [400, ".git is never read", true],
        [409, "a.txt changed on disk", true],
      ]);
    });

    it("reports an unreachable server for a save like for any other call", async () => {
      const { api } = setup(() => Promise.reject(new TypeError("Failed to fetch")));
      const error = await failureOf(api.writeFile("s1", "sr1", "a.txt", { text: "x" }));
      expect(error.unreachable).toBe(true);
      expect(error.message).toBe("Cannot reach the server");
    });
  });

  describe("sign-in", () => {
    it("calls the account routes with their method and path", async () => {
      const token = { id: "t1", name: "laptop", created_at: 1, last_used_at: null };
      const { api, fetchFn } = setup((input, init) => {
        if (init?.method === "DELETE" || input === "/auth/logout") {
          return Promise.resolve(new Response(null, { status: 204 }));
        }
        if (input.endsWith("/me")) {
          return Promise.resolve(
            json({ mode: "public", identity: "me@x.org", device_token: false }),
          );
        }
        if (input.endsWith("/auth/sessions")) return Promise.resolve(json([]));
        if (init?.method === "POST") {
          return Promise.resolve(json({ info: token, token: "calin_secret" }, 201));
        }
        return Promise.resolve(json([token]));
      });

      await expect(api.me()).resolves.toEqual({
        mode: "public",
        identity: "me@x.org",
        device_token: false,
      });
      await api.logout();
      await api.listAuthSessions();
      await api.revokeAuthSession("a/b");
      await api.listDeviceTokens();
      await expect(api.createDeviceToken({ name: "laptop" })).resolves.toEqual({
        info: token,
        token: "calin_secret",
      });
      await api.revokeDeviceToken("t1");

      const calls = fetchFn.mock.calls.map(([input, init]) => [init?.method, input, init?.body]);
      expect(calls).toEqual([
        ["GET", "/api/v1/me", undefined],
        // Outside /api/v1: the browser navigates to its siblings (proto/api.go).
        ["POST", "/auth/logout", undefined],
        ["GET", "/api/v1/auth/sessions", undefined],
        ["DELETE", "/api/v1/auth/sessions/a%2Fb", undefined],
        ["GET", "/api/v1/tokens", undefined],
        ["POST", "/api/v1/tokens", JSON.stringify({ name: "laptop" })],
        ["DELETE", "/api/v1/tokens/t1", undefined],
      ]);
    });

    it("calls the push routes with their method, path and body", async () => {
      const device = {
        id: "p/1",
        label: "Pixel",
        endpoint_sha256: "ab",
        service: "fcm.googleapis.com",
        created_at: 1,
        last_sent_at: null,
      };
      const preferences = { waiting: true, review: false, failed: true, merged: true };
      const { api, fetchFn } = setup((input, init) => {
        if (init?.method === "DELETE" || input.endsWith("/push/test")) {
          return Promise.resolve(
            new Response(null, { status: init?.method === "DELETE" ? 204 : 202 }),
          );
        }
        if (input.endsWith("/push/key")) return Promise.resolve(json({ public_key: "BKey" }));
        if (input.endsWith("/push/preferences")) return Promise.resolve(json(preferences));
        if (init?.method === "POST") return Promise.resolve(json(device, 201));
        return Promise.resolve(json([device]));
      });
      const subscription = { endpoint: "https://push.example/1", p256dh: "p", auth: "a" };

      await expect(api.getPushKey()).resolves.toEqual({ public_key: "BKey" });
      await expect(api.listPushSubscriptions()).resolves.toEqual([device]);
      await expect(api.createPushSubscription(subscription)).resolves.toEqual(device);
      await api.deletePushSubscription("p/1");
      await expect(api.getPushPreferences()).resolves.toEqual(preferences);
      await expect(api.putPushPreferences(preferences)).resolves.toEqual(preferences);
      await api.sendTestPush();

      const calls = fetchFn.mock.calls.map(([input, init]) => [init?.method, input, init?.body]);
      expect(calls).toEqual([
        ["GET", "/api/v1/push/key", undefined],
        ["GET", "/api/v1/push/subscriptions", undefined],
        ["POST", "/api/v1/push/subscriptions", JSON.stringify(subscription)],
        ["DELETE", "/api/v1/push/subscriptions/p%2F1", undefined],
        ["GET", "/api/v1/push/preferences", undefined],
        ["PUT", "/api/v1/push/preferences", JSON.stringify(preferences)],
        ["POST", "/api/v1/push/test", undefined],
      ]);
    });

    it("tells every listener about a 401, from any route, and still rejects", async () => {
      const { api } = setup((input) =>
        input.endsWith("/settings")
          ? Promise.resolve(json({ error: "sign-in required" }, 401))
          : Promise.resolve(new Response("nope", { status: 401 })),
      );
      const heard = vi.fn();
      const stop = api.onUnauthorized(heard);

      const fromServer = await failureOf(api.getSettings());
      expect([fromServer.status, fromServer.message, fromServer.fromServer]).toEqual([
        401,
        "sign-in required",
        true,
      ]);
      const bare = await failureOf(api.me());
      expect([bare.status, bare.message, bare.unreachable]).toEqual([401, "Not signed in", false]);
      expect(heard).toHaveBeenCalledTimes(2);

      stop();
      await failureOf(api.listSessions());
      expect(heard).toHaveBeenCalledTimes(2);
    });

    it("does not take other failures for a sign-in that ended", async () => {
      const { api } = setup((input) =>
        input.endsWith("/me")
          ? Promise.reject(new TypeError("Failed to fetch"))
          : Promise.resolve(json({ error: "not possible in local mode" }, 409)),
      );
      const heard = vi.fn();
      api.onUnauthorized(heard);
      expect((await failureOf(api.me())).unreachable).toBe(true);
      expect((await failureOf(api.listDeviceTokens())).status).toBe(409);
      expect(heard).not.toHaveBeenCalled();
    });

    it("takes the reduced health of a caller who is not signed in for a 401", async () => {
      const { api } = setup(() => Promise.resolve(json({ name: "calin", auth: "required" })));
      const heard = vi.fn();
      api.onUnauthorized(heard);
      const error = await failureOf(api.health());
      expect(error.status).toBe(401);
      expect(heard).toHaveBeenCalledTimes(1);
    });
  });
});
