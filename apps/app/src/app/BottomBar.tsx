import { For } from "solid-js";
import { Icon } from "../ui/Icon";
import type { IconName } from "../ui/icons";
import { Tooltip } from "../ui/Tooltip";
import { href, type Address } from "./address";
import { useAddress } from "./useAddress";

type Destination = { label: string; icon: IconName; to: string; covers: Address["view"][] };

/** The phone's five places, in order. */
export const DESTINATIONS: readonly Destination[] = [
  {
    label: "Inbox",
    icon: "inbox",
    to: href({ view: "inbox" }),
    covers: ["inbox", "task", "archived", "setup"],
  },
  {
    label: "GitHub: issues and pull requests",
    icon: "github",
    to: href({ view: "github", list: "pulls" }),
    covers: ["github"],
  },
  { label: "New task", icon: "newTask", to: href({ view: "new" }), covers: ["new"] },
  { label: "Search", icon: "search", to: href({ view: "search" }), covers: ["search"] },
  { label: "Settings", icon: "settings", to: href({ view: "settings" }), covers: ["settings"] },
];

/** The phone's bottom bar: Inbox, GitHub, New task, Search, Settings, each with a tooltip on a long press. */
export function BottomBar() {
  const address = useAddress();
  return (
    <nav aria-label="Sections" class="flex flex-none border-t border-line bg-panel">
      <For each={DESTINATIONS}>
        {(destination) => {
          const on = () => destination.covers.includes(address().view);
          return (
            <Tooltip text={destination.label} placement="above">
              <a
                href={destination.to}
                aria-label={destination.label}
                aria-current={on() ? "page" : undefined}
                class={[
                  "flex min-h-11 flex-1 items-center justify-center px-1 py-3 select-none [-webkit-touch-callout:none]",
                  on()
                    ? "text-text shadow-[inset_0_2px_0_var(--c-accent)] hover:text-text"
                    : "text-muted hover:text-text",
                ]}
              >
                <Icon name={destination.icon} size={20} />
              </a>
            </Tooltip>
          );
        }}
      </For>
    </nav>
  );
}
