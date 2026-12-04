import { useContext } from "solid-js";
import { IconButton } from "../ui/IconButton";
import { Quotas, TaskCounts, TodayCost } from "./Counts";
import { href } from "./address";
import { AppDataContext } from "./data";

/**
 * The desk's status bar: panel toggles, running / need you / to review, the day's cost and the
 * plan's quotas, scheduled tasks, Doctor and Settings.
 */
export function StatusBar() {
  const { ui, scheduled } = useContext(AppDataContext);
  const scheduledTip = () => {
    const count = scheduled();
    return count === undefined ? "Scheduled tasks" : `Scheduled tasks: ${count}`;
  };
  return (
    <footer class="flex flex-none items-center gap-4 border-t border-line bg-panel px-4 py-1 text-small text-muted">
      <IconButton
        icon="leftPanel"
        label="Show or hide the left panel"
        tooltip="Left panel · ALT E"
        tooltipPlacement="above"
        pressed={!ui.isHidden("left")}
        onClick={() => ui.togglePanel("left")}
      />
      <TaskCounts />
      <span class="flex-1" />
      <TodayCost />
      <Quotas />
      <div class="flex gap-1">
        <IconButton
          icon="scheduled"
          label={scheduledTip()}
          tooltipPlacement="above"
          href={href({ view: "settings", page: "scheduled" })}
        />
        <IconButton
          icon="doctor"
          label="Doctor"
          tooltipPlacement="above"
          href={href({ view: "settings", page: "doctor" })}
        />
        <IconButton
          icon="settings"
          label="Settings"
          tooltipPlacement="above"
          href={href({ view: "settings", page: "behaviour" })}
        />
        <IconButton
          icon="rightPanel"
          label="Show or hide the right panel"
          tooltip="Right panel · ALT A"
          tooltipPlacement="above"
          pressed={!ui.isHidden("right")}
          onClick={() => ui.togglePanel("right")}
        />
      </div>
    </footer>
  );
}
