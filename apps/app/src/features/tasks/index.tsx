// The tasks lot's screens: the Current tasks section of the left panel, and the inbox (`/`):
// the task list on a phone, the new-task page in the centre on a desk. While nothing is set up
// (no repo, no coding tool) the desk's centre shows the set-up instead, and the phone says so.
import { Show, useContext } from "solid-js";
import { TaskCounts, UsageArea } from "../../app/Counts";
import { href } from "../../app/address";
import { AppDataContext } from "../../app/data";
import { FormFactorContext } from "../../app/formFactor";
import { GcloudButton } from "../../app/GcloudSignIn";
import { Icon } from "../../ui/Icon";
import { NewTaskPage } from "../newtask";
import { FirstRun, needsSetup, useMachine } from "../setup";
import { CurrentTasks } from "./CurrentTasks";

export { CurrentTasks } from "./CurrentTasks";

/** `/`: on a phone, the counts and the task list; on a desk the list is already on the left. */
export function InboxPage() {
  const { desk } = useContext(FormFactorContext);
  const { health } = useContext(AppDataContext);
  const machine = useMachine();
  const unset = () => needsSetup(machine, health());
  return (
    <Show
      when={!desk()}
      fallback={
        <Show
          when={unset()}
          // Home on a desk is the new-task page: the tasks are already on the left.
          fallback={<NewTaskPage />}
        >
          <FirstRun machine={machine} />
        </Show>
      }
    >
      <div class="flex flex-wrap gap-x-4 gap-y-1 border-b border-line px-4 py-3 text-small text-muted">
        <TaskCounts />
        <UsageArea align="start" class="basis-full" />
        {/* The bottom bar has no room for a sixth place; the phone reaches the shell from here. */}
        <div class="ml-auto flex items-center gap-3">
          <GcloudButton placement="below" />
          <a
            href={href({ view: "terminal" })}
            class="flex min-h-11 items-center gap-1 text-muted hover:text-text"
          >
            <Icon name="terminal" size={16} />
            Home terminal
          </a>
        </div>
      </div>
      <Show when={unset()}>
        <p class="m-0 border-b border-line px-4 py-3 text-small">
          Calin has nothing to work with yet: no repo or no coding tool.{" "}
          <a href={href({ view: "setup" })}>Set up</a>
        </p>
      </Show>
      <div class="py-2">
        <CurrentTasks />
      </div>
    </Show>
  );
}
