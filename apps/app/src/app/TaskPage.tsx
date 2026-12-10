import { useNavigate } from "@solidjs/router";
import { Dynamic } from "@solidjs/web";
import { createEffect, createMemo, createSignal, Show, useContext } from "solid-js";
import { ArtifactsTool } from "../features/artifacts";
import { WorkDialog } from "../features/github";
import { ChangesTool } from "../features/changes";
import { EditorTool } from "../features/editor";
import { FlowTool, TaskStop, TaskTitle } from "../features/flow";
import { ShipTool } from "../features/ship";
import { TerminalTool } from "../features/terminal";
import { taskStateOf } from "../model/task";
import { StateTag } from "../ui/StateIcon";
import { Tabs } from "../ui/Tabs";
import { href, toolHref, TOOLS, type Tool } from "./address";
import { BoxShownContext } from "../features/flow/boxShown";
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
  // Memos: the address changes on every move inside the task (a panel tab, an open file), and
  // an effect does not compare what it is given. A tool that starts again "when the task
  // changes" must not start again for the same task.
  const task = createMemo(() => {
    const here = address();
    return here.view === "task" ? here.task : "";
  });
  const tool = createMemo((): Tool => {
    const here = address();
    return here.view === "task" ? here.tool : "flow";
  });
  const session = () => sessions.get(task());
  const [boxShown, setBoxShown] = createSignal(false);
  const opened = createMemo(() => {
    const here = address();
    if (here.view !== "task") return undefined;
    if (here.pull !== undefined) return { list: "pulls" as const, param: here.pull };
    if (here.issue !== undefined) return { list: "issues" as const, param: here.issue };
    return undefined;
  });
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
        {/* Stop task is in the message box when it is on screen, else here. */}
        <Show when={session() !== undefined && !boxShown()}>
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
        <BoxShownContext value={setBoxShown}>
          <Dynamic component={TOOL_VIEW[tool()]} task={task()} />
        </BoxShownContext>
      </div>
      {/* A pull request or an issue of the task, at full size over it: the task stays open. */}
      <Show when={opened()}>
        {(work) => (
          <WorkDialog
            list={work().list}
            param={work().param}
            onClose={() => {
              const here = address();
              if (here.view === "task")
                navigate(href({ ...here, pull: undefined, issue: undefined }), { replace: true });
            }}
          />
        )}
      </Show>
    </div>
  );
}
