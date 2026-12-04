import type { Api } from "@calin/client/api/http";
import { diffContent } from "@calin/client/diffs";
import { highlightLines, type CodeToken } from "../editor/code";
import { loadLanguage } from "../editor/languages";
import type { FileTarget } from "./changes";
import { diffLines, diffRows, type DiffRow } from "./lineDiff";

/** What the Changes tool shows for one file: its lines, coloured, or why there are none. */
export type FileDiffView =
  | { kind: "lines"; rows: DiffRow[]; old: CodeToken[][]; new: CodeToken[][] }
  | { kind: "note"; text: string };

/** Reads one changed file's diff, matches its lines and colours both sides. */
export async function loadFileDiff(
  api: Pick<Api, "getDiff">,
  task: string,
  target: FileTarget,
): Promise<FileDiffView> {
  const content = diffContent(await api.getDiff(task, target.sessionRepoId, target.path));
  switch (content.kind) {
    case "binary":
      return { kind: "note", text: "A binary file: there are no lines to show." };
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
