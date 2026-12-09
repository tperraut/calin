import { Show, useContext } from "solid-js";
import { IconButton } from "../ui/IconButton";
import { href } from "./address";
import { AppDataContext } from "./data";
import { keysFor } from "./keys";
import { panelStyle } from "./panels";

/**
 * The desk's top bar: over the left panel, the app's name and version, then Search and New
 * task. Tasks are reached from the left panel; the bar holds no tabs.
 */
export function TopBar() {
  const { health, ui } = useContext(AppDataContext);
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
    </header>
  );
}
