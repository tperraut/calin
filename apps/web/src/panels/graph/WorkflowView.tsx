import {
  createEffect,
  createMemo,
  createSignal,
  createUniqueId,
  For,
  onSettled,
  Show,
} from "solid-js";
import { IconGlyph } from "../../components/Icon";
import type { WorkflowGraph } from "@calin/client/gen/WorkflowGraph";
import type { WorkflowRun } from "@calin/client/gen/WorkflowRun";
import { dollars, kindIcon, kindIconName, kindWord, runStatusWords } from "../../lib/workflow";
import { DetailsSheet } from "./Details";
import type { Size } from "./layout";
import { clip } from "./model";
import { ConnectDrag, EDIT_LAYOUT, EditPorts, type WorkflowEditing } from "./workflowEditing";
import {
  alongOrder,
  createCalmScene,
  createTabStop,
  flag,
  CanvasControls,
  createCanvasGestures,
  observeCanvas,
  onCanvasKey,
  type KeyActions,
} from "./canvas";

import {
  fittingOrientation,
  layoutWorkflow,
  shapeOf,
  type LayoutOptions,
  type Orientation,
  type WorkflowLayout,
} from "./workflowLayout";
import {
  nodeLines,
  nodeName,
  portSentence,
  portTargets,
  runOverlay,
  stateWords,
  takenPath,
  waitsForYou,
  type EdgeOverlay,
  type NodeOverlay,
  type RunOverlay,
} from "./workflowModel";

const ZOOM_STEP = 1.3;

/** Kinds whose work shows in the transcript, so a node of theirs can be found there. */
const IN_TRANSCRIPT = new Set(["agent", "check", "gate", "ask"]);

/** What a run's node's corner says: running, its loop count, or its last port and how often it ran. */
function runCorner(node: NodeOverlay): string {
  if (node.state === "active") return waitsForYou(node) ? "Waiting for you" : "Running";
  if (node.loop !== undefined) return node.loop;
  if (node.state !== "finished") return "";
  const port = node.lastPort === null ? "" : `${node.failed ? "✕" : "→"} ${clip(node.lastPort, 9)}`;
  return node.runs > 1 ? `${port} ×${node.runs}` : port;
}

const problemWords = (count: number): string =>
  count === 0 ? "" : count === 1 ? "1 problem" : `${count} problems`;

/**
 * The card of one node: kind as icon and word, id, then its label in a run, or
 * what matters about it in the editor; on the first line's right, its result
 * in a run, or its problems in the editor.
 */
function NodeCard(props: { node: NodeOverlay; layout: WorkflowLayout; edit?: WorkflowEditing }) {
  const size = () => props.layout.byId.get(props.node.id) ?? { w: 168, h: 60 };
  const corner = (): string =>
    props.edit ? problemWords(props.edit.problems(props.node.id).length) : runCorner(props.node);
  return (
    <>
      <rect class="wfocus" x="-5" y="-5" width={size().w + 10} height={size().h + 10} rx="12" />
      <rect class="wshape" width={size().w} height={size().h} rx="8" />
      <g class="wglyph">
        <IconGlyph name={kindIconName(props.node.info.kind)} x={10} y={7} size={13} />
      </g>
      <text class="wkind" x="28" y="17">
        {kindWord(props.node.info.kind)}
      </text>
      <text class="wcorner" x={size().w - 10} y="17" text-anchor="end">
        {corner()}
      </text>
      <text class="wtitle" x="10" y="35">
        {clip(props.node.id, 22)}
      </text>
      <Show
        when={props.edit?.lines(props.node.id)}
        fallback={
          <text class="wlabel" x="10" y="51">
            {clip(props.node.info.label, 24)}
          </text>
        }
      >
        {(lines) => (
          <>
            <text class={["wlabel", lines().mono && "wmono"]} x="10" y="53">
              {clip(lines().first, lines().mono ? 25 : 28)}
            </text>
            <text class="wlabel" x="10" y="69">
              {clip(lines().second, 28)}
            </text>
          </>
        )}
      </Show>
    </>
  );
}

/** One fact of the details, skipped when it has nothing to say. */
function Fact(props: { term: string; value: string | null | undefined; mono?: boolean }) {
  return (
    <Show when={props.value !== null && props.value !== undefined && props.value !== ""}>
      <dt class="text-muted">{props.term}</dt>
      <dd
        class={["min-w-0 whitespace-pre-wrap wrap-anywhere", { "font-mono text-xs": props.mono }]}
      >
        {props.value}
      </dd>
    </Show>
  );
}

/** The details of the node picked in the drawing. */
export function WorkflowNodeDetails(props: {
  run: WorkflowRun;
  node: NodeOverlay;
  wide: boolean;
  onSelect: (id: string | undefined) => void;
  /** Absent when the transcript holds no row of this node, or the kind leaves none. */
  onShowInTranscript: (() => void) | undefined;
}) {
  const ports = () => portTargets(props.run, props.node.id);
  return (
    <DetailsSheet title={props.node.id} wide={props.wide} onClose={() => props.onSelect(undefined)}>
      <dl class="grid grid-cols-[auto_1fr] gap-x-3 gap-y-1">
        <Fact
          term="Kind"
          value={`${kindIcon(props.node.info.kind)} ${kindWord(props.node.info.kind)}`}
        />
        <Fact term="Label" value={props.node.info.label} />
        <Fact term="State" value={stateWords(props.node)} />
        <Fact term="Runs" value={String(props.node.runs)} />
        <Fact term="Loop" value={props.node.loop} />
        <Fact term="Last port" value={props.node.lastPort} />
        <Fact term="Outcome" value={props.node.outcome} mono={true} />
      </dl>
      <Show when={ports().length > 0}>
        <div>
          <h3 class="text-xs font-medium text-muted">Ports</h3>
          <ul aria-label="Ports" class="flex flex-col">
            <For each={ports()} keyed={(one) => one.port}>
              {(target) => (
                <li data-failure={flag(target().failure)}>
                  <Show
                    when={target().to}
                    fallback={<p class="flex min-h-11 items-center">{portSentence(target())}</p>}
                  >
                    {(to) => (
                      <button
                        type="button"
                        class="flex min-h-11 w-full items-center text-left underline decoration-line underline-offset-4 hover:decoration-current"
                        onClick={() => props.onSelect(to())}
                      >
                        {portSentence(target())}
                      </button>
                    )}
                  </Show>
                </li>
              )}
            </For>
          </ul>
        </div>
      </Show>
      <Show when={props.onShowInTranscript}>
        {(show) => (
          <div>
            <button type="button" class="btn" onClick={() => show()()}>
              Show in transcript
            </button>
          </div>
        )}
      </Show>
    </DetailsSheet>
  );
}

/** The run's name, its status in words, why it failed, and what it cost against its budget. */
export function WorkflowHeader(props: { run: WorkflowRun }) {
  const share = (): number => {
    const budget = props.run.budget_usd;
    return budget === null || budget <= 0 ? 0 : Math.min(1, props.run.cost_usd / budget);
  };
  return (
    <div
      data-part="workflow-header"
      class="flex shrink-0 flex-wrap items-center gap-x-3 gap-y-1 border-b border-line bg-surface px-3 py-1.5 text-sm"
    >
      <span class="min-w-0 font-medium wrap-anywhere">{props.run.name}</span>
      <span data-status={props.run.status} class="wstatus font-medium">
        {runStatusWords(props.run.status)}
      </span>
      <Show when={props.run.status === "failed" && props.run.reason}>
        {(reason) => <span class="min-w-0 text-muted wrap-anywhere">{reason()}</span>}
      </Show>
      <Show
        when={props.run.budget_usd}
        fallback={<span class="text-muted">spent {dollars(props.run.cost_usd)}</span>}
      >
        {(budget) => (
          <span class="ml-auto flex items-center gap-2">
            <span>
              spent {dollars(props.run.cost_usd)} of {dollars(budget())}
            </span>
            <span aria-hidden="true" class="h-1.5 w-16 overflow-hidden rounded-full bg-sunken">
              <span
                class={["block h-full", share() >= 1 ? "bg-tone-danger" : "bg-accent"]}
                style={{ width: `${Math.round(share() * 100)}%` }}
              />
            </span>
          </span>
        )}
      </Show>
    </div>
  );
}

/** The Delete key of the editor's drawing: removes the picked node. True when it did. */
function deleteKey(
  event: KeyboardEvent,
  edit: WorkflowEditing | undefined,
  picked: string | undefined,
): boolean {
  if (!edit || picked === undefined || (event.key !== "Delete" && event.key !== "Backspace")) {
    return false;
  }
  event.preventDefault();
  edit.remove(picked);
  return true;
}

/** The orientation asked for; for `auto`, the one in which the drawing shows larger in its pane. */
function createOrientation(
  asked: () => Orientation | "auto",
  graph: () => WorkflowGraph,
  pane: () => Size | undefined,
  options: () => LayoutOptions,
): () => Orientation {
  // A plain mirror, so a pane that grows a little does not flip the drawing back and forth.
  let lastAuto: Orientation = "across";
  return createMemo((): Orientation => {
    const wanted = asked();
    if (wanted !== "auto") return wanted;
    lastAuto = fittingOrientation(graph(), pane(), lastAuto, options());
    return lastAuto;
  });
}

/** What the drawing's styles and gestures mean: a run's, or the editor's. */
function Legend(props: { edit: boolean }) {
  return (
    <Show when={props.edit} fallback={<WorkflowLegend />}>
      <EditLegend />
    </Show>
  );
}

/** A key on the drawing: Delete in the editor, else the canvas's own keys. */
function workflowKey(
  event: KeyboardEvent,
  order: readonly string[],
  selection: string | undefined,
  edit: WorkflowEditing | undefined,
  act: KeyActions,
): void {
  if (deleteKey(event, edit, selection)) return;
  // The run reads in one direction: the side arrows step through it too.
  const nav = {
    order,
    selected: selection !== undefined,
    step: ZOOM_STEP,
    side: alongOrder(order),
  };
  onCanvasKey(event, nav, act);
}

/** The scene's own form of a layout: where the nodes are, and how big the drawing is. */
const sceneLayout = (layout: WorkflowLayout) => ({
  mode: "columns" as const,
  nodes: layout.nodes.map(({ id, x, y, w, h }) => ({ id, x, y, w, h })),
  edges: [],
  width: layout.width,
  height: layout.height,
});

/**
 * The workflow of a session as a picture: its graph laid out by
 * `layoutWorkflow`, the run over it. Pan and zoom are the session graph's own
 * (its scene), so are the keyboard keys; the graph never changes during a run,
 * so nothing here moves but the view.
 */
export function WorkflowView(props: {
  run: WorkflowRun;
  /** `auto`: the one in which the drawing fits its pane larger. */
  orientation: Orientation | "auto";
  selection: string | undefined;
  onSelect: (id: string | undefined) => void;
  /** The editor's: handles, "+", problems on the cards, the Delete key. */
  edit?: WorkflowEditing;
}) {
  const scene = createCalmScene(() => {});
  const markerBase = createUniqueId();
  const [pane, setPane] = createSignal<Size>();
  const options = () => (props.edit ? EDIT_LAYOUT : {});
  const orientation = createOrientation(
    () => props.orientation,
    () => props.run.graph,
    pane,
    options,
  );
  // A run's graph is fixed: only the orientation lays it out again. The editor's changes.
  const layout = createMemo(() => layoutWorkflow(props.run.graph, orientation(), options()));
  const overlay = createMemo((): RunOverlay => runOverlay(props.run));
  let canvas: SVGSVGElement | undefined;
  let measured = false;
  let shown = "";

  createEffect(layout, (next) => {
    scene.setLayout(sceneLayout(next), false);
    // A new orientation, or a node or an edge more or less, is a new drawing: show it whole.
    const shape = shapeOf(next);
    if (measured && shape !== shown) scene.fit(true);
    shown = shape;
  });
  const tabStop = createTabStop(scene, () => ({
    order: layout().order,
    has: (id) => layout().byId.has(id),
  }));

  const gestures = createCanvasGestures(scene, () => canvas);
  const drag = new ConnectDrag(
    scene,
    () => canvas,
    (from, port, to) => props.edit?.connect(from, port, to),
  );

  const keyActions = {
    zoomBy: (factor: number) => scene.zoomBy(factor),
    fit: () => scene.fit(),
    select: (id: string | undefined) => props.onSelect(id),
    focus: tabStop.move,
  };
  const onKeyDown = (event: KeyboardEvent): void =>
    workflowKey(event, layout().order, props.selection, props.edit, keyActions);

  onSettled(() =>
    observeCanvas(
      canvas,
      scene,
      (size) => {
        scene.setViewport(size);
        setPane(size);
        // Fit on open: the whole run at a glance. The editor's drawing follows its pane.
        if (!measured || props.edit) scene.fit(true);
        measured = true;
      },
      gestures.onWheel,
    ),
  );

  return (
    <div class="relative min-h-0 min-w-0 flex-1">
      <svg
        ref={(element) => (canvas = element)}
        class="graph-canvas"
        role="group"
        aria-label="Workflow graph"
        data-orientation={orientation()}
        data-edit={flag(props.edit !== undefined)}
        data-dragging={flag(gestures.dragging())}
        onPointerDown={gestures.onPointerDown}
        onPointerMove={gestures.onPointerMove}
        onPointerUp={gestures.onPointerEnd}
        onPointerCancel={gestures.onPointerEnd}
        onKeyDown={onKeyDown}
        onClick={(event) => {
          if (gestures.tappedBackground(event)) props.onSelect(undefined);
        }}
      >
        <WorkflowMarkers base={markerBase} />
        <g ref={(element) => scene.mount(element)}>
          <g>
            <For each={layout().edges} keyed={(edge) => `${layout().orientation}:${edge.index}`}>
              {(placed) => (
                <WorkflowEdge
                  placed={placed()}
                  overlay={overlay().edges[placed().index]}
                  markerBase={markerBase}
                />
              )}
            </For>
          </g>
          <g>
            <For each={overlay().nodes} keyed={(node) => node.id}>
              {(node) => (
                <WorkflowNode
                  node={node()}
                  layout={layout()}
                  edit={props.edit}
                  drag={drag}
                  selected={props.selection === node().id}
                  tabStop={tabStop.stop() === node().id}
                  onElement={(element) => {
                    tabStop.element(node().id, element);
                    scene.nodeRef(node().id, element);
                  }}
                  onFocus={() => tabStop.focused(node().id)}
                  onTap={() => {
                    if (gestures.tapped()) props.onSelect(node().id);
                  }}
                />
              )}
            </For>
          </g>
          <Show when={props.edit}>
            {(edit) => (
              <EditPorts layout={layout()} selection={props.selection} edit={edit()} drag={drag} />
            )}
          </Show>
        </g>
      </svg>
      <CanvasControls
        step={ZOOM_STEP}
        zoomBy={(factor) => scene.zoomBy(factor)}
        fit={() => scene.fit()}
        fitTitle="Show the whole workflow (0)"
      >
        <Legend edit={props.edit !== undefined} />
      </CanvasControls>
    </div>
  );
}

/** The arrowheads: one for the edges the run took, one for those it never did. */
function WorkflowMarkers(props: { base: string }) {
  return (
    <defs>
      <For each={["taken", "idle"] as const}>
        {(kind) => (
          <marker
            id={`${props.base}-${kind}`}
            viewBox="0 0 8 8"
            refX="7"
            refY="4"
            markerWidth={kind === "taken" ? 9 : 7}
            markerHeight={kind === "taken" ? 9 : 7}
            markerUnits="userSpaceOnUse"
            orient="auto"
          >
            <path
              d="M0,0.5L8,4L0,7.5z"
              style={{ fill: kind === "taken" ? "var(--fg)" : "var(--muted)" }}
            />
          </marker>
        )}
      </For>
    </defs>
  );
}

/** One edge: its line, its port, and how often the run went through it when that is more than once. */
function WorkflowEdge(props: {
  placed: WorkflowLayout["edges"][number];
  overlay: EdgeOverlay | undefined;
  markerBase: string;
}) {
  const taken = (): number => props.overlay?.taken ?? 0;
  return (
    <g
      class="wedge"
      data-edge={props.placed.index}
      data-back={flag(props.placed.back)}
      data-failure={flag(props.overlay?.failure)}
      data-taken={flag(taken() > 0)}
    >
      <path
        class="wline"
        d={props.placed.d}
        marker-end={`url(#${props.markerBase}-${taken() > 0 ? "taken" : "idle"})`}
      />
      <text
        class="wport"
        x={props.placed.label.x}
        y={props.placed.label.y}
        text-anchor={props.placed.label.anchor}
      >
        {props.overlay?.failure ? `✕ ${props.placed.edge.port}` : props.placed.edge.port}
      </text>
      <Show when={taken() > 1}>
        <g
          class="wcount"
          transform={`translate(${props.placed.middle.x},${props.placed.middle.y})`}
        >
          <rect x="-13" y="-8" width="26" height="16" rx="8" />
          <text y="3.8">×{props.overlay?.taken}</text>
        </g>
      </Show>
    </g>
  );
}

/** One node, a button: Enter or a tap selects it. */
function WorkflowNode(props: {
  node: NodeOverlay;
  layout: WorkflowLayout;
  edit: WorkflowEditing | undefined;
  /** A way out being dragged: the node under it is outlined. */
  drag: ConnectDrag;
  selected: boolean;
  /** True for the one node the Tab key reaches. */
  tabStop: boolean;
  onElement: (element: SVGGElement) => void;
  onFocus: () => void;
  onTap: () => void;
}) {
  const problems = () => props.edit?.problems(props.node.id) ?? [];
  /** In the editor a node has no state yet: its kind, what it does, and what is wrong with it. */
  const name = (): string => {
    const edit = props.edit;
    if (!edit) return nodeName(props.node);
    const lines = edit.lines(props.node.id);
    const about = [lines.first, lines.second].filter((line) => line !== "").join(", ");
    const wrong = problems().length === 0 ? "" : `. ${problems().join(". ")}`;
    return `${props.node.id}, ${kindWord(props.node.info.kind)}: ${about}${wrong}`;
  };
  return (
    <g
      ref={(element) => props.onElement(element)}
      class="wnode"
      data-node={props.node.id}
      data-kind={props.node.info.kind}
      data-state={props.node.state}
      data-failed={flag(props.node.failed)}
      data-problem={flag(problems().length > 0)}
      data-drop={flag(props.drag.drag()?.over === props.node.id)}
      data-selected={flag(props.selected)}
      role="button"
      tabindex={props.tabStop ? 0 : -1}
      aria-label={name()}
      aria-pressed={props.selected ? "true" : "false"}
      onFocus={() => props.onFocus()}
      onClick={(event) => {
        event.stopPropagation();
        props.onTap();
      }}
    >
      <Show when={problems().length > 0}>
        <title>{problems().join("\n")}</title>
      </Show>
      <NodeCard node={props.node} layout={props.layout} edit={props.edit} />
    </g>
  );
}

const nodeStates = [
  ["active", "Running now: thick outline, “Running”"],
  ["finished", "Finished: “→ port” it left through, “×2” when it ran twice"],
  ["failed", "Left through a failure port: “✕ port”"],
  ["idle", "Not run yet: faint"],
] as const;

const edgeStates = [
  ["taken", "Taken: bold, “×3” when taken more than once"],
  ["idle", "Never taken: faint"],
  ["failure", "Failure port: dashed, “✕” before its name"],
] as const;

/** What the node and edge styles mean. */
function WorkflowLegend() {
  return (
    <>
      <For each={nodeStates}>
        {([state, words]) => (
          <li class="flex items-center gap-2">
            <svg width="40" height="16" aria-hidden="true">
              <g
                class="wnode"
                data-state={state === "failed" ? "finished" : state}
                data-failed={flag(state === "failed")}
              >
                <rect class="wshape" x="4" y="2" width="32" height="12" rx="3" />
              </g>
            </svg>
            {words}
          </li>
        )}
      </For>
      <For each={edgeStates}>
        {([kind, words]) => (
          <li class="flex items-center gap-2">
            <svg width="40" height="12" aria-hidden="true">
              <g
                class="wedge"
                data-taken={flag(kind === "taken")}
                data-failure={flag(kind === "failure")}
              >
                <path class="wline" d="M2,6H36" />
              </g>
            </svg>
            {words}
          </li>
        )}
      </For>
    </>
  );
}

const editHelp = [
  "Drag a dot on a node's edge to another node: that way out leads there.",
  "Pick a node, then + beside a free way out: a new node there.",
  "Delete or Backspace removes the picked node.",
  "A red outline and its words: what the engine refuses there.",
  "Wheel or pinch zooms, a drag pans, 0 fits.",
] as const;

/** How the editor's drawing is worked. */
function EditLegend() {
  return <For each={editHelp}>{(words) => <li>{words}</li>}</For>;
}

/** The run as text, for those who cannot see the drawing: every node, then the path taken. */
export function WorkflowText(props: { run: WorkflowRun }) {
  const overlay = createMemo(() => runOverlay(props.run));
  const path = createMemo(() => takenPath(props.run));
  return (
    <div class="sr-only" data-part="workflow-text">
      <h3>Workflow {props.run.name} as text</h3>
      <ol>
        <For each={nodeLines(props.run, overlay())}>{(line) => <li>{line}</li>}</For>
      </ol>
      <p>
        {path().length === 0 ? "Path taken: nothing yet." : `Path taken: ${path().join(" → ")}.`}
      </p>
    </div>
  );
}

/** Whether the transcript keeps rows for nodes of this kind (see "Show in transcript"). */
export const inTranscript = (kind: string): boolean => IN_TRANSCRIPT.has(kind);

/** Orientation for a pane `width` pixels wide; see `ACROSS_MIN_WIDTH`. */
export { ACROSS_MIN_WIDTH } from "./workflowLayout";
export type { Orientation } from "./workflowLayout";
