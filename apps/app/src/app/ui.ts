import { readStored, writeStored } from "@calin/client/storage";
import { createSignal } from "solid-js";
import { DEFAULT_VIEW, parseView, type ListView } from "../features/github/model";
import type { KeptFile } from "../features/attach/staging";
import {
  EMPTY_NEW_TASK,
  parseNewTask,
  type NewTask,
  type NewTaskOptions,
} from "../features/newtask/kept";
import { clampSize } from "../ui/clamp";
import {
  readChanges,
  refusalOf,
  SHORTCUTS,
  shortcutsWith,
  type KeyCombo,
  type Shortcut,
  type ShortcutChanges,
  type ShortcutId,
} from "./keys";

/**
 * What this browser remembers of the screen (not of the work): folded sections, hidden panels,
 * the tasks open as tabs. Everything the URL holds stays out of here.
 */
export type UiState = {
  /** Fold key → folded. Only keys the user toggled are stored; the rest use their default. */
  folded: Record<string, boolean>;
  hidden: { left: boolean; right: boolean };
  /** How each GitHub table is filtered and sorted, kept across navigation. */
  lists: Record<GithubTable, ListView>;
  /** Input key → text typed and not yet sent. Oldest first; see `setDraft`. */
  drafts: Record<string, string>;
  /** The options and files of the task being written on the New task page; its text is a draft. */
  newTask: NewTask;
  /** Task id → where the user was in it (`TASK_AT`, the open item of a tool, a scroll position). */
  places: Record<string, Record<string, string>>;
  /** Size in px the user dragged a panel to (a width; for `composer`, a height); one not in here has its default. */
  panels: Partial<Record<SizedPanel, number>>;
  /** Table id → column id → width in px, for the columns the user dragged. */
  columns: Record<string, Record<string, number>>;
  /** Table id → column ids in the order the user dragged them to; a table not in here has its default. */
  columnOrder: Record<string, string[]>;
  /** The keys the user changed; a shortcut not in here has its default. */
  shortcuts: ShortcutChanges;
};

export type GithubTable = "issues" | "pulls";
export type PanelSide = "left" | "right";
/**
 * What has a size the user can drag: the two side panels and the GitHub page's preview panel (widths),
 * and the task's message box (`composer`, the height of its text field).
 */
export type SizedPanel = PanelSide | "preview" | "composer";

/** Size limits of each panel, in px. The layout also caps a panel at a share of the window. */
export const PANEL_SIZE = {
  left: { min: 200, max: 560, initial: 280 },
  right: { min: 260, max: 720, initial: 360 },
  // The preview beside the GitHub tables: wide enough to read, never so wide the list is lost.
  preview: { min: 320, max: 960, initial: 480 },
  // Two rows of text, as the box always was; the layout caps it at a share of the window height.
  composer: { min: 44, max: 640, initial: 44 },
} as const satisfies Record<SizedPanel, { min: number; max: number; initial: number }>;

/** Width limits of any table column, in px: a stored width outside them is clamped on load. */
export const COLUMN_WIDTH = { min: 32, max: 960 } as const;

/** Bounds of a stored column order: tables kept, columns per table, and the length of an id. */
const MAX_ORDERED_TABLES = 60;
const MAX_ORDERED_COLUMNS = 40;
const MAX_COLUMN_ID_CHARS = 80;

export const UI_KEY = "calin.app.ui.v1";
/** Drafts kept: a new one past this drops the oldest. Each is cut to `MAX_DRAFT_CHARS`. */
export const MAX_DRAFTS = 12;
export const MAX_DRAFT_CHARS = 8000;
/** Tasks whose place is kept (oldest dropped), entries per task, and the length of a value. */
export const MAX_PLACES = 40;
const MAX_PLACE_ENTRIES = 16;
const MAX_PLACE_CHARS = 500;
/** The place key that holds the task's last address (its tool, agent, panel and file). */
export const TASK_AT = "at";

const isRecord = (value: unknown): value is Record<string, unknown> =>
  typeof value === "object" && value !== null && !Array.isArray(value);

/** What is stored, checked field by field: it may come from another build. */
export function loadUi(stored: unknown = readStored(UI_KEY)): UiState {
  const state: UiState = {
    folded: {},
    hidden: { left: false, right: false },
    lists: { issues: DEFAULT_VIEW, pulls: DEFAULT_VIEW },
    drafts: {},
    newTask: EMPTY_NEW_TASK,
    places: {},
    panels: {},
    columns: {},
    columnOrder: {},
    shortcuts: readChanges(isRecord(stored) ? stored.shortcuts : undefined),
  };
  if (!isRecord(stored)) return state;
  if (isRecord(stored.drafts)) {
    const entries = Object.entries(stored.drafts).filter(
      (entry): entry is [string, string] => typeof entry[1] === "string" && entry[1] !== "",
    );
    for (const [key, text] of entries.slice(-MAX_DRAFTS)) {
      state.drafts[key] = text.slice(0, MAX_DRAFT_CHARS);
    }
  }
  if (isRecord(stored.newTask)) state.newTask = parseNewTask(stored.newTask);
  if (isRecord(stored.places)) {
    for (const [task, place] of Object.entries(stored.places).slice(-MAX_PLACES)) {
      if (!isRecord(place)) continue;
      const kept: Record<string, string> = {};
      for (const [key, value] of Object.entries(place).slice(0, MAX_PLACE_ENTRIES)) {
        if (typeof value === "string") kept[key] = value.slice(0, MAX_PLACE_CHARS);
      }
      if (Object.keys(kept).length > 0) state.places[task] = kept;
    }
  }
  if (isRecord(stored.panels)) {
    for (const side of Object.keys(PANEL_SIZE) as SizedPanel[]) {
      const width = stored.panels[side];
      if (typeof width === "number" && Number.isFinite(width)) {
        state.panels[side] = clampSize(
          Math.round(width),
          PANEL_SIZE[side].min,
          PANEL_SIZE[side].max,
        );
      }
    }
  }
  if (isRecord(stored.columns)) {
    for (const [table, widths] of Object.entries(stored.columns)) {
      if (!isRecord(widths)) continue;
      const kept: Record<string, number> = {};
      for (const [column, width] of Object.entries(widths)) {
        if (typeof width === "number" && Number.isFinite(width)) {
          kept[column] = clampSize(Math.round(width), COLUMN_WIDTH.min, COLUMN_WIDTH.max);
        }
      }
      state.columns[table] = kept;
    }
  }
  if (isRecord(stored.columnOrder)) {
    for (const [table, ids] of Object.entries(stored.columnOrder).slice(0, MAX_ORDERED_TABLES)) {
      if (!Array.isArray(ids)) continue;
      const kept = [
        ...new Set(
          ids.filter(
            (id): id is string =>
              typeof id === "string" && id !== "" && id.length <= MAX_COLUMN_ID_CHARS,
          ),
        ),
      ].slice(0, MAX_ORDERED_COLUMNS);
      if (kept.length > 0) state.columnOrder[table] = kept;
    }
  }
  if (isRecord(stored.folded)) {
    for (const [key, value] of Object.entries(stored.folded)) {
      if (typeof value === "boolean") state.folded[key] = value;
    }
  }
  if (isRecord(stored.hidden)) {
    state.hidden.left = stored.hidden.left === true;
    state.hidden.right = stored.hidden.right === true;
  }
  if (isRecord(stored.lists)) {
    state.lists = { issues: parseView(stored.lists.issues), pulls: parseView(stored.lists.pulls) };
  }
  return state;
}

/**
 * The keys of `UiState` that are configuration (layout and preferences): the ones "Export and
 * import" in Settings carries between browsers. A key that is working state (`drafts`,
 * `newTask`, `places`) stays out. A new configuration key (a new per-table setting, say) is added
 * HERE and in `loadUi`, and nowhere else: export and import both read this list.
 */
export const CONFIG_KEYS = [
  "folded",
  "hidden",
  "lists",
  "panels",
  "columns",
  "columnOrder",
  "shortcuts",
] as const satisfies readonly (keyof UiState)[];

/** The configuration keys of a state, and nothing else. */
export function pickConfig(
  state: UiState,
  keys: readonly string[] = CONFIG_KEYS,
): Record<string, unknown> {
  const from = state as Record<string, unknown>;
  return Object.fromEntries(keys.filter((key) => key in from).map((key) => [key, from[key]]));
}

/**
 * The configuration an imported file holds, checked by `loadUi`'s own reader. Only the keys the
 * file has, and has in the shape the state has them, come out: a missing or broken key leaves
 * what the browser has instead of resetting it. Working state in the file is never read.
 */
export function readConfig(
  file: unknown,
  keys: readonly string[] = CONFIG_KEYS,
  load: (stored: unknown) => Record<string, unknown> = loadUi,
): Record<string, unknown> {
  if (!isRecord(file)) return {};
  const checked = load(file);
  const defaults = load({});
  const sameShape = (a: unknown, b: unknown) =>
    typeof a === typeof b && Array.isArray(a) === Array.isArray(b);
  return Object.fromEntries(
    keys
      .filter((key) => key in file && key in checked && sameShape(file[key], defaults[key]))
      .map((key) => [key, checked[key]]),
  );
}

export type UiStore = ReturnType<typeof createUiStore>;

/** The one store of screen state, saved in this browser at each change. */
export function createUiStore(initial: UiState = loadUi()) {
  // One signal per field: a screen that reads the width of a column is not re-run when a section
  // folds, and a table is never rebuilt under the finger that drags one of its columns.
  const signals = {
    folded: createSignal(initial.folded),
    hidden: createSignal(initial.hidden),
    lists: createSignal(initial.lists),
    drafts: createSignal(initial.drafts),
    newTask: createSignal(initial.newTask),
    places: createSignal(initial.places),
    panels: createSignal(initial.panels),
    columns: createSignal(initial.columns),
    columnOrder: createSignal(initial.columnOrder),
    shortcuts: createSignal(initial.shortcuts),
  } satisfies { [K in keyof UiState]: unknown };
  const state = {
    get folded() {
      return signals.folded[0]();
    },
    get hidden() {
      return signals.hidden[0]();
    },
    get lists() {
      return signals.lists[0]();
    },
    get newTask() {
      return signals.newTask[0]();
    },
    // drafts and places are read from `current`, untracked, so they have no getter here.
    get panels() {
      return signals.panels[0]();
    },
    get columns() {
      return signals.columns[0]();
    },
    get columnOrder() {
      return signals.columnOrder[0]();
    },
    get shortcuts() {
      return signals.shortcuts[0]();
    },
  };
  const publish = <K extends keyof UiState>(key: K, from: UiState, to: UiState) => {
    if (to[key] !== from[key]) (signals[key][1] as (value: UiState[K]) => void)(to[key]);
  };
  // What writers decide from: a plain copy, so a write (from an effect, say) never reads the
  // signals, and screens alone track them.
  let current = initial;
  const change = (next: (from: UiState) => UiState) => {
    const updated = next(current);
    if (updated === current) return;
    const before = current;
    current = updated;
    writeStored(UI_KEY, updated);
    for (const key of Object.keys(signals) as (keyof UiState)[]) publish(key, before, updated);
  };
  return {
    isFolded: (key: string, byDefault = false): boolean => state.folded[key] ?? byDefault,
    toggleFold(key: string, byDefault = false): void {
      change((from) => ({
        ...from,
        folded: { ...from.folded, [key]: !(from.folded[key] ?? byDefault) },
      }));
    },
    listView: (table: GithubTable): ListView => state.lists[table],
    /** Changes some of what narrows or orders a table; the rest stays. */
    setListView(table: GithubTable, patch: Partial<ListView>): void {
      change((from) => ({
        ...from,
        lists: { ...from.lists, [table]: { ...from.lists[table], ...patch } },
      }));
    },
    /** A kept draft, read once when an input opens: the input holds the live text, so no screen tracks it. */
    draft: (key: string): string => current.drafts[key] ?? "",
    /** Keeps what was typed in an input; empty text forgets it. A written draft becomes the newest. */
    setDraft(key: string, text: string): void {
      change((from) => {
        const { [key]: before, ...rest } = from.drafts;
        if (text === "") return before === undefined ? from : { ...from, drafts: rest };
        const drafts = { ...rest, [key]: text.slice(0, MAX_DRAFT_CHARS) };
        const keys = Object.keys(drafts);
        for (const old of keys.slice(0, Math.max(0, keys.length - MAX_DRAFTS))) delete drafts[old];
        return { ...from, drafts };
      });
    },
    newTask: (): NewTask => state.newTask,
    /** Replaces the options of the task being written, from what they are now. */
    setNewTaskOptions: (next: (from: NewTaskOptions) => NewTaskOptions): void =>
      change((from) => ({
        ...from,
        newTask: { ...from.newTask, options: next(from.newTask.options) },
      })),
    setNewTaskFiles: (files: readonly KeptFile[]): void =>
      change((from) => ({ ...from, newTask: { ...from.newTask, files } })),
    /**
     * One thing remembered of a task's screen (`TASK_AT`, an open item, a scroll position), read
     * when the screen opens; the screen holds the live value, so none tracks it.
     */
    place: (task: string, key: string): string | undefined => current.places[task]?.[key],
    /** Remembers (or, with `undefined`, forgets) one thing of a task's screen. */
    setPlace(task: string, key: string, value: string | undefined): void {
      change((from) => {
        const { [task]: before, ...rest } = from.places;
        if ((before?.[key] ?? undefined) === value) return from;
        const { [key]: _gone, ...others } = before ?? {};
        const next =
          value === undefined ? others : { ...others, [key]: value.slice(0, MAX_PLACE_CHARS) };
        const places = Object.keys(next).length === 0 ? rest : { ...rest, [task]: next };
        const tasks = Object.keys(places);
        for (const old of tasks.slice(0, Math.max(0, tasks.length - MAX_PLACES)))
          delete places[old];
        return { ...from, places };
      });
    },
    panelSize: (side: SizedPanel): number => state.panels[side] ?? PANEL_SIZE[side].initial,
    /** Keeps a dragged size; `undefined` goes back to the default. */
    setPanelSize(side: SizedPanel, width: number | undefined): void {
      change((from) => {
        const panels = { ...from.panels };
        if (width === undefined) delete panels[side];
        else
          panels[side] = clampSize(Math.round(width), PANEL_SIZE[side].min, PANEL_SIZE[side].max);
        return { ...from, panels };
      });
    },
    /** The widths the user dragged in one table, by column id. */
    columnWidths: (table: string): Readonly<Record<string, number>> => state.columns[table] ?? {},
    /** Keeps a dragged column width; `undefined` goes back to the column's default. */
    setColumnWidth(table: string, column: string, width: number | undefined): void {
      change((from) => {
        const widths = { ...from.columns[table] };
        if (width === undefined) delete widths[column];
        else widths[column] = clampSize(Math.round(width), COLUMN_WIDTH.min, COLUMN_WIDTH.max);
        return { ...from, columns: { ...from.columns, [table]: widths } };
      });
    },
    /** The column ids of one table in the order the user chose; empty means the default order. */
    columnOrder: (table: string): readonly string[] => state.columnOrder[table] ?? [],
    /** Keeps a table's column order; `undefined` goes back to the default. */
    setColumnOrder(table: string, ids: readonly string[] | undefined): void {
      change((from) => {
        const { [table]: _before, ...rest } = from.columnOrder;
        const columnOrder =
          ids === undefined ? rest : { ...rest, [table]: ids.slice(0, MAX_ORDERED_COLUMNS) };
        return { ...from, columnOrder };
      });
    },
    /** Forgets what the user did to one table's columns: their order and their widths. */
    resetColumns(table: string): void {
      change((from) => {
        const { [table]: _order, ...columnOrder } = from.columnOrder;
        const { [table]: _widths, ...columns } = from.columns;
        return { ...from, columnOrder, columns };
      });
    },
    /** Every shortcut with the keys it has in this browser. */
    shortcuts: (): readonly Shortcut[] => shortcutsWith(state.shortcuts),
    isShortcutChanged: (id: ShortcutId): boolean => state.shortcuts[id] !== undefined,
    /**
     * Gives a shortcut other keys, or with `undefined` its default ones. Answers why not, in
     * words, when it may not have them; nothing changes then.
     */
    setShortcut(id: ShortcutId, keys: KeyCombo | undefined): string | undefined {
      const wanted = keys ?? SHORTCUTS.find((one) => one.id === id);
      const refusal = wanted && refusalOf(id, wanted, shortcutsWith(current.shortcuts));
      if (refusal !== undefined) return refusal;
      // `readChanges` leaves the default keys out, however they were given.
      change((from) => ({
        ...from,
        shortcuts: readChanges({ ...from.shortcuts, [id]: keys }),
      }));
      return undefined;
    },
    /** The configuration part of the state (`CONFIG_KEYS`), as it is now. */
    config: (): Record<string, unknown> => pickConfig(current),
    /** Replaces the configuration keys of `patch` (from `readConfig`); the rest stays. Screens follow live. */
    applyConfig(patch: Record<string, unknown>): void {
      const keys = CONFIG_KEYS as readonly string[];
      const kept = Object.entries(patch).filter(([key]) => keys.includes(key));
      change((from) => (kept.length === 0 ? from : { ...from, ...Object.fromEntries(kept) }));
    },
    isHidden: (side: PanelSide): boolean => state.hidden[side],
    togglePanel(side: PanelSide): void {
      change((from) => ({ ...from, hidden: { ...from.hidden, [side]: !from.hidden[side] } }));
    },
  };
}
