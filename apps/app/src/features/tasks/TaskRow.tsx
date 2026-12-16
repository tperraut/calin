import type { Session } from "@calin/client/gen/Session";
import { createSignal, Show, useContext } from "solid-js";
import { taskHref } from "../../app/address";
import { FormFactorContext } from "../../app/formFactor";
import { useAddress } from "../../app/useAddress";
import { pullRequestCount, taskStateOf } from "../../model/task";
import { ActiveDuration } from "../../ui/ActiveDuration";
import { IconButton } from "../../ui/IconButton";
import { Popover } from "../../ui/Popover";
import { StateIcon } from "../../ui/StateIcon";
import { When } from "../github/Chips";
import { TaskDetails } from "./TaskDetails";

/** How long the pointer rests on a row before its card opens, and how long the card waits to close. */
export const CARD_OPEN_MS = 300;
export const CARD_CLOSE_MS = 250;

type Card = "closed" | "hover" | "held";

/**
 * One task in the list, on two lines: its state and title (a link to the task; one line, cut
 * when too long, whole in its tooltip), then its repo count, pull request count, its active
 * time, the time since it last stopped, pin and archive. On a desk the pointer resting on the row opens
 * the task's card to the right (repos, pull requests, editors); the counts hold it open. On a
 * phone the counts open the same content under the row.
 */
export function TaskRow(props: {
  session: Session;
  onArchive: (session: Session) => void;
  onPin: (session: Session, pinned: boolean) => void;
}) {
  const address = useAddress();
  const { desk } = useContext(FormFactorContext);
  const [card, setCard] = createSignal<Card>("closed");
  const [row, setRow] = createSignal<HTMLElement | undefined>();
  let timer: ReturnType<typeof setTimeout> | undefined;
  const after = (ms: number, next: Card) => {
    clearTimeout(timer);
    timer = setTimeout(() => setCard(next), ms);
  };
  const selected = () => {
    const here = address();
    return here.view === "task" && here.task === props.session.id;
  };
  const pinned = () => props.session.pinned === true;
  const holds = () => card() === "held";
  const toggleCard = () => {
    clearTimeout(timer);
    setCard(holds() ? "closed" : "held");
  };
  const close = () => {
    clearTimeout(timer);
    setCard("closed");
  };
  return (
    <div
      ref={(element) => setRow(element)}
      class={[
        "border-t border-divider bg-panel desk:border-t-0 desk:bg-transparent",
        { "bg-selected shadow-[inset_2px_0_0_var(--c-accent)] desk:bg-selected": selected() },
      ]}
      onPointerEnter={(event) => {
        if (desk() && event.pointerType !== "touch" && card() === "closed")
          after(CARD_OPEN_MS, "hover");
        else clearTimeout(timer);
      }}
      onPointerLeave={() => {
        if (card() === "hover") after(CARD_CLOSE_MS, "closed");
        else if (card() === "closed") clearTimeout(timer);
      }}
    >
      <a
        href={taskHref(props.session.id, "flow", address())}
        aria-current={selected() ? "page" : undefined}
        title={props.session.title}
        class="flex items-center gap-2 px-3 pt-3 pb-1 text-body text-text hover:text-text desk:pt-2 desk:pr-2"
      >
        <span class="flex h-5 flex-none items-center">
          <StateIcon state={taskStateOf(props.session)} />
        </span>
        <span class="min-w-0 truncate">{props.session.title}</span>
      </a>
      <div class="flex items-center gap-1 pr-1 pb-1 pl-7 desk:pr-2 desk:pl-2">
        <IconButton icon="repo" label="Repos" tooltip="Repos and worktrees" onClick={toggleCard}>
          {props.session.attached_repos.length}
        </IconButton>
        <IconButton icon="pullRequest" label="Pull requests" onClick={toggleCard}>
          {pullRequestCount(props.session)}
        </IconButton>
        <span class="flex-1" />
        <ActiveDuration time={props.session.active_time} class="px-1 text-small text-muted" />
        {/* A task that works has not stopped: the time is that of its last stop. */}
        <Show when={props.session.status !== "running"}>
          <span class="px-1 text-small" aria-label="Stopped">
            <When at={props.session.updated_at} />
          </span>
        </Show>
        <IconButton
          icon="pin"
          label={pinned() ? "Unpin" : "Pin to the top"}
          pressed={pinned()}
          // The base colour of a plain icon button wins over `pressed`, so the pin names its own.
          class={pinned() ? "text-accent! hover:text-accent!" : undefined}
          onClick={() => props.onPin(props.session, !pinned())}
        />
        <IconButton icon="archive" label="Archive" onClick={() => props.onArchive(props.session)} />
      </div>
      <Show when={!desk() && holds()}>
        <div class="mx-3 mb-3 rounded-box border border-line bg-card p-3">
          <TaskDetails session={props.session} desk={false} onOpen={close} />
        </div>
      </Show>
      <Popover
        open={desk() && card() !== "closed"}
        anchor={row()}
        placement="right"
        label="Task details"
        onClose={close}
        onPointerEnter={() => clearTimeout(timer)}
        onPointerLeave={() => {
          if (card() === "hover") after(CARD_CLOSE_MS, "closed");
        }}
      >
        <span class="text-small font-semibold text-text">{props.session.title}</span>
        <TaskDetails session={props.session} desk={true} onOpen={close} />
      </Popover>
    </div>
  );
}
