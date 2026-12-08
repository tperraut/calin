import { useNavigate } from "@solidjs/router";
import { Dynamic } from "@solidjs/web";
import { createEffect, Show, useContext } from "solid-js";
import { ArtifactsTool } from "../features/artifacts";
import { ChangesTool } from "../features/changes";
import { EditorTool } from "../features/editor";
import { FlowTool, TaskEffort, TaskStop, TaskTitle } from "../features/flow";
import { ShipTool } from "../features/ship";
import { TerminalTool } from "../features/terminal";
import { taskStateOf } from "../model/task";
import { StateTag } from "../ui/StateIcon";
import { Tabs } from "../ui/Tabs";
import { toolHref, TOOLS, type Tool } from "./address";
import { TOOL_LOOK } from "./tools";
import { AppDataContext } from "./data";
import { isBare, placeOf, restoredAddress } from "./place";
import { TASK_AT } from "./ui";
import { useAddress } from "./useAddress";

/** What each tool shows, from the lot that owns it. */
const TOOL_VIEW = {
  flow: FlowTool,
  changes: ChangesTool,
  ship: ShipTool,
  terminal: TerminalTool,
  editor: EditorTool,
  artifacts: ArtifactsTool,
} as const satisfies Record<Tool, unknown>;

/** `/tasks/:task/:tool?`: the task's title and state, its tools as icon tabs, the open tool. */
export function TaskPage() {
  const { sessions, ui } = useContext(AppDataContext);
  const address = useAddress();
  const navigate = useNavigate();
  const task = () => {
    const here = address();
    return here.view === "task" ? here.task : "";
  };
  const tool = (): Tool => {
    const here = address();
    return here.view === "task" ? here.tool : "flow";
  };
  const session = () => sessions.get(task());
  const agent = () => {
    const here = address();
    return here.view === "task" ? here.agent : undefined;
  };
  // A task opened here becomes a tab of the top bar.
  createEffect(
    () => (session() === undefined ? undefined : task()),
    (id) => {
      if (id !== undefined) ui.openTask(id);
    },
  );
  // Coming back to a task (from another screen or task) with a bare address opens it where the
  // user left it; moving inside the task never does, so a click on "Flow" still shows the flow.
  let arrivedAt: string | undefined;
  createEffect(address, (here) => {
    if (here.view !== "task") return;
    const arriving = arrivedAt !== here.task;
    arrivedAt = here.task;
    if (arriving && isBare(here)) {
      const back = restoredAddress(here.task, ui.place(here.task, TASK_AT));
      if (back !== undefined) {
        navigate(back, { replace: true });
        return;
      }
    }
    ui.setPlace(here.task, TASK_AT, placeOf(here));
  });
  return (
    <div class="flex min-h-0 flex-1 flex-col">
      <div class="flex flex-wrap items-center gap-2 border-b border-line px-4 py-3">
        {/* On a phone the top bar names the task. */}
        <div class="hidden min-w-0 desk:block">
          <TaskTitle
            task={task()}
            title={session()?.title}
            fallback={sessions.loaded() ? "No such task" : "Loading…"}
          />
        </div>
        <Show when={session()}>{(known) => <StateTag state={taskStateOf(known())} />}</Show>
        <Show when={session()}>
          <TaskEffort task={task()} agent={agent()} />
          <TaskStop task={task()} />
        </Show>
        <span class="flex-1" />
        <Tabs
          label="Task tools"
          selected={tool()}
          items={TOOLS.map((id) => ({
            id,
            label: TOOL_LOOK[id].label,
            icon: TOOL_LOOK[id].icon,
            tooltip: TOOL_LOOK[id].tooltip,
            href: toolHref(task(), id, address()),
          }))}
        />
      </div>
      {/* On a phone the page itself scrolls, so a tool's sticky bar sticks to the screen. */}
      <div class="min-h-0 flex-1 desk:overflow-y-auto">
        <Dynamic component={TOOL_VIEW[tool()]} task={task()} />
      </div>
    </div>
  );
}
