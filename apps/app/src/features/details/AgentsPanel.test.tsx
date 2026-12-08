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
    const links = [...panel().querySelectorAll('section[aria-label="Agents"] a')];
    expect(links.map((link) => link.getAttribute("href"))).toEqual([
      "/tasks/s1?agent=a1&panel=agents",
      "/tasks/s1?agent=a2&panel=agents",
    ]);
    expect(links[1].getAttribute("aria-current")).toBe("page");
    // An agent that has not started has nothing to open yet.
    expect(text(panel())).toContain("Not started yet");
  });
});

describe("the Agents tab: what an agent does now", () => {
  const MIN = 60_000;
  const idle = { running: null, open_tools: 0, last_output_at: null, turn_started_at: null };
  const busy = (patch: object) => [
    makeTeamMember("s1", {
      agent_id: "a1",
      name: "Ship",
      role: "planner",
      state: "review",
      activity: { ...idle, waiting_for: [{ session_id: "s2", role: "coder", title: "API" }] },
    }),
    makeTeamMember("s2", {
      agent_id: "a2",
      name: "API",
      role: "coder",
      activity: { ...idle, waiting_for: [], ...patch },
    }),
  ];
  const read = (members: ReturnType<typeof busy>) => ({
    getGraph: () => Promise.resolve(makeGraph()),
    getTeam: () => Promise.resolve(members),
  });

  it("says which tool runs and since when, and which agents a planner waits for", async () => {
    const now = Date.now();
    const members = busy({
      running: { kind: "execute", title: "cargo test", started_at: now - 4 * MIN },
      open_tools: 2,
      last_output_at: now - 10_000,
      turn_started_at: now - 9 * MIN,
    });
    const { host } = await mountApp("/tasks/s1?panel=agents", {
      sessions: [session],
      api: read(members),
    });
    const panel = () => host.querySelector('[aria-label="Task details"]')!;
    await until(() => text(panel()).includes("Running cargo test · 4 min +1"));
    expect(text(panel())).toContain("Waiting for agents");
    expect(text(panel())).toContain("Waiting for coder");
    expect(text(panel())).not.toContain("To review");
  });

  it("warns in the question colour when a tool is open and nothing came out for minutes", async () => {
    const now = Date.now();
    const members = busy({
      running: { kind: "execute", title: "cargo test", started_at: now - 30 * MIN },
      open_tools: 1,
      last_output_at: now - 6 * MIN,
      turn_started_at: now - 30 * MIN,
    });
    const { host } = await mountApp("/tasks/s1?panel=agents", {
      sessions: [session],
      api: read(members),
    });
    await until(() => text(host).includes("Silent for 6 min"));
    const line = host.querySelector('[data-part="activity"][data-silent]') as HTMLElement;
    expect(line.style.color).toBe("var(--c-state-question)");
  });
});
