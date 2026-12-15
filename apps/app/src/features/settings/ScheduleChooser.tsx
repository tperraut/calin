// "When" of a scheduled task: a choice of schedule, the cron expression it makes, and the next
// times the server says it fires.
import type { CronPreview } from "@calin/client/gen/CronPreview";
import { createEffect, createSignal, For, Show, useContext, type Accessor } from "solid-js";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";
import { Button } from "../../ui/Button";
import { Choice } from "../../ui/Form";
import { NumberInput, TextInput } from "./controls";
import {
  cronOf,
  inWords,
  KINDS,
  switchedTo,
  toggledDays,
  weekdayAndTime,
  WEEK,
  type Schedule,
} from "./schedule";

/** How long the expression rests before the server is asked about it. */
const PREVIEW_DELAY_MS = 300;

export type PreviewState =
  | { status: "loading" }
  | { status: "ready"; preview: CronPreview }
  | { status: "failed"; why: string };

/** What the server says about `cron`, asked again each time it changes, after a short rest. */
export function createCronPreview(cron: Accessor<string>): Accessor<PreviewState> {
  const { api } = useContext(AppDataContext);
  const [state, setState] = createSignal<PreviewState>({ status: "loading" });
  createEffect(cron, (expression) => {
    setState({ status: "loading" });
    let current = true;
    const timer = setTimeout(() => {
      api.previewCron(expression).then(
        (preview) => current && setState({ status: "ready", preview }),
        (error: unknown) => current && setState({ status: "failed", why: messageOf(error) }),
      );
    }, PREVIEW_DELAY_MS);
    return () => {
      current = false;
      clearTimeout(timer);
    };
  });
  return state;
}

/** Whether the server accepts what the preview was asked about. */
export const isAccepted = (state: PreviewState): boolean =>
  state.status === "ready" && state.preview.problem === null;

function NextRuns(props: { state: PreviewState }) {
  return (
    <div class="flex flex-col gap-2 rounded-box border border-line bg-panel px-3 py-2">
      <div class="text-caption uppercase text-muted">Next 5 runs</div>
      <Show when={props.state.status === "loading"}>
        <span class="text-muted">Checking the schedule…</span>
      </Show>
      <Show when={props.state.status === "failed" ? props.state : undefined}>
        {(failed) => (
          <span role="alert" class="text-error">
            {failed().why}
          </span>
        )}
      </Show>
      <Show when={props.state.status === "ready" ? props.state.preview : undefined}>
        {(preview) => (
          <Show
            when={preview().problem}
            fallback={
              <>
                <span class="text-muted">{preview().text}</span>
                <ol class="m-0 flex list-none flex-col gap-1 p-0">
                  <For each={preview().next}>
                    {(at) => (
                      <li class="flex flex-wrap gap-x-3">
                        <span class="font-code text-mono">{weekdayAndTime(at)}</span>{" "}
                        <span class="text-muted">{inWords(at, Date.now())}</span>
                      </li>
                    )}
                  </For>
                </ol>
              </>
            }
          >
            {(problem) => (
              <span role="alert" class="text-error">
                {problem()}
              </span>
            )}
          </Show>
        )}
      </Show>
    </div>
  );
}

/** The time of day, as an hour and a minute. */
function TimeOfDay(props: {
  hour: number;
  minute: number;
  onChange: (time: { hour: number; minute: number }) => void;
}) {
  return (
    <div class="flex flex-wrap items-center gap-2">
      <span class="text-muted">at</span>
      <NumberInput
        label="Hour"
        unit="h"
        max={23}
        value={props.hour}
        onChange={(hour) => props.onChange({ hour, minute: props.minute })}
      />
      <NumberInput
        label="Minute"
        unit="min"
        max={59}
        value={props.minute}
        onChange={(minute) => props.onChange({ hour: props.hour, minute })}
      />
      {/* The server does not say its time zone: nothing in the API carries it. */}
      <span class="text-muted">server time</span>
    </div>
  );
}

export function ScheduleChooser(props: {
  value: Schedule;
  onChange: (value: Schedule) => void;
  preview: PreviewState;
}) {
  const timed = () => {
    const value = props.value;
    return value.kind === "daily" || value.kind === "weekdays" || value.kind === "weekly"
      ? value
      : undefined;
  };
  const weekly = () => (props.value.kind === "weekly" ? props.value : undefined);
  const hours = () => (props.value.kind === "hours" ? props.value : undefined);
  const custom = () => (props.value.kind === "custom" ? props.value : undefined);
  return (
    <>
      <Choice
        radio
        label="Schedule"
        value={props.value.kind}
        options={KINDS}
        onChange={(kind) => props.onChange(switchedTo(kind, props.value))}
      />
      <Show when={timed()}>
        {(shown) => (
          <TimeOfDay
            hour={shown().hour}
            minute={shown().minute}
            onChange={(time) => props.onChange({ ...shown(), ...time })}
          />
        )}
      </Show>
      <Show when={weekly()}>
        {(shown) => (
          <div role="group" aria-label="Days" class="flex flex-wrap gap-2">
            <For each={WEEK}>
              {(day) => (
                <Button
                  size="small"
                  selected={shown().days.includes(day.value)}
                  onClick={() =>
                    props.onChange({ ...shown(), days: toggledDays(shown().days, day.value) })
                  }
                >
                  {day.name}
                </Button>
              )}
            </For>
          </div>
        )}
      </Show>
      <Show when={hours()}>
        {(shown) => (
          <div class="flex flex-wrap items-center gap-2">
            <span class="text-muted">every</span>
            <NumberInput
              label="Hours between runs"
              unit="h"
              max={23}
              value={shown().every}
              onChange={(every) => props.onChange({ ...shown(), every: Math.max(1, every) })}
            />
            <span class="text-muted">at minute</span>
            <NumberInput
              label="Minute"
              unit="min"
              max={59}
              value={shown().minute}
              onChange={(minute) => props.onChange({ ...shown(), minute })}
            />
            <span class="text-muted">server time</span>
          </div>
        )}
      </Show>
      <Show when={custom()}>
        {(shown) => (
          <>
            <TextInput
              label="Schedule as a cron expression"
              mono
              value={shown().cron}
              onInput={(cron) => props.onChange({ kind: "custom", cron })}
            />
            <span class="text-small text-muted">
              Five fields, in the server's local time. No @daily, no seconds.
            </span>
          </>
        )}
      </Show>
      <div class="flex flex-wrap items-center gap-2 text-muted">
        <span>cron</span>
        <code aria-label="Cron expression" class="font-code text-mono text-text">
          {cronOf(props.value)}
        </code>
      </div>
      <NextRuns state={props.preview} />
    </>
  );
}
