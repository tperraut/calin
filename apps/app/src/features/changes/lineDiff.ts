import { diff } from "@codemirror/merge";

/** One line of a diff: kept, added or removed, with its number on each side it is on. */
export type DiffLine =
  | { kind: "same"; old: number; new: number; text: string }
  | { kind: "added"; new: number; text: string }
  | { kind: "removed"; old: number; text: string };

/** What a diff shows: lines, and runs of unchanged lines folded away between them. */
export type DiffRow = { kind: "line"; line: DiffLine } | { kind: "gap"; lines: DiffLine[] };

/** A file's lines; a last newline ends the last line rather than starting an empty one. */
export function splitLines(text: string): string[] {
  if (text === "") return [];
  const lines = text.split("\n");
  if (lines.at(-1) === "") lines.pop();
  return lines;
}

// Characters that stand for lines: the Basic Multilingual Plane after the controls, without
// the surrogates, so each line is one UTF-16 unit.
const FIRST_CODE = 0x100;
const SURROGATES = 0xd800;
const LAST_CODE = 0xffff - (0xe000 - SURROGATES);

/**
 * The lines of `before` and `after`, matched line by line. CodeMirror's character diff does the
 * matching: each distinct line becomes one character, so a changed character is a changed line.
 */
export function diffLines(before: string, after: string): DiffLine[] {
  const a = splitLines(before);
  const b = splitLines(after);
  const codes = new Map<string, string>();
  const encode = (lines: string[]): string | undefined => {
    let out = "";
    for (const line of lines) {
      let code = codes.get(line);
      if (code === undefined) {
        const next = FIRST_CODE + codes.size;
        if (next > LAST_CODE) return undefined;
        code = String.fromCharCode(next < SURROGATES ? next : next + (0xe000 - SURROGATES));
        codes.set(line, code);
      }
      out += code;
    }
    return out;
  };
  const left = encode(a);
  const right = encode(b);
  // Too many distinct lines to match: every line is shown as replaced.
  const changes =
    left === undefined || right === undefined
      ? [{ fromA: 0, toA: a.length, fromB: 0, toB: b.length }]
      : diff(left, right, { timeout: 2000 });

  const lines: DiffLine[] = [];
  let atA = 0;
  let atB = 0;
  const keep = (untilA: number) => {
    while (atA < untilA) {
      lines.push({ kind: "same", old: atA + 1, new: atB + 1, text: b[atB] });
      atA += 1;
      atB += 1;
    }
  };
  for (const change of changes) {
    keep(change.fromA);
    for (; atA < change.toA; atA += 1) lines.push({ kind: "removed", old: atA + 1, text: a[atA] });
    for (; atB < change.toB; atB += 1) lines.push({ kind: "added", new: atB + 1, text: b[atB] });
  }
  keep(a.length);
  return lines;
}

/** How many unchanged lines stay around each change; longer runs fold into a gap. */
export const CONTEXT_LINES = 3;

/** The lines to show: each change with a few lines around it, the rest folded into gaps. */
export function diffRows(lines: readonly DiffLine[], context = CONTEXT_LINES): DiffRow[] {
  const near = Array.from({ length: lines.length }, () => false);
  lines.forEach((line, at) => {
    if (line.kind === "same") return;
    const from = Math.max(0, at - context);
    const to = Math.min(lines.length - 1, at + context);
    for (let index = from; index <= to; index += 1) near[index] = true;
  });
  const rows: DiffRow[] = [];
  let gap: DiffLine[] = [];
  const closeGap = () => {
    if (gap.length > 0) rows.push({ kind: "gap", lines: gap });
    gap = [];
  };
  lines.forEach((line, at) => {
    if (near[at]) {
      closeGap();
      rows.push({ kind: "line", line });
    } else gap.push(line);
  });
  closeGap();
  return rows;
}

/**
 * The lines of a unified patch, the hunks of one file as `gh pr diff` prints them, numbered on
 * each side from the `@@` lines. The hunks follow one another: what lies between is not known.
 */
export function patchRows(patch: string): DiffRow[] {
  const rows: DiffRow[] = [];
  let [old, now] = [0, 0];
  for (const text of splitLines(patch)) {
    const header = /^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/.exec(text);
    if (header !== null) {
      [old, now] = [Number(header[1]), Number(header[2])];
      continue;
    }
    const rest = text.slice(1);
    let line: DiffLine;
    switch (text[0]) {
      case "+":
        line = { kind: "added", new: now++, text: rest };
        break;
      case "-":
        line = { kind: "removed", old: old++, text: rest };
        break;
      case "\\": // "\ No newline at end of file"
        continue;
      default:
        line = { kind: "same", old: old++, new: now++, text: rest };
    }
    rows.push({ kind: "line", line });
  }
  return rows;
}

/** What a file with no lines to show says. */
export const BINARY_NOTE = "A binary file: there are no lines to show.";

/** Where a comment sits: the side of the diff and the line's number on that side. */
export type LineAnchor = { side: "old" | "new"; line: number };

/** A removed line is named by its old number, every other line by its new one. */
export const anchorOf = (line: DiffLine): LineAnchor =>
  line.kind === "removed" ? { side: "old", line: line.old } : { side: "new", line: line.new };
