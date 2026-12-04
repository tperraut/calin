// A task's team as the Flow view draws it: one agent per session of the tree (its lead), "You",
// and the links between them in three kinds (README "Decisions": prompt, report, question).
// Pure: the graph and the team come from the server, the user's own links from the events.
import type { Effort } from "@calin/client/gen/Effort";
import type { EventBody } from "@calin/client/gen/EventBody";
import type { Graph } from "@calin/client/gen/Graph";
import type { GraphEdge } from "@calin/client/gen/GraphEdge";
import type { TeamMember } from "@calin/client/gen/TeamMember";
import { stateOfAttention } from "../../model/task";
import type { TaskState } from "../../ui/states";

export type LinkKind = "prompt" | "report" | "question";
export const LINK_KINDS: readonly LinkKind[] = ["prompt", "report", "question"];

/** The node id of the user, as the graph names it. */
export const USER = "user";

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
  effort: Effort | undefined;
  state: TaskState;
  messages: number;
  toolCalls: number;
  cost: number;
  /** Subagents its lead started; they are not nodes of their own. */
  subagents: number;
  /** The planner: the root session's lead, in the centre. */
  centre: boolean;
  /** Its place in the team, from 0 (the planner): picks its colour. */
  index: number;
};

export type FlowLink = { from: string; to: string; kind: LinkKind; count: number };

export type FlowModel = { agents: FlowAgent[]; links: FlowLink[] };

/** What the user's own messages and the agents' questions to the user add, per session. */
export type UserTraffic = { prompts: number; questions: number };

export const NO_TRAFFIC: UserTraffic = { prompts: 0, questions: 0 };

/** Counts what the user sent a session and what its agents asked the user, event by event. */
export function foldUserTraffic(traffic: UserTraffic, body: EventBody): UserTraffic {
  if (body.type === "user_message") return { ...traffic, prompts: traffic.prompts + 1 };
  if (body.type === "question_asked") return { ...traffic, questions: traffic.questions + 1 };
  return traffic;
}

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

  const agents = team.map((member, index): FlowAgent => {
    const node = member.agent_id === null ? undefined : nodes.get(`agent:${member.agent_id}`);
    const subagents = graph.nodes.filter(
      (one) => one.agent?.kind === "subagent" && one.session_id === member.session_id,
    ).length;
    return {
      id: sessionNode(member.session_id),
      sessionId: member.session_id,
      agentId: member.agent_id ?? undefined,
      name: member.role ?? member.name,
      title: member.name,
      role: member.role ?? undefined,
      runner: member.runner,
      model: member.model ?? undefined,
      effort: member.effort ?? undefined,
      state: stateOfAttention(member.state),
      messages: member.message_count,
      toolCalls: node?.tool_call_count ?? 0,
      cost: member.cost_usd,
      subagents,
      centre: member.session_id === graph.root_session_id,
      index,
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
  return { agents, links: [...counts.values()] };
}

/** "Claude Code", "Codex", or the runner's own id. */
export function runnerName(runner: string): string {
  if (runner === "claude") return "Claude Code";
  if (runner === "codex") return "Codex";
  return runner;
}

/** What runs an agent: runner, model when known, effort when set. */
export function runsOn(agent: Pick<FlowAgent, "runner" | "model" | "effort">): string {
  return [runnerName(agent.runner), agent.model, agent.effort && `effort ${agent.effort}`]
    .filter((part) => part !== undefined)
    .join(" · ");
}

/** The colour of an agent of the team: the planner the accent, the others one each in turn. */
export const agentColor = (agent: Pick<FlowAgent, "centre" | "index">): string =>
  agent.centre ? "var(--c-accent)" : `var(--c-agent-${((agent.index - 1) % 5) + 1})`;
