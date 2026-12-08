import { render } from "@solidjs/web";
import { createEffect, For, onCleanup, runWithOwner, Show } from "solid-js";
import { href } from "../../app/address";
import { Button } from "../../ui/Button";
import { useMachine } from "../setup/machine";
import { Shell } from "./Shell";
import { ShellTabs } from "./ShellTabs";
import { createShellList, MAX_SHELLS } from "./shells";

/** The home terminal's shells, kept in an element of their own so leaving the page keeps them. */
type Deck = { list: ReturnType<typeof createShellList>; element: HTMLElement; stop: () => void };

let deck: Deck | undefined;

/**
 * The shells live in their own Solid root, outside the page: leaving `/terminal` only takes their
 * element out of the document, so coming back shows the same shells with their scrollback
 * (workspace spec, section 9). A reload ends them, as it does a task's shells.
 */
function homeDeck(): Deck {
  if (deck !== undefined) return deck;
  const list = createShellList();
  const element = document.createElement("div");
  element.className = "flex min-h-0 flex-1 flex-col";
  // Detached from the page that first showed it, or leaving that page would end the shells.
  const stop = runWithOwner(null, () =>
    render(
      () => (
        <For each={list.shells()}>
          {(shell) => <Shell visible={shell.key === list.shown(list.shells(), "")} />}
        </For>
      ),
      element,
    ),
  );
  deck = { list, element, stop };
  return deck;
}

/** Closes every home shell: for tests, which share the module. */
export function forgetHomeShells(): void {
  deck?.stop();
  deck = undefined;
}

/**
 * `/terminal`: a shell in the home repo, from any screen. It is the task Terminal tool's shell
 * and tabs, owned by no task. Without a home repo it says so and points to Settings.
 */
export function HomeTerminalPage() {
  const machine = useMachine();
  const { list, element } = homeDeck();
  // The home repo: `undefined` until the settings are read, `null` when none is set.
  const home = () => {
    const settings = machine.settings();
    return settings === undefined ? undefined : (settings.home_repo ?? null);
  };
  // The first visit starts the first shell.
  createEffect(home, (path) => {
    if (typeof path === "string" && !list.has(undefined, "")) list.add(undefined, "");
  });
  onCleanup(() => element.remove());

  return (
    <div class="flex h-full min-h-0 flex-1 flex-col">
      <Show when={home() === undefined}>
        <p class="m-0 p-6 text-muted">Loading…</p>
      </Show>
      <Show when={home() === null}>
        <p class="m-0 p-6 text-muted">
          No home repo is set, so there is no home terminal.{" "}
          <a href={href({ view: "settings", page: "projects" })}>
            Set one in Settings: Projects and repos
          </a>
          .
        </p>
      </Show>
      <Show when={home()}>
        {(path) => (
          <>
            <div class="flex flex-wrap items-center gap-2 px-4 py-3">
              <span class="text-muted">Home repo</span>
              <span class="min-w-0 truncate font-code">{path()}</span>
              <span class="flex-1" />
              <Button
                disabled={list.shells().length >= MAX_SHELLS}
                onClick={() => list.add(undefined, "")}
              >
                + New terminal
              </Button>
            </div>
            <ShellTabs
              shells={list.shells()}
              shown={list.shown(list.shells(), "")}
              onPick={(shell) => list.pick(shell.repo, shell.key)}
              onClose={list.close}
            />
            <div
              class="flex min-h-0 flex-1 flex-col px-4 pb-4"
              ref={(slot: HTMLElement) => slot.append(element)}
            />
          </>
        )}
      </Show>
    </div>
  );
}
