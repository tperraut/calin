import { sessionTopic } from "@calin/client/api/socket";
import { makeEvent, makeSession } from "@calin/client/testing/fixtures";
import { makeGraph, makeTeamMember } from "@calin/client/testing/orchestration";
import { describe, expect, it, vi } from "vite-plus/test";
import { mountApp, PHONE, until } from "../../test/app";

const session = makeSession("s1", 1000, { title: "Ship the health check", status: "running" });
const team = [
  makeTeamMember("s1", { agent_id: "a1", name: "Ship the health check", role: "planner" }),
  makeTeamMember("s2", { agent_id: "a2", name: "API: add /health", state: "review" }),
  makeTeamMember("s3", { agent_id: "a3", name: "Web: status badge", state: "question" }),
];

const text = (element: Element) => (element.textContent ?? "").replace(/\s+/g, " ").trim();

describe("the Flow tool", () => {
  it("draws the team as a graph whose nodes open each agent", async () => {
    const getGraph = vi.fn(() => Promise.resolve(makeGraph()));
    const { host } = await mountApp("/tasks/s1", {
      sessions: [session],
      api: { getGraph, getTeam: () => Promise.resolve(team) },
    });
    await until(() => host.querySelectorAll("[data-node]").length === 4);
    const group = host.querySelector('[aria-label^="Graph of the team"]')!;
    expect(text(group)).toContain("You");
    const links = [...group.querySelectorAll("a")].map((link) => link.getAttribute("href"));
    expect(links).toEqual(["/tasks/s1?agent=a1", "/tasks/s1?agent=a2", "/tasks/s1?agent=a3"]);
    expect(text(host)).toContain("3 agents");
    // Three kinds of links: the dispatches, the notes and reports going up.
    expect(group.querySelectorAll("svg g").length).toBe(3);
    expect(text(host)).toContain("Drag the background to move");
    for (const label of ["Zoom out", "Zoom in", "Fit the graph"])
      expect(host.querySelector(`[aria-label="${label}"]`)).not.toBeNull();
  });

  it("reads the graph again when an agent of the team does something new", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const getGraph = vi.fn(() => Promise.resolve(makeGraph()));
      const { host, socket } = await mountApp("/tasks/s1", {
        sessions: [session],
        api: { getGraph, getTeam: () => Promise.resolve(team) },
      });
      await until(() => host.querySelectorAll("[data-node]").length === 4);
      const before = getGraph.mock.calls.length;
      socket.emit(sessionTopic("s2"), { op: "subscribed", topic: sessionTopic("s2"), head_seq: 0 });
      socket.emit(sessionTopic("s2"), {
        op: "event",
        topic: sessionTopic("s2"),
        event: makeEvent(1, { type: "agent_status", status: "running" }),
      });
      vi.advanceTimersByTime(500);
      await until(() => getGraph.mock.calls.length > before);
    } finally {
      vi.useRealTimers();
    }
  });

  it("counts what the user sent the planner from its events", async () => {
    const { host, socket } = await mountApp("/tasks/s1", {
      sessions: [session],
      api: { getGraph: () => Promise.resolve(makeGraph()), getTeam: () => Promise.resolve(team) },
    });
    await until(() => host.querySelectorAll("[data-node]").length === 4);
    socket.emit(sessionTopic("s1"), {
      op: "event",
      topic: sessionTopic("s1"),
      event: makeEvent(1, { type: "user_message", text: "Ship it" }),
    });
    await until(
      () => host.querySelectorAll('[aria-label^="Graph of the team"] svg g').length === 4,
    );
  });

  it("works on a phone", async () => {
    const { host } = await mountApp("/tasks/s1", {
      sessions: [session],
      width: PHONE,
      api: { getGraph: () => Promise.resolve(makeGraph()), getTeam: () => Promise.resolve(team) },
    });
    await until(() => host.querySelectorAll("[data-node]").length === 4);
    expect(text(host)).toContain("Drag to move, pinch to zoom.");
  });
});
