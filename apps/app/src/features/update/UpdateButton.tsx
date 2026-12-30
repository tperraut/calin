import { Show, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import { Button } from "../../ui/Button";
import { IconButton } from "../../ui/IconButton";
import type { Placement } from "../../ui/place";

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

/** The same as an icon, filled so that it stands out among the plain ones of a bar. */
export function UpdateIcon(props: { placement: Placement }) {
  const { updates } = useContext(AppDataContext);
  return (
    <Show when={updates.status()?.available}>
      {(available) => (
        <IconButton
          icon="updateCalin"
          variant="primary"
          size={18}
          label={`New calin version ${available().version} available !`}
          tooltipPlacement={props.placement === "above" ? "above" : "below"}
          class="desk:px-2! desk:py-1!"
          onClick={() => updates.openDialog()}
        />
      )}
    </Show>
  );
}
