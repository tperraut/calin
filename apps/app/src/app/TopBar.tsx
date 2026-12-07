import type { Session } from "@calin/client/gen/Session";
import { For, Show, useContext } from "solid-js";
import { taskStateOf } from "../model/task";
import { Chip } from "../ui/Chip";
import { Icon } from "../ui/Icon";
import { ariaKeys, IconButton } from "../ui/IconButton";
import { StateIcon } from "../ui/StateIcon";
import { Tooltip } from "../ui/Tooltip";
import { href, taskHref } from "./address";
import { AppDataContext } from "./data";
import { keysFor } from "./keys";
import { panelStyle } from "./panels";
import { useAddress } from "./useAddress";

/** The most characters of a task's title a tab shows; the tab's tooltip has the whole title. */
const MAX_TAB_CHARS = 32;

const tabTitle = (title: string): string =>
  title.length > MAX_TAB_CHARS ? `${title.slice(0, MAX_TAB_CHARS).trimEnd()}…` : title;

/** The desk's top bar: name and version, Search, New task, then the open tasks as tabs. */
export function TopBar() {
  const { health, sessions, ui } = useContext(AppDataContext);
  const address = useAddress();
  // An open tab whose task is gone or archived closes by itself.
  const open = () =>
    ui
      .openTasks()
      .map((id) => sessions.get(id))
      .filter((session): session is Session => session !== undefined && session.archived !== true);
  const current = () => {
    const here = address();
    return here.view === "task" ? here.task : undefined;
  };
  return (
    <header class="flex min-h-9 flex-none items-stretch border-b border-line bg-panel">
      <div
        style={panelStyle(ui.panelWidth("left"), "left")}
        // The right padding is the margin of the sections below (Section.tsx): New task ends where they end.
        class="flex flex-none items-center gap-2 border-r border-line pr-2 pl-4 text-[length:var(--t-title)] font-semibold"
      >
        <a href={href({ view: "inbox" })} class="text-text hover:text-text">
          Calin
        </a>
        <Show when={health()}>
          {(known) => (
            <span class="font-code text-mono font-normal text-muted">v{known().version}</span>
          )}
        </Show>
        <Show when={health()?.dry_run}>
          <Chip>dry run</Chip>
        </Show>
        {/* It looks like a field and opens the search page, whose own field takes the typing. */}
        <Tooltip text={`Search · ${keysFor("search")}`}>
          <a
            href={href({ view: "search" })}
            aria-label="Search"
            aria-keyshortcuts={ariaKeys(keysFor("search"))}
            // A container: the word shows only where it fits whole, else the magnifier stands alone.
            class="@container flex min-w-8 flex-1 items-center gap-2 rounded-small border border-line bg-window px-2 py-1 text-small font-normal text-muted hover:border-accent hover:text-muted"
          >
            <Icon name="search" size={14} />
            <span class="hidden whitespace-nowrap @min-[4.5rem]:inline">Search</span>
          </a>
        </Tooltip>
        <IconButton
          icon="newTask"
          label="New task"
          shortcut={keysFor("new")}
          variant="accent"
          href={href({ view: "new" })}
        />
      </div>
      <nav aria-label="Open tasks" class="flex min-w-0 overflow-x-auto">
        <For each={open()}>
          {(session) => (
            <a
              href={taskHref(session.id, "flow", address())}
              aria-current={current() === session.id ? "page" : undefined}
              title={session.title}
              class={[
                "flex flex-none items-center gap-2 border-r border-line px-4 py-2 whitespace-nowrap",
                current() === session.id
                  ? "bg-window text-text hover:text-text"
                  : "text-muted hover:text-text",
              ]}
            >
              <StateIcon state={taskStateOf(session)} size={14} />
              {tabTitle(session.title)}
            </a>
          )}
        </For>
      </nav>
    </header>
  );
}
