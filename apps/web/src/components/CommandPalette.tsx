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

export type Entry = {
  key: string;
  label: string;
  hint: string;
  kind: "command" | "session";
  run: () => void;
};

const MAX_ENTRIES = 30;

/** The commands something on screen handles, but the palette's own and Send (a field's). */
function commandEntries(): Entry[] {
  return COMMANDS.filter(
    (command) => command.id !== "palette" && command.id !== "send" && handled(command.id),
  ).map((command) => ({
    key: `c:${command.id}`,
    label: command.label,
    hint: keyOf(command.id),
    kind: "command",
    run: () => runCommand(command.id),
  }));
}

/** The entries that match `query`, best first, at most `MAX_ENTRIES`. */
export function ranked(entries: readonly Entry[], query: string): Entry[] {
  return entries
    .map((entry) => ({ entry, score: fuzzyScore(query, entry.label) }))
    .filter((one): one is { entry: Entry; score: number } => one.score !== undefined)
    .sort((a, b) => b.score - a.score)
    .slice(0, MAX_ENTRIES)
    .map((one) => one.entry);
}

/** What a key in the field does: move to another entry, choose, close, or nothing. */
export type PaletteKey = { move: number } | "choose" | "close" | undefined;

export function paletteKey(key: string, active: number, count: number): PaletteKey {
  if (key === "Escape") return "close";
  if (key === "Enter") return "choose";
  if (count === 0) return undefined;
  if (key === "ArrowDown") return { move: (active + 1) % count };
  return key === "ArrowUp" ? { move: (active - 1 + count) % count } : undefined;
}

/** One result: its label, and its key or "Session" on the right. */
function PaletteOption(props: {
  id: string;
  entry: Entry;
  active: boolean;
  onPoint: () => void;
  onChoose: () => void;
}) {
  return (
    <li
      id={props.id}
      role="option"
      aria-selected={props.active ? "true" : "false"}
      class={[
        "flex min-h-11 cursor-pointer items-center justify-between gap-3 px-3 text-sm lg:min-h-9",
        props.active ? "bg-accent-soft" : "hover:bg-sunken",
      ]}
      onPointerMove={() => props.onPoint()}
      onClick={() => props.onChoose()}
    >
      <span class="min-w-0 truncate">{props.entry.label}</span>
      <span
        class={[
          "shrink-0 text-xs text-muted",
          // A key means nothing on a touch screen; "Session" still does.
          props.entry.kind === "command" && "font-mono pointer-coarse:hidden",
        ]}
      >
        {props.entry.hint}
      </span>
    </li>
  );
}

/** Does what a key asks, and keeps it from the field when it asks anything. */
function onPaletteKey(
  event: KeyboardEvent,
  action: PaletteKey,
  act: { close: () => void; choose: () => void; move: (to: number) => void },
): void {
  if (action === undefined) return;
  event.preventDefault();
  if (action === "close") act.close();
  else if (action === "choose") act.choose();
  else act.move(action.move);
}

/** A tap on the dimmed page around the dialog closes it. */
function closeOnBackdrop(event: MouseEvent, close: () => void): void {
  if (event.target === event.currentTarget) close();
}

const optionId = (listId: string, index: number) => `${listId}-${index}`;

/** The option the field points at, when there is one. */
const activeOption = (listId: string, count: number, active: number): string | undefined =>
  count > 0 ? optionId(listId, active) : undefined;

/** The results, or "Nothing matches." */
function PaletteResults(props: {
  listId: string;
  entries: readonly Entry[];
  active: number;
  onPoint: (index: number) => void;
  onChoose: (entry: Entry) => void;
}) {
  return (
    <ul id={props.listId} role="listbox" aria-label="Results" class="overflow-y-auto py-1">
      <For each={props.entries} keyed={(entry) => entry.key}>
        {(entry, index) => (
          <PaletteOption
            id={optionId(props.listId, index())}
            entry={entry()}
            active={index() === props.active}
            onPoint={() => props.onPoint(index())}
            onChoose={() => props.onChoose(entry())}
          />
        )}
      </For>
      <Show when={props.entries.length === 0}>
        <li class="px-3 py-2 text-sm text-muted">Nothing matches.</li>
      </Show>
    </ul>
  );
}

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

  const sessionEntries = (): Entry[] =>
    listedOrder(app.sessions(), sessionSort()).map((session) => ({
      key: `s:${session.id}`,
      label: session.title,
      hint: "Session",
      kind: "session",
      run: () => navigate(sessionPath(session.id)),
    }));
  const entries = createMemo((): Entry[] =>
    open() ? ranked([...commandEntries(), ...sessionEntries()], query()) : [],
  );

  function choose(entry: Entry | undefined): void {
    if (!entry) return;
    close();
    entry.run();
  }
  const onKey = (event: KeyboardEvent): void =>
    onPaletteKey(event, paletteKey(event.key, active(), entries().length), {
      close,
      choose: () => choose(entries()[active()]),
      move: setActive,
    });
  return (
    <Show when={open()}>
      <div
        class="fixed inset-0 z-50 flex items-start justify-center bg-black/50 px-3 pt-[12vh]"
        onClick={(event) => closeOnBackdrop(event, close)}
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
            aria-activedescendant={activeOption(listId, entries().length, active())}
            value={query()}
            onInput={(event) => {
              setQuery(event.currentTarget.value);
              setActive(0);
            }}
            onKeyDown={onKey}
          />
          <PaletteResults
            listId={listId}
            entries={entries()}
            active={active()}
            onPoint={setActive}
            onChoose={choose}
          />
        </div>
      </div>
    </Show>
  );
}
