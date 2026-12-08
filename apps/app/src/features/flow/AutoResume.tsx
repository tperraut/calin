// Automatic resume at a usage limit (integrations spec, section 1), as the app shows it: the time
// the task continues at, and the per-task setting, on the stop card and in the Info panel.
import { useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import { formatResetAt } from "../../app/usage";
import { LIMIT_BEHAVIOURS } from "../../model/choices";
import { TaskOptionChoice, useTaskOption } from "./TaskOption";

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
  return useTaskOption(
    () => sessions.get(sessionId())?.auto_resume !== false,
    (enabled) => sessions.setAutoResume(sessionId(), enabled),
  );
}

/** The two behaviours at a usage limit, as buttons that change the task's setting. */
export function AutoResumeChoice(props: { sessionId: string }) {
  const option = useAutoResume(() => props.sessionId);
  return (
    <TaskOptionChoice
      label="When the usage limit is reached"
      choices={LIMIT_BEHAVIOURS}
      option={option}
    />
  );
}
