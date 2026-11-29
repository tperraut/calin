import { createSignal, For, Show } from "solid-js";
import {
  chordOf,
  COMMANDS,
  commandSpec,
  conflicts,
  keyLabel,
  type CommandId,
} from "../lib/shortcuts";
import { bindings, rebind, resetAllBindings, resetBinding } from "../state/shortcuts";
import { onMac } from "../state/sidebar";

/**
 * Settings → Keyboard: every command with its key, rebound by pressing the
 * new one, with a warning when two share a key (workspace spec, section 3).
 */
export function KeyboardSettings() {
  const [recording, setRecording] = createSignal<CommandId>();
  const clashes = () => conflicts(bindings());
  const others = (id: CommandId): string[] => {
    const chord = bindings()[id];
    if (chord === null) return [];
    return (clashes().get(chord) ?? [])
      .filter((one) => one !== id)
      .map((one) => commandSpec(one)?.label ?? one);
  };
  const changed = () => COMMANDS.some((command) => bindings()[command.id] !== command.key);

  function record(id: CommandId, event: KeyboardEvent): void {
    event.preventDefault();
    event.stopPropagation();
    if (event.key === "Escape") {
      setRecording(undefined);
      return;
    }
    if (event.key === "Backspace" || event.key === "Delete") {
      rebind(id, null);
      setRecording(undefined);
      return;
    }
    const chord = chordOf(event, onMac());
    if (chord === undefined) return;
    rebind(id, chord);
    setRecording(undefined);
  }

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
        Press Change, then the new keys; Backspace removes the key, Escape keeps it. Keys without
        Ctrl, Alt or ⌘ never fire while you type, and the terminal keeps the ones its shell reads.
      </p>
      <ul class="divide-y divide-line text-sm" data-part="keyboard">
        <For each={COMMANDS} keyed={(command) => command.id}>
          {(command) => (
            <li class="flex flex-wrap items-center gap-x-3 gap-y-1 py-1.5">
              <span class="min-w-0 flex-1">{command().label}</span>
              <kbd class="rounded-sm bg-sunken px-1.5 py-0.5 font-mono text-xs">
                {keyLabel(bindings()[command().id], onMac()) || "None"}
              </kbd>
              <Show
                when={recording() === command().id}
                fallback={
                  <button
                    type="button"
                    class="btn"
                    aria-label={`Change the key of ${command().label}`}
                    onClick={() => setRecording(command().id)}
                  >
                    Change
                  </button>
                }
              >
                <button
                  type="button"
                  class="btn border-accent bg-accent-soft"
                  ref={(element) => queueMicrotask(() => element.focus())}
                  onKeyDown={(event) => record(command().id, event)}
                  onBlur={() => setRecording(undefined)}
                >
                  Press keys…
                </button>
              </Show>
              <Show when={bindings()[command().id] !== command().key}>
                <button
                  type="button"
                  class="btn btn-ghost"
                  aria-label={`Reset the key of ${command().label}`}
                  onClick={() => resetBinding(command().id)}
                >
                  Reset
                </button>
              </Show>
              <Show when={others(command().id).length > 0}>
                <p role="alert" class="w-full text-xs text-tone-attention">
                  Also the key of {others(command().id).join(", ")}: only the first in this list
                  runs.
                </p>
              </Show>
            </li>
          )}
        </For>
      </ul>
    </section>
  );
}
