// A per-task option that is on or off, changed from the task's own screens: the state, the call
// and the check box, shared by automatic resume and the advisor.
import type { JSX } from "@solidjs/web";
import { createSignal } from "solid-js";
import { createAction } from "../../app/action";
import { Check } from "../../ui/Check";
import { Failure } from "../../ui/Failure";

/** What the check box needs of an option: its state, whether a change is under way, and the call. */
export interface TaskOptionState {
  on: () => boolean;
  busy: () => boolean;
  problem: () => string | undefined;
  set: (enabled: boolean) => unknown;
}

/** An option that is only a choice on a form, not yet a call: always ready, nothing refused. */
export function formOption(on: () => boolean, set: (enabled: boolean) => void): TaskOptionState {
  return { on, busy: () => false, problem: () => undefined, set };
}

/** The option's state, and the call that changes it with its progress and its refusal. */
export function useTaskOption(
  on: () => boolean,
  write: (enabled: boolean) => Promise<void>,
): TaskOptionState {
  const action = createAction();
  // What the user ticked, shown until the call ends: a box must not snap back while it waits.
  const [asked, setAsked] = createSignal<boolean | undefined>();
  return {
    on: () => asked() ?? on(),
    busy: action.busy,
    problem: action.problem,
    set: (enabled: boolean) => {
      setAsked(enabled);
      action.run(() => write(enabled).finally(() => setAsked(undefined)));
    },
  };
}

/** The option as a check box, checked while it is on, with its help under it. */
export function TaskOptionChoice(props: {
  label: string;
  option: TaskOptionState;
  /** Turns the box off, for an option that cannot be changed now. */
  disabled?: boolean;
  /** What the option does. */
  children?: JSX.Element;
}) {
  return (
    <div class="flex flex-col gap-1">
      <Check
        label={props.label}
        checked={props.option.on()}
        disabled={props.option.busy() || props.disabled === true}
        onChange={(enabled) => props.option.set(enabled)}
      />
      {props.children}
      <Failure message={props.option.problem()} />
    </div>
  );
}
