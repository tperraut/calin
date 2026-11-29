// Undo and redo over whole values: each edit keeps the value it replaced. Pure.

export type Undo<T> = { past: readonly T[]; future: readonly T[] };

/** How many steps back are kept. */
export const UNDO_LIMIT = 100;

export const noUndo = <T>(): Undo<T> => ({ past: [], future: [] });

/** An edit replaced `before`: it can be undone, and what was undone can no longer be redone. */
export const recorded = <T>(undo: Undo<T>, before: T): Undo<T> => ({
  past: [...undo.past, before].slice(-UNDO_LIMIT),
  future: [],
});

/** One step back from `now`; `undefined` when there is none. */
export function undone<T>(undo: Undo<T>, now: T): { undo: Undo<T>; value: T } | undefined {
  const value = undo.past.at(-1);
  if (value === undefined) return undefined;
  return { undo: { past: undo.past.slice(0, -1), future: [...undo.future, now] }, value };
}

/** One step forward again from `now`; `undefined` when there is none. */
export function redone<T>(undo: Undo<T>, now: T): { undo: Undo<T>; value: T } | undefined {
  const value = undo.future.at(-1);
  if (value === undefined) return undefined;
  return { undo: { past: [...undo.past, now], future: undo.future.slice(0, -1) }, value };
}
