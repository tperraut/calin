import type { AvailableUpdate } from "@calin/client/gen/AvailableUpdate";
import { Show, useContext } from "solid-js";
import { createAction } from "../../app/action";
import { AppDataContext } from "../../app/data";
import { whyNoChecks } from "../../app/updates";
import { useNow } from "../../app/useNow";
import { Button } from "../../ui/Button";
import { IconBadge } from "../../ui/IconBadge";
import { IconButton } from "../../ui/IconButton";
import { agoOf } from "../github/model";

/** Opens the update's dialog; nothing while no update is available. */
export function UpdateButton() {
  const { updates } = useContext(AppDataContext);
  return (
    <Show when={updates.status()?.available}>
      {(available) => (
        <Button
          variant="primary"
          size="small"
          label={`Update Calin to ${available().version}`}
          class="flex-none"
          onClick={() => updates.openDialog()}
        >
          Update
        </Button>
      )}
    </Show>
  );
}

const availableLabel = (available: AvailableUpdate) =>
  `New calin version ${available.version} available !`;

/** The same as a filled icon, for the phone's top bar. */
export function UpdateIcon() {
  const { updates } = useContext(AppDataContext);
  return (
    <Show when={updates.status()?.available}>
      {(available) => (
        <IconButton
          icon="updateCalin"
          variant="primary"
          label={availableLabel(available())}
          onClick={() => updates.openDialog()}
        />
      )}
    </Show>
  );
}

/** Always in the status bar: opens the update's dialog, or looks for an update when none is known. */
export function UpdateStatusIcon() {
  const { updates } = useContext(AppDataContext);
  const { busy, run } = createAction();
  const [now] = useNow(30_000);
  const available = () => updates.status()?.available ?? undefined;
  const label = () => {
    const update = available();
    return update === undefined ? "Look for a new version of Calin" : availableLabel(update);
  };
  const tooltip = () => {
    const status = updates.status();
    if (status === undefined || available() !== undefined) return label();
    const never = whyNoChecks(status);
    if (never !== undefined) return never;
    return status.checked_at === null
      ? label()
      : `${label()} · last checked ${agoOf(status.checked_at, now())}`;
  };
  return (
    <IconButton
      icon={busy() ? "refreshUsage" : "updateCalin"}
      label={label()}
      tooltip={tooltip()}
      tooltipPlacement="above"
      busy={busy()}
      disabled={available() === undefined && updates.status()?.checks === false}
      onClick={() => {
        if (available() === undefined) run(() => updates.checkAndShow());
        else updates.openDialog();
      }}
    >
      <Show when={available()}>
        <IconBadge tone="done" part="update-badge" />
      </Show>
    </IconButton>
  );
}
