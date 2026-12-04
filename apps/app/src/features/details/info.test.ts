import type { TaskStep } from "@calin/client/gen/TaskStep";
import type { WorkLink } from "@calin/client/gen/WorkLink";
import { makeWorkPull } from "@calin/client/testing/work";
import { describe, expect, it } from "vite-plus/test";
import {
  artifactsOf,
  currentStep,
  issuesOf,
  pullsByRepo,
  pullsCount,
  stepTime,
  todosOf,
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
    ]);
    expect(rows.map((row) => [row.repo, row.pulls.map((pull) => pull.number)])).toEqual([
      ["api", [412]],
      ["infra", []],
      ["web", [77]],
    ]);
    expect(pullsCount(rows)).toBe("2 of 3 repos");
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

  it("has no artifacts to list: the server keeps none yet", () => {
    expect(artifactsOf().available).toBe(false);
  });
});
