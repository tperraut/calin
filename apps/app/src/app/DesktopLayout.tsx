import type { JSX } from "@solidjs/web";
import { Show, useContext } from "solid-js";
import { AppDataContext } from "./data";
import { LeftPanel } from "./LeftPanel";
import { PanelSplitter } from "./panels";
import { RightPanel } from "./RightPanel";
import { StatusBar } from "./StatusBar";
import { TopBar } from "./TopBar";
import { useAddress } from "./useAddress";

/** The desk: top bar, left panel, centre, right panel of a task, status bar; both panels
 * are as wide as the user dragged them (280 and 360 px at first). */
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
          <PanelSplitter side="left" />
        </Show>
        <main class="flex min-w-0 flex-1 flex-col overflow-y-auto">{props.children}</main>
        <Show when={ui.isHidden("right") ? undefined : task()}>
          {(id) => (
            <>
              <PanelSplitter side="right" />
              <RightPanel task={id()} />
            </>
          )}
        </Show>
      </div>
      <StatusBar />
    </div>
  );
}
