/**
 * The repos a session touched, as the list and the session screen show them.
 * A session starts from its home repo and attaches others; every view lists
 * the primary repo first (api.rs, `SessionDetail::repos`). Pure.
 */

/** The primary repo first, the others in the order given. */
export function primaryFirst<T extends { primary: boolean }>(repos: readonly T[]): T[] {
  return [...repos.filter((one) => one.primary), ...repos.filter((one) => !one.primary)];
}

/** The chips a row has room for, and the repos a "+N" chip stands for. */
export type ListedRepos<T> = { shown: T[]; more: T[] };

/** At most `room` chips, primary first; the rest go behind a "+N" chip. */
export function listedRepos<T extends { primary: boolean }>(
  repos: readonly T[],
  room: number,
): ListedRepos<T> {
  const ordered = primaryFirst(repos);
  if (ordered.length <= room) return { shown: ordered, more: [] };
  return { shown: ordered.slice(0, room), more: ordered.slice(room) };
}
