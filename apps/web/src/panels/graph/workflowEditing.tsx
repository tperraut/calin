import { createMemo, createSignal, For, Show, type Accessor, type Setter } from "solid-js";
import { IconGlyph } from "../../components/Icon";
import type { CardLines } from "../../lib/workflowDraft";
import { at, choosing, flag, markedAt, type Point } from "./canvas";
import type { Scene } from "./scene";
import type { LayoutOptions, PlacedPort, WorkflowLayout } from "./workflowLayout";

// What the workflow drawing adds when it is the editor's (workspace spec,
// section 4): a handle on every way out, dragged to a node to wire it; a "+"
// beyond each free way out of the picked node; and the line of a drag.

/** What the editor does with the drawing's gestures. */
export type WorkflowEditing = {
  /** What a card says under its id. */
  lines: (id: string) => CardLines;
  /** The engine's problems about a node. */
  problems: (id: string) => readonly string[];
  /** Wires `port` of `from` to `to`. */
  connect: (from: string, port: string, to: string) => void;
  /** The "+" beyond a free way out: a node is to be added there. */
  addAfter: (from: string, port: string) => void;
  /** The Delete key on the picked node. */
  remove: (id: string) => void;
  /** The way out a node from the palette will be wired to, when one was picked. */
  waiting: { from: string; port: string } | undefined;
};

/** The editor's cards: a line taller than a run's, for what matters about the node. */
export const EDIT_NODE = { w: 192, h: 80 };
/** How the editor lays its drawing out: its cards, and a place for every port. */
export const EDIT_LAYOUT: LayoutOptions = { node: EDIT_NODE, portSlots: true };

/** How far beyond its port a "+" sits, and how much further a crowded node's every other one. */
const PLUS_REACH = 30;
const PLUS_STAGGER = 26;
const PLUS_RADIUS = 10;

const portKey = (node: string, port: string): string => `${node}\n${port}`;

/** The node drawn under a point of the page. */
const nodeAt = (point: Point): string | undefined =>
  markedAt(document.elementFromPoint(point.x, point.y), "data-node");

type Drag = { from: string; port: string; start: Point; at: Point; over: string | undefined };

/** A point of the page in the drawing's own units, given the canvas and its view. */
function inDrawing(point: Point, canvas: Element | undefined, scene: Pick<Scene, "view">): Point {
  const bounds = canvas?.getBoundingClientRect() ?? { left: 0, top: 0 };
  const view = scene.view();
  return {
    x: (point.x - bounds.left - view.x) / view.k,
    y: (point.y - bounds.top - view.y) / view.k,
  };
}

/** The node a drag from `from` would wire to: the one under the pointer, never its own. */
function dropTarget(from: string, event: PointerEvent): string | undefined {
  const over = nodeAt(at(event));
  return over === from ? undefined : over;
}

/**
 * Wiring by drag: from a port's handle to the node it is let go on.
 */
// A class rather than a closure of functions: each method then stands, and is measured, on its own.
export class ConnectDrag {
  /** The drag being drawn, for the line and the node under it. */
  readonly drag: Accessor<Drag | undefined>;
  private readonly setDrawn: Setter<Drag | undefined>;
  // A plain mirror for the handlers: a signal's write shows only once the update has run,
  // and a move or a release can come before it.
  private current: Drag | undefined;
  private readonly scene: Pick<Scene, "view">;
  private readonly canvas: () => Element | undefined;
  private readonly connect: (from: string, port: string, to: string) => void;

  constructor(
    scene: Pick<Scene, "view">,
    canvas: () => Element | undefined,
    connect: (from: string, port: string, to: string) => void,
  ) {
    this.scene = scene;
    this.canvas = canvas;
    this.connect = connect;
    [this.drag, this.setDrawn] = createSignal<Drag>();
  }

  private set(next: Drag | undefined): void {
    this.current = next;
    this.setDrawn(next);
  }

  down(port: PlacedPort, event: PointerEvent): void {
    if (event.pointerType === "mouse" && event.button !== 0) return;
    // The drag is the handle's: the canvas must not pan.
    event.stopPropagation();
    (event.currentTarget as Element | null)?.setPointerCapture?.(event.pointerId);
    this.set({ from: port.node, port: port.name, start: port.at, at: port.at, over: undefined });
  }

  move(event: PointerEvent): void {
    const now = this.current;
    if (!now) return;
    const point = inDrawing(at(event), this.canvas(), this.scene);
    this.set({ ...now, at: point, over: dropTarget(now.from, event) });
  }

  up(event: PointerEvent): void {
    const now = this.current;
    this.set(undefined);
    if (!now) return;
    const to = dropTarget(now.from, event);
    if (to !== undefined) this.connect(now.from, now.port, to);
  }

  cancel(): void {
    this.set(undefined);
  }
}

/**
 * Where the "+" of a port sits: beyond it, and every other one further still
 * when the node's ports are too close for two "+" side by side.
 */
export function plusPoint(port: PlacedPort, layout: WorkflowLayout): Point {
  const siblings = layout.ports.filter((one) => one.node === port.node);
  const [first, second] = siblings;
  const apart = second ? Math.hypot(second.at.x - first.at.x, second.at.y - first.at.y) : Infinity;
  const crowded = apart < 2 * PLUS_RADIUS + 4;
  const reach = PLUS_REACH + (crowded ? (siblings.indexOf(port) % 2) * PLUS_STAGGER : 0);
  return layout.orientation === "across"
    ? { x: port.at.x + reach, y: port.at.y }
    : { x: port.at.x, y: port.at.y + reach };
}

/** The handles, the names of free ports, the picked node's "+" and the drag's line. */
export function EditPorts(props: {
  layout: WorkflowLayout;
  selection: string | undefined;
  edit: WorkflowEditing;
  drag: ConnectDrag;
}) {
  const wired = createMemo(
    () => new Set(props.layout.edges.map((placed) => portKey(placed.edge.from, placed.edge.port))),
  );
  return (
    <g class="wports">
      <For each={props.layout.ports} keyed={(port) => portKey(port.node, port.name)}>
        {(port) => {
          const free = () => !wired().has(portKey(port().node, port().name));
          const waiting = () =>
            props.edit.waiting?.from === port().node && props.edit.waiting.port === port().name;
          return (
            <g
              data-port={port().name}
              data-of={port().node}
              data-failure={flag(port().failure)}
              data-waiting={flag(waiting())}
            >
              <Show when={free()}>
                <text
                  class="wport"
                  x={port().label.x}
                  y={port().label.y}
                  text-anchor={port().label.anchor}
                >
                  {port().name}
                </text>
              </Show>
              <Show when={free() && props.selection === port().node}>
                <PlusButton
                  port={port()}
                  at={plusPoint(port(), props.layout)}
                  onAdd={() => props.edit.addAfter(port().node, port().name)}
                />
              </Show>
              <g
                class="whandle"
                onPointerDown={(event) => props.drag.down(port(), event)}
                onPointerMove={(event) => props.drag.move(event)}
                onPointerUp={(event) => props.drag.up(event)}
                onPointerCancel={() => props.drag.cancel()}
              >
                <title>Drag to a node: where {port().name} leads</title>
                <circle class="whit" cx={port().at.x} cy={port().at.y} r="11" />
                <circle class="wdot" cx={port().at.x} cy={port().at.y} r="4.5" />
              </g>
            </g>
          );
        }}
      </For>
      <Show when={props.drag.drag()}>
        {(now) => (
          <path
            class="wdrag"
            d={`M${now().start.x},${now().start.y}L${now().at.x},${now().at.y}`}
          />
        )}
      </Show>
    </g>
  );
}

/** A "+" beyond a free way out: Enter, Space or a tap adds a node there. */
function PlusButton(props: { port: PlacedPort; at: Point; onAdd: () => void }) {
  return (
    <>
      <path
        class="wstub"
        d={`M${props.port.at.x},${props.port.at.y}L${props.at.x},${props.at.y}`}
      />
      <g
        class="wplus"
        role="button"
        tabindex="0"
        aria-label={`Add a node after ${props.port.node} ${props.port.name}`}
        transform={`translate(${props.at.x},${props.at.y})`}
        onPointerDown={(event) => event.stopPropagation()}
        onClick={(event) => {
          event.stopPropagation();
          props.onAdd();
        }}
        onKeyDown={(event) => {
          if (!choosing(event.key)) return;
          event.preventDefault();
          event.stopPropagation();
          props.onAdd();
        }}
      >
        <title>Add a node after {props.port.name}</title>
        {/* A larger, unseen target: the drawing is often shown smaller than life. */}
        <circle class="wplushit" r={PLUS_RADIUS * 2} />
        <circle class="wplusdot" r={PLUS_RADIUS} />
        <IconGlyph name="plus" x={-7} y={-7} size={14} />
      </g>
    </>
  );
}
