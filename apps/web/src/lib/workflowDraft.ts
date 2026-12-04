import type { WorkflowGraph } from "@calin/client/gen/WorkflowGraph";
import type { WorkflowNodeInfo } from "@calin/client/gen/WorkflowNodeInfo";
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

const listOf = (value: unknown): unknown[] => (Array.isArray(value) ? value : []);
const isNode = (node: unknown): boolean => isRecord(node) && typeof node.id === "string";
const isEdge = (edge: unknown): boolean =>
  isRecord(edge) && typeof edge.from === "string" && typeof edge.to === "string";

/** What the server read from YAML, as a draft; `undefined` when it has no nodes and edges to edit. */
export function draftFrom(value: unknown): WorkflowDraft | undefined {
  if (!isRecord(value)) return undefined;
  const nodes = listOf(value.nodes);
  const edges = listOf(value.edges);
  if (!nodes.every(isNode) || !edges.every(isEdge)) return undefined;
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

/** The ports of each kind whose ports do not depend on its fields (workflows spec, section 3). */
const KIND_PORTS: Record<string, readonly string[]> = {
  start: ["next"],
  end: [],
  check: ["pass", "fail"],
  loop: ["repeat", "exhausted"],
  gate: ["approve", "reject"],
  ask: ["answered"],
  parallel: ["done", "failed"],
  commit: ["done", "nothing", "failed"],
  ship: ["done", "failed"],
};
const FAILURE_PORTS: ReadonlySet<string> = new Set(["failed", "fail", "exhausted", "reject"]);

/** An agent's ports are its verdicts, when it has some, and `failed`. */
function portNames(node: DraftNode): readonly string[] {
  if (node.type === "agent") {
    const verdicts = strings(node.verdicts);
    return verdicts.length > 0 ? [...verdicts, "failed"] : ["done", "failed"];
  }
  return Object.hasOwn(KIND_PORTS, node.type) ? KIND_PORTS[node.type] : [];
}

/** A node's output ports, from its type (workflows spec, section 3). */
export function portsOf(node: DraftNode): { name: string; failure: boolean }[] {
  return portNames(node).map((name) => ({ name, failure: FAILURE_PORTS.has(name) }));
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

/** Each kind's label, the line a run's card shows. */
const labels: Record<string, (node: DraftNode) => string> = {
  agent: (node) => firstLine(node.prompt),
  check: (node) => firstLine(node.command) || "The repos' own checks",
  loop: (node) => `Up to ${typeof node.max === "number" ? node.max : "?"} times`,
  gate: (node) => firstLine(node.message),
  commit: (node) => firstLine(node.message),
  ask: (node) => firstLine(node.question),
  end: (node) => (node.status === "failed" ? "Failed" : "Success"),
};

/** One short line for a node, as the run's view shows it. */
export const nodeLabel = (node: DraftNode): string =>
  Object.hasOwn(labels, node.type) ? labels[node.type](node) : "";

/** What an editor's card says under the node's id: a first line, mono when a machine reads it, and a second. */
export type CardLines = { first: string; mono: boolean; second: string };

const text = (value: unknown): string => (typeof value === "string" ? value.trim() : "");
const lines = (first: string, second = "", mono = false): CardLines => ({ first, mono, second });

const branchIds = (node: DraftNode): string[] =>
  (Array.isArray(node.branches) ? node.branches : []).map((one: unknown) =>
    text((one as { id?: unknown } | null)?.id),
  );

/** Each kind's card, where it says more than the run's label. */
const cards: Record<string, (node: DraftNode) => CardLines> = {
  agent: (node) =>
    lines(
      `${text(node.runner) || "default runner"} · ${text(node.model) || "default model"}`,
      firstLine(node.prompt),
      true,
    ),
  check: (node) => {
    const command = firstLine(node.command);
    const repo = text(node.repo);
    return lines(command || "The repos' own checks", repo && `in ${repo}`, command !== "");
  },
  loop: (node) => lines(`At most ${typeof node.max === "number" ? node.max : "?"} times`),
  ask: (node) => lines(firstLine(node.question), strings(node.options).join(", ")),
  parallel: (node) => lines(`${branchIds(node).length} branches`, branchIds(node).join(", ")),
  ship: (node) =>
    lines(
      firstLine(node.title) || "Title from the session",
      node.draft === false ? "Ready pull requests" : "Draft pull requests",
    ),
};

/** What matters about a node at a glance, for the editor's card (workspace spec, section 4). */
export const cardLines = (node: DraftNode): CardLines =>
  Object.hasOwn(cards, node.type) ? cards[node.type](node) : lines(nodeLabel(node));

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
