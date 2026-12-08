import { onSettled, Show, useContext } from "solid-js";
import { doctorOf } from "../features/settings/doctor";
import { IconButton } from "../ui/IconButton";
import { Tooltip } from "../ui/Tooltip";
import { Quotas, TaskCounts, TodayCost } from "./Counts";
import { href } from "./address";
import { AppDataContext } from "./data";
import { keysFor } from "./keys";

/**
 * The desk's status bar: panel toggles, running / need you / to review, the app's name and
 * version in the middle, the day's cost and the plan's quotas, scheduled tasks, Doctor and
 * Settings.
 */
export function StatusBar() {
  const { ui, scheduled, api, health } = useContext(AppDataContext);
  const scheduledTip = () => {
    const count = scheduled();
    return count === undefined ? "Scheduled tasks" : `Scheduled tasks: ${count}`;
  };
  const doctor = doctorOf(api);
  onSettled(() => {
    void doctor.run();
  });
  const warnings = () => doctor.warnings() ?? 0;
  const doctorTip = () =>
    warnings() === 0
      ? "Doctor"
      : `Doctor: ${warnings()} ${warnings() === 1 ? "warning" : "warnings"}`;
  return (
    <footer class="flex flex-none items-center gap-4 border-t border-line bg-panel px-4 py-1 text-small text-muted">
      {/* Both sides take the same share of the bar, so the name stays in its middle. */}
      <div class="flex flex-1 items-center gap-4">
        <IconButton
          icon="leftPanel"
          label="Show or hide the left panel"
          tooltip={`Left panel · ${keysFor("left")}`}
          tooltipPlacement="above"
          pressed={!ui.isHidden("left")}
          onClick={() => ui.togglePanel("left")}
        />
        <TaskCounts />
      </div>
      <a
        href={href({ view: "inbox" })}
        class="flex flex-none items-baseline gap-2 text-muted hover:text-text"
      >
        <span class="font-semibold">Calin</span>
        <Show when={health()}>
          {(known) => <span class="font-code text-mono">v{known().version}</span>}
        </Show>
      </a>
      <div class="flex flex-1 items-center justify-end gap-4">
        <Tooltip text="Usage: today's cost and the plan's limits" placement="above">
          <a
            href={href({ view: "settings", page: "usage" })}
            class="flex items-center gap-4 text-muted hover:text-text"
          >
            <TodayCost />
            <Quotas />
            <span class="sr-only">Usage</span>
          </a>
        </Tooltip>
        <div class="flex gap-1">
          <IconButton
            icon="terminal"
            label="Home terminal"
            shortcut={keysFor("home")}
            tooltipPlacement="above"
            href={href({ view: "terminal" })}
          />
          <IconButton
            icon="scheduled"
            label={scheduledTip()}
            tooltipPlacement="above"
            href={href({ view: "settings", page: "scheduled" })}
          />
          <IconButton
            icon="doctor"
            label={doctorTip()}
            tooltipPlacement="above"
            href={href({ view: "settings", page: "doctor" })}
          >
            <Show when={warnings() > 0}>
              <span class="text-small text-question">{warnings()}</span>
            </Show>
          </IconButton>
          <IconButton
            icon="settings"
            label="Settings"
            tooltipPlacement="above"
            href={href({ view: "settings", page: "behaviour" })}
          />
          <IconButton
            icon="rightPanel"
            label="Show or hide the right panel"
            tooltip={`Right panel · ${keysFor("right")}`}
            tooltipPlacement="above"
            pressed={!ui.isHidden("right")}
            onClick={() => ui.togglePanel("right")}
          />
        </div>
      </div>
    </footer>
  );
}
