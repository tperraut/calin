import { createMemo, createSignal, For, onSettled, Show } from "solid-js";
import { PairLink } from "../../app/NotPaired";
import { ActiveDuration } from "../../ui/ActiveDuration";
import { Button } from "../../ui/Button";
import { Failure } from "../../ui/Failure";
import { IconButton } from "../../ui/IconButton";
import { StateIcon, StateLabel } from "../../ui/StateIcon";
import { STATE_LOOK } from "../../ui/states";
import { counted } from "@calin/client/words";
import {
  clampZoom,
  curvePath,
  fitView,
  PHONE_FLOOR,
  panBy,
  zoomAt,
  type Point,
  type Size,
  MIN_ZOOM,
  type View,
} from "./layout";
import { ActivityText, RunningSubagents, useActivity } from "./ActivityLine";
import { useResume, type ResumeTarget } from "./NeedsYou";
import { flowScene } from "./scene";
import { formatCost } from "../../app/usage";
import {
  agentColor,
  modelAndEffort,
  USER,
  type FlowAgent,
  type FlowModel,
  type LinkKind,
} from "./team";

/** The colour of each kind of link, and the words for its count. */
export const LINK_LOOK: Readonly<
  Record<LinkKind, { color: string; one: string; many: string; label: string }>
> = {
  prompt: { color: "var(--c-accent)", one: "prompt", many: "prompts", label: "prompt" },
  report: { color: "var(--c-muted)", one: "report", many: "reports", label: "report" },
  question: {
    color: "var(--c-state-question)",
    one: "question",
    many: "questions",
    label: "question",
  },
};

/** A press that moves farther than this drags the view instead of opening a node. */
const DRAG_THRESHOLD = 4;
const ZOOM_STEP = 1.2;

function Retry(props: ResumeTarget & { reason: string | null }) {
  const { action, resume, disabled, archived } = useResume(props);
  return (
    <div class="mt-2 flex flex-col gap-1 wrap-anywhere">
      <span class="line-clamp-4 text-error" title={props.reason ?? undefined}>
        {props.reason || "Session failed."}
      </span>
      <Button
        size="small"
        class="min-h-[var(--retry-height)]"
        disabled={disabled()}
        onClick={() => resume("error")}
      >
        {action.busy() ? "Retrying…" : "Retry"}
      </Button>
      <Show when={archived()}>
        <span class="text-muted">Unarchive to retry.</span>
      </Show>
      <Show when={!props.paired}>
        <PairLink />
      </Show>
      <Failure message={action.problem()} />
    </div>
  );
}

function AgentNode(props: {
  agent: FlowAgent;
  href: string | undefined;
  paired: boolean;
  archived: boolean;
}) {
  const look = () => STATE_LOOK[props.agent.state];
  const activity = useActivity(() => props.agent);
  // The outline says who (the role's colour), the strip on the left says how it stands (the state's).
  const color = () => agentColor(props.agent);
  const body = () => (
    <>
      <span class="flex items-center gap-2">
        <StateIcon state={props.agent.state} />
        <b class="min-w-0 font-semibold break-words" style={{ color: color() }}>
          {props.agent.name}
        </b>
      </span>
      <Show when={props.agent.role !== undefined}>
        <span class="line-clamp-2 text-muted">{props.agent.title}</span>
      </Show>
      <span class="text-muted">{modelAndEffort(props.agent)}</span>
      <StateLabel state={props.agent.state} />
      <ActivityText line={activity.line()} />
      <span class="text-muted">
        {counted(props.agent.messages, "message", "messages")} ·{" "}
        {counted(props.agent.toolCalls, "tool call", "tool calls")}
        <Show when={props.agent.subagents > 0}>
          {" · "}
          {counted(props.agent.subagents, "subagent", "subagents")}
        </Show>
      </span>
      <RunningSubagents agent={props.agent} now={activity.now()} />
      <span class="flex flex-wrap gap-x-2">
        <span data-part="cost">≈ {formatCost(props.agent.cost)}</span>
        <ActiveDuration time={props.agent.activeTime} class="text-muted" />
      </span>
    </>
  );
  const classes = () => [
    "flex w-max max-w-52 flex-col gap-0 rounded-box border border-line bg-card py-3 pr-3 pl-4 text-small text-text",
    { "hover:bg-selected": props.href !== undefined },
  ];
  const style = () => ({
    "border-color": color(),
    "box-shadow": `inset 4px 0 0 ${look().color}`,
  });
  return (
    <div class={classes()} style={style()} title={activity.line()?.hint}>
      <Show when={props.href} fallback={body()}>
        {(link) => (
          <a
            href={link()}
            class="flex flex-col"
            draggable={false}
            aria-label={`${props.agent.name}: ${look().label}. Open its conversation`}
          >
            {body()}
          </a>
        )}
      </Show>
      <Show when={props.agent.failure} keyed>
        {(failure) => (
          <Retry
            reason={failure.reason}
            sessionId={props.agent.sessionId}
            runner={props.agent.runner}
            paired={props.paired}
            archived={props.archived}
          />
        )}
      </Show>
    </div>
  );
}

/**
 * The team as a star: the planner in the centre, "You" and the other agents around it, links
 * of three kinds with their counts. Drag to move, scroll or pinch to zoom toward the pointer,
 * the controls under it to zoom and fit. A node opens its agent's conversation.
 */
export function FlowGraph(props: {
  model: FlowModel;
  paired: boolean;
  archived: boolean;
  /** Where a node goes: its agent's conversation. */
  agentHref: (agentId: string) => string;
  /** A phone: the fit stays readable, the rest of the team a drag away. */
  narrow?: boolean;
  class?: string;
}) {
  const [sizes, setSizes] = createSignal<ReadonlyMap<string, Size>>(new Map());
  const [viewport, setViewport] = createSignal<Size>({ w: 0, h: 0 });
  const [view, setView] = createSignal<View>({ x: 0, y: 0, k: 1 });
  // Once the user moves the view, a change of the team does not take it back.
  const [moved, setMoved] = createSignal(false);
  let frame: HTMLDivElement | undefined;

  const scene = createMemo(() => flowScene(props.model, (id) => sizes().get(id), viewport()));
  const fitted = createMemo(() =>
    viewport().w === 0
      ? view()
      : fitView(
          scene().boxes.values(),
          viewport(),
          24,
          props.narrow === true ? PHONE_FLOOR : MIN_ZOOM,
        ),
  );
  const shown = createMemo(() => (moved() ? view() : fitted()));

  const observer =
    typeof ResizeObserver === "undefined"
      ? undefined
      : new ResizeObserver((entries) => {
          const next = new Map(sizes());
          let changed = false;
          for (const entry of entries) {
            const element = entry.target as HTMLElement;
            const id = element.dataset.node;
            if (id === undefined) continue;
            const size = { w: element.offsetWidth, h: element.offsetHeight };
            const known = next.get(id);
            if (known?.w === size.w && known.h === size.h) continue;
            next.set(id, size);
            changed = true;
          }
          if (changed) setSizes(next);
        });
  const frameObserver =
    typeof ResizeObserver === "undefined"
      ? undefined
      : new ResizeObserver(() => {
          if (frame) setViewport({ w: frame.clientWidth, h: frame.clientHeight });
        });

  const measure = (element: HTMLElement) => observer?.observe(element);

  const set = (next: View) => {
    setView(next);
    setMoved(true);
  };
  const middle = (): Point => ({ x: viewport().w / 2, y: viewport().h / 2 });
  const zoomBy = (factor: number, at: Point = middle()) =>
    set(zoomAt(shown(), at, shown().k * factor));
  const fit = () => {
    setView(fitted());
    setMoved(false);
  };

  // Pointers down on the view: one drags it, two pinch it.
  const pointers = new Map<number, Point>();
  let drag: { start: Point; view: View; moving: boolean } | undefined;
  let pinch: { distance: number; middle: Point; view: View } | undefined;
  let swallowClick = false;
  const local = (event: { clientX: number; clientY: number }): Point => {
    const rect = frame?.getBoundingClientRect();
    return { x: event.clientX - (rect?.left ?? 0), y: event.clientY - (rect?.top ?? 0) };
  };
  const twoFingers = () => {
    const [a, b] = [...pointers.values()];
    return {
      distance: Math.hypot(a.x - b.x, a.y - b.y) || 1,
      middle: { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 },
    };
  };
  const onPointerDown = (event: PointerEvent) => {
    if (event.pointerType === "mouse" && event.button !== 0) return;
    pointers.set(event.pointerId, local(event));
    swallowClick = false;
    if (pointers.size === 1) drag = { start: local(event), view: shown(), moving: false };
    if (pointers.size === 2) {
      drag = undefined;
      pinch = { ...twoFingers(), view: shown() };
    }
  };
  const onPointerMove = (event: PointerEvent) => {
    if (!pointers.has(event.pointerId)) return;
    pointers.set(event.pointerId, local(event));
    if (pinch && pointers.size >= 2) {
      const now = twoFingers();
      const zoomed = zoomAt(
        pinch.view,
        pinch.middle,
        pinch.view.k * (now.distance / pinch.distance),
      );
      set(panBy(zoomed, now.middle.x - pinch.middle.x, now.middle.y - pinch.middle.y));
      swallowClick = true;
      return;
    }
    if (!drag) return;
    const at = local(event);
    const dx = at.x - drag.start.x;
    const dy = at.y - drag.start.y;
    if (!drag.moving && Math.hypot(dx, dy) > DRAG_THRESHOLD) {
      drag.moving = true;
      frame?.setPointerCapture?.(event.pointerId);
    }
    if (drag.moving) {
      swallowClick = true;
      set(panBy(drag.view, dx, dy));
    }
  };
  const onPointerUp = (event: PointerEvent) => {
    pointers.delete(event.pointerId);
    if (pointers.size < 2) pinch = undefined;
    if (pointers.size === 0) drag = undefined;
  };

  const onKey = (event: KeyboardEvent) => {
    const step = 48;
    const keys: Record<string, () => void> = {
      "+": () => zoomBy(ZOOM_STEP),
      "=": () => zoomBy(ZOOM_STEP),
      "-": () => zoomBy(1 / ZOOM_STEP),
      "0": fit,
      ArrowLeft: () => set(panBy(shown(), step, 0)),
      ArrowRight: () => set(panBy(shown(), -step, 0)),
      ArrowUp: () => set(panBy(shown(), 0, step)),
      ArrowDown: () => set(panBy(shown(), 0, -step)),
    };
    const run = keys[event.key];
    if (run === undefined || event.target !== frame) return;
    event.preventDefault();
    run();
  };

  onSettled(() => {
    if (!frame) return;
    const element = frame;
    setViewport({ w: element.clientWidth, h: element.clientHeight });
    frameObserver?.observe(element);
    // Not passive: the wheel zooms the graph instead of scrolling the page.
    const onWheel = (event: WheelEvent) => {
      event.preventDefault();
      const lines = event.deltaMode === 1 ? 16 : 1;
      zoomBy(Math.exp(-event.deltaY * lines * 0.002), local(event));
    };
    element.addEventListener("wheel", onWheel, { passive: false });
    // A drag that ends on a node does not open it.
    const onClick = (event: MouseEvent) => {
      if (!swallowClick) return;
      swallowClick = false;
      event.preventDefault();
      event.stopPropagation();
    };
    element.addEventListener("click", onClick, { capture: true });
    return () => {
      element.removeEventListener("wheel", onWheel);
      element.removeEventListener("click", onClick, { capture: true });
      observer?.disconnect();
      frameObserver?.disconnect();
    };
  });

  const agentsById = createMemo(
    () => new Map(props.model.agents.map((agent) => [agent.id, agent] as const)),
  );
  const nameOf = (id: string) => (id === USER ? "You" : (agentsById().get(id)?.name ?? id));
  const conversation = (agent: FlowAgent) =>
    agent.agentId === undefined ? undefined : props.agentHref(agent.agentId);
  const placed = (id: string) => {
    const box = scene().boxes.get(id);
    return box === undefined ? undefined : { left: `${box.x}px`, top: `${box.y}px` };
  };

  return (
    <div class={["flex min-h-0 flex-col", props.class]}>
      <div
        ref={(element) => (frame = element)}
        tabindex="0"
        role="group"
        aria-label="Graph of the team. Drag to move, scroll to zoom, + − 0 keys to zoom and fit"
        class="relative min-h-0 flex-1 cursor-grab touch-none overflow-hidden border-y border-line select-none active:cursor-grabbing"
        onPointerDown={onPointerDown}
        onPointerMove={onPointerMove}
        onPointerUp={onPointerUp}
        onPointerCancel={onPointerUp}
        onKeyDown={onKey}
      >
        <div
          class="absolute top-0 left-0 origin-top-left"
          style={{
            transform: `translate(${shown().x}px, ${shown().y}px) scale(${shown().k})`,
            "--retry-height": props.narrow ? `${Math.ceil(44 / shown().k)}px` : "0px",
          }}
        >
          <svg
            aria-hidden="true"
            width="1"
            height="1"
            class="absolute top-0 left-0 overflow-visible"
            fill="none"
            stroke-width="2"
            stroke-linecap="round"
          >
            <For each={scene().links}>
              {(link) => (
                <g>
                  <path d={curvePath(link.curve)} stroke={LINK_LOOK[link.kind].color} />
                  <path
                    d="M-4 -4 L4 0 L-4 4 Z"
                    fill={LINK_LOOK[link.kind].color}
                    stroke="none"
                    transform={`translate(${link.arrow.at.x.toFixed(1)} ${link.arrow.at.y.toFixed(1)}) rotate(${link.arrow.angle.toFixed(1)})`}
                  />
                </g>
              )}
            </For>
          </svg>
          <For each={scene().pills}>
            {(pill) => (
              <span
                class="absolute flex -translate-1/2 items-center gap-1 rounded-chip border border-line bg-window px-2 text-label leading-5 whitespace-nowrap"
                style={{ left: `${pill.at.x}px`, top: `${pill.at.y}px` }}
                title={pill.counts
                  .map(
                    (count) =>
                      `${nameOf(count.from)} to ${nameOf(count.to)}: ${counted(count.count, LINK_LOOK[count.kind].one, LINK_LOOK[count.kind].many)}`,
                  )
                  .join("\n")}
              >
                <For each={pill.counts}>
                  {(count) => (
                    <span style={{ color: LINK_LOOK[count.kind].color }}>{count.count}</span>
                  )}
                </For>
              </span>
            )}
          </For>
          <Show when={placed(USER)}>
            {(at) => (
              <div
                data-node={USER}
                ref={measure}
                class="absolute flex -translate-1/2 flex-col items-center rounded-full border border-done bg-card px-6 py-2 text-small font-semibold"
                style={at()}
              >
                You
              </div>
            )}
          </Show>
          <For each={props.model.agents} keyed={(agent) => agent.id}>
            {(agent) => (
              <div
                data-node={agent().id}
                ref={measure}
                class="absolute -translate-1/2"
                style={placed(agent().id)}
              >
                <AgentNode
                  agent={agent()}
                  paired={props.paired}
                  archived={props.archived}
                  href={conversation(agent())}
                />
              </div>
            )}
          </For>
        </div>
      </div>
      <div class="flex flex-none flex-wrap items-center gap-2 px-4 py-2">
        <span class="min-w-0 flex-1 text-small text-muted">
          <Show
            when={props.narrow === true}
            fallback="Drag the background to move. Scroll to zoom toward the pointer."
          >
            Drag to move, pinch to zoom.
          </Show>
        </span>
        <span class="flex items-center gap-1">
          <IconButton
            icon="zoomOut"
            label="Zoom out"
            shortcut="−"
            variant="boxed"
            tooltipPlacement="above"
            disabled={shown().k <= clampZoom(0)}
            onClick={() => zoomBy(1 / ZOOM_STEP)}
          />
          <span class="w-12 text-center font-code text-mono text-muted">
            {Math.round(shown().k * 100)}%
          </span>
          <IconButton
            icon="zoomIn"
            label="Zoom in"
            shortcut="+"
            variant="boxed"
            tooltipPlacement="above"
            disabled={shown().k >= clampZoom(Infinity)}
            onClick={() => zoomBy(ZOOM_STEP)}
          />
          <IconButton
            icon="fit"
            label="Fit the graph"
            shortcut="0"
            variant="boxed"
            tooltipPlacement="above"
            onClick={fit}
          />
        </span>
      </div>
    </div>
  );
}
