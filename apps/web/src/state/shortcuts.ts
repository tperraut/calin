import { createSignal } from "solid-js";
import { loadShortcutOverrides, saveShortcutOverrides } from "../lib/prefs";
import {
  bindingsOf,
  chordOf,
  commandFor,
  commandSpec,
  firesIn,
  keyLabel,
  overridesFrom,
  placeOf,
  withKey,
  type Bindings,
  type CommandId,
  type KeyEventLike,
  type Overrides,
} from "../lib/shortcuts";
import { onMac } from "./sidebar";

// The one dispatcher of the app's shortcuts: workspace spec, section 3.
// Components register what a command does while they are on screen; the
// key it is bound to comes from the registry and the reader's changes.

type Handler = () => void;

const [overrides, setOverrides] = createSignal<Overrides>(overridesFrom(loadShortcutOverrides()));
const handlers = new Map<CommandId, Handler[]>();

export const bindings = (): Bindings => bindingsOf(overrides());

export const binding = (id: CommandId): string | null => bindings()[id];

/** "Ctrl+K", or "" when the command has no key. */
export const keyOf = (id: CommandId): string => keyLabel(binding(id), onMac());

/** A control's tooltip: its label, and its key when it has one. */
export const titleWithKey = (label: string, id: CommandId): string =>
  withKey(label, binding(id), onMac());

function store(next: Overrides): void {
  setOverrides(next);
  saveShortcutOverrides(next as Record<string, string | null>);
}

/** Binds `id` to `chord`; `null` leaves it without a key. */
export const rebind = (id: CommandId, chord: string | null): void =>
  store({ ...overrides(), [id]: chord });

export function resetBinding(id: CommandId): void {
  const next = { ...overrides() };
  delete next[id];
  store(next);
}

export const resetAllBindings = (): void => store({});

/**
 * Makes `run` what `id` does, for as long as the caller is on screen. The
 * newest registration wins; the returned function takes it back.
 */
export function onCommand(id: CommandId, run: Handler): () => void {
  handlers.set(id, [...(handlers.get(id) ?? []), run]);
  return () => {
    handlers.set(
      id,
      (handlers.get(id) ?? []).filter((one) => one !== run),
    );
  };
}

/** True when something on screen does `id` now. */
export const handled = (id: CommandId): boolean => (handlers.get(id)?.length ?? 0) > 0;

/** Runs a command now, as the palette does; false when nothing on screen handles it. */
export function runCommand(id: CommandId): boolean {
  const run = handlers.get(id)?.at(-1);
  if (!run) return false;
  run();
  return true;
}

/**
 * True when `event` is the chord bound to `id`, wherever it was pressed. A
 * field's own chord takes Ctrl and Cmd alike, as it always did: a Mac
 * keyboard on another system still sends.
 */
export function isCommandKey(event: KeyEventLike, id: CommandId): boolean {
  const chord = binding(id);
  if (chord === null) return false;
  return chordOf(event, onMac()) === chord || chordOf(event, !onMac()) === chord;
}

/** The one keydown listener: finds the command bound to the chord and runs it, where it may fire. */
export function dispatchKey(event: KeyboardEvent): void {
  if (event.defaultPrevented || event.isComposing) return;
  const chord = chordOf(event, onMac());
  if (chord === undefined) return;
  const id = commandFor(chord, bindings());
  // `send` belongs to the field it submits (`onSubmitChord`), never to the page.
  if (id === undefined || id === "send") return;
  if (!firesIn(placeOf(event.target), chord, event, commandSpec(id)?.fieldsKeep)) return;
  if (runCommand(id)) event.preventDefault();
}
