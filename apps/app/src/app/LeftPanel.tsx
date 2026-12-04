import { Show } from "solid-js";
import { GitHubSection } from "../features/github";
import { SettingsMenu } from "../features/settings";
import { CurrentTasks } from "../features/tasks";
import { useAddress } from "./useAddress";

/** The desk's left panel: GitHub and Current tasks, or the settings menu on a settings page. */
export function LeftPanel() {
  const address = useAddress();
  return (
    <nav
      aria-label={address().view === "settings" ? "Settings" : "Work"}
      class="w-70 flex-none overflow-y-auto border-r border-line bg-panel py-1 pb-4"
    >
      <Show when={address().view !== "settings"} fallback={<SettingsMenu />}>
        <GitHubSection />
        <CurrentTasks />
      </Show>
    </nav>
  );
}
