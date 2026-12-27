import type { Api } from "@calin/client/api/http";
import type { CatalogEntry } from "@calin/client/gen/CatalogEntry";

export type SlashEntry = CatalogEntry & { kind: "skill" | "command" };

export type SlashQuery = { start: number; prefix: "/" | "$"; query: string };

export function slashQueryAt(text: string, caret: number): SlashQuery | undefined {
  const found = /[/$][^\s/$]*$/.exec(text.slice(0, caret));
  if (found === null) return undefined;
  return { start: found.index, prefix: found[0][0] === "/" ? "/" : "$", query: found[0].slice(1) };
}

/** Entries whose name starts with the query, then those that contain it; each group by name. */
export function filterSlash(
  entries: readonly SlashEntry[],
  query: string,
  prefix: SlashQuery["prefix"],
): SlashEntry[] {
  const wanted = query.toLowerCase();
  const rank = (entry: SlashEntry): number => {
    const at = entry.name.toLowerCase().indexOf(wanted);
    return at === 0 ? 0 : at > 0 ? 1 : 2;
  };
  return entries
    .filter((entry) => (prefix === "/" || entry.kind === "skill") && rank(entry) < 2)
    .sort((a, b) => rank(a) - rank(b) || a.name.localeCompare(b.name));
}

export function completeSlash(
  text: string,
  at: SlashQuery,
  caret: number,
  name: string,
): { text: string; caret: number } {
  const inserted = `${at.prefix}${name} `;
  const rest = text.slice(caret).replace(/^ /, "");
  return {
    text: text.slice(0, at.start) + inserted + rest,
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
