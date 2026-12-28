// The strip above an agent's message box: the task's step and what runs in the background, in one
// line beside the agent's state, and the list of it all when unfolded.
import type { JSX } from "@solidjs/web";
import { formatDuration } from "@calin/client/words";
import { createMemo, For, onSettled, Show, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import { useSessionDetail } from "../../app/sessionDetail";
import { useNow } from "../../app/useNow";
import { ariaBool } from "../../ui/aria";
import { Dot } from "../../ui/Dot";
import { Row } from "../../ui/Row";
import { FoldArrow } from "../../ui/Section";
import { StateIcon, StateLabel } from "../../ui/StateIcon";
import { ACTIVITY_TICK_MS } from "./activity";
import { ActivityText, useActivity } from "./ActivityLine";
import {
  needsUser,
  stepUnderWay,
  stripRows,
  stripSummary,
  type StepUnderWay,
  type StripRow,
  type StripSummary,
} from "./stripRows";
import { agentColor, type FlowAgent, type Subagent } from "./team";
import type { TeamData } from "./useTeam";

/** One key for every chat: the user wants the list open, or not. */
export const STRIP_FOLD = "chat:activity";
const NEEDS_YOU = "var(--c-state-question)";

export function ActivityStrip(props: {
  task: string;
  /** The agent whose chat it is; none in a subagent's chat, which has nothing below it. */
  lead: FlowAgent | undefined;
  team: TeamData;
  agentHref: (agentId: string) => string;
  /** The strip got taller or shorter. */
  onResize: () => void;
  /** What the row says at its start: the agent's state. */
  children: JSX.Element;
}) {
  const { sessions, ui } = useContext(AppDataContext);
  const detail = useSessionDetail(() => (props.lead?.centre === true ? props.task : undefined));
  const step = createMemo(() => {
    const task = detail.detail();
    return task && stepUnderWay(task);
  });
  const rows = createMemo(() =>
    props.lead === undefined
      ? []
      : stripRows({
          leadSessionId: props.lead.sessionId,
          agents: props.team.model().agents,
          sessions: sessions.list(),
        }),
  );
  const summary = createMemo(() => stripSummary(rows()));
  const open = () => !ui.isFolded(STRIP_FOLD, true);

  let strip: HTMLDivElement | undefined;
  onSettled(() => {
    if (strip === undefined || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(() => props.onResize());
    observer.observe(strip);
    return () => observer.disconnect();
  });

  return (
    <div ref={(element) => (strip = element)} class="flex flex-col gap-2">
      <div class="flex items-center gap-2 text-small text-muted">
        {props.children}
        <Show
          when={rows().length > 0}
          fallback={
            <Show when={step()}>
              <span data-part="activity-strip" class="flex min-w-0 flex-1 justify-end">
                <Summary step={step()} summary={summary()} />
              </span>
            </Show>
          }
        >
          <button
            type="button"
            data-part="activity-strip"
            aria-expanded={ariaBool(open())}
            aria-label={`Background activity: ${summaryText(step(), summary())}`}
            class="flex min-h-11 min-w-0 flex-1 items-center justify-end gap-1 rounded-small px-1 text-right hover:bg-selected hover:text-text desk:min-h-0"
            onClick={() => ui.toggleFold(STRIP_FOLD, true)}
          >
            <Summary step={step()} summary={summary()} />
            <FoldArrow open={open()} />
          </button>
        </Show>
      </div>
      <Show when={open() && rows().length > 0}>
        <ul
          data-part="activity-list"
          aria-label="Background activity"
          class="m-0 max-h-[25vh] list-none overflow-x-hidden overflow-y-auto rounded-box border border-line p-0"
        >
          <For each={rows()} keyed={(row) => row.id}>
            {(row) => (
              <li>
                <ActivityRow row={row()} agentHref={props.agentHref} />
              </li>
            )}
          </For>
        </ul>
      </Show>
    </div>
  );
}

const countsOf = (summary: StripSummary): { text: string; color?: string }[] => [
  ...(summary.needsYou === undefined ? [] : [{ text: summary.needsYou, color: NEEDS_YOU }]),
  ...(summary.errors === undefined
    ? []
    : [{ text: summary.errors, color: "var(--c-state-error)" }]),
  ...summary.work.map((text) => ({ text })),
];

const summaryText = (step: StepUnderWay | undefined, summary: StripSummary): string =>
  [
    ...(step === undefined ? [] : [`${step.place}: ${step.title}`]),
    ...countsOf(summary).map((count) => count.text),
  ].join(" · ");

/** A phone puts the counts under the step; only the step's title is ever cut. */
function Summary(props: { step: StepUnderWay | undefined; summary: StripSummary }) {
  const counts = () => countsOf(props.summary);
  return (
    <span class="flex min-w-0 flex-col items-end desk:flex-row desk:items-center">
      <Show when={props.step}>
        {(step) => (
          <span
            data-part="activity-step"
            title={step().title}
            class="max-w-full min-w-0 truncate"
            style={{ color: step().needsYou ? NEEDS_YOU : undefined }}
          >
            {step().place}: {step().title}
          </span>
        )}
      </Show>
      <span data-part="activity-counts" class="flex flex-wrap justify-end desk:flex-none">
        <For each={counts()} keyed={false}>
          {(count, at) => (
            <span class="whitespace-pre">
              <Show when={at > 0 || props.step !== undefined}>
                <span class={at === 0 ? "hidden desk:inline" : undefined}> · </span>
              </Show>
              <span style={{ color: count().color }}>{count().text}</span>
            </span>
          )}
        </For>
      </span>
    </span>
  );
}

function ActivityRow(props: { row: StripRow; agentHref: (agentId: string) => string }) {
  const agentRow = () => (props.row.kind === "agent" ? props.row : undefined);
  const subagentRow = () => (props.row.kind === "agent" ? undefined : props.row);
  const link = () => {
    if (props.row.kind === "command") return undefined;
    const id = props.row.kind === "agent" ? props.row.agent.agentId : props.row.subagent.agentId;
    return id === undefined ? undefined : props.agentHref(id);
  };
  return (
    <Row href={link()} class="flex-wrap gap-y-0 text-small desk:flex-nowrap">
      <Show when={props.row.depth > 0}>
        <span
          aria-hidden="true"
          class="flex-none text-muted"
          style={{ "padding-left": `${Math.min(props.row.depth, 3) * 16 - 8}px` }}
        >
          ↳
        </span>
      </Show>
      <Show when={agentRow()}>
        {(row) => (
          <AgentCells agent={row().agent} queued={row().queued} needsYou={needsUser(row())} />
        )}
      </Show>
      <Show when={subagentRow()}>
        {(row) => (
          <SubagentCells
            subagent={row().subagent}
            command={row().kind === "command"}
            failed={row().failed}
          />
        )}
      </Show>
    </Row>
  );
}

/** What the work is, on one line, then how it goes: under it on a phone. */
function Cells(props: {
  mark: JSX.Element;
  name: string;
  color?: string;
  title: string;
  children: JSX.Element;
}) {
  return (
    <>
      {props.mark}
      <span
        class="max-w-4/5 min-w-0 truncate font-medium"
        style={{ color: props.color }}
        title={props.name}
      >
        {props.name}
      </span>
      <span class="min-w-0 flex-1 truncate" title={props.title}>
        {props.title === props.name ? "" : props.title}
      </span>
      <span class="basis-full pl-6 text-muted wrap-anywhere desk:max-w-3/5 desk:basis-auto desk:pl-0 desk:text-right">
        {props.children}
      </span>
    </>
  );
}

function AgentCells(props: { agent: FlowAgent; queued: boolean; needsYou: boolean }) {
  const activity = useActivity(() => props.agent);
  return (
    <Cells
      mark={
        <Show when={props.queued} fallback={<StateIcon state={props.agent.state} />}>
          <Dot color="var(--c-muted)" hollow />
        </Show>
      }
      name={props.agent.name}
      color={agentColor(props.agent)}
      title={props.agent.title}
    >
      <Show when={!props.queued} fallback="Queued">
        <Show when={!props.needsYou} fallback={<span style={{ color: NEEDS_YOU }}>Needs you</span>}>
          <Show when={activity.line()} fallback={<StateLabel state={props.agent.state} />}>
            <ActivityText line={activity.line()} />
          </Show>
        </Show>
      </Show>
    </Cells>
  );
}

function SubagentCells(props: { subagent: Subagent; command: boolean; failed: boolean }) {
  const activity = useActivity(() => ({ activity: props.subagent.activity, state: "working" }));
  const [now] = useNow(ACTIVITY_TICK_MS);
  const elapsed = () =>
    props.subagent.since === undefined ? "Running" : formatDuration(now() - props.subagent.since);
  return (
    <Cells
      mark={
        <Show
          when={props.command && !props.failed}
          fallback={<StateIcon state={props.failed ? "error" : "working"} />}
        >
          <Dot color="var(--c-muted)" hollow />
        </Show>
      }
      name={props.command ? "command" : props.subagent.role}
      title={props.subagent.name}
    >
      <Show when={!props.failed} fallback={<StateLabel state="error" />}>
        <Show when={props.command ? undefined : activity.line()} fallback={elapsed()}>
          <ActivityText line={activity.line()} />
        </Show>
      </Show>
    </Cells>
  );
}
