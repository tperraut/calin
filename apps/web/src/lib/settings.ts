import type { Fallback } from "@calin/client/gen/Fallback";
import type { PermissionMode } from "@calin/client/gen/PermissionMode";
import type { Settings } from "@calin/client/gen/Settings";
import { blankAsNull } from "./format";

export type SettingsField =
  | "home_repo"
  | "scan_roots"
  | "clone_root"
  | "max_parallel"
  | "github_refresh_minutes"
  | "github_project";

/** The field a refusal is about, and for the scan roots which one, when the message names it. */
export type SettingsBlame = { field: SettingsField; scanRoot?: string };

const NAMED: ReadonlyArray<[RegExp, SettingsField]> = [
  [/home[ _-]?repo/, "home_repo"],
  [/scan[ _-]?root/, "scan_roots"],
  [/clone[ _-]?root/, "clone_root"],
  [/(max[ _-]?)?parallel|at once/, "max_parallel"],
  [/github[ _-]?refresh|refresh/, "github_refresh_minutes"],
  [/github[ _-]?project|project/, "github_project"],
];

/**
 * The field a 400 from `PUT /settings` most plausibly concerns. The contract
 * gives a message only (api.rs), so this reads it: a field named in words
 * first, then the longest path that was sent and is quoted back, then what the
 * rule that failed is about. `undefined` when nothing points anywhere.
 */
export function blameSettingsField(message: string, sent: Settings): SettingsBlame | undefined {
  return namedBlame(message, sent) ?? quotedBlame(message, sent) ?? ruleBlame(message, sent);
}

/** The field the message names in words, and the longest scan root it quotes for that one. */
function namedBlame(message: string, sent: Settings): SettingsBlame | undefined {
  const text = message.toLowerCase();
  // The field named first is the subject: "scan root /x is inside the home repo" is about the scan root.
  const named = NAMED.map(([pattern, field]) => ({ field, at: text.search(pattern) }))
    .filter((one) => one.at !== -1)
    .toSorted((a, b) => a.at - b.at)
    .at(0);
  if (!named) return undefined;
  if (named.field !== "scan_roots") return { field: named.field };
  const quotedRoot = sent.scan_roots
    .filter((root) => root !== "" && message.includes(root))
    .toSorted((a, b) => b.length - a.length)
    .at(0);
  return { field: named.field, scanRoot: quotedRoot };
}

/** Every path that was sent, with the field it was sent in. */
function sentPaths(sent: Settings): Array<{ path: string; blame: SettingsBlame }> {
  const paths: Array<{ path: string; blame: SettingsBlame }> = [];
  if (sent.home_repo) paths.push({ path: sent.home_repo, blame: { field: "home_repo" } });
  if (sent.clone_root) paths.push({ path: sent.clone_root, blame: { field: "clone_root" } });
  for (const root of sent.scan_roots) {
    if (root !== "") paths.push({ path: root, blame: { field: "scan_roots", scanRoot: root } });
  }
  return paths;
}

/** The field of the longest sent path the message quotes back. */
function quotedBlame(message: string, sent: Settings): SettingsBlame | undefined {
  const [longest, next] = sentPaths(sent)
    .filter((one) => message.includes(one.path))
    .toSorted((a, b) => b.path.length - a.path.length);
  // Two fields holding the same path say nothing about which one is meant.
  if (longest && (!next || next.path.length < longest.path.length)) return longest.blame;
  return undefined;
}

/** api.rs: the home repo must be the root of a git work tree, a scan root an existing directory. */
function ruleBlame(message: string, sent: Settings): SettingsBlame | undefined {
  const text = message.toLowerCase();
  if (/work ?tree|git/.test(text)) return { field: "home_repo" };
  if (/director|folder/.test(text) && sent.scan_roots.length > 0) return { field: "scan_roots" };
  return undefined;
}

/** What the form sends: trimmed, without blanks or repeats, an empty path as "not set". */
export function settingsFromForm(form: {
  homeRepo: string;
  scanRoots: readonly string[];
  cloneRoot: string;
  /** As typed; empty for the server's default. The server says what it does not accept. */
  maxParallel?: string;
  /** "" for the server's own default. */
  defaultRunner?: string;
  /** By runner; "" for the CLI's own default. */
  defaultModels?: Readonly<Record<string, string>>;
  /** Absent for the server's default. */
  defaultPermissionMode?: PermissionMode;
  /** As typed; empty for the server's default. */
  githubRefresh?: string;
  /** As typed; empty for none. */
  githubProject?: string;
  projectAutoMove?: boolean;
  /** Off with no pair when absent. */
  fallback?: Fallback;
}): Settings {
  const models: Record<string, string> = {};
  for (const [runner, model] of Object.entries(form.defaultModels ?? {})) {
    if (model.trim() !== "") models[runner] = model.trim();
  }
  const roots: string[] = [];
  for (const root of form.scanRoots) {
    const path = root.trim();
    if (path !== "" && !roots.includes(path)) roots.push(path);
  }
  return {
    home_repo: blankAsNull(form.homeRepo),
    scan_roots: roots,
    clone_root: blankAsNull(form.cloneRoot),
    max_parallel: parallelOf(form.maxParallel ?? ""),
    default_runner: blankAsNull(form.defaultRunner ?? ""),
    default_models: models,
    ...(form.defaultPermissionMode === undefined
      ? {}
      : { default_permission_mode: form.defaultPermissionMode }),
    // Absent is the server's default, as empty means here.
    ...withRefresh(parallelOf(form.githubRefresh ?? "")),
    // A PUT replaces everything: absent is "no project" and "off".
    ...withProject(blankAsNull(form.githubProject ?? "")),
    ...(form.projectAutoMove === true ? { project_auto_move: true } : {}),
    fallback: form.fallback ?? { enabled: false, order: [] },
  };
}

const withProject = (named: string | null): Pick<Settings, "github_project"> =>
  named === null ? {} : { github_project: named };

const withRefresh = (minutes: number | null): Pick<Settings, "github_refresh_minutes"> =>
  minutes === null ? {} : { github_refresh_minutes: minutes };

/** The number typed, or `null` for none; a value that is not a number is the server's to refuse. */
function parallelOf(typed: string): number | null {
  const text = typed.trim();
  if (text === "") return null;
  const value = Number(text);
  return Number.isFinite(value) ? value : null;
}
