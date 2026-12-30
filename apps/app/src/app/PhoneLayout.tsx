import type { JSX } from "@solidjs/web";
import { Show, useContext } from "solid-js";
import { UpdateIcon } from "../features/update";
import { Icon } from "../ui/Icon";
import { BottomBar } from "./BottomBar";
import { AppDataContext } from "./data";
import { phoneHeading } from "./titles";
import { useAddress } from "./useAddress";

/** The phone: one column, a top bar with Back, the page, the bottom bar. Nothing scrolls sideways. */
export function PhoneLayout(props: { children: JSX.Element }) {
  const { sessions } = useContext(AppDataContext);
  const address = useAddress();
  const heading = () => {
    const here = address();
    return phoneHeading(here, here.view === "task" ? sessions.get(here.task)?.title : undefined);
  };
  return (
    <div class="flex h-full flex-col overflow-hidden">
      <header class="flex flex-none items-center gap-2 border-b border-line bg-panel px-3 py-1">
        <Show when={heading().back}>
          {(back) => (
            <a href={back()} class="flex min-h-11 flex-none items-center gap-1 px-2 text-accent">
              <Icon name="back" size={16} />
              Back
            </a>
          )}
        </Show>
        <h1 class="m-0 min-w-0 flex-1 truncate px-1 py-3 text-title font-semibold">
          {heading().title}
        </h1>
        <Show when={heading().back === undefined}>
          <UpdateIcon placement="below" />
        </Show>
      </header>
      <main class="min-h-0 flex-1 overflow-x-hidden overflow-y-auto">{props.children}</main>
      <BottomBar />
    </div>
  );
}
