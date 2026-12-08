// The advisor option of a task (docs/guide.md, "Advisor"), as the Info panel shows it. It is read
// when the main agent starts, so a change here never touches an agent that is running.
import { Show, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import { ADVISOR_CHOICES } from "../../model/choices";
import { TaskOptionChoice, useTaskOption } from "./TaskOption";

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

/** The two choices as buttons that change the task's setting, with what a change does. */
export function AdvisorChoice(props: { sessionId: string }) {
  const problem = useAdvisorProblem();
  // A hook runs in the component body: a prop expression is read later, outside the owner.
  const option = useAdvisor(() => props.sessionId);
  return (
    <div class="flex flex-col gap-2">
      <span class="text-muted">{ADVISOR_HELP}</span>
      <TaskOptionChoice
        label="Advisor"
        choices={ADVISOR_CHOICES}
        option={option}
        disabled={problem() !== undefined}
      />
      <Show
        when={problem()}
        fallback={
          <span class="text-small text-muted">
            A change applies from the main agent's next start; an agent that is running keeps what
            it started with.
          </span>
        }
      >
        {(why) => <span class="text-small text-error">Unavailable: {why()}.</span>}
      </Show>
    </div>
  );
}
