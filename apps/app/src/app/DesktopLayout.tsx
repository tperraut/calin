import type { JSX } from "@solidjs/web";
import { Show, useContext } from "solid-js";
import { AppDataContext } from "./data";
import { LeftPanel } from "./LeftPanel";
import { RightPanel } from "./RightPanel";
import { StatusBar } from "./StatusBar";
import { TopBar } from "./TopBar";
import { useAddress } from "./useAddress";

/** The desk: top bar, left panel (280 px), centre, right panel of a task (360 px), status bar. */
export function DesktopLayout(props: { children: JSX.Element }) {
  const { ui } = useContext(AppDataContext);
  const address = useAddress();
  const task = () => {
    const here = address();
    return here.view === "task" ? here.task : undefined;
  };
  return (
    <div class="flex h-full flex-col">
      <TopBar />
      <div class="flex min-h-0 flex-1">
        <Show when={!ui.isHidden("left")}>
          <LeftPanel />
        </Show>
        <main class="flex min-w-0 flex-1 flex-col overflow-y-auto">{props.children}</main>
        <Show when={ui.isHidden("right") ? undefined : task()}>
          {(id) => <RightPanel task={id()} />}
        </Show>
      </div>
      <StatusBar />
    </div>
  );
}
