import type { Session } from "@calin/client/gen/Session";
import type { SessionStatus } from "@calin/client/gen/SessionStatus";
import { makeSession } from "@calin/client/testing/fixtures";
import { makeWorkPull } from "@calin/client/testing/work";
import { describe, expect, it } from "vite-plus/test";
import type { Attention } from "@calin/client/gen/Attention";
import {
  attentionOf,
  canInterrupt,
  canStop,
  countTasks,
  listTasks,
  pullRequestCount,
  repoLines,
  stateOfAttention,
  taskGroupOf,
  taskStateOf,
} from "./task";

const withStatus = (id: string, status: SessionStatus, patch: Partial<Session> = {}) =>
  makeSession(id, 1000, { status, ...patch });

describe("a session's attention as a task", () => {
  it.each<[Attention, string, string]>([
    ["question", "question", "needs-you"],
    ["permission", "permission", "needs-you"],
    ["limit", "error", "needs-you"],
    ["error", "error", "needs-you"],
    ["review", "review", "needs-you"],
    ["working", "working", "in-progress"],
    ["done", "done", "done"],
    ["stopped", "done", "done"],
  ])("%s attention shows %s in %s", (attention, state, group) => {
    const session = makeSession("s1", 1000, { attention });
    expect(taskStateOf(session)).toBe(state);
    expect(taskGroupOf(session)).toBe(group);
  });

  it("follows the attention the server gives, not the status", () => {
    const session = makeSession("s1", 1000, { status: "waiting", attention: "permission" });
    expect(taskStateOf(session)).toBe("permission");
  });

  it("reads a session the index gave no attention as working, as the index does", () => {
    const { attention: _given, ...bare } = makeSession("s1", 1000, { status: "waiting" });
    expect(attentionOf(bare)).toBe("working");
  });

  it("puts a pinned task first, whatever its state", () => {
    expect(taskGroupOf(makeSession("s1", 1000, { status: "done", pinned: true }))).toBe("pinned");
    const list = listTasks([
      withStatus("a", "waiting"),
      withStatus("b", "done", { pinned: true, updated_at: 1 }),
    ]);
    expect(list.groups.map((entry) => entry.group)).toEqual(["pinned", "needs-you"]);
  });
});

describe("the statuses the server takes an action in", () => {
  const ALL: SessionStatus[] = [
    "queued",
    "preparing",
    "running",
    "waiting",
    "review",
    "shipping",
    "done",
    "failed",
    "cancelled",
  ];
  it("interrupts a turn under way or waiting for a slot", () => {
    expect(ALL.filter(canInterrupt)).toEqual(["queued", "running", "waiting"]);
  });
  it("stops anything that is not over", () => {
    expect(ALL.filter(canStop)).toEqual([
      "queued",
      "preparing",
      "running",
      "waiting",
      "review",
      "shipping",
    ]);
  });
});

describe("an agent's state", () => {
  it.each<[Attention, string]>([
    ["question", "question"],
    ["permission", "permission"],
    ["limit", "error"],
    ["error", "error"],
    ["review", "review"],
    ["working", "working"],
    ["done", "done"],
    ["stopped", "done"],
  ])("%s shows as %s", (attention, state) => {
    expect(stateOfAttention(attention)).toBe(state);
  });
});

describe("listTasks", () => {
  it("groups root sessions in order, newest first, and leaves out empty groups", () => {
    const list = listTasks([
      makeSession("old-run", 1, { status: "running" }),
      withStatus("ask", "waiting", { updated_at: 5 }),
      makeSession("new-run", 9, { status: "running" }),
      withStatus("child", "waiting", { parent_session_id: "ask", root_session_id: "ask" }),
    ]);
    expect(list.groups.map((entry) => [entry.group, entry.tasks.map((task) => task.id)])).toEqual([
      ["needs-you", ["ask"]],
      ["in-progress", ["new-run", "old-run"]],
    ]);
    expect(list.current).toBe(3);
  });

  it("keeps running tasks in creation order when activity changes, even for tied starts", () => {
    const older = makeSession("a", 1, { status: "running" });
    const newer = makeSession("b", 2, { status: "running" });
    const tied = makeSession("c", 2, { status: "running" });
    const order = (sessions: Session[]) =>
      listTasks(sessions).groups[0].tasks.map((task) => task.id);

    const before = order([older, newer, tied]);
    expect(before).toEqual(["b", "c", "a"]);
    expect(order([{ ...older, updated_at: 4 }, { ...tied, updated_at: 3 }, newer])).toEqual(before);
  });

  it.each([
    ["pinned", { pinned: true }],
    ["needs-you", { status: "waiting" }],
    ["done", { status: "done" }],
    ["archived", { archived: true }],
  ] as const)("keeps %s ordered by latest update", (group, patch) => {
    const newer = makeSession("newer", 2, patch);
    const updated = makeSession("older", 1, { ...patch, updated_at: 3 });
    const list = listTasks([newer, updated]);
    const tasks = group === "archived" ? list.archived : list.groups[0].tasks;
    expect(tasks).toEqual([updated, newer]);
  });

  it("puts archived tasks apart, whatever their state", () => {
    const list = listTasks([
      withStatus("a", "waiting", { archived: true }),
      withStatus("b", "done"),
    ]);
    expect(list.archived.map((task) => task.id)).toEqual(["a"]);
    expect(list.groups.map((entry) => entry.group)).toEqual(["done"]);
    expect(list.current).toBe(1);
  });
});

describe("countTasks", () => {
  it("counts what runs, what needs you and what waits for a review", () => {
    expect(
      countTasks([
        withStatus("a", "running"),
        withStatus("b", "waiting"),
        withStatus("c", "failed"),
        withStatus("d", "review"),
        withStatus("e", "done"),
        withStatus("f", "waiting", { archived: true }),
        withStatus("g", "running", { parent_session_id: "a", root_session_id: "a" }),
      ]),
    ).toEqual({ running: 1, needYou: 2, review: 1 });
  });
});

describe("pullRequestCount", () => {
  it("counts the pull requests a task opened and the ones linked to it", () => {
    const session = makeSession("s1", 1000, {
      pull_requests: [{ number: 1, state: "open", checks: "none", review: "none" }],
      linked_pull_requests: [{ repo_id: "api", kind: "pull_request", number: 2 }],
    });
    expect(pullRequestCount(session)).toBe(2);
  });
});

describe("repoLines", () => {
  const name = (repoId: string) => `name of ${repoId}`;

  it("only labels links with a confirmed state for the same repo and number", () => {
    const session = makeSession("s1", 1000, {
      linked_pull_requests: [
        { repo_id: "api", kind: "pull_request", number: 7 },
        { repo_id: "api", kind: "pull_request", number: 8 },
      ],
    });
    const [api] = repoLines(session, name, [
      makeWorkPull("web", 7, { state: "open" }),
      makeWorkPull("api", 8, { unread: true }),
      makeWorkPull("api", 7, { state: "closed" }),
    ]);
    expect(api.pulls).toEqual([{ number: 7, state: "closed", checks: "passing" }, { number: 8 }]);
  });

  it("lists the attached repos in order, each with its pull requests and linked ones", () => {
    const session = makeSession("s1", 1000, {
      attached_repos: [
        { id: "r1", repo_id: "api", name: "api", mode: "write", primary: true },
        { id: "r2", repo_id: "web", name: "web", mode: "write", primary: false },
      ],
      pull_requests: [
        { repo_id: "api", number: 412, state: "draft", checks: "passing", review: "none" },
      ],
      linked_pull_requests: [
        { repo_id: "api", kind: "pull_request", number: 409 },
        { repo_id: "api", kind: "pull_request", number: 412 },
      ],
    });
    expect(repoLines(session, name)).toEqual([
      {
        repoId: "api",
        name: "api",
        pulls: [{ number: 409 }, { number: 412, state: "draft", checks: "passing" }],
      },
      { repoId: "web", name: "web", pulls: [] },
    ]);
  });

  it("adds a repo that only a pull request names, and says when the repo is unknown", () => {
    const session = makeSession("s1", 1000, {
      pull_requests: [{ number: 3, state: "open", checks: "none", review: "none" }],
      linked_pull_requests: [{ repo_id: "infra", kind: "pull_request", number: 31 }],
    });
    expect(repoLines(session, name).map((line) => line.name)).toEqual([
      "Repo unknown",
      "name of infra",
    ]);
  });
});
