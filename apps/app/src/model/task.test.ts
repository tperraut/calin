import type { Session } from "@calin/client/gen/Session";
import type { SessionStatus } from "@calin/client/gen/SessionStatus";
import { makeSession } from "@calin/client/testing/fixtures";
import { describe, expect, it } from "vite-plus/test";
import { countTasks, listTasks, pullRequestCount, taskGroupOf, taskStateOf } from "./task";

const withStatus = (id: string, status: SessionStatus, patch: Partial<Session> = {}) =>
  makeSession(id, 1000, { status, ...patch });

describe("a session as a task", () => {
  it.each<[SessionStatus, string, string]>([
    ["queued", "working", "in-progress"],
    ["preparing", "working", "in-progress"],
    ["running", "working", "in-progress"],
    ["shipping", "working", "in-progress"],
    ["waiting", "question", "needs-you"],
    ["review", "review", "needs-you"],
    ["failed", "error", "needs-you"],
    ["done", "done", "done"],
    ["cancelled", "done", "done"],
  ])("a %s session shows %s in %s", (status, state, group) => {
    const session = withStatus("s1", status);
    expect(taskStateOf(session)).toBe(state);
    expect(taskGroupOf(session)).toBe(group);
  });
});

describe("listTasks", () => {
  it("groups root sessions in order, newest first, and leaves out empty groups", () => {
    const list = listTasks([
      withStatus("old-run", "running", { updated_at: 1 }),
      withStatus("ask", "waiting", { updated_at: 5 }),
      withStatus("new-run", "running", { updated_at: 9 }),
      withStatus("child", "waiting", { parent_session_id: "ask", root_session_id: "ask" }),
    ]);
    expect(list.groups.map((entry) => [entry.group, entry.tasks.map((task) => task.id)])).toEqual([
      ["needs-you", ["ask"]],
      ["in-progress", ["new-run", "old-run"]],
    ]);
    expect(list.current).toBe(3);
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
