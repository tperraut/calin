// A small Markdown reader for agent messages. It produces a tree of plain
// data; `components/Markdown.tsx` turns that into DOM nodes. Nothing in the
// source is ever treated as HTML: tags are text, like everything else.
//
// What it knows: paragraphs, ATX headings, fenced code, bullet and numbered
// lists (nested by indentation, with `[ ]` / `[x]` task items), block quotes, tables,
// rules, inline code, bold, italics, links and
// bare http(s) addresses. Whatever else Markdown has shows as written.
//
// It runs on every streamed chunk, over text an agent chose, so every scan is
// bounded: a search that fails once is not repeated, and nesting has a limit.

import { languageOfFence } from "./languages";

export type Inline =
  | { kind: "text"; text: string }
  | { kind: "markup"; match: RegExpExecArray }
  | { kind: "code"; text: string }
  | { kind: "strong"; children: Inline[] }
  | { kind: "em"; children: Inline[] }
  /** `href` is always an absolute http(s) address. */
  | { kind: "link"; href: string; children: Inline[] };

export type ListItem = {
  content: Inline[];
  lists: ListBlock[];
  /** A task item (`[ ]` or `[x]`): whether it is ticked. Absent for an ordinary item. */
  checked?: boolean;
};

export type ListBlock = {
  kind: "list";
  raw: string;
  ordered: boolean;
  /** The number the first item carries in the source. */
  start: number;
  items: ListItem[];
};

/** `raw` is the source the block was read from: two blocks with the same `raw` render the same. */
export type Block =
  | { kind: "paragraph"; raw: string; content: Inline[] }
  | { kind: "heading"; raw: string; level: number; content: Inline[] }
  /** `closed` is false while the closing fence has not arrived: the text so far is still code. */
  | { kind: "code"; raw: string; text: string; lang: string; closed: boolean }
  | { kind: "rule"; raw: string }
  | { kind: "quote"; raw: string; blocks: Block[] }
  | TableBlock
  | ListBlock;

export type TableAlign = "left" | "center" | "right" | null;

export type TableBlock = {
  kind: "table";
  raw: string;
  align: TableAlign[];
  header: Inline[][];
  /** Every row has as many cells as the header. */
  rows: Inline[][][];
};

const MAX_INLINE_DEPTH = 6;
const MAX_LIST_DEPTH = 6;
const MAX_QUOTE_DEPTH = 6;
/** Longest link destination or bare address looked at. */
const MAX_URL = 2048;

const isSpace = (char: string | undefined): boolean =>
  char === undefined || char === " " || char === "\n" || char === "\t" || char === "\r";

const isWord = (char: string | undefined): boolean =>
  char !== undefined && /[\p{L}\p{N}]/u.test(char);

/** The address as the browser would follow it, when it is plain http or https; nothing else is linked. */
export function safeHref(address: string): string | undefined {
  const trimmed = address.trim();
  if (!/^https?:\/\//i.test(trimmed)) return undefined;
  try {
    const url = new URL(trimmed);
    return url.protocol === "http:" || url.protocol === "https:" ? url.href : undefined;
  } catch {
    return undefined;
  }
}

const NAMED_ENTITIES: Readonly<Record<string, string>> = {
  amp: "&",
  lt: "<",
  gt: ">",
  quot: '"',
  apos: "'",
  nbsp: "\u00a0",
};

const ENTITY = /^&(?:#(\d{1,7})|#[xX]([0-9a-fA-F]{1,6})|([a-z]{2,4}));/;

/** The character an entity at the start of `text` stands for, and how long the entity is. */
function entityAt(text: string): { char: string; length: number } | undefined {
  const match = ENTITY.exec(text);
  if (!match) return undefined;
  const [whole, decimal, hex, name] = match;
  const char = name === undefined ? numericChar(decimal, hex) : NAMED_ENTITIES[name];
  return char === undefined ? undefined : { char, length: whole.length };
}

/** The character a numeric entity names; U+FFFD for a code point no text may hold. */
function numericChar(decimal: string | undefined, hex: string | undefined): string {
  const code = hex === undefined ? Number(decimal) : Number.parseInt(hex, 16);
  const valid = code > 0 && code <= 0x10ffff && (code < 0xd800 || code > 0xdfff);
  return valid ? String.fromCodePoint(code) : "\ufffd";
}

const ESCAPABLE = "\\`*_{}[]()<>#+-.!|~&\"'";
const SPECIAL = /[\\`*_[<&h!]/g;
const URL_END = /[\s<>"`]/;
/** What ends the sentence after a bare address rather than the address. */
const TRAILING = ".,;:!?*_~'";

/** How many times `char` repeats from `at`. */
function runLength(text: string, at: number, char: string): number {
  let end = at;
  while (text[end] === char) end += 1;
  return end - at;
}

/** Start of the first run of `char` at or after `from` that `fits`, or -1. */
function runWhere(
  text: string,
  char: string,
  from: number,
  fits: (at: number, run: number) => boolean,
): number {
  let at = text.indexOf(char, from);
  while (at !== -1) {
    const run = runLength(text, at, char);
    if (fits(at, run)) return at;
    at = text.indexOf(char, at + run);
  }
  return -1;
}

/** Remembers the answer to "where is the next … at or after here", so a scan is not walked twice. */
type Memo = { from: number; at: number };
const recall = (memo: Memo | undefined, from: number): number | undefined =>
  memo && from >= memo.from && (memo.at === -1 || memo.at >= from) ? memo.at : undefined;

/** One `parseInline` call: its arguments, and the answers its searches found. */
type Scan = {
  text: string;
  depth: number;
  inLink: boolean;
  memos: Map<string, Memo>;
  markup?: RegExp;
};

/** What a special character reads as, a node or text as written, and where reading goes on. */
type Step = { node: Inline; end: number } | { plain: string; end: number };

const plainStep = (text: string, at: number, end: number): Step => ({
  plain: text.slice(at, end),
  end,
});

/** `search(from)`, unless an earlier answer under `key` already holds for `from`. */
function remembered(
  scan: Scan,
  key: string,
  from: number,
  search: (from: number) => number,
): number {
  const known = recall(scan.memos.get(key), from);
  if (known !== undefined) return known;
  const at = search(from);
  scan.memos.set(key, { from, at });
  return at;
}

/** Where `char` next occurs at or after `from`. */
const nextOf = (scan: Scan, char: string, from: number): number =>
  remembered(scan, char, from, (start) => scan.text.indexOf(char, start));

/**
 * Reads the inline constructs of `text`. Never throws, whatever the text.
 * `inLink`: the text is a link's label, where another link cannot start.
 */
export function parseInline(text: string, depth = 0, inLink = false, markup?: RegExp): Inline[] {
  if (depth > MAX_INLINE_DEPTH) return text === "" ? [] : [{ kind: "text", text }];
  const scan: Scan = { text, depth, inLink, memos: new Map(), markup };
  const out: Inline[] = [];
  let index = 0;
  while (index < text.length) {
    SPECIAL.lastIndex = index;
    const at = SPECIAL.exec(text)?.index ?? text.length;
    appendText(out, text.slice(index, at));
    if (at === text.length) break;
    const step = stepAt(scan, at);
    if ("node" in step) out.push(step.node);
    else appendText(out, step.plain);
    index = step.end;
  }
  return out;
}

/** Adds `text` to the end of `out`, joined to the text already last there. */
function appendText(out: Inline[], text: string): void {
  if (text === "") return;
  const last = out.at(-1);
  if (last?.kind === "text") last.text += text;
  else out.push({ kind: "text", text });
}

/** Reads the construct that the special character at `at` starts. */
function stepAt(scan: Scan, at: number): Step {
  const char = scan.text[at];
  if (char === "\\") return escapeAt(scan.text, at);
  if (char === "&") return entityStepAt(scan.text, at);
  if (char === "`") return codeSpanAt(scan, at);
  if (char === "*" || char === "_") return emphasisAt(scan, at);
  if (scan.markup && (char === "<" || char === "[" || char === "!")) {
    scan.markup.lastIndex = at;
    const match = scan.markup.exec(scan.text);
    if (match?.index === at && match[0].length > 0)
      return { node: { kind: "markup", match }, end: at + match[0].length };
  }
  const link = scan.inLink ? undefined : linkLikeAt(scan, at);
  return link ?? plainStep(scan.text, at, at + 1);
}

/** `\` keeps the punctuation after it as text; before anything else it is text itself. */
function escapeAt(text: string, at: number): Step {
  const next = text[at + 1];
  return next !== undefined && ESCAPABLE.includes(next)
    ? { plain: next, end: at + 2 }
    : plainStep(text, at, at + 1);
}

function entityStepAt(text: string, at: number): Step {
  const entity = entityAt(text.slice(at, at + 12));
  return entity ? { plain: entity.char, end: at + entity.length } : plainStep(text, at, at + 1);
}

/** Code from a run of backticks to the next run exactly as long; without one, the run is text. */
function codeSpanAt(scan: Scan, at: number): Step {
  const run = runLength(scan.text, at, "`");
  const close = closingTicks(scan, at + run, run);
  if (close === -1) return plainStep(scan.text, at, at + run);
  const text = codeText(scan.text.slice(at + run, close));
  return { node: { kind: "code", text }, end: close + run };
}

export function* matchesOutsideCode(text: string, patterns: readonly RegExp[]) {
  const scan: Scan = { text, depth: 0, inLink: false, memos: new Map() };
  const search = new RegExp(
    [/`|\\./, ...patterns].map((pattern) => pattern.source).join("|"),
    "gi",
  );
  for (let match = search.exec(text); match; match = search.exec(text)) {
    if (match[0] === "") search.lastIndex++;
    else if (match[0] === "`") search.lastIndex = codeSpanAt(scan, match.index).end;
    else if (!match[0].startsWith("\\")) yield match;
  }
}

/** Start of the next run of backticks exactly `length` long, at or after `from`. */
const closingTicks = (scan: Scan, from: number, length: number): number =>
  remembered(scan, `\`${length}`, from, (start) =>
    runWhere(scan.text, "`", start, (_at, run) => run === length),
  );

function codeText(written: string): string {
  const code = written.replace(/\n/g, " ");
  // One space of padding lets a span start or end with a backtick.
  const padded =
    code.length > 2 && code.startsWith(" ") && code.endsWith(" ") && code.trim() !== "";
  return padded ? code.slice(1, -1) : code;
}

function emphasisAt(scan: Scan, at: number): Step {
  const { text } = scan;
  const char = text[at];
  const run = runLength(text, at, char);
  if (!opensEmphasis(text, at, run, char)) return plainStep(text, at, at + run);
  // `***` is bold and italic; when nothing closes all three, it is bold around a `*`.
  for (const size of run >= 3 ? [3, 2] : [run]) {
    const closer = closingRun(scan, at + run, char, size);
    if (closer) return emphasisNode(scan, at, size, closer);
  }
  return plainStep(text, at, at + run);
}

/** A run of `run` × `char` at `at` opens emphasis: not before a space, and `_` not inside a word. */
const opensEmphasis = (text: string, at: number, run: number, char: string): boolean =>
  !isSpace(text[at + run]) && (char === "*" || !isWord(text[at - 1]));

/**
 * The run of `char` that can close emphasis opened with `size` of them: not
 * after a space, and for `_` not inside a word. A lone `*` skips over `**`,
 * which belongs to bold text inside. Returns the run's start and length.
 */
function closingRun(
  scan: Scan,
  from: number,
  char: string,
  size: number,
): [number, number] | undefined {
  const { text } = scan;
  const at = remembered(scan, `${char}${size}`, from, (start) =>
    runWhere(text, char, start, (run, length) => closesEmphasis(text, run, length, char, size)),
  );
  return at === -1 ? undefined : [at, runLength(text, at, char)];
}

function closesEmphasis(
  text: string,
  at: number,
  run: number,
  char: string,
  size: number,
): boolean {
  const fits = size === 1 ? run !== 2 : run >= size;
  return fits && !isSpace(text[at - 1]) && (char === "*" || !isWord(text[at + run]));
}

function emphasisNode(scan: Scan, at: number, size: number, closer: [number, number]): Step {
  const [start, length] = closer;
  const inner = parseInline(
    scan.text.slice(at + size, start + length - size),
    scan.depth + 1,
    scan.inLink,
    scan.markup,
  );
  return { node: emphasis(size, inner), end: start + length };
}

const emphasis = (size: number, children: Inline[]): Inline =>
  size === 1
    ? { kind: "em", children }
    : size === 2
      ? { kind: "strong", children }
      : { kind: "strong", children: [{ kind: "em", children }] };

/** A link or an address starting at `at`, when one does. */
function linkLikeAt(scan: Scan, at: number): Step | undefined {
  const char = scan.text[at];
  if (char === "[") return linkAt(scan, at);
  if (char === "<") return angleAddressAt(scan, at);
  return addressAt(scan.text, at);
}

/** `[label](address "title")` at `at`, when the address may be followed. */
function linkAt(scan: Scan, at: number): Step | undefined {
  const close = nextOf(scan, "]", at + 1);
  if (close === -1 || scan.text[close + 1] !== "(") return undefined;
  const target = linkTargetAt(scan, close + 2);
  if (!target) return undefined;
  const children = parseInline(scan.text.slice(at + 1, close), scan.depth + 1, true, scan.markup);
  return { node: { kind: "link", href: target.href, children }, end: target.end };
}

/** `address "title")` from `start`: where the link goes and where it ends. */
function linkTargetAt(scan: Scan, start: number): { href: string; end: number } | undefined {
  const limit = Math.min(scan.text.length, start + MAX_URL);
  // Without a closing parenthesis in reach there is no link, and nothing to walk through.
  const paren = nextOf(scan, ")", start);
  if (paren === -1 || paren > limit) return undefined;
  const destination = destinationAt(scan, start, limit);
  if (!destination) return undefined;
  const end = titleEnd(scan, skipBlanks(scan.text, destination.end));
  if (end === undefined || scan.text[end] !== ")") return undefined;
  const href = safeHref(destination.address);
  return href === undefined ? undefined : { href, end: end + 1 };
}

/** `<address>` or an address up to a space or its unmatched `)`, and where it ends. */
function destinationAt(
  scan: Scan,
  start: number,
  limit: number,
): { address: string; end: number } | undefined {
  if (scan.text[start] !== "<") {
    const end = bareDestinationEnd(scan.text, start, limit);
    return { address: scan.text.slice(start, end), end };
  }
  const end = nextOf(scan, ">", start);
  if (end === -1 || end > limit) return undefined;
  return { address: scan.text.slice(start + 1, end), end: end + 1 };
}

function bareDestinationEnd(text: string, start: number, limit: number): number {
  let cursor = start;
  let open = 0;
  while (cursor < limit && !isSpace(text[cursor])) {
    if (text[cursor] === "(") open += 1;
    else if (text[cursor] === ")") {
      if (open === 0) break;
      open -= 1;
    }
    cursor += 1;
  }
  return cursor;
}

/** Past an optional quoted title at `from` and the blanks after it; undefined when it never ends. */
function titleEnd(scan: Scan, from: number): number | undefined {
  const quote = scan.text[from];
  if (quote !== '"' && quote !== "'") return from;
  const end = nextOf(scan, quote, from + 1);
  if (end === -1 || end > from + MAX_URL) return undefined;
  return skipBlanks(scan.text, end + 1);
}

function skipBlanks(text: string, from: number): number {
  let at = from;
  while (text[at] === " " || text[at] === "\t") at += 1;
  return at;
}

/** `<https://…>`; any other `<` is text, tags included. */
function angleAddressAt(scan: Scan, at: number): Step | undefined {
  const close = scan.text.startsWith("<http", at) ? nextOf(scan, ">", at) : -1;
  if (close === -1 || close > at + MAX_URL) return undefined;
  const written = scan.text.slice(at + 1, close);
  const href = /\s/.test(written) ? undefined : safeHref(written);
  return href === undefined ? undefined : addressLink(href, written, close + 1);
}

/** A bare `http://` or `https://` address at `at`, without the punctuation that ends the sentence. */
function addressAt(text: string, at: number): Step | undefined {
  if (!text.startsWith("http://", at) && !text.startsWith("https://", at)) return undefined;
  if (isWord(text[at - 1])) return undefined;
  const written = text.slice(at, addressEnd(text, at));
  const href = safeHref(written);
  return href === undefined ? undefined : addressLink(href, written, at + written.length);
}

function addressEnd(text: string, at: number): number {
  let end = at;
  const limit = Math.min(text.length, at + MAX_URL);
  while (end < limit && !URL_END.test(text[end])) end += 1;
  while (end > at && trailsAddress(text, at, end)) end -= 1;
  return end;
}

/** The character before `end` follows the address rather than belonging to it. */
function trailsAddress(text: string, at: number, end: number): boolean {
  const last = text[end - 1];
  const unmatched =
    (last === ")" && !text.slice(at, end - 1).includes("(")) ||
    (last === "]" && !text.slice(at, end - 1).includes("["));
  return unmatched || TRAILING.includes(last);
}

/** An address shown as it was written, linked to where it goes. */
const addressLink = (href: string, written: string, end: number): Step => ({
  node: { kind: "link", href, children: [{ kind: "text", text: written }] },
  end,
});

const indentOf = (line: string): number => {
  let width = 0;
  for (const char of line) {
    if (char === " ") width += 1;
    else if (char === "\t") width += 4;
    else break;
  }
  return width;
};

type Fence = { indent: number; char: string; length: number; info: string };

function fenceAt(line: string): Fence | undefined {
  const start = line.length - line.trimStart().length;
  const char = line[start];
  if (char !== "`" && char !== "~") return undefined;
  const length = runLength(line, start, char);
  if (length < 3) return undefined;
  const info = line.slice(start + length).trim();
  // A backtick after the opening run means inline code, not a fence.
  if (char === "`" && info.includes("`")) return undefined;
  return { indent: start, char, length, info };
}

const closesFence = (line: string, fence: Fence): boolean => {
  const trimmed = line.trim();
  return trimmed.length >= fence.length && runLength(trimmed, 0, fence.char) === trimmed.length;
};

const HEADING = /^ {0,3}(#{1,6})[ \t]+(?=\S)/;

function headingAt(line: string): { level: number; text: string } | undefined {
  const match = HEADING.exec(line);
  if (!match) return undefined;
  let text = line.slice(match[0].length).trimEnd();
  // A closing run of `#` set off by a space is decoration.
  let end = text.length;
  while (text[end - 1] === "#") end -= 1;
  if (end < text.length && (end === 0 || text[end - 1] === " " || text[end - 1] === "\t")) {
    text = text.slice(0, end).trimEnd();
  }
  return { level: match[1].length, text };
}

function isRule(line: string): boolean {
  if (indentOf(line) > 3) return false;
  const marks = line.replace(/[ \t]/g, "");
  const char = marks[0];
  if (marks.length < 3 || (char !== "-" && char !== "*" && char !== "_")) return false;
  return runLength(marks, 0, char) === marks.length;
}

const LIST_ITEM = /^[ \t]*(?:([-*+])|(\d{1,9})[.)])(?:[ \t]+|$)/;

type Bullet = { indent: number; ordered: boolean; start: number; text: string };

function bulletAt(line: string): Bullet | undefined {
  const match = LIST_ITEM.exec(line);
  if (!match) return undefined;
  return {
    indent: indentOf(line),
    ordered: match[2] !== undefined,
    start: match[2] === undefined ? 1 : Number(match[2]),
    text: line.slice(match[0].length),
  };
}

/** Nests the bullets of one list by their indentation. */
function buildList(bullets: readonly Bullet[], raw: string, inline: InlineReader): ListBlock {
  const [first] = bullets;
  const root: ListBlock = {
    kind: "list",
    raw,
    ordered: first.ordered,
    start: first.start,
    items: [],
  };
  const open = [{ indent: first.indent, list: root }];
  for (const bullet of bullets) {
    while (open.length > 1 && bullet.indent < open[open.length - 1].indent) open.pop();
    let level = open[open.length - 1];
    const parent = level.list.items.at(-1);
    if (bullet.indent >= level.indent + 2 && parent && open.length < MAX_LIST_DEPTH) {
      const nested: ListBlock = {
        kind: "list",
        raw: "",
        ordered: bullet.ordered,
        start: bullet.start,
        items: [],
      };
      parent.lists.push(nested);
      level = { indent: bullet.indent, list: nested };
      open.push(level);
    }
    level.list.items.push(itemOf(bullet.text, inline));
  }
  return root;
}

const TASK = /^\[([ xX])\](?:[ \t]+|$)/;

function itemOf(text: string, inline: InlineReader): ListItem {
  const task = TASK.exec(text);
  if (!task) return { content: inline(text), lists: [] };
  return {
    content: inline(text.slice(task[0].length)),
    lists: [],
    checked: task[1] !== " ",
  };
}

type InlineReader = (text: string) => Inline[];
type MarkdownReader = { inline: InlineReader; startsBlock?: (line: string) => boolean };

const isBlank = (line: string): boolean => line.trim() === "";

/** A line that starts a block of its own, ending the paragraph or list before it. */
const startsBlock = (line: string): boolean =>
  fenceAt(line) !== undefined ||
  headingAt(line) !== undefined ||
  isRule(line) ||
  quoteText(line) !== undefined;

const rawOf = (lines: readonly string[], from: number, to: number): string =>
  lines.slice(from, to).join("\n");

/** A block read from the lines, and the line after it. */
type Read = { block: Block; next: number };

/** Reads the blocks of `source`. Incomplete text reads as what it is so far; nothing throws. */
export function parseMarkdown(
  source: string,
  depth = 0,
  reader: MarkdownReader = { inline: parseInline },
): Block[] {
  const lines = source.replace(/\r\n?/g, "\n").split("\n");
  const blocks: Block[] = [];
  let index = 0;
  while (index < lines.length) {
    if (isBlank(lines[index])) {
      index += 1;
      continue;
    }
    const read = readBlock(lines, index, depth, reader);
    blocks.push(read.block);
    index = read.next;
  }
  return blocks;
}

/** The block that starts at the line `from`, which is not blank. */
function readBlock(
  lines: readonly string[],
  from: number,
  depth: number,
  reader: MarkdownReader,
): Read {
  const line = lines[from];
  const fence = fenceAt(line);
  if (fence) return readFence(lines, from, fence);
  const heading = headingAt(line);
  if (heading) {
    const content = reader.inline(heading.text);
    return { block: { kind: "heading", raw: line, level: heading.level, content }, next: from + 1 };
  }
  if (isRule(line)) return { block: { kind: "rule", raw: line }, next: from + 1 };
  if (depth < MAX_QUOTE_DEPTH && quoteText(line) !== undefined)
    return readQuote(lines, from, depth, reader);
  const table = readTable(lines, from, reader);
  if (table) return table;
  const first = bulletAt(line);
  if (first) return readList(lines, from, first, reader);
  return readParagraph(lines, from, reader.inline);
}

const QUOTE = /^ {0,3}>[ ]?/;

/** The text of a block quote's line without its `>`; undefined when the line is not one. */
const quoteText = (line: string): string | undefined => {
  const match = QUOTE.exec(line);
  return match ? line.slice(match[0].length) : undefined;
};

/** A run of `>` lines: its text, read as blocks of its own. */
function readQuote(
  lines: readonly string[],
  from: number,
  depth: number,
  reader: MarkdownReader,
): Read {
  const { inner, next } = quotedLines(lines, from);
  const block: Block = {
    kind: "quote",
    raw: rawOf(lines, from, next),
    blocks: parseMarkdown(inner.join("\n"), depth + 1, reader),
  };
  return { block, next };
}

/** The run of `>` lines from the line `from`, without their `>`, and the line after it. */
function quotedLines(lines: readonly string[], from: number): { inner: string[]; next: number } {
  const inner: string[] = [];
  let index = from;
  while (index < lines.length) {
    const text = quoteText(lines[index]);
    if (text === undefined) break;
    inner.push(text);
    index += 1;
  }
  return { inner, next: index };
}

/** The cells of a table row, split at the `|` that is not escaped; `\|` is a `|` in a cell. */
function tableCells(line: string): string[] {
  let text = line.trim();
  if (text.startsWith("|")) text = text.slice(1);
  if (text.endsWith("|") && !text.endsWith("\\|")) text = text.slice(0, -1);
  return text.split(/(?<!\\)\|/).map((cell) => cell.replace(/\\\|/g, "|").trim());
}

const DELIMITER_CELL = /^(:)?-+(:)?$/;

function alignOf(cell: string): TableAlign | undefined {
  const match = DELIMITER_CELL.exec(cell);
  if (!match) return undefined;
  if (match[1] && match[2]) return "center";
  return match[2] ? "right" : match[1] ? "left" : null;
}

/** The alignments of a delimiter row (`|---|:-:|`) with `columns` cells; undefined when it is not one. */
function delimiterRow(line: string | undefined, columns: number): TableAlign[] | undefined {
  if (line === undefined || !line.includes("-")) return undefined;
  const cells = tableCells(line);
  const align = cells.map(alignOf);
  if (cells.length !== columns || align.some((one) => one === undefined)) return undefined;
  return align as TableAlign[];
}

/** The header cells and the alignments when a table starts at the line `from`. */
function tableStart(
  lines: readonly string[],
  from: number,
): { header: string[]; align: TableAlign[] } | undefined {
  const head = lines[from];
  if (!head.includes("|") || bulletAt(head) !== undefined) return undefined;
  const header = tableCells(head);
  const align = delimiterRow(lines[from + 1], header.length);
  return align && { header, align };
}

/** A header row, a delimiter row, then rows up to a blank line or another block. */
function readTable(
  lines: readonly string[],
  from: number,
  reader: MarkdownReader,
): Read | undefined {
  const start = tableStart(lines, from);
  if (!start) return undefined;
  const { header, align } = start;
  const { inline } = reader;
  const rows: Inline[][][] = [];
  let index = from + 2;
  while (index < lines.length && !isBlank(lines[index]) && !startsBlock(lines[index])) {
    if (reader.startsBlock?.(lines[index])) break;
    // A short row is padded and a long one cut, as GitHub does.
    const cells = tableCells(lines[index]);
    rows.push(header.map((_, column) => inline(cells[column] ?? "")));
    index += 1;
  }
  const block: TableBlock = {
    kind: "table",
    raw: rawOf(lines, from, index),
    align,
    header: header.map((cell) => inline(cell)),
    rows,
  };
  return { block, next: index };
}

function readFence(lines: readonly string[], from: number, fence: Fence): Read {
  let index = from + 1;
  const body: string[] = [];
  let closed = false;
  while (index < lines.length) {
    const next = lines[index];
    index += 1;
    if (closesFence(next, fence)) {
      closed = true;
      break;
    }
    // Code inside an indented fence is indented with it.
    body.push(next.slice(Math.min(fence.indent, next.length - next.trimStart().length)));
  }
  const block: Block = {
    kind: "code",
    raw: rawOf(lines, from, index),
    text: body.join("\n"),
    lang: fence.info.split(/\s+/)[0] ?? "",
    closed,
  };
  return { block, next: index };
}

/** Lines rewritten, the line where reading goes on, and what is left of that line when it is cut. */
type Rewrite = { written: string[]; next: number; rest?: string };

/**
 * What a person typed, with every ``` pair that spans lines written as a fence, wherever on a
 * line its backticks sit. Markdown would hide the words after the opening ones, and miss the
 * closing ones. A fence that is already one stays as it is.
 */
export function looseFences(source: string, depth = 0): string {
  const lines = source.replace(/\r\n?/g, "\n").split("\n");
  const out: string[] = [];
  let index = 0;
  while (index < lines.length) {
    const step = standardFence(lines, index) ??
      looseQuote(lines, index, depth) ??
      looseFence(lines, index) ?? { written: [lines[index]], next: index + 1 };
    for (const line of step.written) out.push(line);
    index = step.next;
    if (step.rest !== undefined) lines[index] = step.rest;
  }
  return out.join("\n");
}

const WORD = /^[\w+#.-]*$/;

/** `words` after an opening ``` name a language: `js`, and neither `cat file.js` nor `file.js`. */
const namesLanguage = (words: string): boolean =>
  !/[\s.]/.test(words) && languageOfFence(words) !== undefined;

const opensLanguage = (line: string): boolean => namesLanguage(fenceAt(line)?.info ?? "");

/** A fence only Markdown's own rules apply to: of `~`, of more than three backticks, or well formed. */
function standardFence(lines: readonly string[], from: number): Rewrite | undefined {
  const fence = fenceAt(lines[from]);
  if (!fence) return undefined;
  const threeTicks = fence.char === "`" && fence.length === 3;
  if (threeTicks && !WORD.test(fence.info)) return undefined;
  const end = threeTicks ? closingLine(lines, from, fence) : readFence(lines, from, fence).next;
  return end === -1 ? undefined : { written: lines.slice(from, end), next: end };
}

/**
 * The line after the one that closes `fence`, or -1 when none does or another fence starts first.
 * After a word that may be code, a ``` left open on a line is taken for the end of that code.
 */
function closingLine(lines: readonly string[], from: number, fence: Fence): number {
  const mayBeCode = fence.info !== "" && !namesLanguage(fence.info);
  for (let index = from + 1; index < lines.length; index += 1) {
    if (closesFence(lines[index], fence)) return index + 1;
    if (opensLanguage(lines[index])) return -1;
    if (mayBeCode && openingTicks(lines[index]) !== -1) return -1;
  }
  return -1;
}

function looseQuote(lines: readonly string[], from: number, depth: number): Rewrite | undefined {
  if (depth >= MAX_QUOTE_DEPTH || quoteText(lines[from]) === undefined) return undefined;
  const { inner, next } = quotedLines(lines, from);
  const written = looseFences(inner.join("\n"), depth + 1).split("\n");
  return { written: written.map((line) => `> ${line}`), next };
}

const THREE_TICKS = /(?<!`)```(?!`)/g;

/** Where the ``` that no other on the line closes starts, or -1. */
function openingTicks(line: string): number {
  const runs = [...line.matchAll(THREE_TICKS)];
  return runs.length % 2 === 1 ? runs[runs.length - 1].index : -1;
}

/** The ``` left open on the line `from` and the next ones, as a fence; what follows them is read next. */
function looseFence(lines: readonly string[], from: number): Rewrite | undefined {
  const at = openingTicks(lines[from]);
  if (at === -1) return undefined;
  const before = lines[from].slice(0, at);
  const first = lines[from].slice(at + 3);
  let end = from + 1;
  while (end < lines.length && lines[end].search(THREE_TICKS) === -1) end += 1;
  if (end === lines.length || opensLanguage(lines[end])) {
    const hidesWords = isBlank(before) && !opensLanguage(lines[from]);
    return hidesWords ? { written: ["```", first], next: from + 1 } : undefined;
  }
  return closedFence(lines, { from, at, end });
}

/** The lines from the ``` at `at` on the line `from` to the first ``` on the line `end`, as a fence. */
function closedFence(
  lines: readonly string[],
  { from, at, end }: { from: number; at: number; end: number },
): Rewrite {
  const before = lines[from].slice(0, at);
  const first = lines[from].slice(at + 3);
  const closeAt = lines[end].search(THREE_TICKS);
  const last = lines[end].slice(0, closeAt);
  const rest = lines[end].slice(closeAt + 3).trimStart();
  const info = first.trim();
  const named = info === "" || namesLanguage(info);
  const written = [
    ...(isBlank(before) ? [] : [before]),
    ...(named ? [`\`\`\`${info}`] : ["```", first]),
    ...lines.slice(from + 1, end),
    ...(isBlank(last) ? [] : [last]),
    "```",
  ];
  return { written, next: end, rest };
}

function readList(
  lines: readonly string[],
  from: number,
  first: Bullet,
  reader: MarkdownReader,
): Read {
  const bullets = [first];
  let index = from + 1;
  while (index < lines.length) {
    if (isBlank(lines[index])) {
      const after = nextFilled(lines, index);
      if (!continuesList(lines[after])) break;
      index = after;
      continue;
    }
    if (reader.startsBlock?.(lines[index]) || !addListLine(bullets, lines[index])) break;
    index += 1;
  }
  return { block: buildList(bullets, rawOf(lines, from, index), reader.inline), next: index };
}

/** The first line after `from` that is not blank, or the end. */
function nextFilled(lines: readonly string[], from: number): number {
  let at = from + 1;
  while (at < lines.length && isBlank(lines[at])) at += 1;
  return at;
}

/** A blank line between items is spacing; before anything else it ends the list. */
const continuesList = (line: string | undefined): boolean =>
  line !== undefined && !isRule(line) && bulletAt(line) !== undefined;

/** Adds `line` to the list, as an item or as more of the last one; false when it ends the list. */
function addListLine(bullets: Bullet[], line: string): boolean {
  if (startsBlock(line)) return false;
  const bullet = bulletAt(line);
  if (!bullet) {
    // A line that is not a bullet continues the item above it.
    bullets[bullets.length - 1].text += `\n${line.trim()}`;
    return true;
  }
  // Bullets after numbers at the same level are another list.
  const [first] = bullets;
  if (bullet.ordered !== first.ordered && bullet.indent < first.indent + 2) return false;
  bullets.push(bullet);
  return true;
}

function readParagraph(lines: readonly string[], from: number, inline: InlineReader): Read {
  let index = from + 1;
  // A table needs no blank line before it: its header row ends the paragraph, as on GitHub.
  while (index < lines.length && !endsParagraph(lines[index]) && !tableStart(lines, index))
    index += 1;
  const raw = rawOf(lines, from, index);
  return { block: { kind: "paragraph", raw, content: inline(raw) }, next: index };
}

const endsParagraph = (line: string): boolean =>
  isBlank(line) || startsBlock(line) || bulletAt(line) !== undefined;

/**
 * `next`, with the blocks of `previous` kept wherever they read the same.
 * While a message streams only its last block changes, so only that one is
 * drawn again.
 */
export function reuseBlocks(previous: readonly Block[] | undefined, next: Block[]): Block[] {
  if (!previous) return next;
  return next.map((block, index) => {
    const before = previous[index];
    return before && before.kind === block.kind && before.raw === block.raw ? before : block;
  });
}
