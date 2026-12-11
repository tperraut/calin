import {
  createEffect,
  createMemo,
  createSignal,
  createUniqueId,
  For,
  Show,
  useContext,
} from "solid-js";
import { AppDataContext } from "../../app/data";
import { ariaBool } from "../../ui/aria";
import { Chip } from "../../ui/Chip";
import { completeSlash, filterSlash, slashCatalog, slashQueryAt, type SlashEntry } from "./slash";

/**
 * The box to write to an agent. Typing `/` at the start of a line lists the skills and commands
 * (read once from the catalog): the list narrows as the word grows, arrows move, Enter or Tab
 * completes, Escape closes. While the list is closed every key keeps its usual meaning, but Arrow
 * up in an empty box, which takes the queued messages back (`onRecall`), as in Claude Code.
 */
export function Composer(props: {
  label: string;
  value: string;
  onInput: (text: string) => void;
  /** Ctrl or Cmd with Enter. */
  onSend: () => void;
  /** A paste in the box; the caller may take files from it. */
  onPaste?: (event: ClipboardEvent) => void;
  /** Arrow up in an empty box with no list open: the caller takes its queued messages back. */
  onRecall?: () => void;
  /** The text field, for the caller to put the caret in. */
  boxRef?: (element: HTMLTextAreaElement) => void;
}) {
  const { api } = useContext(AppDataContext);
  const id = createUniqueId();
  const listId = `slash-${id}`;
  let box: HTMLTextAreaElement | undefined;
  const [caret, setCaret] = createSignal(0);
  const [entries, setEntries] = createSignal<readonly SlashEntry[]>([]);
  const [chosen, setChosen] = createSignal(0);
  // The `/` the user closed the list at with Escape: it stays closed until another word starts.
  const [closedAt, setClosedAt] = createSignal<number | undefined>();

  const word = createMemo(() => slashQueryAt(props.value, caret()));
  const matches = createMemo(() => {
    const at = word();
    return at === undefined || at.start === closedAt() ? [] : filterSlash(entries(), at.query);
  });
  const open = () => matches().length > 0;
  const current = () => Math.min(chosen(), Math.max(0, matches().length - 1));
  const optionId = (index: number) => `${listId}-${index}`;

  createEffect(
    () => word() !== undefined,
    (typing) => {
      if (typing) void slashCatalog(api).then(setEntries);
    },
  );
  createEffect(
    () => word()?.query,
    () => {
      setChosen(0);
    },
  );
  createEffect(
    () => word() === undefined,
    (none) => {
      if (none) setClosedAt(undefined);
    },
  );

  const pick = (entry: SlashEntry) => {
    const at = word();
    if (at === undefined || box === undefined) return;
    const done = completeSlash(props.value, at, caret(), entry.name);
    props.onInput(done.text);
    setCaret(done.caret);
    box.focus();
    queueMicrotask(() => box?.setSelectionRange(done.caret, done.caret));
  };
  const move = (by: 1 | -1) => {
    const count = matches().length;
    setChosen((current() + by + count) % count);
    document.getElementById(optionId(current()))?.scrollIntoView?.({ block: "nearest" });
  };
  const onKeyDown = (event: KeyboardEvent) => {
    if (event.key === "Enter" && (event.ctrlKey || event.metaKey)) {
      event.preventDefault();
      props.onSend();
      return;
    }
    const plain = !event.shiftKey && !event.altKey && !event.ctrlKey && !event.metaKey;
    if (
      event.key === "ArrowUp" &&
      plain &&
      !open() &&
      props.value.trim() === "" &&
      props.onRecall
    ) {
      event.preventDefault();
      props.onRecall();
      return;
    }
    if (!open()) return;
    const entry = matches()[current()];
    if (event.key === "ArrowDown") move(1);
    else if (event.key === "ArrowUp") move(-1);
    else if ((event.key === "Enter" && !event.shiftKey) || event.key === "Tab") pick(entry);
    else if (event.key === "Escape") setClosedAt(word()?.start);
    else return;
    event.preventDefault();
  };

  return (
    <div class="relative min-w-0 flex-1">
      <Show when={open()}>
        <ul
          id={listId}
          role="listbox"
          aria-label="Skills and commands"
          class="absolute right-0 bottom-full left-0 z-10 m-0 mb-2 max-h-60 list-none overflow-y-auto rounded-box border border-line bg-raised p-0 shadow-raised"
        >
          <For each={matches()}>
            {(entry, index) => (
              <li
                id={optionId(index())}
                role="option"
                aria-selected={ariaBool(index() === current())}
                class={[
                  "flex min-h-11 cursor-pointer flex-col justify-center gap-1 border-t border-divider px-3 py-2 first:border-t-0 desk:min-h-8 desk:flex-row desk:items-center desk:gap-3",
                  index() === current() ? "bg-selected" : "hover:bg-selected",
                ]}
                // Keeps the focus in the box, so the pick lands where the user is typing.
                onPointerDown={(event) => event.preventDefault()}
                onClick={() => pick(entry)}
                onMouseMove={() => setChosen(index())}
              >
                <span class="flex flex-none items-center gap-2">
                  <span class="font-code text-mono text-text">/{entry.name}</span>
                  <Chip>{entry.kind}</Chip>
                </span>
                <Show when={entry.description !== ""}>
                  <span class="min-w-0 text-small break-words text-muted desk:truncate">
                    {entry.description}
                  </span>
                </Show>
              </li>
            )}
          </For>
        </ul>
      </Show>
      <textarea
        ref={(element) => {
          box = element;
          props.boxRef?.(element);
        }}
        role="combobox"
        aria-autocomplete="list"
        aria-expanded={ariaBool(open())}
        aria-controls={open() ? listId : undefined}
        aria-activedescendant={open() ? optionId(current()) : undefined}
        aria-label={props.label}
        placeholder={props.label}
        rows={2}
        value={props.value}
        onInput={(event) => {
          props.onInput(event.currentTarget.value);
          setCaret(event.currentTarget.selectionStart);
        }}
        onKeyUp={(event) => setCaret(event.currentTarget.selectionStart)}
        onClick={(event) => setCaret(event.currentTarget.selectionStart)}
        onKeyDown={onKeyDown}
        onPaste={(event) => props.onPaste?.(event)}
        class="min-h-11 w-full resize-none desk:h-(--composer-height,auto) desk:max-h-[60vh] border-0 bg-transparent text-body text-text outline-none placeholder:text-muted"
      />
    </div>
  );
}
