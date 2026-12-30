import { Show, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import { Button } from "../../ui/Button";
import { IconBadge } from "../../ui/IconBadge";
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

/** The same as an icon: plain with a badge among the icons of the status bar, else filled. */
export function UpdateIcon(props: { placement: Placement; plain?: boolean }) {
  const { updates } = useContext(AppDataContext);
  return (
    <Show when={updates.status()?.available}>
      {(available) => (
        <IconButton
          icon="updateCalin"
          variant={props.plain === true ? "plain" : "primary"}
          label={`New calin version ${available().version} available !`}
          tooltipPlacement={props.placement === "above" ? "above" : "below"}
          onClick={() => updates.openDialog()}
        >
          <Show when={props.plain}>
            <IconBadge tone="error" part="update-badge" />
          </Show>
        </IconButton>
      )}
    </Show>
  );
}
