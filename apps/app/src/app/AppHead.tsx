import { Show, useContext } from "solid-js";
import { UpdateButton } from "../features/update";
import { IconButton } from "../ui/IconButton";
import { href } from "./address";
import { AppDataContext } from "./data";
import { keysFor } from "./keys";
import { versionName } from "./updates";

/**
 * The head of the desk's left panel: the app's name and version, Update when there is one, then Settings, Search and New task. The
 * desk has no bar across the top, so the page starts at the top of the window.
 */
export function AppHead() {
  const { health, ui } = useContext(AppDataContext);
  return (
    // The side paddings are the margins of the sections below (Section.tsx): New task ends
    // where they do.
    <header class="flex flex-none items-center gap-2 border-b border-line p-2">
      {/* The app's name and version, in the corner; the name goes home. With Update beside it,
          or under it in a narrow panel, it takes the room the buttons leave, which puts them at the
          other end of the head. */}
      <div class="flex min-w-0 flex-1 flex-wrap items-center gap-x-2 gap-y-1 px-2">
        <a href={href({ view: "inbox" })} class="min-w-0 truncate text-muted hover:text-text">
          <span class="font-semibold">Calin</span>
          <Show when={health()}>
            {(known) => (
              <>
                {" - "}
                <span class="font-code text-mono">{versionName(known().version)}</span>
              </>
            )}
          </Show>
        </a>
        <UpdateButton />
      </div>
      {/* Three buttons of one size: Settings, Search (the search page) and New task (the form). */}
      <IconButton
        icon="settings"
        label="Settings"
        variant="large"
        class="size-9"
        href={href({ view: "settings" })}
      />
      <IconButton
        icon="search"
        label="Search"
        shortcut={keysFor("search", ui.shortcuts())}
        variant="large"
        class="size-9"
        href={href({ view: "search" })}
      />
      <IconButton
        icon="newTask"
        label="New task"
        shortcut={keysFor("new", ui.shortcuts())}
        variant="primary"
        class="size-9"
        href={href({ view: "new" })}
      />
    </header>
  );
}
