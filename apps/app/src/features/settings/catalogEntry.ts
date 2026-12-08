// How the Agents page names one catalog entry in the address, and how a file's text splits into
// its front matter and its body.
import type { CatalogEntry } from "@calin/client/gen/CatalogEntry";

export type EntryId = Pick<CatalogEntry, "kind" | "source" | "name">;

export const SOURCES: Readonly<Record<CatalogEntry["source"], string>> = {
  user: "Yours",
  project: "Home repo",
  plugin: "Plugin",
};

const KINDS: readonly CatalogEntry["kind"][] = ["agent", "skill", "command"];
const SOURCE_IDS = Object.keys(SOURCES);

/** `<kind>/<source>/<name>`: a name has no `/` (the server refuses one), so this is exact. */
export const entryParam = (entry: EntryId): string => `${entry.kind}/${entry.source}/${entry.name}`;

/** The entry an address names, or `undefined` for text that names none. */
export function parseEntryParam(param: string): EntryId | undefined {
  const [kind, source, name, ...rest] = param.split("/");
  const known =
    KINDS.find((one) => one === kind) !== undefined &&
    SOURCE_IDS.find((one) => one === source) !== undefined;
  if (!known || name === undefined || name === "" || rest.length > 0) return undefined;
  return { kind: kind as EntryId["kind"], source: source as EntryId["source"], name };
}

/**
 * A file's text as its front matter (the lines between the opening `---` and the next `---`
 * line, without them) and the rest. A file that does not open with one has none.
 */
export function splitFrontMatter(text: string): { front: string | undefined; body: string } {
  const plain = text.startsWith("\u{feff}") ? text.slice(1) : text;
  const lines = plain.split("\n");
  if (lines[0]?.trimEnd() !== "---") return { front: undefined, body: text };
  const end = lines.findIndex((line, at) => at > 0 && line.trimEnd() === "---");
  if (end < 0) return { front: undefined, body: text };
  return {
    front: lines.slice(1, end).join("\n"),
    body: lines
      .slice(end + 1)
      .join("\n")
      .replace(/^\n+/, ""),
  };
}
