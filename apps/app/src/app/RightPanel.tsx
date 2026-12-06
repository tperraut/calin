import { Dynamic } from "@solidjs/web";
import { useContext } from "solid-js";
import { ChangesPanel } from "../features/changes";
import { FilesPanel, InfoPanel } from "../features/details";
import { AgentsPanel } from "../features/flow";
import { Tabs } from "../ui/Tabs";
import { href, PANEL_LABEL, PANELS, type Panel } from "./address";
import { AppDataContext } from "./data";
import { panelStyle } from "./panels";
import { useAddress } from "./useAddress";

/** What each right-panel tab shows, from the lot that owns it. */
const PANEL_VIEW = {
  info: InfoPanel,
  changes: ChangesPanel,
  files: FilesPanel,
  agents: AgentsPanel,
} as const satisfies Record<Panel, unknown>;

/** The desk's right panel of a task: Info, Changes, Files, Agents; the open tab is in the URL. */
export function RightPanel(props: { task: string }) {
  const address = useAddress();
  const { ui } = useContext(AppDataContext);
  const panel = (): Panel => {
    const here = address();
    return here.view === "task" ? here.panel : "info";
  };
  const panelHref = (tab: Panel): string => {
    const here = address();
    return here.view === "task" ? href({ ...here, panel: tab }) : href({ view: "inbox" });
  };
  return (
    <aside
      aria-label="Task details"
      style={panelStyle(ui.panelWidth("right"), "right")}
      class="flex-none overflow-y-auto border-l border-line bg-panel pb-4"
    >
      <Tabs
        label="Task details"
        selected={panel()}
        class="border-b border-line px-1"
        items={PANELS.map((tab) => ({ id: tab, label: PANEL_LABEL[tab], href: panelHref(tab) }))}
      />
      <Dynamic component={PANEL_VIEW[panel()]} task={props.task} />
    </aside>
  );
}
