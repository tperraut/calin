import type { Session } from "@calin/client/gen/Session";
import { Show } from "solid-js";
import { taskHref } from "../../app/address";
import { useAddress } from "../../app/useAddress";
import { isPinned, PINNING_AVAILABLE, setPinned } from "../../model/pins";
import { pullRequestCount, taskStateOf } from "../../model/task";
import { IconButton } from "../../ui/IconButton";
import { StateIcon } from "../../ui/StateIcon";

/**
 * One task in the list, on two lines: its state and full title (a link to the task), then its
 * repo count, pull request count, pin and archive.
 */
export function TaskRow(props: { session: Session; onArchive: (session: Session) => void }) {
  const address = useAddress();
  const selected = () => {
    const here = address();
    return here.view === "task" && here.task === props.session.id;
  };
  const pinned = () => isPinned(props.session);
  return (
    <div
      class={[
        "border-t border-divider bg-panel desk:border-t-0 desk:bg-transparent",
        { "bg-selected shadow-[inset_2px_0_0_var(--c-accent)] desk:bg-selected": selected() },
      ]}
    >
      <a
        href={taskHref(props.session.id, "flow", address())}
        aria-current={selected() ? "page" : undefined}
        class="flex items-start gap-2 px-3 pt-3 pb-1 text-body text-text hover:text-text desk:pt-2 desk:pr-2"
      >
        <span class="flex h-5 flex-none items-center">
          <StateIcon state={taskStateOf(props.session)} />
        </span>
        <span class="min-w-0">{props.session.title}</span>
      </a>
      <div class="flex items-center gap-1 pr-1 pb-1 pl-7 desk:pr-2 desk:pl-2">
        <IconButton icon="repo" label="Repos" tooltip="Repos and worktrees">
          {props.session.attached_repos.length}
        </IconButton>
        <IconButton icon="pullRequest" label="Pull requests">
          {pullRequestCount(props.session)}
        </IconButton>
        <span class="flex-1" />
        <Show
          when={PINNING_AVAILABLE}
          fallback={
            <IconButton
              icon="pin"
              label="Pin to the top"
              tooltip="Pin to the top: not available yet"
              disabled
            />
          }
        >
          <IconButton
            icon="pin"
            label={pinned() ? "Unpin" : "Pin to the top"}
            pressed={pinned()}
            onClick={() => void setPinned(props.session, !pinned())}
          />
        </Show>
        <IconButton icon="archive" label="Archive" onClick={() => props.onArchive(props.session)} />
      </div>
    </div>
  );
}
