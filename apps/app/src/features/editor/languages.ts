// The grammar of each kind of file, fetched the first time a file of that kind is shown. Which
// kind a file is comes from the table shared with the old app (@calin/client/languages).
import { languageOf, type LanguageId } from "@calin/client/languages";
import { StreamLanguage, type Language, type StreamParser } from "@codemirror/language";

type Loader = () => Promise<Language>;

// A classic CodeMirror 5 mode, wrapped for CodeMirror 6.
const legacy =
  (load: () => Promise<StreamParser<unknown>>): Loader =>
  () =>
    load().then((parser) => StreamLanguage.define(parser));

const javascript =
  (config: { jsx?: boolean; typescript?: boolean }): Loader =>
  () =>
    import("@codemirror/lang-javascript").then((m) => m.javascript(config).language);
const clike = () => import("@codemirror/legacy-modes/mode/clike");

const loaders: Record<LanguageId, Loader> = {
  typescript: javascript({ typescript: true }),
  tsx: javascript({ typescript: true, jsx: true }),
  javascript: javascript({}),
  jsx: javascript({ jsx: true }),
  json: () => import("@codemirror/lang-json").then((m) => m.json().language),
  markdown: () => import("@codemirror/lang-markdown").then((m) => m.markdown().language),
  rust: () => import("@codemirror/lang-rust").then((m) => m.rust().language),
  html: () => import("@codemirror/lang-html").then((m) => m.html().language),
  css: () => import("@codemirror/lang-css").then((m) => m.css().language),
  python: () => import("@codemirror/lang-python").then((m) => m.python().language),
  yaml: () => import("@codemirror/lang-yaml").then((m) => m.yaml().language),
  toml: legacy(() => import("@codemirror/legacy-modes/mode/toml").then((m) => m.toml)),
  shell: legacy(() => import("@codemirror/legacy-modes/mode/shell").then((m) => m.shell)),
  go: legacy(() => import("@codemirror/legacy-modes/mode/go").then((m) => m.go)),
  c: legacy(() => clike().then((m) => m.c)),
  cpp: legacy(() => clike().then((m) => m.cpp)),
  java: legacy(() => clike().then((m) => m.java)),
  kotlin: legacy(() => clike().then((m) => m.kotlin)),
  sql: legacy(() => import("@codemirror/legacy-modes/mode/sql").then((m) => m.standardSQL)),
  ruby: legacy(() => import("@codemirror/legacy-modes/mode/ruby").then((m) => m.ruby)),
  xml: legacy(() => import("@codemirror/legacy-modes/mode/xml").then((m) => m.xml)),
  diff: legacy(() => import("@codemirror/legacy-modes/mode/diff").then((m) => m.diff)),
  dockerfile: legacy(() =>
    import("@codemirror/legacy-modes/mode/dockerfile").then((m) => m.dockerFile),
  ),
};

/** The grammar of a file, or `undefined` for plain text or a grammar that failed to load. */
export function loadLanguage(path: string): Promise<Language | undefined> {
  return loadLanguageId(languageOf(path));
}

/** The grammar of one of the known kinds of text (a fenced block's), as `loadLanguage`. */
export async function loadLanguageId(id: LanguageId | undefined): Promise<Language | undefined> {
  if (id === undefined) return undefined;
  try {
    return await loaders[id]();
  } catch {
    // Without its grammar a file is still readable as plain text.
    return undefined;
  }
}
