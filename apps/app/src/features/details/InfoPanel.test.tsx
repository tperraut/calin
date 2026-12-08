import { makeDetail, makeSession, makeSessionRepo } from "@calin/client/testing/fixtures";
import { makeGraph, makeTeamMember } from "@calin/client/testing/orchestration";
import { makeWorkPull } from "@calin/client/testing/work";
import { describe, expect, it, vi } from "vite-plus/test";
import { mountApp, PHONE, until } from "../../test/app";

const session = makeSession("s1", 1000, {
  title: "Export invoices",
  status: "running",
  role: "planner",
});
const detail = {
  ...makeDetail(session, [
    makeSessionRepo("r1", { repo_id: "api", name: "api", session_id: "s1" }),
    makeSessionRepo("r2", { repo_id: "infra", name: "infra", session_id: "s1" }),
  ]),
  steps: [
    {
      title: "Plan",
      state: "done" as const,
      started_at: 0,
      finished_at: 720_000,
      spent_ms: 720_000,
    },
    {
      title: "Review",
      state: "needs_user" as const,
      started_at: 720_000,
      finished_at: null,
      spent_ms: null,
    },
  ],
};
const api = {
  getSession: () => Promise.resolve(detail),
  sessionPullRequests: () =>
    Promise.resolve([
      makeWorkPull("api", 412, { title: "Export invoices as PDF", state: "draft" as const }),
    ]),
  listArtifacts: () =>
    Promise.resolve([
      {
        session_id: "s1",
        session_title: "Export invoices",
        session_repo_id: "r1",
        repo: "api",
        path: ".archify/architecture-x-1/x.html",
        kind: "html" as const,
        size: 10,
        modified: 1,
      },
    ]),
  getGraph: () => Promise.resolve(makeGraph()),
  getTeam: () => Promise.resolve([makeTeamMember("s1", { agent_id: "a1", role: "planner" })]),
};
const text = (element: Element) => (element.textContent ?? "").replace(/\s+/g, " ").trim();

describe("the Info tab", () => {
  it("shows the steps, the pull requests repo by repo, and the artifacts", async () => {
    const { host } = await mountApp("/tasks/s1", { sessions: [session], api });
    await until(() => text(host).includes("Export invoices as PDF"));
    const panel = host.querySelector('[aria-label="Task details"]')!;
    for (const words of ["set by planner", "Plan", "12 min", "Review", "needs you"])
      expect(text(panel)).toContain(words);
    expect(text(panel)).toContain("1 of 2 repos");
    expect(text(panel)).toContain("Draft");
    expect(text(panel)).toContain("No pull request yet");
    await until(() => text(panel).includes("x.html"));
    expect(text(panel)).toContain("Page · by Export invoices");
    const artifact = [...panel.querySelectorAll("a")].find((one) => text(one).includes("x.html"));
    expect(artifact?.getAttribute("href")).toBe("/tasks/s1/artifacts");
    const link = [...panel.querySelectorAll("a")].find((one) => text(one).includes("#412"));
    expect(link?.getAttribute("href")).toBe("/github/pulls?preview=acme%2Fapi%2F412");
  });

  it("shows the usage-limit setting of the task and changes it", async () => {
    const setAutoResume = vi.fn(() => Promise.resolve());
    const { host } = await mountApp("/tasks/s1", {
      sessions: [session],
      api: { ...api, setAutoResume },
    });
    const panel = () => host.querySelector('[aria-label="Task details"]')!;
    const button = (label: string) =>
      [...panel().querySelectorAll("button")].find((one) => text(one) === label)!;
    await until(() => text(panel()).includes("Usage limit"));
    expect(button("Continue when usage is back").getAttribute("aria-pressed")).toBe("true");
    expect(button("Wait for me").getAttribute("aria-pressed")).toBe("false");
    button("Wait for me").click();
    await until(() => button("Wait for me").getAttribute("aria-pressed") === "true");
    expect(setAutoResume).toHaveBeenCalledWith("s1", false);
  });

  it("folds a section", async () => {
    const { host } = await mountApp("/tasks/s1", { sessions: [session], api });
    await until(() => text(host).includes("Plan"));
    const steps = host.querySelector<HTMLButtonElement>('section[aria-label="Steps"] button')!;
    steps.click();
    await until(() => !text(host.querySelector('section[aria-label="Steps"]')!).includes("Plan"));
  });

  it("has no right panel on a phone", async () => {
    const { host } = await mountApp("/tasks/s1", { sessions: [session], api, width: PHONE });
    await until(() => text(host).includes("agent"));
    expect(host.querySelector('[aria-label="Task details"]')).toBeNull();
  });
});
