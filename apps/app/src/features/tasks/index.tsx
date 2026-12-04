// The tasks lot's screens: the Current tasks section of the left panel, and the inbox (`/`):
// the task list on a phone, a short welcome in the centre on a desk.
import { Show, useContext } from "solid-js";
import { Quotas, TaskCounts } from "../../app/Counts";
import { href } from "../../app/address";
import { FormFactorContext } from "../../app/formFactor";
import { CurrentTasks } from "./CurrentTasks";

export { CurrentTasks } from "./CurrentTasks";

/** `/`: on a phone, the counts and the task list; on a desk the list is already on the left. */
export function InboxPage() {
  const { desk } = useContext(FormFactorContext);
  return (
    <Show
      when={!desk()}
      fallback={
        <div class="flex flex-col items-start gap-2 p-6 text-muted">
          <p class="m-0">Choose a task on the left, or start a new one.</p>
          <a href={href({ view: "new" })}>New task</a>
        </div>
      }
    >
      <div class="flex flex-wrap gap-x-4 gap-y-1 border-b border-line px-4 py-3 text-small text-muted">
        <TaskCounts />
        <Quotas compact />
      </div>
      <div class="py-2">
        <CurrentTasks />
      </div>
    </Show>
  );
}
