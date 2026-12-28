// A task's team as the Flow view draws it: one agent per session of the tree (its lead), "You",
// and the links between them in three kinds (README "Decisions": prompt, report, question).
// Pure: the graph and the team come from the server, the user's own links from the events.
import type { ActiveTime } from "@calin/client/gen/ActiveTime";
import type { Agent } from "@calin/client/gen/Agent";
import type { AgentActivity } from "@calin/client/gen/AgentActivity";
import type { AgentStatus } from "@calin/client/gen/AgentStatus";
import type { Effort } from "@calin/client/gen/Effort";
import type { EventBody } from "@calin/client/gen/EventBody";
import type { Graph } from "@calin/client/gen/Graph";
import type { GraphEdge } from "@calin/client/gen/GraphEdge";
import type { GraphNode } from "@calin/client/gen/GraphNode";
import type { TeamMember } from "@calin/client/gen/TeamMember";
import { NO_TRAFFIC, type UserTraffic } from "@calin/client/sessionView";
import { runnerLabel } from "../../model/choices";
import { stateOfAttention } from "../../model/task";
import type { TaskState } from "../../ui/states";

export type LinkKind = "prompt" | "report" | "question";
export const LINK_KINDS: readonly LinkKind[] = ["prompt", "report", "question"];

/** The node id of the user, as the graph names it. */
export const USER = "user";

/** A subagent of the CLI, or a shell command it left running (role `shell`): what it was asked to do. */
export type Subagent = {
  id: string;
  agentId: string;
  name: string;
  role: string;
  /** When it began. */
  since: number | undefined;
  activity: AgentActivity | undefined;
};
export type FailedSubagent = Subagent & {
  /** From an old server, its newest sign of life. */
  failedAt: number;
  /** When the agent that started it last ended a turn. */
  starterEndedTurnAt: number | undefined;
};
export type StatusEvent = Extract<EventBody, { type: "session_status" }>;
const UNKNOWN_FAILURE = { reason: null };

export type FlowAgent = {
  /** The node id: the session's, so a new lead taking over keeps the same node. */
  id: string;
  sessionId: string;
  /** The lead agent, for `?agent=`; absent before it started. */
  agentId: string | undefined;
  /** What the node is called: its role, else what it was asked to do. */
  name: string;
  /** What it was asked to do (the session's title). */
  title: string;
  role: string | undefined;
  runner: string;
  model: string | undefined;
  selectedModel: TeamMember["selected_model"];
  effort: Effort | undefined;
  state: TaskState;
  failure: Pick<StatusEvent, "reason"> | undefined;
  messages: number;
  toolCalls: number;
  cost: number;
  tokens: number;
  /** Subagents its lead started, finished ones included. */
  subagents: number;
  /** The ones that run now, each drawn inside the node of its session. */
  runningSubagents: readonly Subagent[];
  failedSubagents: readonly FailedSubagent[];
  /** When its session failed; from an old server, when it last reported: a failure reports too. */
  failedAt: number | undefined;
  /** When its session's lead, or one before it, last ended a turn; absent from an old server. */
  endedTurnAt: number | undefined;
  /** What it does now, from the server; absent from an old server. */
  activity: AgentActivity | undefined;
  activeTime: ActiveTime | undefined;
  /** The planner: the root session's lead, in the centre. */
  centre: boolean;
};

export type FlowLink = { from: string; to: string; kind: LinkKind; count: number };

export type FlowModel = { agents: FlowAgent[]; links: FlowLink[] };

const sessionNode = (sessionId: string): string => `session:${sessionId}`;

/**
 * The kind of link a graph edge is, or none (a subagent spawned, a repo changed). A note
 * (`message`) going up the tree, to the user or to an agent that started the sender, reports;
 * any other note asks something of its reader, like a prompt.
 */
export function linkKindOf(
  edge: Pick<GraphEdge, "kind" | "from" | "to">,
  isAbove: (upper: string, lower: string) => boolean,
): LinkKind | undefined {
  switch (edge.kind) {
    case "dispatched":
      return "prompt";
    case "report":
      return "report";
    case "question":
      return "question";
    case "message":
      return edge.to === USER || isAbove(edge.to, edge.from) ? "report" : "prompt";
    default:
      return undefined;
  }
}

/** The team, its links and the user's, ready to lay out. */
export function flowModel(
  graph: Graph,
  team: readonly TeamMember[],
  traffic: (sessionId: string) => UserTraffic = () => NO_TRAFFIC,
  statuses: Readonly<Record<string, StatusEvent>> = {},
): FlowModel {
  const nodes = new Map(graph.nodes.map((node) => [node.id, node]));
  // Every agent node of a session stands for that session's member: a lead that took over,
  // and the subagents, all draw as one node.
  const memberOf = (nodeId: string): string | undefined => {
    if (nodeId === USER) return USER;
    const sessionId = nodes.get(nodeId)?.session_id;
    return sessionId === null || sessionId === undefined ? undefined : sessionNode(sessionId);
  };
  const parentOf = new Map<string, string>();
  for (const node of graph.nodes) {
    const member = memberOf(node.id);
    const parent = node.parent_id === null ? undefined : memberOf(node.parent_id);
    if (member !== undefined && member !== USER && parent !== undefined && parent !== member)
      parentOf.set(member, parent);
  }
  const isAbove = (upper: string, lower: string): boolean => {
    for (let at = parentOf.get(lower); at !== undefined; at = parentOf.get(at))
      if (at === upper) return true;
    return false;
  };

  const spawnedAt = new Map<string, number>();
  const reportedAt = new Map<string, number>();
  for (const edge of graph.edges) {
    if (edge.kind === "spawned") spawnedAt.set(edge.to, edge.last_ts);
    const from = memberOf(edge.from);
    if (edge.kind === "report" && from !== undefined && from !== memberOf(edge.to))
      reportedAt.set(from, Math.max(edge.last_ts, reportedAt.get(from) ?? 0));
  }
  const subagentOf = (node: GraphNode, agent: Agent): Subagent => {
    const since = node.activity?.turn_started_at ?? spawnedAt.get(node.id);
    return {
      id: node.id,
      agentId: agent.id,
      name: node.label,
      role: agent.role,
      since,
      activity: node.activity,
    };
  };

  const failedSubagentOf = (node: GraphNode, agent: Agent): FailedSubagent => {
    const subagent = subagentOf(node, agent);
    return {
      ...subagent,
      failedAt: node.activity?.failed_at ?? node.activity?.last_output_at ?? subagent.since ?? 0,
      starterEndedTurnAt: nodes.get(`agent:${agent.parent_agent_id}`)?.activity?.last_turn_ended_at,
    };
  };
  const endedTurnAt = (member: TeamMember): number | undefined => {
    const leads = graph.nodes.filter(
      (one) => one.agent?.kind === "process" && one.session_id === member.session_id,
    );
    const ends = [member.activity, ...leads.map((lead) => lead.activity)].flatMap(
      (activity) => activity?.last_turn_ended_at ?? [],
    );
    return ends.length === 0 ? undefined : Math.max(...ends);
  };

  const agents = team.map((member): FlowAgent => {
    const node = member.agent_id === null ? undefined : nodes.get(`agent:${member.agent_id}`);
    const subagents = graph.nodes.filter(
      (one) => one.agent?.kind === "subagent" && one.session_id === member.session_id,
    );
    const subagentsIn = <T>(status: AgentStatus, read: (node: GraphNode, agent: Agent) => T) =>
      subagents.flatMap((one) => (one.agent?.status === status ? [read(one, one.agent)] : []));
    const activity = member.activity ?? node?.activity;
    // Its turn ended while the sessions it dispatched still work: it waits, it is not "to review".
    const waits = activity !== undefined && activity.waiting_for.length > 0;
    const attention = stateOfAttention(member.state);
    const status = statuses[member.session_id];
    return {
      id: sessionNode(member.session_id),
      sessionId: member.session_id,
      agentId: member.agent_id ?? undefined,
      name: member.role ?? member.name,
      title: member.name,
      role: member.role ?? undefined,
      runner: member.runner,
      model: member.model ?? undefined,
      selectedModel: member.selected_model,
      effort: member.effort ?? undefined,
      state: waits && attention === "review" ? "waiting" : attention,
      failure:
        member.state === "error" && (!status || status.status === "failed")
          ? (status ?? UNKNOWN_FAILURE)
          : undefined,
      messages: member.message_count,
      toolCalls: node?.tool_call_count ?? 0,
      cost: member.cost_usd,
      tokens: member.tokens,
      subagents: subagents.length,
      runningSubagents: subagentsIn("running", subagentOf),
      failedSubagents: subagentsIn("failed", failedSubagentOf),
      failedAt: member.failed_at ?? reportedAt.get(sessionNode(member.session_id)),
      endedTurnAt: endedTurnAt(member),
      activity,
      activeTime: member.active_time,
      centre: member.session_id === graph.root_session_id,
    };
  });

  const known = new Set([USER, ...agents.map((agent) => agent.id)]);
  const counts = new Map<string, FlowLink>();
  const add = (from: string, to: string, kind: LinkKind, count: number) => {
    if (count <= 0 || from === to || !known.has(from) || !known.has(to)) return;
    const key = `${kind}:${from}:${to}`;
    const seen = counts.get(key);
    counts.set(key, { from, to, kind, count: (seen?.count ?? 0) + count });
  };
  for (const edge of graph.edges) {
    const from = memberOf(edge.from);
    const to = memberOf(edge.to);
    if (from === undefined || to === undefined) continue;
    const kind = linkKindOf({ kind: edge.kind, from, to }, isAbove);
    if (kind !== undefined) add(from, to, kind, edge.count);
  }
  for (const agent of agents) {
    const own = traffic(agent.sessionId);
    add(USER, agent.id, "prompt", own.prompts);
    add(agent.id, USER, "question", own.questions);
  }
  const links = [...counts.values()];
  // A child that ended its turn and reported has handed its work to its parent: nothing of it
  // waits for the user, who reviews the root's result.
  const reported = new Set(links.filter((link) => link.kind === "report").map((link) => link.from));
  const shown = agents.map((agent) =>
    !agent.centre && agent.state === "review" && reported.has(agent.id)
      ? { ...agent, state: "done" as const }
      : agent,
  );
  return { agents: shown, links };
}

/** "Claude Code", "Codex", or the runner's own id. */
export const runnerName = runnerLabel;

/** What runs an agent: runner, model when known, effort when set. */
export function runsOn(agent: Pick<FlowAgent, "runner" | "model" | "effort">): string {
  return [runnerName(agent.runner), agent.model, agent.effort && `effort ${agent.effort}`]
    .filter((part) => part !== undefined)
    .join(" · ");
}

/** "opus · high": the model and the effort alone, for a node of the graph; the tool when no model is known. */
export function modelAndEffort(agent: Pick<FlowAgent, "runner" | "model" | "effort">): string {
  if (agent.model === undefined) return runnerName(agent.runner);
  return agent.effort === undefined ? agent.model : `${agent.model} · ${agent.effort}`;
}

/** The colours of the roles a new install has; another role takes one by its name. */
const ROLE_COLOR: Readonly<Record<string, string>> = {
  planner: "var(--c-accent)",
  coder: "var(--c-agent-4)",
  reviewer: "var(--c-agent-2)",
  tester: "var(--c-agent-1)",
};
const OTHER_COLORS = ["var(--c-agent-3)", "var(--c-agent-5)", "var(--c-agent-1)"];

/**
 * The colour of an agent of the team: its role's, the same for every agent of that role (all
 * the planners are the accent). Without a role, the root is the planner and the others share one.
 */
export function agentColor(agent: Pick<FlowAgent, "role" | "centre">): string {
  const role = agent.role ?? (agent.centre ? "planner" : "");
  const known = ROLE_COLOR[role];
  if (known !== undefined) return known;
  let sum = 0;
  for (const letter of role) sum += letter.charCodeAt(0);
  return OTHER_COLORS[sum % OTHER_COLORS.length];
}
