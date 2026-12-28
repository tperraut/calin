import { createMemo, createSignal, onCleanup, useContext } from "solid-js";
import { AppDataContext } from "./data";

/** Typing is saved this long after its last key, and at once when the input goes away. */
const SAVE_AFTER_MS = 300;

/**
 * The text of an input that survives leaving and coming back (a draft, kept in the UI store
 * under `key`). Returns the text, its setter, `save` to store what was just typed without waiting,
 * and `clear` for once it was sent. When the key
 * changes (another agent's box) the text becomes that key's draft. Never use it for a secret
 * or a one-line search or filter.
 */
export function createDraft(key: () => string) {
  const { ui } = useContext(AppDataContext);
  // The key as a value: what it is computed from (a block, a session) changes far more often
  // than the key does, and only another key may replace what is typed.
  const at = createMemo(key);
  // Seeded from the store, and again when the key changes; a typed value stands until then.
  const [text, setText] = createSignal(() => ui.draft(at()));
  let timer: ReturnType<typeof setTimeout> | undefined;
  let pending: { key: string; text: string } | undefined;
  const flush = () => {
    clearTimeout(timer);
    if (pending !== undefined) ui.setDraft(pending.key, pending.text);
    pending = undefined;
  };
  // A reload or a closed tab never runs the cleanup below.
  window.addEventListener("pagehide", flush);
  onCleanup(() => {
    window.removeEventListener("pagehide", flush);
    flush();
  });
  return {
    text,
    set: (next: string): void => {
      setText(next);
      pending = { key: key(), text: next };
      clearTimeout(timer);
      timer = setTimeout(flush, SAVE_AFTER_MS);
    },
    save: flush,
    clear: (): void => {
      setText("");
      clearTimeout(timer);
      pending = undefined;
      ui.setDraft(key(), "");
    },
  };
}
