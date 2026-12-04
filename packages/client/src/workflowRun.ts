// How a workflow run moves as its events arrive (workflows spec, section 6): pure folds that the
// session view and both apps share.
import type { EventBody } from "./gen/EventBody";
import type { WorkflowEdge } from "./gen/WorkflowEdge";
import type { WorkflowGraph } from "./gen/WorkflowGraph";
import type { WorkflowNodeInfo } from "./gen/WorkflowNodeInfo";
import type { WorkflowNodeRun } from "./gen/WorkflowNodeRun";
import type { WorkflowRun } from "./gen/WorkflowRun";

/** The edge a node leaves through `port`, if one is wired. */
export const edgeOf = (
  graph: WorkflowGraph,
  nodeId: string,
  port: string,
): WorkflowEdge | undefined =>
  graph.edges.find((edge) => edge.from === nodeId && edge.port === port);

/** True when `port` of `node` is a failure port (spec section 3). */
export function isFailurePort(node: WorkflowNodeInfo | undefined, port: string): boolean {
  const known = node?.ports.find((one) => one.name === port);
  if (known) return known.failure;
  return ["failed", "fail", "exhausted", "reject"].includes(port);
}

/** A node that has not run yet. */
export const idleRun = (id: string): WorkflowNodeRun => ({
  id,
  state: "idle",
  runs: 0,
  last_port: null,
  outcome: null,
  iteration: null,
  max: null,
});

type Started = Extract<EventBody, { type: "workflow_started" }>;
type NodeEvent = Extract<EventBody, { type: "workflow_node" }>;
type Finished = Extract<EventBody, { type: "workflow_finished" }>;

/** The run as `workflow_started` begins it: every node idle. */
export function startRun(body: Started): WorkflowRun {
  // Widened on purpose: a graph missing from a malformed event must not throw in the fold.
  const graph = (body.graph as WorkflowGraph | null | undefined) ?? { nodes: [], edges: [] };
  return {
    workflow_id: body.workflow_id,
    name: body.name,
    graph,
    nodes: graph.nodes.map((node) => idleRun(node.id)),
    taken: [],
    status: "running",
    reason: null,
    budget_usd: body.budget_usd ?? null,
    cost_usd: 0,
  };
}

/** A node started or finished (workflows spec, section 6). Pure; an unknown node changes nothing. */
export function foldNode(run: WorkflowRun, body: NodeEvent): WorkflowRun {
  const index = run.nodes.findIndex((node) => node.id === body.node_id);
  if (index === -1) return run;
  const node = run.nodes[index];
  if (body.phase === "started") {
    const runs = node.runs + 1;
    // A loop counts its entries up to its limit (spec section 3); the limit comes from the server.
    const iteration = node.max === null ? node.iteration : Math.min(runs, node.max);
    return {
      ...run,
      nodes: run.nodes.with(index, { ...node, state: "active", runs, iteration }),
    };
  }
  if (body.phase !== "finished") return run;
  const port = body.port;
  const edge = port === null ? undefined : edgeOf(run.graph, body.node_id, port);
  return {
    ...run,
    nodes: run.nodes.with(index, {
      ...node,
      state: "finished",
      last_port: port ?? node.last_port,
      outcome: body.outcome,
    }),
    taken: edge ? [...run.taken, edge] : run.taken,
  };
}

/** The run ended: nothing is active any more. */
export function finishRun(run: WorkflowRun, body: Finished): WorkflowRun {
  return {
    ...run,
    status: body.status,
    reason: body.reason,
    nodes: run.nodes.map((node) =>
      node.state === "active" ? { ...node, state: "finished" } : node,
    ),
  };
}

/**
 * The run on screen: the one the events folded, with what only the server
 * knows (each loop's limit, the session tree's cost) from its last answer.
 * Without events (a replay still on its way), the server's answer as it is.
 */
export function mergeRun(
  folded: WorkflowRun | null,
  served: WorkflowRun | undefined,
): WorkflowRun | undefined {
  if (!folded) return served;
  if (!served || served.workflow_id !== folded.workflow_id) return folded;
  const byId = new Map(served.nodes.map((node) => [node.id, node]));
  return {
    ...folded,
    budget_usd: folded.budget_usd ?? served.budget_usd,
    cost_usd: served.cost_usd,
    nodes: folded.nodes.map((node) => mergeNode(node, byId.get(node.id))),
  };
}

/** One node of `mergeRun`: the loop limit from the server, the entries from the events. */
function mergeNode(node: WorkflowNodeRun, known: WorkflowNodeRun | undefined): WorkflowNodeRun {
  const max = known?.max ?? node.max;
  if (max === null) return { ...node, iteration: known?.iteration ?? node.iteration };
  // The events count entries as they come; the server's count may be a moment behind.
  return { ...node, max, iteration: Math.min(node.runs, max) };
}
