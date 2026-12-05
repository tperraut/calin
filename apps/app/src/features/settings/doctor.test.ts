import type { Health } from "@calin/client/gen/Health";
import type { RunnerInfo } from "@calin/client/gen/RunnerInfo";
import {
  makeBrowserStatus,
  makeHealth,
  makeRepo,
  mockRunnerInfo,
} from "@calin/client/testing/fixtures";
import { describe, expect, it } from "vite-plus/test";
import { doctorChecks, unreportedChecks, warningCount } from "./doctor";

const health = (patch: Partial<Health> = {}): Health =>
  makeHealth({ version: "1.2.3", dry_run: false, runners: ["claude"], ...patch });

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
      browser: makeBrowserStatus(),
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

  it("names the mode, and in private network mode each origin", () => {
    const network = (patch: Partial<Health> = {}, browser = makeBrowserStatus()) =>
      doctorChecks({ health: health(patch), browser }).find((check) => check.id === "network");
    expect(network()).toMatchObject({ level: "ok", result: expect.stringContaining("Local mode") });
    expect(network({}, makeBrowserStatus({ public: true, paired: false }))?.result).toContain(
      "Public mode",
    );
    const origins = ["http://calin.tail.example:4680", "http://100.64.0.5:4680"];
    const listening = network({
      private_network: { origins, listeners: [{ address: "100.64.0.5:4680", listening: true }] },
    });
    expect(listening?.level).toBe("ok");
    expect(listening?.result).toBe(
      "Private network mode: paired browsers reach Calin on http://calin.tail.example:4680, http://100.64.0.5:4680.",
    );
  });

  it("warns when a private address is on no interface yet, with a command to check it", () => {
    const checks = doctorChecks({
      health: health({
        private_network: {
          origins: ["http://100.64.0.5:4680"],
          listeners: [{ address: "100.64.0.5:4680", listening: false }],
        },
      }),
    });
    const network = checks.find((check) => check.id === "network");
    expect(network?.level).toBe("warning");
    expect(network?.result).toContain("not listening on 100.64.0.5:4680 yet");
    expect(network?.command).toBe("tailscale ip");
    expect(warningCount(checks)).toBe(1);
  });

  it("warns about a browser that is not paired, and reports a server that does not answer", () => {
    const checks = doctorChecks({ browser: makeBrowserStatus({ paired: false }) });
    expect(level(checks, "browser")).toBe("warning");
    expect(level(checks, "server")).toBe("error");
  });
});
