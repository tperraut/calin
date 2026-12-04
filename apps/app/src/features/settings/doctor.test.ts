import type { Health } from "@calin/client/gen/Health";
import type { RunnerInfo } from "@calin/client/gen/RunnerInfo";
import { makeRepo, mockRunnerInfo } from "@calin/client/testing/fixtures";
import { describe, expect, it } from "vite-plus/test";
import { doctorChecks, unreportedChecks, warningCount } from "./doctor";

const health = (patch: Partial<Health> = {}): Health => ({
  name: "calin",
  version: "1.2.3",
  dry_run: false,
  runners: ["claude"],
  github_problem: null,
  ...patch,
});

const makeRunner = (id: string, patch: Partial<RunnerInfo> = {}): RunnerInfo => ({
  ...mockRunnerInfo,
  id,
  ...patch,
});

const level = (checks: ReturnType<typeof doctorChecks>, id: string) =>
  checks.find((check) => check.id === id)?.level;

describe("doctorChecks", () => {
  it("passes what the server reports well, and names what it does not report", () => {
    const checks = doctorChecks({
      health: health(),
      runners: [makeRunner("claude")],
      repos: [makeRepo("api")],
      browser: { public: false, paired: true, first: false },
    });
    expect(warningCount(checks)).toBe(0);
    expect(checks.filter((check) => check.level === "unknown").map((check) => check.id)).toEqual(
      unreportedChecks().map((check) => check.id),
    );
  });

  it("warns about the GitHub login with the server's own words and a command to run", () => {
    const [, github] = doctorChecks({ health: health({ github_problem: "gh is not signed in" }) });
    expect(github).toMatchObject({ level: "warning", result: "gh is not signed in" });
    expect(github?.command).toBe("gh auth login");
  });

  it("warns about a runner that is not signed in or has a problem", () => {
    const checks = doctorChecks({
      health: health(),
      runners: [
        makeRunner("claude", { signed_in: false }),
        makeRunner("codex", { problem: "too old" }),
      ],
    });
    expect(level(checks, "runner-claude")).toBe("warning");
    expect(checks.find((check) => check.id === "runner-codex")?.result).toBe("too old");
  });

  it("warns when no repo is listed or one is missing on disk", () => {
    expect(level(doctorChecks({ repos: [] }), "repos")).toBe("warning");
    const checks = doctorChecks({
      repos: [makeRepo("api"), makeRepo("web", { available: false })],
    });
    expect(checks.find((check) => check.id === "repos")?.result).toContain("Missing: web");
  });

  it("warns about a browser that is not paired, and reports a server that does not answer", () => {
    const checks = doctorChecks({ browser: { public: false, paired: false, first: false } });
    expect(level(checks, "browser")).toBe("warning");
    expect(level(checks, "server")).toBe("error");
  });
});
