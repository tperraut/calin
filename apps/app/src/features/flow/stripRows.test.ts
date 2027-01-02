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
const REPORTED_AT = FAILED_AT + 900;

const activity = (patch: Partial<AgentActivity> = {}): AgentActivity => ({
  running: null,
  open_tools: 0,
  last_output_at: null,
  turn_started_at: null,
  waiting_for: [],
  ...patch,
});

type Member = Partial<TeamMember> & { parent?: string; status?: Session["status"] };
type Sub = {
  session: string;
  role: string;
  status?: AgentStatus;
  /** The subagent that started it, instead of the session's lead. */
  by?: string;
  activity?: Partial<AgentActivity>;
};

/** A tree of sessions (`s1` is the root, each led by `a:<session>`) and the subagents in them. */
function rowsFor(
  lead: string,
  members: Record<string, Member>,
  subs: Record<string, Sub> = {},
  /** What the lead before the present one did, by session. */
  formerLeads: Record<string, AgentActivity> = {},
) {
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
      graph.edges.push(makeEdge("report", `agent:${agentId}`, from, { last_ts: REPORTED_AT }));
  }
  for (const [id, { session, role, status = "running", by, activity: does }] of Object.entries(
    subs,
  )) {
    const starter = by ?? `a:${session}`;
    const agent = makeSubagent(id, role, {
      session_id: session,
      status,
      parent_agent_id: starter,
    });
    graph.nodes.push(
      agentNode(agent, `agent:${starter}`, { label: `Do ${id}`, activity: activity(does) }),
    );
    graph.edges.push(makeEdge("spawned", `agent:${starter}`, `agent:${id}`, { last_ts: 5000 }));
  }
  for (const [id, did] of Object.entries(formerLeads))
    graph.nodes.push(
      agentNode(makeAgent(`old:${id}`, { session_id: id }), "user", { activity: did }),
    );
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
  const failedUnder = (parent: Partial<AgentActivity>, patch: Member = {}, failure: Member = {}) =>
    ids(
      rowsFor("s1", {
        s1: { activity: activity(parent), ...patch },
        s2: { parent: "s1", state: "error", status: "failed", failed_at: FAILED_AT, ...failure },
      }),
    );
  const shown = ["session:s2"];

  it("stays until its parent ends the turn it happened in", () => {
    const during = { turn_started_at: FAILED_AT - 5000, last_output_at: FAILED_AT + 5000 };
    expect(failedUnder(during)).toEqual(shown);
    expect(failedUnder({ ...during, last_turn_ended_at: FAILED_AT - 6000 })).toEqual(shown);
    expect(
      failedUnder({ last_output_at: FAILED_AT - 1, last_turn_ended_at: FAILED_AT + 1 }),
    ).toEqual([]);
  });

  it("stays while its parent waits, and through its next turn however late it starts", () => {
    const rested = { last_turn_ended_at: FAILED_AT - 5000 };
    expect(failedUnder({ ...rested, last_output_at: FAILED_AT + 1 })).toEqual(shown);
    for (const late of [900, 11_000, 3_600_000])
      expect(failedUnder({ ...rested, turn_started_at: FAILED_AT + late })).toEqual(shown);
    expect(failedUnder({ last_turn_ended_at: FAILED_AT + 3_700_000 })).toEqual([]);
  });

  it("does not come back with the turns after the one that dealt with it", () => {
    const later = { turn_started_at: FAILED_AT + 9000, last_turn_ended_at: FAILED_AT + 5000 };
    expect(failedUnder(later)).toEqual([]);
  });

  it("is dated by the failure, not by its report", () => {
    expect(failedUnder({ last_turn_ended_at: REPORTED_AT - 1 })).toEqual([]);
  });

  it("is dealt with by a turn of the lead that a new one took over from", () => {
    const members = {
      s1: { activity: activity({ turn_started_at: FAILED_AT + 9000 }) },
      s2: { parent: "s1", state: "error", status: "failed", failed_at: FAILED_AT },
    } satisfies Record<string, Member>;
    expect(ids(rowsFor("s1", members))).toEqual(shown);
    const before = { s1: activity({ last_turn_ended_at: FAILED_AT + 5000 }) };
    expect(ids(rowsFor("s1", members, {}, before))).toEqual([]);
  });

  it("leaves with a parent that is done", () => {
    expect(failedUnder({}, { state: "done" })).toEqual([]);
  });

  it("does not outlive a failed parent that was itself dealt with", () => {
    const tree = (root: Partial<AgentActivity>) =>
      ids(
        rowsFor("s1", {
          s1: { activity: activity(root) },
          s2: { parent: "s1", state: "error", status: "failed", failed_at: FAILED_AT },
          s3: { parent: "s2", state: "error", status: "failed", failed_at: FAILED_AT },
        }),
      );
    expect(tree({})).toEqual(["session:s2", "session:s3"]);
    expect(tree({ last_turn_ended_at: FAILED_AT + 1 })).toEqual([]);
  });

  it("is not a plan limit, which stays until it resets", () => {
    const rows = rowsFor("s1", {
      s1: { activity: activity({ last_turn_ended_at: FAILED_AT + 1 }) },
      s2: { parent: "s1", state: "limit", status: "waiting" },
    });
    expect(ids(rows)).toEqual(shown);
  });

  const failedCommand = (lead: Member, command: Partial<Sub> = {}, starter: Partial<Sub> = {}) =>
    ids(
      rowsFor(
        "s1",
        { s1: lead },
        {
          starter: { session: "s1", role: "Explore", status: "done", ...starter },
          cmd: {
            session: "s1",
            role: "shell",
            status: "failed",
            activity: { failed_at: FAILED_AT },
            ...command,
          },
        },
      ),
    );

  it("of a command that failed after its lead spoke and rested stays", () => {
    // It started at 5 s, before both: it has no output to date it by.
    const rested = { last_output_at: 6000, last_turn_ended_at: 7000 };
    expect(failedCommand({ activity: activity(rested) })).toEqual(["agent:cmd"]);
  });

  it("of a command follows the same rule, and leaves with its agent's session", () => {
    const at = (patch: Partial<AgentActivity>) => failedCommand({ activity: activity(patch) });
    expect(at({ turn_started_at: FAILED_AT + 11_000, last_turn_ended_at: 7000 })).toEqual([
      "agent:cmd",
    ]);
    expect(at({ last_turn_ended_at: FAILED_AT + 1 })).toEqual([]);
    expect(failedCommand({ state: "error" })).toEqual([]);
  });

  it("is dealt with by the subagent that started it, else by the lead", () => {
    const lead = { activity: activity({ turn_started_at: 1000 }) };
    const endedAt = (at: number) => ({ activity: { last_turn_ended_at: at } });
    const by = { by: "starter" };
    expect(failedCommand(lead, by, endedAt(FAILED_AT + 1))).toEqual([]);
    expect(failedCommand(lead, by, endedAt(FAILED_AT - 1))).toEqual(["agent:cmd"]);
    const leadEnded = { activity: activity({ last_turn_ended_at: FAILED_AT + 1 }) };
    expect(failedCommand(leadEnded, by, endedAt(FAILED_AT - 1))).toEqual([]);
  });

  it("from an old server, which dates neither, stays until its agent has spoken and rests", () => {
    const old = { failed_at: undefined };
    const spoke = { last_output_at: REPORTED_AT + 1 };
    expect(failedUnder({ last_output_at: FAILED_AT - 1 }, {}, old)).toEqual(shown);
    expect(failedUnder({ ...spoke, turn_started_at: REPORTED_AT }, {}, old)).toEqual(shown);
    expect(failedUnder(spoke, {}, old)).toEqual([]);
    const command = { activity: { last_output_at: 8000 } };
    expect(failedCommand({ activity: activity({ last_output_at: 7000 }) }, command)).toEqual([
      "agent:cmd",
    ]);
    expect(failedCommand({ activity: activity({ last_output_at: 9000 }) }, command)).toEqual([]);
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
        s5: { parent: "s1", state: "silent" },
      },
      {
        cmd: { session: "s1", role: "shell" },
        deep: { session: "s2", role: "Explore" },
        deepCmd: { session: "s2", role: "shell" },
      },
    );
    // What runs inside another agent is that agent's work: it is not counted again.
    expect(stripSummary(rows)).toEqual({
      needsYou: "2 need you",
      errors: "1 error",
      work: ["3 agents", "1 command in background"],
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
    for (const status of ["running", "waiting", "review"] as const)
      expect(placeIn({ status })).toBe("Step 1 of 1");
  });
});
