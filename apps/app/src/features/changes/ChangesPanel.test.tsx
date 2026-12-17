import type { RepoChanges } from "@calin/client/gen/RepoChanges";
import { TOPIC_SESSIONS } from "@calin/client/api/socket";
import { deferred, makeSession } from "@calin/client/testing/fixtures";
import { describe, expect, it, vi } from "vite-plus/test";
import { mountApp } from "../../test/app";
import { find, settle } from "../../test/render";
import { readFileParam } from "./changes";

const sampleChanges = (): RepoChanges[] => [
  {
    session_repo_id: "r1",
    name: "api",
    branch: "calin/pdf",
    base_ref: "abc",
    added: 130,
    removed: 14,
    files: [
      {
        path: "src/pdf/render.rs",
        old_path: null,
        status: "added",
        added: 121,
        removed: 0,
        binary: false,
      },
      {
        path: "src/routes.rs",
        old_path: null,
        status: "modified",
        added: 9,
        removed: 14,
        binary: false,
      },
    ],
  },
  {
    session_repo_id: "r2",
    name: "infra",
    branch: "calin/pdf",
    base_ref: "abc",
    added: 0,
    removed: 0,
    files: [],
  },
];

const panel = (host: HTMLElement) => find(host, 'aside[aria-label="Task details"]');

describe("the right panel's Changes tab", () => {
  it("shows a deleted branch even with a saved comparison", async () => {
    localStorage.setItem("calin.app.comparisons.v1.t1", JSON.stringify({ r2: "dev" }));
    const deleted = { ...sampleChanges()[1], branch_deleted: true, base_ref: null };
    const { host } = await mountApp("/tasks/t1?panel=changes", {
      sessions: [makeSession("t1")],
      api: { getChanges: () => Promise.resolve([deleted]) },
    });
    await settle();
    expect(panel(host).textContent).toContain("Branch calin/pdf deleted");
    expect(panel(host).textContent).not.toContain("Cannot compare");
  });

  it("shows each repo as a box with its totals, and each file with its counts", async () => {
    const { host } = await mountApp("/tasks/t1?panel=changes", {
      sessions: [makeSession("t1")],
      api: { getChanges: () => Promise.resolve(sampleChanges()) },
    });
    await settle();
    const api = find(panel(host), 'section[aria-label="api"]');
    expect(find(api, "button").textContent).toContain("+130−14");
    const rows = [...api.querySelectorAll("a")].map((row) => row.textContent);
    expect(rows).toEqual(["src/pdf/render.rs+121", "src/routes.rs+9−14"]);
    expect(find(panel(host), 'section[aria-label="infra"]').textContent).toContain("No change yet");
  });

  it("says which branch each repo's changes are measured against", async () => {
    const [api, infra] = sampleChanges();
    const list = [
      { ...api, target: "dev", pull_request: 7 },
      { ...infra, target: "main" },
    ];
    const { host } = await mountApp("/tasks/t1?panel=changes", {
      sessions: [makeSession("t1")],
      api: { getChanges: () => Promise.resolve(list) },
    });
    await settle();
    expect(find(panel(host), 'section[aria-label="api"]').textContent).toContain(
      "Changes against dev",
    );
    expect(find(panel(host), 'section[aria-label="api"]').textContent).not.toContain(
      "no pull request yet",
    );
    expect(find(panel(host), 'section[aria-label="infra"]').textContent).toContain(
      "Changes against main (no pull request yet)",
    );
  });

  it("says nothing when the changes are measured against the commit the session started from", async () => {
    const { host } = await mountApp("/tasks/t1?panel=changes", {
      sessions: [makeSession("t1")],
      api: { getChanges: () => Promise.resolve(sampleChanges()) },
    });
    await settle();
    expect(panel(host).textContent).not.toContain("Changes against");
  });

  it("opens the Changes tool on a file and marks its row", async () => {
    const { host } = await mountApp("/tasks/t1/changes?panel=changes&file=api%2Fsrc%2Froutes.rs", {
      sessions: [makeSession("t1")],
      api: { getChanges: () => Promise.resolve(sampleChanges()) },
    });
    await settle();
    const first = find(panel(host), 'section[aria-label="api"] a');
    expect(first.getAttribute("href")).toBe(
      "/tasks/t1/changes?panel=changes&file=api%2Fsrc%2Fpdf%2Frender.rs",
    );
    expect(find(panel(host), 'section a[aria-current="page"]').textContent).toContain(
      "src/routes.rs",
    );
  });

  it("folds a repo, and remembers it", async () => {
    const { host, data } = await mountApp("/tasks/t1?panel=changes", {
      sessions: [makeSession("t1")],
      api: { getChanges: () => Promise.resolve(sampleChanges()) },
    });
    await settle();
    find(panel(host), 'section[aria-label="api"] button').click();
    await settle();
    expect(panel(host).querySelector('section[aria-label="api"] a')).toBeNull();
    expect(data.ui.isFolded("changes:api")).toBe(true);
  });

  it("keeps a read error visible until a refresh succeeds", async () => {
    const retry = deferred<RepoChanges[]>();
    const session = makeSession("t1");
    const getChanges = vi.fn((): Promise<RepoChanges[]> =>
      Promise.reject(new Error("unknown session")),
    );
    const { host, socket } = await mountApp("/tasks/t1?panel=changes", {
      sessions: [session],
      api: { getChanges },
    });
    await settle();
    expect(find(panel(host), '[role="alert"]').textContent).toBe(
      "Could not read the changes: unknown session",
    );
    getChanges.mockClear().mockReturnValue(retry.promise);
    socket.emit(TOPIC_SESSIONS, {
      op: "session_upserted",
      session: { ...session, head_seq: session.head_seq + 1 },
    });
    await settle();
    expect(getChanges).toHaveBeenCalledOnce();
    expect(panel(host).textContent).toContain("unknown session");
    retry.resolve([]);
    await settle();
    expect(panel(host).textContent).not.toContain("unknown session");
  });
});

describe("a file in the address", () => {
  const repos = [
    { id: "r1", name: "api" },
    { id: "r2", name: "api-docs" },
  ];
  it("reads back as its repo and path, the longest repo name first", () => {
    expect(readFileParam("api/src/main.rs", repos)).toEqual({
      sessionRepoId: "r1",
      repo: "api",
      path: "src/main.rs",
    });
    expect(readFileParam("api-docs/README.md", repos)?.sessionRepoId).toBe("r2");
    expect(readFileParam("web/x", repos)).toBeUndefined();
    expect(readFileParam("api/", repos)).toBeUndefined();
    expect(readFileParam(undefined, repos)).toBeUndefined();
  });
});
