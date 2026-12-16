import type { GcloudStatus } from "@calin/client/gen/GcloudStatus";
import type { Health } from "@calin/client/gen/Health";
import type { ProjectView } from "@calin/client/gen/ProjectView";
import type { RunnerInfo } from "@calin/client/gen/RunnerInfo";
import {
  makeBrowserStatus,
  makeHealth,
  makeRepo,
  mockRunnerInfo,
} from "@calin/client/testing/fixtures";
import { describe, expect, it } from "vite-plus/test";
import { doctorChecks, warningCount } from "./doctor";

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
    expect(checks.filter((check) => check.level === "unknown")).toEqual([
      { id: "git", name: "git", level: "unknown", result: "Calin does not check this yet." },
      {
        id: "terminal",
        name: "Terminal",
        level: "unknown",
        result: "Calin does not check this yet.",
      },
    ]);
  });

  it("warns about the GitHub login with the server's own words and a command to run", () => {
    const [, github] = doctorChecks({ health: health({ github_problem: "gh is not signed in" }) });
    expect(github).toMatchObject({ level: "warning", result: "gh is not signed in" });
    expect(github?.command).toBe("gh auth login");
  });

  it("checks the GitHub project once the server has read it", () => {
    const view = (patch: Partial<ProjectView>): ProjectView => ({
      configured: true,
      project: "acme/1",
      board: null,
      problem: null,
      command: null,
      ...patch,
    });
    const project = (patch: Partial<ProjectView>) =>
      doctorChecks({ project: view(patch) }).find((check) => check.id === "projects");
    const board = { title: "SPRINTS", url: "https://example.test", statuses: [], items: [] };
    expect(project({ board })).toMatchObject({
      name: "GitHub project",
      level: "ok",
      result: "Calin reads SPRINTS.",
    });
    expect(project({ configured: false, project: null })?.level).toBe("ok");
    const scope = project({
      problem: "the GitHub token cannot read projects",
      command: "gh auth refresh -s read:project",
    });
    expect(scope).toMatchObject({
      level: "warning",
      result: "The GitHub token cannot read projects.",
      command: "gh auth refresh -s read:project",
    });
    const missing = project({
      problem: "the project `acme/1` was not found with this GitHub login",
    });
    expect(missing?.level).toBe("warning");
    expect(missing?.command).toBeUndefined();
    expect(missing?.fix).toContain("Settings, Behaviour");
    const waiting = doctorChecks({ health: health(), project: "checking" });
    expect(level(waiting, "projects")).toBe("checking");
    expect(warningCount(waiting)).toBe(0);
  });

  it("checks Google Cloud: not installed is fine, signed in names the account, signed out warns", () => {
    const gcloud = (patch: Partial<GcloudStatus>) =>
      doctorChecks({
        gcloud: { installed: true, account: null, signed_in: false, login: null, ...patch },
      }).find((check) => check.id === "gcloud");
    const absent = gcloud({ installed: false });
    expect(absent).toMatchObject({
      name: "Google Cloud",
      level: "ok",
      result: "gcloud is not installed. It is optional.",
    });
    expect(absent?.command).toBeUndefined();
    expect(gcloud({ account: "dev@example.com", signed_in: true })).toMatchObject({
      level: "ok",
      result: "Signed in as dev@example.com.",
    });
    const signedOut = gcloud({ account: "dev@example.com" });
    expect(signedOut).toMatchObject({
      level: "warning",
      command: "gcloud auth login",
      action: "gcloud-sign-in",
    });
    expect(
      warningCount(
        doctorChecks({
          health: health(),
          gcloud: { installed: false, account: null, signed_in: false, login: null },
        }),
      ),
    ).toBe(0);
    expect(doctorChecks({ health: health() }).some((check) => check.id === "gcloud")).toBe(false);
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
