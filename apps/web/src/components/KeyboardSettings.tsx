import { createSignal, For, Show } from "solid-js";
import {
  chordOf,
  COMMANDS,
  commandSpec,
  conflicts,
  keyLabel,
  type CommandId,
  type CommandSpec,
} from "../lib/shortcuts";
import { bindings, rebind, resetAllBindings, resetBinding } from "../state/shortcuts";
import { onMac } from "../state/sidebar";

/** What a key pressed while recording does: keep the old key, set a new one, or none. */
export function recorded(
  event: KeyboardEvent,
  mac: boolean,
): "keep" | { chord: string | null } | undefined {
  if (event.key === "Escape") return "keep";
  if (event.key === "Backspace" || event.key === "Delete") return { chord: null };
  const chord = chordOf(event, mac);
  return chord === undefined ? undefined : { chord };
}

/** The commands that share `id`'s key, by label. */
function sharing(id: CommandId): string[] {
  const chord = bindings()[id];
  if (chord === null) return [];
  return (conflicts(bindings()).get(chord) ?? [])
    .filter((one) => one !== id)
    .map((one) => commandSpec(one)?.label ?? one);
}

/** One command: its label, its key as the button that changes it, Reset, and a clash. */
function KeyRow(props: {
  command: CommandSpec;
  recording: boolean;
  onRecord: (on: boolean) => void;
}) {
  const id = () => props.command.id;
  function onKey(event: KeyboardEvent): void {
    event.preventDefault();
    event.stopPropagation();
    const next = recorded(event, onMac());
    if (next === undefined) return;
    if (next !== "keep") rebind(id(), next.chord);
    props.onRecord(false);
  }
  return (
    <li class="flex flex-wrap items-center gap-x-3 gap-y-1 py-1">
      <span class="min-w-0 flex-1">{props.command.label}</span>
      <Show
        when={props.recording}
        fallback={
          <button
            type="button"
            class="btn btn-ghost font-mono text-xs"
            aria-label={`Change the key of ${props.command.label}`}
            title="Change"
            onClick={() => props.onRecord(true)}
          >
            <kbd class="rounded-sm bg-sunken px-1.5 py-0.5">
              {keyLabel(bindings()[id()], onMac()) || "None"}
            </kbd>
          </button>
        }
      >
        <button
          type="button"
          class="btn border-accent bg-accent-soft text-xs"
          ref={(element) => queueMicrotask(() => element.focus())}
          onKeyDown={onKey}
          onBlur={() => props.onRecord(false)}
        >
          Press keys…
        </button>
      </Show>
      <Show when={bindings()[id()] !== props.command.key}>
        <button
          type="button"
          class="btn btn-ghost"
          aria-label={`Reset the key of ${props.command.label}`}
          onClick={() => resetBinding(id())}
        >
          Reset
        </button>
      </Show>
      <Show when={sharing(id()).length > 0}>
        <p role="alert" class="w-full text-xs text-tone-attention">
          Also the key of {sharing(id()).join(", ")}: only the first in this list runs.
        </p>
      </Show>
    </li>
  );
}

/**
 * Settings → Keyboard: every command with its key, rebound by pressing the
 * new one, with a warning when two share a key (workspace spec, section 3).
 */
export function KeyboardSettings() {
  const [recording, setRecording] = createSignal<CommandId>();
  const changed = () => COMMANDS.some((command) => bindings()[command.id] !== command.key);

  return (
    <section
      aria-labelledby="keyboard-heading"
      class="flex flex-col gap-3 border-t border-line pt-4"
    >
      <div class="flex items-center justify-between gap-2">
        <h2 id="keyboard-heading" class="text-sm font-medium">
          Keyboard
        </h2>
        <button type="button" class="btn" disabled={!changed()} onClick={() => resetAllBindings()}>
          Reset all
        </button>
      </div>
      <p class="text-sm text-muted">
        Press a key to change it, then the new keys; Backspace removes the key, Escape keeps it.
        Keys without {onMac() ? "⌘, ⌥ or ⌃" : "Ctrl or Alt"} never fire while you type, and the
        terminal keeps the ones its shell reads.
      </p>
      <ul class="divide-y divide-line text-sm" data-part="keyboard">
        <For each={COMMANDS} keyed={(command) => command.id}>
          {(command) => (
            <KeyRow
              command={command()}
              recording={recording() === command().id}
              onRecord={(on) => setRecording(on ? command().id : undefined)}
            />
          )}
        </For>
      </ul>
    </section>
  );
}
