import type { Api } from "@calin/client/api/http";
import type { CatalogEntry } from "@calin/client/gen/CatalogEntry";

/** What the user can call with a `/`: skills and commands (agents are chosen elsewhere). */
export type SlashEntry = CatalogEntry & { kind: "skill" | "command" };

/** A `/word` being typed at the start of a line: where its `/` is, and what follows it. */
export type SlashQuery = { start: number; query: string };

/** The word under the caret when it is a `/` at the start of a line, else nothing. */
export function slashQueryAt(text: string, caret: number): SlashQuery | undefined {
  const lineStart = text.lastIndexOf("\n", caret - 1) + 1;
  const found = /^\s*\/(\S*)$/.exec(text.slice(lineStart, caret));
  if (found === null) return undefined;
  return { start: caret - found[1].length - 1, query: found[1] };
}

/** Entries whose name starts with the query, then those that contain it; each group by name. */
export function filterSlash(entries: readonly SlashEntry[], query: string): SlashEntry[] {
  const wanted = query.toLowerCase();
  const rank = (entry: SlashEntry): number => {
    const at = entry.name.toLowerCase().indexOf(wanted);
    return at === 0 ? 0 : at > 0 ? 1 : 2;
  };
  return entries
    .filter((entry) => rank(entry) < 2)
    .sort((a, b) => rank(a) - rank(b) || a.name.localeCompare(b.name));
}

/** The text with the word at `at` replaced by `/name ` and the caret after it. */
export function completeSlash(
  text: string,
  at: SlashQuery,
  caret: number,
  name: string,
): { text: string; caret: number } {
  const inserted = `/${name} `;
  return {
    text: text.slice(0, at.start) + inserted + text.slice(caret),
    caret: at.start + inserted.length,
  };
}

const catalogs = new WeakMap<Api, Promise<SlashEntry[]>>();

/** The skills and commands, read once per client. A failed read gives none and is tried again later. */
export function slashCatalog(api: Api): Promise<SlashEntry[]> {
  let known = catalogs.get(api);
  if (known === undefined) {
    known = api.listCatalog().then(
      (entries) => entries.filter((entry): entry is SlashEntry => entry.kind !== "agent"),
      () => {
        catalogs.delete(api);
        return [];
      },
    );
    catalogs.set(api, known);
  }
  return known;
}
