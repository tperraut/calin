import { useNavigate } from "@solidjs/router";
import {
  createMemo,
  createSignal,
  createUniqueId,
  For,
  onSettled,
  Show,
  useContext,
} from "solid-js";
import { COMMANDS, fuzzyScore } from "../lib/shortcuts";
import { sessionPath } from "../panels/registry";
import { AppContext } from "../state/app";
import { handled, keyOf, onCommand, runCommand } from "../state/shortcuts";
import { sessionSort } from "../state/sessionSort";
import { listedOrder } from "../state/sessionsList";

type Entry = {
  key: string;
  label: string;
  hint: string;
  kind: "command" | "session";
  run: () => void;
};

const MAX_ENTRIES = 30;

/**
 * Ctrl+K (Cmd+K on a Mac): one field over the commands that mean something
 * here and the sessions, matched loosely (workspace spec, section 3).
 */
export function CommandPalette() {
  const app = useContext(AppContext);
  const navigate = useNavigate();
  const listId = createUniqueId();
  const [open, setOpen] = createSignal(false);
  const [query, setQuery] = createSignal("");
  const [active, setActive] = createSignal(0);
  let field: HTMLInputElement | undefined;
  let before: Element | null = null;

  function show(): void {
    before = document.activeElement;
    setQuery("");
    setActive(0);
    setOpen(true);
    queueMicrotask(() => field?.focus());
  }
  function close(): void {
    setOpen(false);
    if (before instanceof HTMLElement) before.focus();
  }
  onSettled(() => onCommand("palette", () => (open() ? close() : show())));

  const entries = createMemo((): Entry[] => {
    if (!open()) return [];
    const commands: Entry[] = COMMANDS.filter(
      (command) => command.id !== "palette" && command.id !== "send" && handled(command.id),
    ).map((command) => ({
      key: `c:${command.id}`,
      label: command.label,
      hint: keyOf(command.id),
      kind: "command",
      run: () => runCommand(command.id),
    }));
    const sessions: Entry[] = listedOrder(app.sessions(), sessionSort()).map((session) => ({
      key: `s:${session.id}`,
      label: session.title,
      hint: "Session",
      kind: "session",
      run: () => navigate(sessionPath(session.id)),
    }));
    return [...commands, ...sessions]
      .map((entry) => ({ entry, score: fuzzyScore(query(), entry.label) }))
      .filter((one): one is { entry: Entry; score: number } => one.score !== undefined)
      .sort((a, b) => b.score - a.score)
      .slice(0, MAX_ENTRIES)
      .map((one) => one.entry);
  });

  function choose(entry: Entry | undefined): void {
    if (!entry) return;
    close();
    entry.run();
  }
  function onKey(event: KeyboardEvent): void {
    const count = entries().length;
    if (event.key === "Escape") {
      event.preventDefault();
      close();
    } else if (event.key === "ArrowDown" && count > 0) {
      event.preventDefault();
      setActive((at) => (at + 1) % count);
    } else if (event.key === "ArrowUp" && count > 0) {
      event.preventDefault();
      setActive((at) => (at - 1 + count) % count);
    } else if (event.key === "Enter") {
      event.preventDefault();
      choose(entries()[active()]);
    }
  }
  const optionId = (index: number) => `${listId}-${index}`;

  return (
    <Show when={open()}>
      <div
        class="fixed inset-0 z-50 flex items-start justify-center bg-black/50 px-3 pt-[12vh]"
        onClick={(event) => {
          if (event.target === event.currentTarget) close();
        }}
      >
        <div
          role="dialog"
          aria-modal="true"
          aria-label="Command palette"
          data-part="palette"
          class="flex max-h-[70dvh] w-full max-w-xl flex-col overflow-hidden rounded-lg border border-line bg-surface shadow-lg"
        >
          <input
            ref={(element) => (field = element)}
            class="min-h-11 border-b border-line bg-transparent px-3 outline-none placeholder:text-muted"
            placeholder="Type a command or a session"
            role="combobox"
            aria-expanded="true"
            aria-controls={listId}
            aria-activedescendant={entries().length > 0 ? optionId(active()) : undefined}
            value={query()}
            onInput={(event) => {
              setQuery(event.currentTarget.value);
              setActive(0);
            }}
            onKeyDown={onKey}
          />
          <ul id={listId} role="listbox" aria-label="Results" class="overflow-y-auto py-1">
            <For each={entries()} keyed={(entry) => entry.key}>
              {(entry, index) => (
                <li
                  id={optionId(index())}
                  role="option"
                  aria-selected={index() === active() ? "true" : "false"}
                  class={[
                    "flex min-h-11 cursor-pointer items-center justify-between gap-3 px-3 text-sm lg:min-h-9",
                    index() === active() ? "bg-accent-soft" : "hover:bg-sunken",
                  ]}
                  onPointerMove={() => setActive(index())}
                  onClick={() => choose(entry())}
                >
                  <span class="min-w-0 truncate">{entry().label}</span>
                  <span
                    class={[
                      "shrink-0 text-xs text-muted",
                      entry().kind === "command" && "font-mono",
                    ]}
                  >
                    {entry().hint}
                  </span>
                </li>
              )}
            </For>
            <Show when={entries().length === 0}>
              <li class="px-3 py-2 text-sm text-muted">Nothing matches.</li>
            </Show>
          </ul>
        </div>
      </div>
    </Show>
  );
}
