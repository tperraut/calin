// Settings, Shortcuts: every shortcut with the keys it has in this browser, and changing them
// (workspace spec, section 3).
import { createEffect, createSignal, Show, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import {
  APPLE,
  comboOf,
  isAltGrPress,
  isModifierPress,
  isSavePress,
  keysFor,
  SAVE_REFUSAL,
  SHORTCUTS,
  type Shortcut,
} from "../../app/keys";
import { Button } from "../../ui/Button";
import { Page } from "../../ui/Form";
import { Note, Table } from "./controls";

/** `/settings/shortcuts`. */
export function ShortcutsPage() {
  const { ui } = useContext(AppDataContext);
  return (
    <Page
      title="Shortcuts"
      lead="Click the keys of a shortcut, then press the new ones. They are saved at once; Escape keeps the old ones."
    >
      <Table
        label="Shortcuts"
        columns={[
          { head: "Action", width: "fluid", sortable: true },
          { head: "Keys", width: 280, sortable: true },
        ]}
        // Always the same rows, so a change redraws a row's keys and not the button that has the focus.
        rows={SHORTCUTS}
        keys={{
          Action: (shortcut) => shortcut.action,
          Keys: (shortcut) => keysFor(shortcut.id, ui.shortcuts()),
        }}
        cells={(shortcut) => ({
          Action: (
            <span>
              {shortcut.action}
              {shortcut.where === undefined ? "" : ` (${shortcut.where.toLowerCase()})`}
            </span>
          ),
          Keys: <ShortcutKeys shortcut={shortcut} />,
        })}
      />
      <Note>
        Keys need {APPLE ? "⌘ or Option" : "Ctrl or Alt"}, and work while you type in a field. They
        are matched by their place on the keyboard and named as on a US one. They are kept in this
        browser; Export and import carries them to another. Your browser may keep some keys for
        itself, such as {APPLE ? "⌘T and ⌘W" : "Ctrl+T and Ctrl+W"}: those never reach Calin.
      </Note>
    </Page>
  );
}

/** The keys of one shortcut: a press records others, and Reset brings the default ones back. */
function ShortcutKeys(props: { shortcut: Shortcut }) {
  const { ui } = useContext(AppDataContext);
  const [recording, setRecording] = createSignal(false);
  const [refusal, setRefusal] = createSignal<string>();
  let button: HTMLButtonElement | undefined;
  /** The key that ended the last recording: while it is held, its repeats are not for anyone. */
  let recorded: string | undefined;
  const keys = () => keysFor(props.shortcut.id, ui.shortcuts());
  const stop = () => {
    setRecording(false);
    setRefusal(undefined);
  };
  createEffect(ui.shortcuts, () => setRefusal(undefined));
  const onKeyDown = (event: KeyboardEvent) => {
    if (!recording()) {
      if (!event.repeat) recorded = undefined;
      if (event.code !== recorded) return;
      event.preventDefault();
      event.stopPropagation();
      return;
    }
    const held = event.ctrlKey || event.metaKey || event.altKey;
    // Tab still moves the focus, which ends the recording.
    if (event.code === "Tab" && !held) return;
    // The app's own handler listens on the document: this press is not for it.
    event.preventDefault();
    event.stopPropagation();
    if (event.key === "Escape") return stop();
    if (event.repeat || isModifierPress(event) || isAltGrPress(event)) return;
    const why = isSavePress(event)
      ? SAVE_REFUSAL
      : ui.setShortcut(props.shortcut.id, comboOf(event));
    if (why !== undefined) {
      setRefusal(why);
      return;
    }
    recorded = event.code;
    stop();
  };
  const reset = () => {
    setRefusal(ui.setShortcut(props.shortcut.id, undefined));
    button?.focus();
  };
  return (
    <div class="flex flex-wrap items-center gap-2">
      <button
        ref={(element) => (button = element)}
        type="button"
        aria-label={
          recording()
            ? `Press the new keys of ${props.shortcut.action}, or Escape to keep ${keys()}`
            : `${keys()}, change the keys of ${props.shortcut.action}`
        }
        class={[
          "min-h-11 min-w-11 rounded-box border px-3 py-1 font-code text-mono desk:min-h-0 desk:px-2 desk:py-0",
          recording() ? "border-accent text-accent" : "border-line text-text hover:bg-selected",
        ]}
        onClick={() => {
          setRefusal(undefined);
          setRecording(true);
          // Safari does not focus a button that is clicked.
          button?.focus();
        }}
        onBlur={() => {
          if (recording()) stop();
        }}
        onKeyDown={onKeyDown}
      >
        {recording() ? "Press the keys…" : keys()}
      </button>
      <Show when={ui.isShortcutChanged(props.shortcut.id) && !recording()}>
        <Button
          size="small"
          label={`Reset ${props.shortcut.action}`}
          class="min-w-11"
          onClick={reset}
        >
          Reset
        </Button>
      </Show>
      <Show when={refusal()}>
        {(why) => (
          <span role="alert" class="min-w-0 basis-full text-small text-error">
            {why()}
          </span>
        )}
      </Show>
    </div>
  );
}
