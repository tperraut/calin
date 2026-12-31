import { Show } from "solid-js";
import { CleanupDialog } from "../cleanup/CleanupDialog";
import type { TaskActions } from "./actions";

/** The clean-up offered while a task that is merged, or has containers, is archived: Archive and clean up, Archive only, Cancel. */
export function ArchiveDialog(props: { actions: TaskActions }) {
  return (
    <Show when={props.actions.pending()} keyed>
      {(pending) => (
        <CleanupDialog
          plan={pending.plan}
          run={(choice) => {
            props.actions.archiveAndClean(pending.session, choice);
            return Promise.resolve(undefined);
          }}
          archiveOnly={() => props.actions.archiveOnly(pending.session)}
          onClose={props.actions.closeArchive}
        />
      )}
    </Show>
  );
}
