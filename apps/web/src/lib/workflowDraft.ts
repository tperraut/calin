import type { WorkflowGraph } from "../gen/WorkflowGraph";
import type { WorkflowNodeInfo } from "../gen/WorkflowNodeInfo";
import { NODE_KINDS } from "./workflow";

// A workflow being edited: the file's structure (workflows spec, section 2),
// as the server reads it from YAML and writes it back (workspace spec,
// section 4). Pure.

export type NodeKind = (typeof NODE_KINDS)[number];

/** A node as in the file: `id`, `type`, then the fields of its type. */
export type DraftNode = { id: string; type: string; [field: string]: unknown };
export type DraftEdge = { from: string; to: string };
export type WorkflowDraft = {
  version: number;
  name: string;
  description?: string;
  budget_usd?: number;
  nodes: DraftNode[];
  edges: DraftEdge[];
  [key: string]: unknown;
};

const isRecord = (value: unknown): value is Record<string, unknown> =>
  typeof value === "object" && value !== null && !Array.isArray(value);

/** What the server read from YAML, as a draft; `undefined` when it has no nodes and edges to edit. */
export function draftFrom(value: unknown): WorkflowDraft | undefined {
  if (!isRecord(value)) return undefined;
  const nodes = Array.isArray(value.nodes) ? value.nodes : [];
  const edges = Array.isArray(value.edges) ? value.edges : [];
  if (!nodes.every((node) => isRecord(node) && typeof node.id === "string")) return undefined;
  if (
    !edges.every(
      (edge) => isRecord(edge) && typeof edge.from === "string" && typeof edge.to === "string",
    )
  ) {
    return undefined;
  }
  return {
    ...value,
    version: typeof value.version === "number" ? value.version : 1,
    name: typeof value.name === "string" ? value.name : "",
    nodes: nodes as DraftNode[],
    edges: edges as DraftEdge[],
  };
}

/** A workflow with nothing but its two ends, joined. */
export function blankDraft(name: string): WorkflowDraft {
  return {
    version: 1,
    name,
    nodes: [
      { id: "start", type: "start" },
      { id: "work", type: "agent", prompt: "{{task}}" },
      { id: "done", type: "end" },
    ],
    edges: [
      { from: "start", to: "work" },
      { from: "work.done", to: "done" },
    ],
  };
}

const strings = (value: unknown): string[] =>
  Array.isArray(value) ? value.filter((item): item is string => typeof item === "string") : [];

/** A node's output ports, from its type (workflows spec, section 3). */
export function portsOf(node: DraftNode): { name: string; failure: boolean }[] {
  const failure = (name: string) => ["failed", "fail", "exhausted", "reject"].includes(name);
  const named = (names: string[]) => names.map((name) => ({ name, failure: failure(name) }));
  switch (node.type) {
    case "start":
      return named(["next"]);
    case "end":
      return [];
    case "agent": {
      const verdicts = strings(node.verdicts);
      return named(verdicts.length > 0 ? [...verdicts, "failed"] : ["done", "failed"]);
    }
    case "check":
      return named(["pass", "fail"]);
    case "loop":
      return named(["repeat", "exhausted"]);
    case "gate":
      return named(["approve", "reject"]);
    case "ask":
      return named(["answered"]);
    case "parallel":
      return named(["done", "failed"]);
    case "commit":
      return named(["done", "nothing", "failed"]);
    case "ship":
      return named(["done", "failed"]);
    default:
      return [];
  }
}

/** An edge's node and port: `node.port`, or `node` for a node's only port. */
export function edgeSource(
  edge: DraftEdge,
  nodes: readonly DraftNode[],
): { node: string; port: string } {
  const dot = edge.from.indexOf(".");
  if (dot !== -1) return { node: edge.from.slice(0, dot), port: edge.from.slice(dot + 1) };
  const node = nodes.find((one) => one.id === edge.from);
  return { node: edge.from, port: (node && portsOf(node)[0]?.name) ?? "" };
}

/** Where `port` of `nodeId` leads; `undefined` when it ends the run. */
export function targetOf(draft: WorkflowDraft, nodeId: string, port: string): string | undefined {
  return draft.edges.find((edge) => {
    const source = edgeSource(edge, draft.nodes);
    return source.node === nodeId && source.port === port;
  })?.to;
}

/** Wires `port` of `nodeId` to `to`, or unwires it when `to` is `undefined`. A port has one edge. */
export function setTarget(
  draft: WorkflowDraft,
  nodeId: string,
  port: string,
  to: string | undefined,
): WorkflowDraft {
  const others = draft.edges.filter((edge) => {
    const source = edgeSource(edge, draft.nodes);
    return !(source.node === nodeId && source.port === port);
  });
  // A node with one port is written by its id alone, as the spec's examples do.
  const node = draft.nodes.find((one) => one.id === nodeId);
  const only = node !== undefined && portsOf(node).length === 1;
  const from = only || port === "" ? nodeId : `${nodeId}.${port}`;
  return { ...draft, edges: to === undefined ? others : [...others, { from, to }] };
}

/** The fields a new node of `kind` starts with. */
function fieldsOf(kind: NodeKind): Record<string, unknown> {
  switch (kind) {
    case "agent":
      return { prompt: "{{task}}" };
    case "loop":
      return { max: 3 };
    case "gate":
      return { message: "Go on?" };
    case "ask":
      return { question: "Which way?" };
    case "parallel":
      return {
        branches: [
          { id: "a", prompt: "Part A of {{task}}" },
          { id: "b", prompt: "Part B of {{task}}" },
        ],
      };
    case "commit":
      return { message: "{{session.title}}" };
    default:
      return {};
  }
}

/** A free id for a new node of `kind`: `kind`, then `kind-2`… */
export function freeId(draft: WorkflowDraft, kind: string): string {
  const taken = new Set(draft.nodes.map((node) => node.id));
  if (!taken.has(kind)) return kind;
  let n = 2;
  while (taken.has(`${kind}-${n}`)) n++;
  return `${kind}-${n}`;
}

export function addNode(
  draft: WorkflowDraft,
  kind: NodeKind,
): { draft: WorkflowDraft; id: string } {
  const id = freeId(draft, kind);
  return {
    draft: { ...draft, nodes: [...draft.nodes, { id, type: kind, ...fieldsOf(kind) }] },
    id,
  };
}

/** Removes the node and every edge from or to it. */
export function removeNode(draft: WorkflowDraft, id: string): WorkflowDraft {
  return {
    ...draft,
    nodes: draft.nodes.filter((node) => node.id !== id),
    edges: draft.edges.filter(
      (edge) => edge.to !== id && edgeSource(edge, draft.nodes).node !== id,
    ),
  };
}

/** Renames a node, and its edges with it. */
export function renameNode(draft: WorkflowDraft, from: string, to: string): WorkflowDraft {
  if (from === to) return draft;
  const rename = (edge: DraftEdge): DraftEdge => {
    const source = edgeSource(edge, draft.nodes);
    const fromPart =
      source.node === from ? (edge.from.includes(".") ? `${to}.${source.port}` : to) : edge.from;
    return { from: fromPart, to: edge.to === from ? to : edge.to };
  };
  return {
    ...draft,
    nodes: draft.nodes.map((node) => (node.id === from ? { ...node, id: to } : node)),
    edges: draft.edges.map(rename),
  };
}

/** Sets a field of a node; `undefined` or `""` removes it. */
export function setField(
  draft: WorkflowDraft,
  id: string,
  field: string,
  value: unknown,
): WorkflowDraft {
  return {
    ...draft,
    nodes: draft.nodes.map((node) => {
      if (node.id !== id) return node;
      const next: DraftNode = { ...node };
      if (value === undefined || value === "") delete next[field];
      else next[field] = value;
      return next;
    }),
  };
}

const firstLine = (value: unknown): string =>
  typeof value === "string"
    ? (value.split("\n").find((line) => line.trim() !== "") ?? "").trim()
    : "";

/** One short line for a node, as the run's view shows it. */
export function nodeLabel(node: DraftNode): string {
  switch (node.type) {
    case "agent":
      return firstLine(node.prompt);
    case "check":
      return firstLine(node.command) || "The repos' own checks";
    case "loop":
      return `Up to ${typeof node.max === "number" ? node.max : "?"} times`;
    case "gate":
    case "commit":
      return firstLine(node.message);
    case "ask":
      return firstLine(node.question);
    case "end":
      return node.status === "failed" ? "Failed" : "Success";
    default:
      return "";
  }
}

/** The draft as the run's view draws a workflow, valid or not: edges to unknown nodes are left out. */
export function draftGraph(draft: WorkflowDraft): WorkflowGraph {
  const ids = new Set(draft.nodes.map((node) => node.id));
  const nodes: WorkflowNodeInfo[] = draft.nodes.map((node) => ({
    id: node.id,
    kind: node.type,
    label: nodeLabel(node),
    ports: portsOf(node),
  }));
  const edges = draft.edges.flatMap((edge) => {
    const source = edgeSource(edge, draft.nodes);
    return ids.has(source.node) && ids.has(edge.to)
      ? [{ from: source.node, port: source.port, to: edge.to }]
      : [];
  });
  return { nodes, edges };
}
