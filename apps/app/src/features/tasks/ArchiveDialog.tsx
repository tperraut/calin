import { Show } from "solid-js";
import { CleanupDialog } from "../cleanup/CleanupDialog";
import type { TaskActions } from "./actions";

/** The clean-up offered while a merged task is archived: Archive and clean up, Archive only, Cancel. */
export function ArchiveDialog(props: { actions: TaskActions }) {
  return (
    <Show when={props.actions.pending()} keyed>
      {(pending) => (
        <CleanupDialog
          mode="archive"
          plan={pending.plan}
          run={(items, discard) => {
            props.actions.archiveAndClean(pending.session, items, discard);
            return Promise.resolve(undefined);
          }}
          archiveOnly={() => props.actions.archiveOnly(pending.session)}
          onClose={props.actions.closeArchive}
        />
      )}
    </Show>
  );
}
