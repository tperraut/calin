import type { RunnerInfo } from "@calin/client/gen/RunnerInfo";
import { createMemo, createSignal, For, onSettled, Show, useContext } from "solid-js";
import { createAction } from "../../app/action";
import { AppDataContext } from "../../app/data";
import { EFFORTS, modelChoices } from "../../model/choices";
import { Button } from "../../ui/Button";
import { Failure } from "../../ui/Failure";
import { Icon } from "../../ui/Icon";
import { Popover } from "../../ui/Popover";
import type { FlowAgent } from "./team";

type Action = ReturnType<typeof createAction>;

function Picker<T extends string>(props: {
  action: Action;
  label: "Model" | "Effort";
  name: string;
  value: T | undefined;
  options: readonly { value: T; label: string }[];
  disabled?: boolean;
  save: (value: T | null) => Promise<void>;
}) {
  const [open, setOpen] = createSignal(false);
  const live = createMemo(() => props.value);
  const [value, setValue] = createSignal(() => live());
  const label = () =>
    props.options.find((one) => one.value === value())?.label ?? value() ?? "default";
  const pick = (next: T | null) => {
    setOpen(false);
    const before = live();
    props.action.run(async () => {
      await props.save(next);
      if (live() === before) setValue(() => next ?? undefined);
    });
  };
  let anchor: HTMLSpanElement | undefined;
  return (
    <>
      <span ref={(element) => (anchor = element)} class="inline-flex min-w-0 max-w-full">
        <Button
          size="small"
          class="min-w-0"
          disabled={props.disabled || props.action.busy()}
          onClick={() => setOpen(!open())}
        >
          <span class="truncate">
            {props.label.toLowerCase()}: {label()}
          </span>
          <Icon name="unfolded" size={16} />
        </Button>
      </span>
      <Popover
        open={open()}
        anchor={anchor}
        placement="above"
        label={`${props.label} of ${props.name}`}
        onClose={() => setOpen(false)}
      >
        <span class="truncate text-small text-muted">
          {props.label} of {props.name}, from its next message
        </span>
        <div
          role="group"
          aria-label={props.label}
          class="flex max-h-[50dvh] flex-col gap-1 overflow-y-auto"
        >
          <For each={props.options}>
            {(option) => (
              <Button
                size="small"
                class="shrink-0"
                wrap
                selected={value() === option.value}
                onClick={() => pick(option.value)}
              >
                <span class="min-w-0 wrap-anywhere">{option.label}</span>
              </Button>
            )}
          </For>
          <Button
            size="small"
            class="shrink-0"
            selected={value() === undefined}
            onClick={() => pick(null)}
          >
            the runner's default
          </Button>
        </div>
      </Popover>
      <Show when={value() !== live()}>
        <span class="text-small text-question">applies from the next message</span>
      </Show>
      <Show when={props.action.problem()}>
        {(text) => <Failure message={`${props.label} not changed: ${text()}`} />}
      </Show>
    </>
  );
}

export function AgentSettings(props: {
  actions: { id: string; model: Action; effort: Action };
  agent: FlowAgent;
}) {
  const { api } = useContext(AppDataContext);
  const lookup = createAction();
  const [runners, setRunners] = createSignal<RunnerInfo[]>();
  const load = () =>
    lookup.run(async () => {
      setRunners(await api.listRunners());
    });
  onSettled(load);
  const models = createMemo(() =>
    modelChoices(runners()?.find((one) => one.id === props.agent.runner)),
  );
  return (
    <>
      <Picker
        action={props.actions.model}
        label="Model"
        name={props.agent.name}
        value={props.agent.selectedModel}
        options={models()}
        disabled={runners() === undefined}
        save={(model) => api.setModel(props.actions.id, model)}
      />
      <Picker
        action={props.actions.effort}
        label="Effort"
        name={props.agent.name}
        value={props.agent.effort}
        options={EFFORTS}
        save={(effort) => api.setEffort(props.actions.id, effort)}
      />
      <Show when={lookup.problem()}>
        {(text) => (
          <>
            <Failure message={`Could not load models: ${text()}`} />
            <Button size="small" onClick={load}>
              Retry models
            </Button>
          </>
        )}
      </Show>
    </>
  );
}
