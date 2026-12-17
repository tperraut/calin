import type { Api } from "@calin/client/api/http";
import { diffContent } from "@calin/client/diffs";
import type { Language } from "@codemirror/language";
import { highlightLines, type CodeToken } from "../editor/code";
import { loadLanguage } from "../editor/languages";
import type { FileTarget } from "./changes";
import { BINARY_NOTE, diffLines, diffRows, type DiffRow } from "./lineDiff";

/** What the Changes tool shows for one file: its lines, coloured, or why there are none. */
export type FileDiffView =
  | { kind: "lines"; rows: DiffRow[]; old: CodeToken[][]; new: CodeToken[][] }
  | { kind: "note"; text: string };

/** The colours of a patch's lines, each side indexed by line number less one; other lines are holes. */
export type PatchColors = { old: CodeToken[][]; new: CodeToken[][] };

/**
 * Colours the lines of a patch. Only its hunks are known, so each run of lines that follow one
 * another is coloured on its own, per side: a hunk that starts inside a comment or a string of
 * several lines is coloured as code until that ends.
 */
export function patchColors(rows: readonly DiffRow[], language: Language | undefined): PatchColors {
  const colors: PatchColors = { old: [], new: [] };
  if (language === undefined) return colors;
  for (const side of ["old", "new"] as const) {
    let run: { first: number; lines: string[] } | undefined;
    const flush = () => {
      if (run === undefined) return;
      const { first, lines } = run;
      highlightLines(lines.join("\n"), language).forEach((tokens, at) => {
        if (at < lines.length) colors[side][first - 1 + at] = tokens;
      });
      run = undefined;
    };
    for (const row of rows) {
      if (row.kind !== "line" || !(side in row.line)) continue;
      const number = (row.line as { old: number; new: number })[side];
      if (run !== undefined && number !== run.first + run.lines.length) flush();
      run ??= { first: number, lines: [] };
      run.lines.push(row.line.text);
    }
    flush();
  }
  return colors;
}

/** The colours of one file's patch, from the grammar its path names. */
export async function loadPatchColors(
  path: string,
  rows: readonly DiffRow[],
): Promise<PatchColors> {
  return patchColors(rows, await loadLanguage(path));
}

/** Reads one changed file's diff, matches its lines and colours both sides. */
export async function loadFileDiff(
  api: Pick<Api, "getDiff">,
  task: string,
  target: FileTarget,
  branch?: string,
): Promise<FileDiffView> {
  const content = diffContent(await api.getDiff(task, target.sessionRepoId, target.path, branch));
  switch (content.kind) {
    case "binary":
      return { kind: "note", text: BINARY_NOTE };
    case "too_large":
      return { kind: "note", text: "This file is too large to show here." };
    case "empty":
      return { kind: "note", text: "This file has no change left." };
  }
  const before =
    content.kind === "both" ? content.original : content.side === "deleted" ? content.text : "";
  const after =
    content.kind === "both" ? content.modified : content.side === "added" ? content.text : "";
  const language = await loadLanguage(target.path);
  return {
    kind: "lines",
    rows: diffRows(diffLines(before, after)),
    old: highlightLines(before, language),
    new: highlightLines(after, language),
  };
}
