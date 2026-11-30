import type { PermissionMode } from "../gen/PermissionMode";
import type { RepoMode } from "../gen/RepoMode";
import { permissionModes, repoModeFrom } from "./status";
import type { ThemeChoice } from "./theme";

export type RepoChoice = { repoId: string; mode: RepoMode };

/** What the composer starts from: the choices of the last session started in this browser. */
export type ComposerPrefs = {
  /**
   * In order; the first is the primary repo. Absent until a session was
   * started here: the composer's own default applies (the home repo, if any).
   */
  repos?: RepoChoice[];
  permissionMode: PermissionMode;
  /** Absent until a runner was used: the server's default applies. */
  runner?: string;
  /** The workflow id last started with; absent for the built-in `quick`. */
  workflow?: string;
};

export const defaultComposerPrefs = (): ComposerPrefs => ({ permissionMode: "ask" });

const COMPOSER_KEY = "calin.composer.v2";
// Written before there was a home repo: its repo list is not a choice made against one, so it is not read.
const COMPOSER_KEY_V1 = "calin.composer.v1";
const SIDE_PANE_KEY = "calin.sidePane.v1";
const SIDEBAR_KEY = "calin.sidebar.v1";
const DIFF_LAYOUT_KEY = "calin.diffLayout.v1";
const EDITOR_WRAP_KEY = "calin.editorWrap.v1";
export const THEME_KEY = "calin.theme.v1";
const SHORTCUTS_KEY = "calin.shortcuts.v1";
const SESSION_SORT_KEY = "calin.sessionSort.v1";

// Storage can be missing, full or forbidden (private windows, blocked site
// data). Every access is guarded: the app works the same, it just forgets.
function read(key: string): unknown {
  try {
    const raw = localStorage.getItem(key);
    return raw === null ? undefined : JSON.parse(raw);
  } catch {
    return undefined;
  }
}

function write(key: string, value: unknown): void {
  try {
    localStorage.setItem(key, JSON.stringify(value));
  } catch {
    // Nothing to do: the next visit starts from the defaults.
  }
}

const isRecord = (value: unknown): value is Record<string, unknown> =>
  typeof value === "object" && value !== null;

function repoChoice(value: unknown): RepoChoice | undefined {
  if (!isRecord(value) || typeof value.repoId !== "string") return undefined;
  const mode = repoModeFrom(value.mode) ?? "write";
  return { repoId: value.repoId, mode };
}

/** Each repo once, in the order stored; whatever is not a repo choice is dropped. */
function storedRepos(values: readonly unknown[]): RepoChoice[] {
  const seen = new Set<string>();
  return values.flatMap((value) => {
    const choice = repoChoice(value);
    if (!choice || seen.has(choice.repoId)) return [];
    seen.add(choice.repoId);
    return [choice];
  });
}

const filledString = (value: unknown): string | undefined =>
  typeof value === "string" && value !== "" ? value : undefined;

/** The fields every version stored: the permission mode, the runner and the workflow. */
function storedChoices(stored: Record<string, unknown>): ComposerPrefs {
  const prefs = defaultComposerPrefs();
  const mode = permissionModes.find((one) => one === stored.permissionMode);
  if (mode) prefs.permissionMode = mode;
  const runner = filledString(stored.runner);
  if (runner !== undefined) prefs.runner = runner;
  const workflow = filledString(stored.workflow);
  if (workflow !== undefined) prefs.workflow = workflow;
  return prefs;
}

/** Whatever is stored is checked field by field: it may come from another build. */
export function loadComposerPrefs(): ComposerPrefs {
  const current = read(COMPOSER_KEY);
  if (!isRecord(current)) {
    const first = read(COMPOSER_KEY_V1);
    return isRecord(first) ? storedChoices(first) : defaultComposerPrefs();
  }
  const prefs = storedChoices(current);
  if (Array.isArray(current.repos)) prefs.repos = storedRepos(current.repos);
  return prefs;
}

export function saveComposerPrefs(prefs: ComposerPrefs): void {
  write(COMPOSER_KEY, prefs);
}

/** Width of the side pane in pixels, when the reader has resized it. */
export function loadSidePaneWidth(): number | undefined {
  const stored = read(SIDE_PANE_KEY);
  return typeof stored === "number" && Number.isFinite(stored) && stored > 0 ? stored : undefined;
}

export function saveSidePaneWidth(width: number): void {
  write(SIDE_PANE_KEY, Math.round(width));
}

/** The desk's sidebar: its width once dragged, and whether it is folded to its rail. */
export type SidebarPrefs = { width?: number; folded: boolean };

export function loadSidebar(): SidebarPrefs {
  const stored = read(SIDEBAR_KEY);
  if (!isRecord(stored)) return { folded: false };
  const prefs: SidebarPrefs = { folded: stored.folded === true };
  const width = stored.width;
  if (typeof width === "number" && Number.isFinite(width) && width > 0) prefs.width = width;
  return prefs;
}

export function saveSidebar(prefs: SidebarPrefs): void {
  write(SIDEBAR_KEY, {
    ...(prefs.width === undefined ? {} : { width: Math.round(prefs.width) }),
    folded: prefs.folded,
  });
}

export type DiffLayoutChoice = "split" | "unified";

/** The diff layout the reader picked on a wide screen, if they did. */
export function loadDiffLayout(): DiffLayoutChoice | undefined {
  const stored = read(DIFF_LAYOUT_KEY);
  return stored === "split" || stored === "unified" ? stored : undefined;
}

export function saveDiffLayout(layout: DiffLayoutChoice): void {
  write(DIFF_LAYOUT_KEY, layout);
}

/** Whether the editor wraps long lines, when the reader has chosen. */
export function loadEditorWrap(): boolean | undefined {
  const stored = read(EDITOR_WRAP_KEY);
  return typeof stored === "boolean" ? stored : undefined;
}

export function saveEditorWrap(wrap: boolean): void {
  write(EDITOR_WRAP_KEY, wrap);
}

/** Light, dark, or the system's setting (the default). `public/theme.js` reads it too. */
export function loadThemeChoice(): ThemeChoice {
  const stored = read(THEME_KEY);
  return stored === "light" || stored === "dark" ? stored : "system";
}

export function saveThemeChoice(choice: ThemeChoice): void {
  write(THEME_KEY, choice);
}

/** The key bindings the reader changed, as stored; checked by whoever reads them. */
export function loadShortcutOverrides(): unknown {
  return read(SHORTCUTS_KEY);
}

export function saveShortcutOverrides(overrides: Record<string, string | null>): void {
  write(SHORTCUTS_KEY, overrides);
}

/** How the session list was last ordered in this browser; "needs-you" until chosen. */
export function loadSessionSort(): "needs-you" | "recent" | "cost" {
  const stored = read(SESSION_SORT_KEY);
  // "budget" ordered by budget use, which became the order by cost on 2026-11-30.
  if (stored === "budget") return "cost";
  return stored === "recent" || stored === "cost" ? stored : "needs-you";
}

export function saveSessionSort(sort: "needs-you" | "recent" | "cost"): void {
  write(SESSION_SORT_KEY, sort);
}

const SHOW_ARCHIVED_KEY = "calin.showArchived.v1";

/** Whether the session list shows archived sessions (workspace spec, section 5); no by default. */
export const loadShowArchived = (): boolean => read(SHOW_ARCHIVED_KEY) === true;

export function saveShowArchived(shown: boolean): void {
  write(SHOW_ARCHIVED_KEY, shown);
}

const AFTER_MERGE_KEY = "calin.afterMerge.v1";

/** The sessions whose after-merge offer was dismissed in this browser (GitHub work spec, section 3). */
export function loadAfterMergeDismissed(): string[] {
  const stored = read(AFTER_MERGE_KEY);
  return Array.isArray(stored) ? stored.filter((id): id is string => typeof id === "string") : [];
}

export function saveAfterMergeDismissed(ids: readonly string[]): void {
  write(AFTER_MERGE_KEY, ids);
}

const BROWSER_KEY = "calin.browserKey.v1";

/**
 * The half of this browser's pairing secret the page keeps (GitHub work spec, section 7). Kept
 * per origin, port included, which a cookie is not; lost with the site's data, after which the
 * browser pairs again with a code.
 */
export function loadBrowserKey(): string | undefined {
  const key = read(BROWSER_KEY);
  return typeof key === "string" ? key : undefined;
}

export function saveBrowserKey(key: string): void {
  write(BROWSER_KEY, key);
}
