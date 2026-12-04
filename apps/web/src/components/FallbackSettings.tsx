import { createSignal, createUniqueId, For, Show } from "solid-js";
import type { Fallback } from "@calin/client/gen/Fallback";
import type { RunnerInfo } from "@calin/client/gen/RunnerInfo";
import type { RunnerModel } from "@calin/client/gen/RunnerModel";
import { arrowStep, movedPair, pairLabel, withPair } from "../lib/fallback";
import { keyLabel } from "../lib/shortcuts";
import { onMac } from "../state/sidebar";
import { Icon, type IconName } from "./Icon";
import { ModelField } from "./SessionOptions";

const hint = "text-xs text-muted";

/** One of the small square buttons of a row. */
function RowButton(props: {
  icon: IconName;
  label: string;
  part: string;
  disabled?: boolean;
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      data-part={props.part}
      class="btn btn-ghost px-0 min-w-11"
      aria-label={props.label}
      title={props.label}
      disabled={props.disabled === true}
      onClick={() => props.onClick()}
    >
      <Icon name={props.icon} class="size-4" />
    </button>
  );
}

/**
 * The fallback at the plan limit (integrations spec, section 1): a switch and
 * the ordered runner and model pairs a session goes on with. Rows move with
 * their buttons, or with Alt+Up and Alt+Down from anywhere in the row.
 */
export function FallbackSettings(props: {
  runners: readonly RunnerInfo[];
  value: Fallback;
  onChange: (next: Fallback) => void;
}) {
  const keysHint = createUniqueId();
  let list: HTMLOListElement | undefined;

  const setOrder = (order: readonly RunnerModel[]): void =>
    props.onChange({ ...props.value, order: [...order] });

  /** Moves a row and keeps the focus on the control that moved it. */
  function move(index: number, by: number, part: string): void {
    const next = movedPair(props.value.order, index, by);
    if (next === props.value.order) return;
    setOrder(next);
    const to = next.indexOf(props.value.order[index]);
    queueMicrotask(() => {
      const row = list?.children[to];
      const control = row?.querySelector<HTMLElement>(`[data-part="${part}"]:not(:disabled)`);
      (control ?? row?.querySelector<HTMLElement>("button:not(:disabled)"))?.focus();
    });
  }

  return (
    <fieldset class="flex flex-col gap-3">
      <legend class="mb-1.5 text-sm font-medium">Fallback at the plan limit</legend>
      <FallbackSwitch
        on={props.value.enabled}
        onChange={(enabled) => props.onChange({ ...props.value, enabled })}
      />
      <Show
        when={props.value.order.length > 0}
        fallback={<p class="text-sm text-muted">No fallback yet.</p>}
      >
        <ol
          ref={(element) => (list = element)}
          aria-label="Fallback order"
          aria-describedby={keysHint}
          class="divide-y divide-line rounded-md border border-line"
        >
          <For each={props.value.order}>
            {(pair, index) => (
              <FallbackRow
                pair={pair}
                index={index()}
                last={index() === props.value.order.length - 1}
                onMove={(by, part) => move(index(), by, part)}
                onRemove={() => setOrder(props.value.order.filter((_, at) => at !== index()))}
              />
            )}
          </For>
        </ol>
        <p id={keysHint} class={hint}>
          Tried top first. {keyLabel("Alt+ArrowUp", onMac())} and{" "}
          {keyLabel("Alt+ArrowDown", onMac())} move the row you are on.
        </p>
      </Show>
      <AddPair
        runners={props.runners}
        onAdd={(pair) => setOrder(withPair(props.value.order, pair))}
      />
      <p class={hint}>
        When the lead agent's plan runs out mid-turn, the first pair here that is installed, signed
        in and not out itself takes the turn over in the same worktrees, handed a summary.
      </p>
    </fieldset>
  );
}

function FallbackSwitch(props: { on: boolean; onChange: (on: boolean) => void }) {
  const switchHint = createUniqueId();
  return (
    <label class="flex min-h-11 cursor-pointer items-center gap-3">
      <input
        type="checkbox"
        role="switch"
        class="size-5 shrink-0 accent-[var(--accent)]"
        checked={props.on}
        aria-describedby={switchHint}
        onChange={(event) => props.onChange(event.currentTarget.checked)}
      />
      <span class="flex min-w-0 flex-col">
        <span class="text-sm">Continue on another runner when a plan runs out</span>
        <span id={switchHint} class={hint}>
          Off, or with no pair below, a session that reaches its plan's limit waits for it to reset.
        </span>
      </span>
    </label>
  );
}

/** One pair: its place, its name, and the buttons that move or remove it. */
function FallbackRow(props: {
  pair: RunnerModel;
  index: number;
  last: boolean;
  /** `part` names the control that moved it, to keep the focus there. */
  onMove: (by: number, part: string) => void;
  onRemove: () => void;
}) {
  const label = () => pairLabel(props.pair);
  return (
    <li
      class="flex items-center gap-1 pl-3"
      onKeyDown={(event) => {
        const by = arrowStep(event);
        if (by === undefined) return;
        event.preventDefault();
        props.onMove(by, (event.target as HTMLElement).dataset.part ?? "");
      }}
    >
      <span class="w-5 shrink-0 text-sm text-muted tabular-nums">{props.index + 1}.</span>
      <span class="min-w-0 flex-1 truncate font-mono text-sm" title={label()}>
        {label()}
      </span>
      <RowButton
        icon="chevronUp"
        part="up"
        label={`Move ${label()} up`}
        disabled={props.index === 0}
        onClick={() => props.onMove(-1, "up")}
      />
      <RowButton
        icon="chevronDown"
        part="down"
        label={`Move ${label()} down`}
        disabled={props.last}
        onClick={() => props.onMove(1, "down")}
      />
      <RowButton
        icon="close"
        part="remove"
        label={`Remove ${label()}`}
        onClick={() => props.onRemove()}
      />
    </li>
  );
}

/** A runner, one of its models, and the button that adds the pair. */
function AddPair(props: { runners: readonly RunnerInfo[]; onAdd: (pair: RunnerModel) => void }) {
  const [runner, setRunner] = createSignal(() => props.runners[0]?.id ?? "");
  const [model, setModel] = createSignal("");
  const models = () => props.runners.find((info) => info.id === runner())?.models ?? [];
  return (
    <div class="flex flex-wrap items-end gap-2">
      <RunnerSelect
        runners={props.runners}
        value={runner()}
        onChange={(id) => {
          setRunner(id);
          setModel("");
        }}
      />
      <ModelField
        class="min-w-0 flex-1 basis-40 sm:max-w-xs"
        label="Model"
        defaultLabel="the CLI's default"
        model={model()}
        models={models()}
        onModel={setModel}
      />
      <button
        type="button"
        class="btn"
        disabled={runner() === ""}
        onClick={() => props.onAdd({ runner: runner(), model: model() || null })}
      >
        Add
      </button>
    </div>
  );
}

function RunnerSelect(props: {
  runners: readonly RunnerInfo[];
  value: string;
  onChange: (runner: string) => void;
}) {
  const id = createUniqueId();
  return (
    <div class="flex flex-col gap-1.5">
      <label for={id} class="text-sm font-medium">
        Runner
      </label>
      <select
        id={id}
        class="field h-11 px-2 font-mono"
        onChange={(event) => props.onChange(event.currentTarget.value)}
      >
        <For each={props.runners}>
          {(info) => (
            <option value={info.id} selected={info.id === props.value}>
              {info.id}
            </option>
          )}
        </For>
      </select>
    </div>
  );
}
