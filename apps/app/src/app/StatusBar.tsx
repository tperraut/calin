import { onSettled, Show, useContext } from "solid-js";
import { doctorOf } from "../features/settings/doctor";
import { UpdateStatusIcon } from "../features/update";
import { IconButton } from "../ui/IconButton";
import { TaskCounts, TodayCost, UsageArea } from "./Counts";
import { href } from "./address";
import { AppDataContext } from "./data";
import { GcloudButton } from "./GcloudSignIn";
import { keysFor } from "./keys";
import { MemoryUse } from "./MemoryUse";

/**
 * The desk's status bar: panel toggles, running / need you / to review, Google Cloud and an update of Calin, the plan's use per
 * provider in the middle (each window with its time left), then the day's cost, the home
 * terminal, scheduled tasks, Doctor and Settings.
 */
export function StatusBar() {
  const { ui, scheduled, api } = useContext(AppDataContext);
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
    <footer class="flex flex-none items-center gap-4 border-t border-line bg-panel px-4 py-1 max-[1112px]:gap-2 text-small text-muted">
      {/* Both sides take the same share of the bar, so the plan's use stays in its middle. */}
      <div class="flex flex-1 items-center gap-4 max-[1112px]:gap-2">
        <IconButton
          icon="leftPanel"
          label="Show or hide the left panel"
          tooltip={`Left panel · ${keysFor("left", ui.shortcuts())}`}
          tooltipPlacement="above"
          pressed={!ui.isHidden("left")}
          onClick={() => ui.togglePanel("left")}
        />
        <TaskCounts />
        <GcloudButton placement="above" />
        <UpdateStatusIcon />
      </div>
      {/* The plan's use sits in the middle, each window with its time left beside it. */}
      <UsageArea cost={false} times class="flex-none" />
      <div class="@container flex min-w-0 flex-1 items-center justify-end gap-4 max-[1112px]:gap-2">
        <MemoryUse />
        <a
          href={href({ view: "settings", page: "usage" })}
          class="text-muted hover:text-text"
          data-usage-cost=""
        >
          <TodayCost />
        </a>
        <div class="flex gap-1">
          <IconButton
            icon="terminal"
            label="Home terminal"
            shortcut={keysFor("home", ui.shortcuts())}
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
            tooltip={`Right panel · ${keysFor("right", ui.shortcuts())}`}
            tooltipPlacement="above"
            pressed={!ui.isHidden("right")}
            onClick={() => ui.togglePanel("right")}
          />
        </div>
      </div>
    </footer>
  );
}
