import { Dynamic } from "@solidjs/web";
import { createEffect, Show, useContext } from "solid-js";
import { ArtifactsTool } from "../features/artifacts";
import { ChangesTool } from "../features/changes";
import { EditorTool } from "../features/editor";
import { FlowTool, TaskEffort, TaskTitle } from "../features/flow";
import { ShipTool } from "../features/ship";
import { TerminalTool } from "../features/terminal";
import { taskStateOf } from "../model/task";
import { Chip } from "../ui/Chip";
import { STATE_LOOK } from "../ui/states";
import { Tabs } from "../ui/Tabs";
import { taskHref, TOOLS, type Tool } from "./address";
import { TOOL_LOOK } from "./tools";
import { AppDataContext } from "./data";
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
        <Show when={session()}>
          {(known) => (
            <Chip color={STATE_LOOK[taskStateOf(known())].color}>
              {STATE_LOOK[taskStateOf(known())].label}
            </Chip>
          )}
        </Show>
        <Show when={session()}>
          <TaskEffort task={task()} agent={agent()} />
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
            href: taskHref(task(), id, address()),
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
