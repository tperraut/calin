// Automatic resume at a usage limit (integrations spec, section 1), as the app shows it: the time
// the task continues at, and the per-task setting, on the stop card and in the Info panel.
import { For, useContext } from "solid-js";
import { createAction } from "../../app/action";
import { AppDataContext } from "../../app/data";
import { formatResetAt } from "../../app/usage";
import { Button } from "../../ui/Button";
import { Failure } from "../../ui/Failure";
import { LIMIT_BEHAVIOURS } from "../../model/choices";

/** "18:02" for a time today, else the day too: when the task continues, in the browser's zone. */
export function resumeTime(at: number, now: number): string {
  const same = new Date(at).toDateString() === new Date(now).toDateString();
  return same
    ? new Date(at).toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" })
    : formatResetAt(at);
}

/** Whether the task continues by itself at a usage limit; on unless it was turned off. */
export function useAutoResume(sessionId: () => string) {
  const { sessions } = useContext(AppDataContext);
  const action = createAction();
  return {
    on: () => sessions.get(sessionId())?.auto_resume !== false,
    busy: action.busy,
    problem: action.problem,
    set: (enabled: boolean) => action.run(() => sessions.setAutoResume(sessionId(), enabled)),
  };
}

/** The two behaviours at a usage limit, as buttons that change the task's setting. */
export function AutoResumeChoice(props: { sessionId: string }) {
  const resume = useAutoResume(() => props.sessionId);
  return (
    <div class="flex flex-col gap-2">
      <div role="group" aria-label="When the usage limit is reached" class="flex flex-wrap gap-2">
        <For each={LIMIT_BEHAVIOURS}>
          {(option) => (
            <Button
              size="small"
              selected={resume.on() === (option.value === "continue")}
              disabled={resume.busy()}
              onClick={() => resume.set(option.value === "continue")}
            >
              {option.label}
            </Button>
          )}
        </For>
      </div>
      <Failure message={resume.problem()} />
    </div>
  );
}
