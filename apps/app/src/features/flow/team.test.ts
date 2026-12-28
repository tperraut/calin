import { makeGraph, makeTeamMember } from "@calin/client/testing/orchestration";
import { foldUserTraffic, NO_TRAFFIC, type UserTraffic } from "@calin/client/sessionView";
import { describe, expect, it } from "vite-plus/test";
import { boxGap } from "./layout";
import { flowScene, pillSize } from "./scene";
import {
  agentColor,
  flowModel,
  modelAndEffort,
  linkKindOf,
  runsOn,
  USER,
  type FlowModel,
} from "./team";

const team = () => [
  makeTeamMember("s1", {
    agent_id: "a1",
    name: "Ship the health check",
    role: "planner",
    state: "working",
    message_count: 4,
  }),
  makeTeamMember("s2", { agent_id: "a2", name: "API: add /health", state: "review" }),
  makeTeamMember("s3", { agent_id: "a3", name: "Web: status badge", state: "limit" }),
];

describe("the kind of a link", () => {
  const above = (upper: string, lower: string) => upper === "p" && lower === "c";
  it.each([
    ["dispatched", "p", "c", "prompt"],
    ["report", "c", "p", "report"],
    ["question", "c", "p", "question"],
    ["message", "c", "p", "report"],
    ["message", "c", USER, "report"],
    ["message", "p", "c", "prompt"],
    ["message", "c", "d", "prompt"],
    ["spawned", "p", "c", undefined],
    ["changed", "p", "repo:api", undefined],
  ] as const)("a %s edge from %s to %s is a %s", (kind, from, to, expected) => {
    expect(linkKindOf({ kind, from, to }, above)).toBe(expected);
  });
});

describe("the team model", () => {
  it("has one agent per session, the root's in the centre, named by role or by its task", () => {
    const model = flowModel(makeGraph(), team());
    expect(model.agents.map((agent) => [agent.id, agent.name, agent.centre, agent.state])).toEqual([
      ["session:s1", "planner", true, "working"],
      // It reported to its parent: nothing of it waits for the user.
      ["session:s2", "API: add /health", false, "done"],
      ["session:s3", "Web: status badge", false, "error"],
    ]);
    expect(model.agents[0]).toMatchObject({ agentId: "a1", messages: 4, subagents: 2 });
    expect(model.agents[2].subagents).toBe(1);
  });

  it("carries each member's own active time, the lead's included, and none from an old server", () => {
    const members = [
      makeTeamMember("s1", { active_time: { spent_ms: 60_000, running_since: 1_000 } }),
      makeTeamMember("s2", { active_time: { spent_ms: 0, running_since: null } }),
      makeTeamMember("s3"),
    ];
    expect(flowModel(makeGraph(), members).agents.map((agent) => agent.activeTime)).toEqual([
      { spent_ms: 60_000, running_since: 1_000 },
      { spent_ms: 0, running_since: null },
      undefined,
    ]);
  });

  it("turns the graph's edges into prompts, reports and questions with their counts", () => {
    const model = flowModel(makeGraph(), team());
    expect(model.links).toEqual(
      expect.arrayContaining([
        { from: "session:s1", to: "session:s2", kind: "prompt", count: 2 },
        { from: "session:s1", to: "session:s3", kind: "prompt", count: 1 },
        { from: "session:s2", to: "session:s1", kind: "report", count: 3 },
      ]),
    );
    expect(model.links).toHaveLength(3);
  });

  it("adds what the user sent each agent and what each one asked the user", () => {
    const traffic: Record<string, UserTraffic> = {
      s1: { prompts: 2, questions: 1 },
      s3: { prompts: 0, questions: 2 },
    };
    const model = flowModel(makeGraph(), team(), (id) => traffic[id] ?? NO_TRAFFIC);
    expect(model.links).toEqual(
      expect.arrayContaining([
        { from: USER, to: "session:s1", kind: "prompt", count: 2 },
        { from: "session:s1", to: USER, kind: "question", count: 1 },
        { from: "session:s3", to: USER, kind: "question", count: 2 },
      ]),
    );
  });

  it("counts user messages and questions from the events", () => {
    let traffic = NO_TRAFFIC;
    traffic = foldUserTraffic(traffic, { type: "user_message", text: "Go" });
    traffic = foldUserTraffic(traffic, {
      type: "question_asked",
      question: { id: "q1", text: "Which?", options: [], gate: false },
    });
    traffic = foldUserTraffic(traffic, { type: "agent_status", status: "idle" });
    expect(traffic).toEqual({ prompts: 1, questions: 1 });
  });

  it("shows as done a child that ended its turn and reported to its parent; the root stays to review", () => {
    const reported = flowModel(makeGraph(), team());
    expect(reported.agents.find((agent) => agent.sessionId === "s2")?.state).toBe("done");
    const root = [
      makeTeamMember("s1", { agent_id: "a1", name: "Ship", role: "planner", state: "review" }),
      makeTeamMember("s2", { agent_id: "a2", name: "API", state: "review" }),
    ];
    const silent = flowModel(makeGraph({ edges: [] }), root);
    expect(silent.agents.map((agent) => agent.state)).toEqual(["review", "review"]);
  });

  it("gives every agent of a role the same colour, and names the model and effort alone", () => {
    const planner = { role: "planner", centre: false };
    expect(agentColor(planner)).toBe(agentColor({ role: "planner", centre: true }));
    expect(agentColor(planner)).toBe("var(--c-accent)");
    expect(agentColor({ role: "coder", centre: false })).toBe(
      agentColor({ role: "coder", centre: false }),
    );
    expect(agentColor({ role: "coder", centre: false })).not.toBe(agentColor(planner));
    // An agent without a role: the root's is the planner's, the others share one.
    expect(agentColor({ role: undefined, centre: true })).toBe("var(--c-accent)");
    expect(modelAndEffort({ runner: "claude", model: "opus", effort: "high" })).toBe("opus · high");
    expect(modelAndEffort({ runner: "claude", model: undefined, effort: undefined })).toBe(
      "Claude Code",
    );
  });

  it("says what an agent runs on", () => {
    expect(runsOn({ runner: "claude", model: "opus", effort: "high" })).toBe(
      "Claude Code · opus · effort high",
    );
    expect(runsOn({ runner: "mock", model: undefined, effort: undefined })).toBe("mock");
  });
});

describe("the scene", () => {
  const teamOf = (size: number): FlowModel => {
    const agents = Array.from({ length: size }, (_, index) => ({
      ...flowModel(makeGraph(), team()).agents[0],
      id: `session:s${index}`,
      sessionId: `s${index}`,
      centre: index === 0,
      index,
    }));
    const links = agents.slice(1).flatMap((agent) => [
      { from: agents[0].id, to: agent.id, kind: "prompt" as const, count: 2 },
      { from: agent.id, to: agents[0].id, kind: "report" as const, count: 1 },
    ]);
    return {
      agents,
      links: [...links, { from: USER, to: agents[0].id, kind: "prompt", count: 1 }],
    };
  };

  it.each([2, 12])("with %i agents, no box of counts covers a node", (size) => {
    const scene = flowScene(teamOf(size), () => undefined);
    expect(scene.boxes.size).toBe(size + 1);
    for (const pill of scene.pills) {
      const box = { ...pill.at, ...pillSize(pill.counts.length) };
      for (const node of scene.boxes.values()) expect(boxGap(box, node)).toBeGreaterThan(0);
    }
  });

  it("draws both ways of a pair side by side, each with its arrow, and one box of counts", () => {
    const scene = flowScene(teamOf(2), () => undefined);
    const pair = scene.links.filter((link) => link.kind !== "prompt" || link.key.includes("s1"));
    expect(pair).toHaveLength(2);
    expect(pair[0].curve.a).not.toEqual(pair[1].curve.b);
    const pill = scene.pills.find((one) => one.counts.length === 2);
    expect(pill?.counts.map((count) => [count.kind, count.count])).toEqual([
      ["prompt", 2],
      ["report", 1],
    ]);
  });

  it("is empty until the team has its planner", () => {
    expect(flowScene({ agents: [], links: [] }, () => undefined).boxes.size).toBe(0);
  });
});

describe("what an agent does now", () => {
  const waiting = { running: null, open_tools: 0, last_output_at: null, turn_started_at: null };

  it("carries the activity of the member, and lists the running subagents with their start", () => {
    const busy = { ...waiting, open_tools: 1, turn_started_at: 7, waiting_for: [] };
    const members = team();
    members[0] = { ...members[0], activity: busy };
    const graph = makeGraph();
    const sub = graph.nodes.find((node) => node.id === "agent:sub2");
    if (sub === undefined) throw new Error("the fixture has sub2");
    sub.activity = { ...waiting, turn_started_at: 1234, waiting_for: [] };
    const planner = flowModel(graph, members).agents[0];
    expect(planner.activity).toEqual(busy);
    // `sub1` is done: only the count knows it; `sub2` runs.
    expect(planner.subagents).toBe(2);
    expect(planner.runningSubagents).toEqual([
      {
        id: "agent:sub2",
        agentId: "sub2",
        name: "reviewer",
        role: "reviewer",
        since: 1234,
        lastSeenAt: 1234,
        activity: sub.activity,
      },
    ]);
  });

  it("shows a planner whose turn ended while its children work as waiting for agents, not to review", () => {
    const children = [{ session_id: "s2", role: "coder", title: "API" }];
    const members = [
      makeTeamMember("s1", {
        agent_id: "a1",
        name: "Ship",
        role: "planner",
        state: "review",
        activity: { ...waiting, waiting_for: children },
      }),
      makeTeamMember("s2", { agent_id: "a2", name: "API", state: "working" }),
    ];
    expect(flowModel(makeGraph(), members).agents.map((agent) => agent.state)).toEqual([
      "waiting",
      "working",
    ]);
    // Nothing to wait for: the planner is to review.
    members[0] = { ...members[0], activity: { ...waiting, waiting_for: [] } };
    expect(flowModel(makeGraph(), members).agents[0].state).toBe("review");
  });

  it("keeps waiting for agents on a child that reported but dispatched work of its own", () => {
    const members = [
      makeTeamMember("s1", { agent_id: "a1", name: "Ship", role: "planner", state: "working" }),
      makeTeamMember("s2", {
        agent_id: "a2",
        name: "API",
        state: "review",
        activity: { ...waiting, waiting_for: [{ session_id: "s3", role: null, title: "T" }] },
      }),
    ];
    expect(flowModel(makeGraph(), members).agents[1].state).toBe("waiting");
  });
});
