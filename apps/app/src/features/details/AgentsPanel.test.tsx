import { makeSession } from "@calin/client/testing/fixtures";
import { makeGraph, makeTeamMember } from "@calin/client/testing/orchestration";
import { describe, expect, it } from "vite-plus/test";
import { mountApp, until } from "../../test/app";

const session = makeSession("s1", 1000, { title: "Ship the health check", status: "running" });
const team = [
  makeTeamMember("s1", {
    agent_id: "a1",
    name: "Ship",
    role: "planner",
    cost_usd: 0.71,
    message_count: 7,
  }),
  makeTeamMember("s2", {
    agent_id: "a2",
    name: "API: add /health",
    state: "question",
    cost_usd: 0.2,
  }),
  makeTeamMember("s3", { name: "Not started yet", state: "working" }),
];
const api = { getGraph: () => Promise.resolve(makeGraph()), getTeam: () => Promise.resolve(team) };
const text = (element: Element) => (element.textContent ?? "").replace(/\s+/g, " ").trim();

describe("the Agents tab", () => {
  it("lists the team with what each runs on, its state, messages and cost; a row opens it", async () => {
    const { host } = await mountApp("/tasks/s1?panel=agents&agent=a2", {
      sessions: [session],
      api,
    });
    const panel = () => host.querySelector('[aria-label="Task details"]')!;
    await until(() => text(panel()).includes("API: add /health"));
    expect(text(panel())).toContain("3 · ≈ $0.91");
    expect(text(panel())).toContain("mock · 7 messages · $0.71");
    expect(text(panel())).toContain("Question");
    const links = [...panel().querySelectorAll('section[aria-label="Agent sessions"] a')];
    expect(links.map((link) => link.getAttribute("href"))).toEqual([
      "/tasks/s1?agent=a1&panel=agents",
      "/tasks/s1?agent=a2&panel=agents",
    ]);
    expect(links[1].getAttribute("aria-current")).toBe("page");
    // An agent that has not started has nothing to open yet.
    expect(text(panel())).toContain("Not started yet");
  });
});
