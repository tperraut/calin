import { StreamLanguage, type StreamParser } from "@codemirror/language";
import type { Extension } from "@codemirror/state";
import { languageOf, type LanguageId } from "@calin/client/languages";

type Loader = () => Promise<Extension>;

// A classic CodeMirror 5 mode, wrapped for CodeMirror 6.
const legacy =
  (load: () => Promise<StreamParser<unknown>>): Loader =>
  () =>
    load().then((parser) => StreamLanguage.define(parser));

const javascript =
  (config: { jsx?: boolean; typescript?: boolean }): Loader =>
  () =>
    import("@codemirror/lang-javascript").then((m) => m.javascript(config));

const shell = legacy(() => import("@codemirror/legacy-modes/mode/shell").then((m) => m.shell));
const toml = legacy(() => import("@codemirror/legacy-modes/mode/toml").then((m) => m.toml));
const clike = () => import("@codemirror/legacy-modes/mode/clike");
const xml = legacy(() => import("@codemirror/legacy-modes/mode/xml").then((m) => m.xml));
const diff = legacy(() => import("@codemirror/legacy-modes/mode/diff").then((m) => m.diff));
const yaml: Loader = () => import("@codemirror/lang-yaml").then((m) => m.yaml());
const json: Loader = () => import("@codemirror/lang-json").then((m) => m.json());
const markdown: Loader = () => import("@codemirror/lang-markdown").then((m) => m.markdown());
const html: Loader = () => import("@codemirror/lang-html").then((m) => m.html());

// Each grammar is its own chunk, fetched the first time a file of that type is shown. Which
// grammar a file takes is shared with the new app (@calin/client/languages).
const loaders: Record<LanguageId, Loader> = {
  typescript: javascript({ typescript: true }),
  tsx: javascript({ typescript: true, jsx: true }),
  javascript: javascript({}),
  jsx: javascript({ jsx: true }),
  json,
  markdown,
  rust: () => import("@codemirror/lang-rust").then((m) => m.rust()),
  html,
  css: () => import("@codemirror/lang-css").then((m) => m.css()),
  python: () => import("@codemirror/lang-python").then((m) => m.python()),
  yaml,
  toml,
  shell,
  go: legacy(() => import("@codemirror/legacy-modes/mode/go").then((m) => m.go)),
  c: legacy(() => clike().then((m) => m.c)),
  cpp: legacy(() => clike().then((m) => m.cpp)),
  java: legacy(() => clike().then((m) => m.java)),
  kotlin: legacy(() => clike().then((m) => m.kotlin)),
  sql: legacy(() => import("@codemirror/legacy-modes/mode/sql").then((m) => m.standardSQL)),
  ruby: legacy(() => import("@codemirror/legacy-modes/mode/ruby").then((m) => m.ruby)),
  xml,
  diff,
  dockerfile: legacy(() =>
    import("@codemirror/legacy-modes/mode/dockerfile").then((m) => m.dockerFile),
  ),
};

/** The grammar for a file, by its name; `undefined` means plain text. */
export function languageFor(path: string): Loader | undefined {
  const id = languageOf(path);
  return id === undefined ? undefined : loaders[id];
}
