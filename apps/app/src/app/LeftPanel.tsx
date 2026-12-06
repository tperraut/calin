import { Show, useContext } from "solid-js";
import { GitHubSection } from "../features/github";
import { SettingsMenu } from "../features/settings";
import { CurrentTasks } from "../features/tasks";
import { AppDataContext } from "./data";
import { panelStyle } from "./panels";
import { useAddress } from "./useAddress";

/** The desk's left panel: GitHub and Current tasks, or the settings menu on a settings page. */
export function LeftPanel() {
  const address = useAddress();
  const { ui } = useContext(AppDataContext);
  return (
    <nav
      aria-label={address().view === "settings" ? "Settings" : "Work"}
      style={panelStyle(ui.panelWidth("left"), "left")}
      class="flex-none overflow-y-auto border-r border-line bg-panel py-1 pb-4"
    >
      <Show when={address().view !== "settings"} fallback={<SettingsMenu />}>
        <GitHubSection />
        <CurrentTasks />
      </Show>
    </nav>
  );
}
