import { makeRunner, makeSettings } from "@calin/client/testing/fixtures";
import { describe, expect, it } from "vite-plus/test";
import { firstPlanner, plannerSummary, startRequest, withRunner } from "./planner";

const runners = [makeRunner("claude", ["opus", "sonnet"], true), makeRunner("codex", ["gpt-6"])];
const settings = makeSettings;

describe("firstPlanner", () => {
  it("starts on the server's default tool with the tool's own model and effort", () => {
    expect(firstPlanner(runners, settings())).toEqual({
      runner: "claude",
      model: undefined,
      effort: undefined,
    });
  });

  it("follows the settings' runner, model and effort", () => {
    const named = settings({
      default_runner: "codex",
      default_models: { codex: "gpt-6", claude: "opus" },
      default_efforts: { codex: "xhigh" },
    });
    expect(firstPlanner(runners, named)).toEqual({
      runner: "codex",
      model: "gpt-6",
      effort: "xhigh",
    });
  });

  it("drops a default model the tool does not list, and a default tool the server lacks", () => {
    const stale = settings({ default_runner: "gone", default_models: { claude: "retired" } });
    expect(firstPlanner(runners, stale).model).toBeUndefined();
    expect(firstPlanner(runners, stale).runner).toBe("claude");
  });

  it("has no tool when the server reports none", () => {
    expect(firstPlanner([], settings()).runner).toBeUndefined();
  });
});

describe("withRunner", () => {
  it("replaces the model and effort with the new tool's defaults", () => {
    const named = settings({
      default_models: { codex: "gpt-6" },
      default_efforts: { codex: "low" },
    });
    expect(withRunner(runners, named, "codex")).toEqual({
      runner: "codex",
      model: "gpt-6",
      effort: "low",
    });
  });
});

describe("plannerSummary", () => {
  it("names the tool, the model and the effort, and says default for what is left open", () => {
    expect(plannerSummary({ runner: "claude", model: "opus", effort: "high" }, runners)).toBe(
      "Claude Code · opus · effort high",
    );
    expect(plannerSummary({ runner: "codex", model: undefined, effort: undefined }, runners)).toBe(
      "Codex · default model · default effort",
    );
  });
});

describe("startRequest", () => {
  it("sends the trimmed text, no repo and only what was chosen", () => {
    expect(
      startRequest({
        text: "  Fix the build \n",
        planner: { runner: "claude", model: undefined, effort: "high" },
        permission: "accept_edits",
        issues: [],
        attachments: [],
      }),
    ).toEqual({
      prompt: "Fix the build",
      repos: [],
      runner: "claude",
      effort: "high",
      permission_mode: "accept_edits",
    });
  });

  it("sends the usage-limit choice only when it is to wait", () => {
    const base = {
      text: "Fix it",
      planner: { runner: undefined, model: undefined, effort: undefined },
      permission: undefined,
      issues: [],
      attachments: [],
    };
    expect(startRequest({ ...base, autoResume: true })).not.toHaveProperty("auto_resume");
    expect(startRequest(base)).not.toHaveProperty("auto_resume");
    expect(startRequest({ ...base, autoResume: false })).toHaveProperty("auto_resume", false);
  });

  it("sends the advisor choice only when it is on", () => {
    const base = {
      text: "Fix it",
      planner: { runner: undefined, model: undefined, effort: undefined },
      permission: undefined,
      issues: [],
      attachments: [],
    };
    expect(startRequest({ ...base, advisor: false })).not.toHaveProperty("advisor");
    expect(startRequest(base)).not.toHaveProperty("advisor");
    expect(startRequest({ ...base, advisor: true })).toHaveProperty("advisor", true);
  });

  it("sends every linked issue in order, never the single `issue`, and the staged files", () => {
    const request = startRequest({
      text: "https://github.com/acme/web/issues/85",
      planner: { runner: undefined, model: undefined, effort: undefined },
      permission: undefined,
      issues: [
        { repo_id: "r1", number: 85 },
        { repo_id: "r1", number: 86 },
        { repo_id: "r2", number: 3 },
      ],
      attachments: ["a1"],
    });
    expect(request.issues).toEqual([
      { repo_id: "r1", number: 85 },
      { repo_id: "r1", number: 86 },
      { repo_id: "r2", number: 3 },
    ]);
    expect(request).not.toHaveProperty("issue");
    expect(request.attachments).toEqual(["a1"]);
    expect(request).not.toHaveProperty("runner");
  });
});
