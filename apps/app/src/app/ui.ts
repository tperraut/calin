import { readStored, writeStored } from "@calin/client/storage";
import { createSignal } from "solid-js";
import { DEFAULT_VIEW, parseView, type ListView } from "../features/github/model";

/**
 * What this browser remembers of the screen (not of the work): folded sections, hidden panels,
 * the tasks open as tabs. Everything the URL holds stays out of here.
 */
export type UiState = {
  /** Fold key → folded. Only keys the user toggled are stored; the rest use their default. */
  folded: Record<string, boolean>;
  hidden: { left: boolean; right: boolean };
  /** Task ids open as tabs in the top bar, oldest first. */
  openTasks: string[];
  /** How each GitHub table is filtered and sorted, kept across navigation. */
  lists: Record<GithubTable, ListView>;
};

export type GithubTable = "issues" | "pulls";

export const UI_KEY = "calin.app.ui.v1";
/** At most this many tasks stay open as tabs; opening another closes the oldest. */
export const MAX_OPEN_TASKS = 6;

const isRecord = (value: unknown): value is Record<string, unknown> =>
  typeof value === "object" && value !== null && !Array.isArray(value);

/** What is stored, checked field by field: it may come from another build. */
export function loadUi(stored: unknown = readStored(UI_KEY)): UiState {
  const state: UiState = {
    folded: {},
    hidden: { left: false, right: false },
    openTasks: [],
    lists: { issues: DEFAULT_VIEW, pulls: DEFAULT_VIEW },
  };
  if (!isRecord(stored)) return state;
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
  if (Array.isArray(stored.openTasks)) {
    state.openTasks = stored.openTasks
      .filter((id): id is string => typeof id === "string")
      .slice(-MAX_OPEN_TASKS);
  }
  return state;
}

export type UiStore = ReturnType<typeof createUiStore>;

/** The one store of screen state, saved in this browser at each change. */
export function createUiStore(initial: UiState = loadUi()) {
  const [state, setState] = createSignal<UiState>(initial);
  // What writers decide from: a plain copy, so a write (from an effect, say) never reads the
  // signal, and screens alone track it.
  let current = initial;
  const change = (next: (from: UiState) => UiState) => {
    const updated = next(current);
    if (updated === current) return;
    current = updated;
    writeStored(UI_KEY, updated);
    setState(updated);
  };
  return {
    isFolded: (key: string, byDefault = false): boolean => state().folded[key] ?? byDefault,
    toggleFold(key: string, byDefault = false): void {
      change((from) => ({
        ...from,
        folded: { ...from.folded, [key]: !(from.folded[key] ?? byDefault) },
      }));
    },
    listView: (table: GithubTable): ListView => state().lists[table],
    /** Changes some of what narrows or orders a table; the rest stays. */
    setListView(table: GithubTable, patch: Partial<ListView>): void {
      change((from) => ({
        ...from,
        lists: { ...from.lists, [table]: { ...from.lists[table], ...patch } },
      }));
    },
    isHidden: (side: "left" | "right"): boolean => state().hidden[side],
    togglePanel(side: "left" | "right"): void {
      change((from) => ({ ...from, hidden: { ...from.hidden, [side]: !from.hidden[side] } }));
    },
    openTasks: (): readonly string[] => state().openTasks,
    /** Adds a task to the open tabs; one already open keeps its place. */
    openTask(id: string): void {
      change((from) =>
        from.openTasks.includes(id)
          ? from
          : { ...from, openTasks: [...from.openTasks, id].slice(-MAX_OPEN_TASKS) },
      );
    },
    closeTask(id: string): void {
      change((from) =>
        from.openTasks.includes(id)
          ? { ...from, openTasks: from.openTasks.filter((open) => open !== id) }
          : from,
      );
    },
  };
}
