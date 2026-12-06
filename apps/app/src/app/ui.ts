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
  /** Input key → text typed and not yet sent. Oldest first; see `setDraft`. */
  drafts: Record<string, string>;
  /** Task id → where the user was in it (`TASK_AT`, the open item of a tool, a scroll position). */
  places: Record<string, Record<string, string>>;
};

export type GithubTable = "issues" | "pulls";

export const UI_KEY = "calin.app.ui.v1";
/** At most this many tasks stay open as tabs; opening another closes the oldest. */
export const MAX_OPEN_TASKS = 6;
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
    openTasks: [],
    lists: { issues: DEFAULT_VIEW, pulls: DEFAULT_VIEW },
    drafts: {},
    places: {},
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
