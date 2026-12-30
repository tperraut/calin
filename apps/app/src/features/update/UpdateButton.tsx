import { Show, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import { Button } from "../../ui/Button";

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
