import type { Session } from "@calin/client/gen/Session";
import { For, Show, useContext } from "solid-js";
import { taskStateOf } from "../model/task";
import { IconButton } from "../ui/IconButton";
import { StateIcon } from "../ui/StateIcon";
import { href, taskHref } from "./address";
import { AppDataContext } from "./data";
import { keysFor } from "./keys";
import { panelStyle } from "./panels";
import { useAddress } from "./useAddress";

/** The most characters of a task's title a tab shows; the tab's tooltip has the whole title. */
const MAX_TAB_CHARS = 32;

const tabTitle = (title: string): string =>
  title.length > MAX_TAB_CHARS ? `${title.slice(0, MAX_TAB_CHARS).trimEnd()}…` : title;

/**
 * The desk's top bar: over the left panel, the app's name and version then Search and New task;
 * then the open tasks as tabs.
 */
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
        // The side paddings are the margins of the sections below (Section.tsx): New task ends
        // where they do.
        class="flex flex-none items-center gap-2 border-r border-line p-2"
      >
        {/* The app's name and version, in the corner; the name goes home. It takes the room the
            buttons leave, which puts them at the other end of the block. */}
        <a
          href={href({ view: "inbox" })}
          class="min-w-0 flex-1 truncate px-2 text-muted hover:text-text"
        >
          <span class="font-semibold">Calin</span>
          <Show when={health()}>
            {(known) => (
              <>
                {" - "}
                <span class="font-code text-mono">v{known().version}</span>
              </>
            )}
          </Show>
        </a>
        {/* Two buttons of one size: Search opens the search page, New task the form. */}
        <IconButton
          icon="search"
          label="Search"
          shortcut={keysFor("search")}
          variant="large"
          class="size-9"
          href={href({ view: "search" })}
        />
        <IconButton
          icon="newTask"
          label="New task"
          shortcut={keysFor("new")}
          variant="primary"
          class="size-9"
          href={href({ view: "new" })}
        />
      </div>
      <nav aria-label="Open tasks" class="flex min-w-0 flex-1 overflow-x-auto">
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
