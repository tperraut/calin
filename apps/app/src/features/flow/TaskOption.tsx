// A per-task option that is on or off, changed from the task's own screens: the state, the call
// and the two buttons, shared by automatic resume and the advisor.
import { For } from "solid-js";
import { createAction } from "../../app/action";
import type { OnOffChoice } from "../../model/choices";
import { Button } from "../../ui/Button";
import { Failure } from "../../ui/Failure";

/** The option's state, and the call that changes it with its progress and its refusal. */
export function useTaskOption(on: () => boolean, write: (enabled: boolean) => Promise<void>) {
  const action = createAction();
  return {
    on,
    busy: action.busy,
    problem: action.problem,
    set: (enabled: boolean) => action.run(() => write(enabled)),
  };
}

/** The two sides of the option as buttons; the one that is on now is pressed. */
export function TaskOptionChoice(props: {
  label: string;
  choices: readonly OnOffChoice<string>[];
  option: ReturnType<typeof useTaskOption>;
  /** Turns both buttons off, for an option that cannot be changed now. */
  disabled?: boolean;
}) {
  return (
    <div class="flex flex-col gap-2">
      <div role="group" aria-label={props.label} class="flex flex-wrap gap-2">
        <For each={props.choices}>
          {(choice) => (
            <Button
              size="small"
              selected={props.option.on() === choice.on}
              disabled={props.option.busy() || props.disabled === true}
              onClick={() => props.option.set(choice.on)}
            >
              {choice.label}
            </Button>
          )}
        </For>
      </div>
      <Failure message={props.option.problem()} />
    </div>
  );
}
