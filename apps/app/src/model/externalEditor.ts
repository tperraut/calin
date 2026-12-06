// Opening a file or a worktree in an editor on the user's machine. The editor's own URL scheme
// does it: the browser hands `vscode://file/<path>:<line>:<col>` or `zed://file/<path>:<line>:<col>`
// to the OS. This is the one place that builds those URLs and the one place that decides which
// text of an agent is a path; every link in the app comes from here.

export type ExternalEditor = "zed" | "vscode";

export const EDITOR_NAME: Readonly<Record<ExternalEditor, string>> = {
  zed: "Zed",
  vscode: "VS Code",
};

/** Where a link points: a path, as the agent or the server wrote it, and where in the file. */
export type EditorTarget = {
  path: string;
  /** The directory a relative `path` is relative to: the repo's worktree. */
  root?: string;
  line?: number;
  col?: number;
};

const SCHEME: Readonly<Record<ExternalEditor, string>> = {
  zed: "zed://file",
  vscode: "vscode://file",
};

/** `root` and `path` as one absolute path with no `.` or `..`, or `undefined` when it has none. */
export function absolutePath(target: Pick<EditorTarget, "path" | "root">): string | undefined {
  const full = target.path.startsWith("/")
    ? target.path
    : target.root?.startsWith("/") === true
      ? `${target.root}/${target.path}`
      : undefined;
  if (full === undefined || full.includes("\0")) return undefined;
  const parts: string[] = [];
  for (const part of full.split("/")) {
    if (part === "" || part === ".") continue;
    if (part === "..") {
      if (parts.pop() === undefined) return undefined;
    } else parts.push(part);
  }
  return `/${parts.join("/")}`;
}

const position = (value: number | undefined): value is number =>
  value !== undefined && Number.isInteger(value) && value >= 1;

/**
 * The URL that opens `target` in `editor`, or `undefined` when the path stays relative for want
 * of a root. Only this function writes such a URL, from an encoded path: an address an agent
 * wrote never goes through.
 */
export function editorUrl(editor: ExternalEditor, target: EditorTarget): string | undefined {
  const abs = absolutePath(target);
  if (abs === undefined) return undefined;
  const encoded = abs.split("/").map(encodeURIComponent).join("/");
  const at = position(target.line)
    ? `:${target.line}${position(target.col) ? `:${target.col}` : ""}`
    : "";
  return `${SCHEME[editor]}${encoded}${at}`;
}

/** `"src/a.rs:42:7"` as a path and its position; a text without one is the path itself. */
export function splitPosition(text: string): { path: string; line?: number; col?: number } {
  const found = /^(.+?)(?::(\d+)(?::(\d+))?|#L(\d+)(?:C(\d+))?)$/.exec(text);
  if (found === null) return { path: text };
  const line = Number(found[2] ?? found[4]);
  const col = found[3] ?? found[5];
  return { path: found[1], line, ...(col === undefined ? {} : { col: Number(col) }) };
}

/** Why an editor link cannot work from this browser, or `undefined` when it can. */
export function externalEditorGap(hostname: string = location.hostname): string | undefined {
  // A browser on another device (a phone on the private network) has none of the server's files.
  // The page's address is all the app knows: only a loopback address proves the same device.
  return isLoopback(hostname) ? undefined : "this browser is not on the computer that runs Calin";
}

const isLoopback = (hostname: string): boolean =>
  hostname === "localhost" || /^127\.\d+\.\d+\.\d+$/.test(hostname) || /^\[?::1\]?$/.test(hostname);

/** The files and worktrees a conversation knows, to tell a path from other text. */
export type PathIndex = {
  /** Absolute paths of the session's worktrees, the primary one first. */
  roots: readonly string[];
  /** Absolute paths of the files the session touched or read. */
  files: ReadonlySet<string>;
};

/** A file of the session's listing that `text` names, as an absolute path. */
export function knownFile(text: string, index: PathIndex): string | undefined {
  for (const root of text.startsWith("/") ? [undefined] : index.roots) {
    const abs = absolutePath({ path: text, root });
    if (abs !== undefined && index.files.has(abs)) return abs;
  }
  return undefined;
}

// What a path looks like in text: segments of name characters, at least one dot or slash.
const PATH_CHARS = String.raw`[\w@+~.\-]+(?:/[\w@+~.\-]+)*`;
const TOKEN = new RegExp(String.raw`(?<![\w/@.~-])/?${PATH_CHARS}(?::\d+(?::\d+)?)?`, "g");
// A file name has an extension that carries a letter: not `1.5`, not `e.g`.
const EXTENSION = /\.(?=[A-Za-z0-9]*[A-Za-z])[A-Za-z0-9]{2,8}$|\/[^/]+\.[A-Za-z0-9]{1,8}$/;

/**
 * The link an inline code span makes: the file when the listing knows it, else any path with
 * an extension, relative to the primary worktree. Not a URL, not a command.
 */
export function codePath(text: string, index: PathIndex): EditorTarget | undefined {
  if (!/^[\w@+~./\-:#]+$/.test(text) || text.includes("://")) return undefined;
  const { path, line, col } = splitPosition(text);
  const known = knownFile(path, index);
  if (known === undefined && !EXTENSION.test(path)) return undefined;
  if (known === undefined && index.roots.length === 0 && !path.startsWith("/")) return undefined;
  const found = { path: known ?? path, root: index.roots[0], line, col };
  return absolutePath(found) === undefined ? undefined : found;
}

export type PathPart = { text: string } | { text: string; target: EditorTarget };

/** Plain text cut into text and the paths of the session's files it names; no other guess. */
export function linkPaths(text: string, index: PathIndex): PathPart[] {
  const parts: PathPart[] = [];
  let from = 0;
  for (const found of text.matchAll(TOKEN)) {
    // The sentence's last full stop is not part of the name.
    const written = found[0].replace(/[.:]+$/, "");
    const { path, line, col } = splitPosition(written);
    const abs = knownFile(path, index);
    if (abs === undefined) continue;
    if (found.index > from) parts.push({ text: text.slice(from, found.index) });
    parts.push({ text: written, target: { path: abs, line, col } });
    from = found.index + written.length;
  }
  if (from < text.length) parts.push({ text: text.slice(from) });
  return parts;
}

/** `path` as written under the worktree that holds it, or as it is. */
export function relativeTo(path: string, roots: readonly string[]): string {
  const root = roots.find((one) => path.startsWith(`${one}/`));
  return root === undefined ? path : path.slice(root.length + 1);
}
