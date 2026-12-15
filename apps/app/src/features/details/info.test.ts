import type { TaskStep } from "@calin/client/gen/TaskStep";
import type { WorkLink } from "@calin/client/gen/WorkLink";
import { makeWorkPull } from "@calin/client/testing/work";
import { describe, expect, it } from "vite-plus/test";
import {
  currentStep,
  issueOrigin,
  issuesOf,
  pullsByRepo,
  pullsCount,
  stepTime,
  todosOf,
  worktreeOf,
} from "./info";

const step = (title: string, patch: Partial<TaskStep> = {}): TaskStep => ({
  title,
  state: "pending",
  started_at: null,
  finished_at: null,
  spent_ms: null,
  ...patch,
});

describe("the Info tab", () => {
  it("gives each step its time spent, or how long the current one has run", () => {
    const steps = [
      step("Plan", { state: "done", spent_ms: 720_000 }),
      step("Test", { state: "running", started_at: 1_000 }),
      step("Ship"),
      step("Review", { state: "needs_user" }),
    ];
    expect(steps.map((one) => stepTime(one, 61_000))).toEqual([
      "12 min",
      "running · 1 min",
      "",
      "needs you",
    ]);
    expect(currentStep(steps)).toBe(1);
  });

  it("reads the to-dos from the lead's task list", () => {
    expect(
      todosOf([
        { content: "Run the tests", status: "completed" },
        { content: "Fix", status: "in_progress" },
      ]),
    ).toEqual([
      { text: "Run the tests", done: true, now: false },
      { text: "Fix", done: false, now: true },
    ]);
  });

  it("lists the pull requests repo by repo, the team's other repos after", () => {
    const repos = [
      { repo_id: "api", name: "api" },
      { repo_id: "infra", name: "infra" },
    ];
    const rows = pullsByRepo(repos, [
      makeWorkPull("api", 412),
      makeWorkPull("web", 77, { repository: "acme/web" }),
      makeWorkPull("api", 9),
      makeWorkPull("web", 8, { repository: "acme/web" }),
    ]);
    expect(rows.map((row) => [row.repo, row.pulls.map((pull) => pull.number)])).toEqual([
      ["api", [9, 412]],
      ["infra", []],
      ["web", [8, 77]],
    ]);
    expect(pullsCount(rows)).toBe("2 of 3 repos");
  });

  it("puts a pull request under its repo even when the clone's folder has another name", () => {
    // The clone is `pony_chaser_app`, the repo on GitHub `acme/pony-chaser-app`, and the pull
    // request came in under another repo id: it is the same repo, so one row, with its worktree.
    const repos = [
      { repo_id: "app", name: "pony_chaser_app", path: "/code/pony_chaser_app/.worktrees/t1" },
      { repo_id: "core", name: "pony-core", path: "/code/pony-core/.worktrees/t1" },
    ];
    const remotes: Record<string, string> = { app: "acme/pony-chaser-app" };
    const rows = pullsByRepo(
      repos,
      [makeWorkPull("other-id", 174, { repository: "Acme/Pony-Chaser-App" })],
      (repoId) => remotes[repoId],
    );
    expect(rows.map((row) => [row.repo, row.path, row.pulls.map((pull) => pull.number)])).toEqual([
      ["pony_chaser_app", "/code/pony_chaser_app/.worktrees/t1", [174]],
      ["pony-core", "/code/pony-core/.worktrees/t1", []],
    ]);
    expect(pullsCount(rows)).toBe("1 of 2 repos");
  });

  it("opens a pull request in the worktree of the session that opened it", () => {
    const linked = (session_id: string, origin: "opened" | "user") => ({
      session_id,
      title: session_id,
      status: "running" as const,
      origin,
    });
    const repos: Record<string, { repo_id: string; path: string; branch: string | null }[]> = {
      lead: [{ repo_id: "api", path: "/code/api/.worktrees/lead", branch: "tp-lead" }],
      coder: [
        { repo_id: "web", path: "/code/web/.worktrees/coder", branch: "tp-web" },
        { repo_id: "api", path: "/code/api/.worktrees/coder", branch: "tp-coder" },
      ],
    };
    const reposOf = (id: string) => repos[id];
    // Two pull requests of one repo, each from its own session: each its own worktree.
    const mine = makeWorkPull("api", 1, { sessions: [linked("lead", "opened")] });
    const theirs = makeWorkPull("api", 2, {
      sessions: [linked("lead", "user"), linked("coder", "opened")],
    });
    expect(worktreeOf(mine, reposOf)).toBe("/code/api/.worktrees/lead");
    expect(worktreeOf(theirs, reposOf)).toBe("/code/api/.worktrees/coder");
    // The repo id differs (a clone named otherwise): the session's branch tells the repo.
    const renamed = makeWorkPull("other-id", 3, {
      branch: "tp-web",
      sessions: [linked("coder", "opened")],
    });
    expect(worktreeOf(renamed, reposOf)).toBe("/code/web/.worktrees/coder");
    // No session read yet, or none has the repo: nothing to open.
    expect(
      worktreeOf(makeWorkPull("api", 4, { sessions: [linked("gone", "opened")] }), reposOf),
    ).toBe(undefined);
    expect(
      worktreeOf(
        makeWorkPull("infra", 5, { branch: null, sessions: [linked("lead", "opened")] }),
        reposOf,
      ),
    ).toBe(undefined);
  });

  it("lists the issue it started from and the ones linked, each once", () => {
    const link = (number: number): WorkLink => ({
      session_id: "s1",
      repo_id: "api",
      kind: "issue",
      number,
      url: `https://github.com/acme/api/issues/${number}`,
      title: `Issue ${number}`,
      origin: "user",
      branch: null,
      linked_at: 1,
    });
    const started = { repo_id: "api", number: 401, title: "Export", url: "https://x/401" };
    const issues = issuesOf(started, [link(401), link(402)], (id) => `repo ${id}`);
    expect(issues.map((issue) => [issue.repo, issue.number])).toEqual([
      ["repo api", 401],
      ["repo api", 402],
    ]);
  });

  it("tells the issue it started from from the ones the task created", () => {
    const link = (number: number, origin: WorkLink["origin"]): WorkLink => ({
      session_id: "s1",
      repo_id: "api",
      kind: "issue",
      number,
      url: `https://github.com/acme/api/issues/${number}`,
      title: `Issue ${number}`,
      origin,
      branch: null,
      linked_at: 1,
    });
    const started = { repo_id: "api", number: 401, title: "Export", url: "https://x/401" };
    const issues = issuesOf(
      started,
      [link(401, "started_from"), link(7, "opened"), link(8, "user")],
      (id) => id,
    );
    expect(issues.map((issue) => [issue.number, issue.origin])).toEqual([
      [401, "started_from"],
      [7, "opened"],
      [8, "user"],
    ]);
    expect(issues.map((issue) => issueOrigin(issue.origin))).toEqual([
      "started from",
      "created here",
      "",
    ]);
  });
});
