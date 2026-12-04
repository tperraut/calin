// Which grammar colours a file, by its name. Each web app maps these ids to its own loaders.

export const LANGUAGE_IDS = [
  "typescript",
  "tsx",
  "javascript",
  "jsx",
  "json",
  "markdown",
  "rust",
  "html",
  "css",
  "python",
  "yaml",
  "toml",
  "shell",
  "go",
  "c",
  "cpp",
  "java",
  "kotlin",
  "sql",
  "ruby",
  "xml",
  "diff",
  "dockerfile",
] as const;

export type LanguageId = (typeof LANGUAGE_IDS)[number];

const byExtension: Record<string, LanguageId> = {
  ts: "typescript",
  mts: "typescript",
  cts: "typescript",
  tsx: "tsx",
  js: "javascript",
  mjs: "javascript",
  cjs: "javascript",
  jsx: "jsx",
  json: "json",
  jsonc: "json",
  md: "markdown",
  markdown: "markdown",
  rs: "rust",
  html: "html",
  htm: "html",
  css: "css",
  py: "python",
  pyi: "python",
  yaml: "yaml",
  yml: "yaml",
  toml: "toml",
  sh: "shell",
  bash: "shell",
  zsh: "shell",
  go: "go",
  c: "c",
  h: "c",
  cpp: "cpp",
  hpp: "cpp",
  cc: "cpp",
  java: "java",
  kt: "kotlin",
  sql: "sql",
  rb: "ruby",
  xml: "xml",
  svg: "xml",
  diff: "diff",
  patch: "diff",
};

// Files known by their whole name rather than an extension.
const byName: Record<string, LanguageId> = {
  dockerfile: "dockerfile",
  "cargo.lock": "toml",
  ".bashrc": "shell",
  ".zshrc": "shell",
  ".profile": "shell",
  ".envrc": "shell",
};

/** The grammar for a file, by its name; `undefined` means plain text. */
export function languageOf(path: string): LanguageId | undefined {
  const name = path.slice(path.lastIndexOf("/") + 1).toLowerCase();
  if (Object.hasOwn(byName, name)) return byName[name];
  const dot = name.lastIndexOf(".");
  if (dot <= 0) return undefined;
  const extension = name.slice(dot + 1);
  return Object.hasOwn(byExtension, extension) ? byExtension[extension] : undefined;
}

/** The grammar a fenced code block names (`rust`, `rs`, `ts`…); `undefined` means plain text. */
export function languageOfFence(info: string): LanguageId | undefined {
  const name = info.trim().toLowerCase();
  if (name === "") return undefined;
  if ((LANGUAGE_IDS as readonly string[]).includes(name)) return name as LanguageId;
  return languageOf(`snippet.${name}`);
}
