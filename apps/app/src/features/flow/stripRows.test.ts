import type { AgentActivity } from "@calin/client/gen/AgentActivity";
import type { AgentStatus } from "@calin/client/gen/AgentStatus";
import type { Graph } from "@calin/client/gen/Graph";
import type { Session } from "@calin/client/gen/Session";
import type { TaskStep } from "@calin/client/gen/TaskStep";
import type { TeamMember } from "@calin/client/gen/TeamMember";
import { makeSession } from "@calin/client/testing/fixtures";
import {
  agentNode,
  makeAgent,
  makeEdge,
  makeSubagent,
  makeTeamMember,
  userNode,
} from "@calin/client/testing/orchestration";
import { describe, expect, it } from "vite-plus/test";
import { stepUnderWay, stripRows, stripSummary, type StripRow } from "./stripRows";
import { flowModel } from "./team";

const FAILED_AT = 100_000;

const activity = (patch: Partial<AgentActivity> = {}): AgentActivity => ({
  running: null,
  open_tools: 0,
  last_output_at: null,
  turn_started_at: null,
  waiting_for: [],
  ...patch,
});

type Member = Partial<TeamMember> & { parent?: string; status?: Session["status"] };
type Sub = { session: string; role: string; status?: AgentStatus; at?: number };

/** A tree of sessions (`s1` is the root, each led by `a:<session>`) and the subagents in them. */
function rowsFor(lead: string, members: Record<string, Member>, subs: Record<string, Sub> = {}) {
  const graph: Graph = {
    root_session_id: "s1",
    nodes: [userNode()],
    edges: [],
    from_ts: 0,
    to_ts: 0,
    at: 0,
  };
  const team: TeamMember[] = [];
  const sessions: Session[] = [];
  for (const [id, { parent, status, ...patch }] of Object.entries(members)) {
    const agentId = patch.agent_id === null ? null : `a:${id}`;
    team.push(makeTeamMember(id, { agent_id: agentId, activity: activity(), ...patch }));
    sessions.push(
      makeSession(id, 1000, {
        parent_session_id: parent ?? null,
        root_session_id: "s1",
        status: status ?? "running",
      }),
    );
    if (agentId === null) continue;
    const from = parent === undefined ? "user" : `agent:a:${parent}`;
    graph.nodes.push(agentNode(makeAgent(agentId, { session_id: id }), from));
    if (patch.state === "error")
      graph.edges.push(makeEdge("report", `agent:${agentId}`, from, { last_ts: FAILED_AT }));
  }
  for (const [id, { session, role, status = "running", at = 0 }] of Object.entries(subs)) {
    const agent = makeSubagent(id, role, { session_id: session, status });
    graph.nodes.push(
      agentNode(agent, `agent:a:${session}`, { label: `Do ${id}`, activity: activity() }),
    );
    graph.edges.push(
      makeEdge("spawned", `agent:a:${session}`, `agent:${id}`, { last_ts: at || 5000 }),
    );
  }
  const { agents } = flowModel(graph, team);
  return stripRows({ leadSessionId: lead, agents, sessions });
}
const shape = (rows: readonly StripRow[]) => rows.map((row) => [row.kind, row.id, row.depth]);
const ids = (rows: readonly StripRow[]) => rows.map((row) => row.id);

describe("what the strip lists", () => {
  const team = {
    s1: { state: "working" },
    s2: { parent: "s1", role: "coder" },
    s3: { parent: "s1", role: "reviewer", state: "question" },
    s4: { parent: "s2", role: "tester" },
  } satisfies Record<string, Member>;
  const subs = {
    cmd: { session: "s1", role: "shell" },
    own: { session: "s1", role: "Explore" },
    deep: { session: "s2", role: "Explore" },
    old: { session: "s2", role: "Explore", status: "done" },
  } satisfies Record<string, Sub>;

  it("covers the root lead's whole team but itself, each agent's own work under it", () => {
    expect(shape(rowsFor("s1", team, subs))).toEqual([
      ["subagent", "agent:own", 0],
      ["agent", "session:s2", 0],
      ["subagent", "agent:deep", 1],
      ["agent", "session:s4", 1],
      ["agent", "session:s3", 0],
      ["command", "agent:cmd", 0],
    ]);
  });

  it("covers only what is below a child lead", () => {
    expect(shape(rowsFor("s2", team, subs))).toEqual([
      ["subagent", "agent:deep", 0],
      ["agent", "session:s4", 0],
    ]);
    expect(rowsFor("s3", team, subs)).toEqual([]);
  });

  it("drops finished work, and keeps what runs below an agent that is finished", () => {
    const rows = rowsFor("s1", {
      s1: {},
      s2: { parent: "s1", state: "review" },
      s3: { parent: "s1", state: "done" },
      s4: { parent: "s1", state: "stopped" },
      s5: { parent: "s2" },
    });
    expect(shape(rows)).toEqual([["agent", "session:s5", 0]]);
  });

  it("lists a queued session before it has an agent", () => {
    const rows = rowsFor("s2", {
      s1: {},
      s2: { parent: "s1" },
      s3: { parent: "s2", agent_id: null, status: "queued" },
      s4: { parent: "s1", agent_id: null, status: "queued" },
    });
    expect(rows).toMatchObject([{ kind: "agent", id: "session:s3", queued: true }]);
  });
});

describe("a failure", () => {
  const failedUnder = (parent: AgentActivity, patch: Member = {}) =>
    ids(
      rowsFor("s1", {
        s1: { activity: parent, ...patch },
        s2: { parent: "s1", state: "error", status: "failed" },
      }),
    );
  const shown = ["session:s2"];

  it("stays until its parent ends the turn it happened in", () => {
    const during = { turn_started_at: FAILED_AT - 5000, last_output_at: FAILED_AT + 5000 };
    expect(failedUnder(activity(during))).toEqual(shown);
    expect(failedUnder(activity({ ...during, turn_started_at: null }))).toEqual([]);
  });

  it("stays while its parent waits, and through the turn the report starts", () => {
    expect(failedUnder(activity({ last_output_at: FAILED_AT - 5000 }))).toEqual(shown);
    expect(failedUnder(activity({ turn_started_at: FAILED_AT + 900 }))).toEqual(shown);
    expect(failedUnder(activity({ turn_started_at: FAILED_AT + 60_000 }))).toEqual([]);
  });

  it("leaves with a parent that is done", () => {
    expect(failedUnder(activity(), { state: "done" })).toEqual([]);
  });

  it("does not outlive a failed parent that was itself dealt with", () => {
    const tree = (root: AgentActivity) =>
      ids(
        rowsFor("s1", {
          s1: { activity: root },
          s2: { parent: "s1", state: "error", status: "failed" },
          s3: { parent: "s2", state: "error", status: "failed" },
        }),
      );
    expect(tree(activity())).toEqual(["session:s2", "session:s3"]);
    expect(tree(activity({ last_output_at: FAILED_AT + 1 }))).toEqual([]);
  });

  it("is not a plan limit, which stays until it resets", () => {
    const rows = rowsFor("s1", {
      s1: { activity: activity({ last_output_at: FAILED_AT + 1 }) },
      s2: { parent: "s1", state: "limit", status: "waiting" },
    });
    expect(ids(rows)).toEqual(shown);
  });

  it("of a subagent or a command follows the same rule, and leaves with its agent's session", () => {
    const failed = (patch: Member) =>
      ids(
        rowsFor(
          "s1",
          { s1: patch },
          { sub: { session: "s1", role: "shell", status: "failed", at: FAILED_AT } },
        ),
      );
    expect(failed({ activity: activity({ turn_started_at: FAILED_AT - 1 }) })).toEqual([
      "agent:sub",
    ]);
    expect(failed({ activity: activity({ last_output_at: FAILED_AT + 1 }) })).toEqual([]);
    expect(failed({ state: "error" })).toEqual([]);
  });
});

describe("the collapsed line", () => {
  it("counts agents and commands, and apart the ones that need the user or failed", () => {
    const rows = rowsFor(
      "s1",
      {
        s1: {},
        s2: { parent: "s1" },
        s3: { parent: "s1", state: "permission" },
        s4: { parent: "s1", state: "error", status: "failed" },
      },
      {
        cmd: { session: "s1", role: "shell" },
        deep: { session: "s2", role: "Explore" },
        deepCmd: { session: "s2", role: "shell" },
      },
    );
    // What runs inside another agent is that agent's work: it is not counted again.
    expect(stripSummary(rows)).toEqual({
      needsYou: "1 needs you",
      errors: "1 error",
      work: ["2 agents", "1 command in background"],
    });
  });

  it("says in background once, whatever runs", () => {
    const rows = rowsFor("s1", { s1: {} }, { own: { session: "s1", role: "Explore" } });
    expect(stripSummary(rows).work).toEqual(["1 agent in background"]);
    expect(stripSummary([])).toEqual({ needsYou: undefined, errors: undefined, work: [] });
  });

  const step = (title: string, state: TaskStep["state"]): TaskStep => ({
    title,
    state,
    started_at: null,
    finished_at: null,
    spent_ms: null,
  });

  it("names the step under way, and none between steps", () => {
    const alive = makeSession("s1", 1000, { status: "running" });
    const under = (steps: TaskStep[]) => stepUnderWay({ session: alive, steps });
    expect(under([step("Plan", "done"), step("Build the route", "running")])).toEqual({
      place: "Step 2 of 2",
      title: "Build the route",
      needsYou: false,
    });
    expect(under([step("Check", "needs_user")])?.needsYou).toBe(true);
    expect(under([step("Plan", "done"), step("Build", "pending")])).toBeUndefined();
    expect(under([])).toBeUndefined();
  });

  it("names no step of a task that is over, though one was still running", () => {
    const placeIn = (patch: Partial<Session>) =>
      stepUnderWay({
        session: makeSession("s1", 1000, patch),
        steps: [step("Build", "running")],
      })?.place;
    for (const status of ["cancelled", "failed", "done"] as const)
      expect(placeIn({ status })).toBeUndefined();
    expect(placeIn({ status: "review", archived: true })).toBeUndefined();
    // Between turns the lead rests and its session is to review: the task goes on.
    for (const status of ["running", "waiting", "review", "shipping"] as const)
      expect(placeIn({ status })).toBe("Step 1 of 1");
  });
});
