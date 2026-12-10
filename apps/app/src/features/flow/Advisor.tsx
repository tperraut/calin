// The advisor option of a task (docs/guide.md, "Advisor"), as the Info panel and the new-task
// page show it. It is read when the main agent starts, so a change here never touches an agent
// that is running.
import { Show, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import { TaskOptionChoice, useTaskOption, type TaskOptionState } from "./TaskOption";

/** Whether the task's main agent may use its advisor; off unless the task turned it on. */
export function useAdvisor(sessionId: () => string) {
  const { sessions } = useContext(AppDataContext);
  return useTaskOption(
    () => sessions.get(sessionId())?.advisor === true,
    (enabled) => sessions.setAdvisor(sessionId(), enabled),
  );
}

/** What the option does, once, for the new-task page and the Info panel. */
export const ADVISOR_HELP =
  "A stronger model the main agent can consult. It costs more: every consultation reads the whole conversation again. Only the Claude Code settings of this machine decide whether an advisor exists at all.";

/** Why the option cannot take effect on this server, when the server's own environment says so. */
export function useAdvisorProblem() {
  const { health } = useContext(AppDataContext);
  return () => health()?.advisor_problem ?? undefined;
}

/** The advisor as a check box with what it does; `fresh` for a task not started yet. */
export function AdvisorChoice(props: { option: TaskOptionState; fresh?: boolean }) {
  const problem = useAdvisorProblem();
  return (
    <TaskOptionChoice
      label="Advisor for the main agent"
      option={props.option}
      disabled={problem() !== undefined}
    >
      <span class="text-small text-muted">{ADVISOR_HELP}</span>
      <Show
        when={problem()}
        fallback={
          <Show when={props.fresh !== true}>
            <span class="text-small text-muted">
              A change applies from the main agent's next start; an agent that is running keeps what
              it started with.
            </span>
          </Show>
        }
      >
        {(why) => <span class="text-small text-error">Unavailable: {why()}.</span>}
      </Show>
    </TaskOptionChoice>
  );
}
