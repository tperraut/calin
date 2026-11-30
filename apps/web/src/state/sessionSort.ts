import { createSignal } from "solid-js";
import { loadSessionSort, loadSessionsTab, saveSessionSort, saveSessionsTab } from "../lib/prefs";
import type { SessionSort, SessionsTab } from "./sessionsList";

// One choice for the whole app: the list, the palette and the keys that step through it agree.
const [sort, setSort] = createSignal<SessionSort>(loadSessionSort());

/** How the session list is ordered, as last chosen in this browser. */
export const sessionSort = sort;

export function chooseSessionSort(next: SessionSort): void {
  setSort(next);
  saveSessionSort(next);
}

const [tab, setTab] = createSignal(loadSessionsTab());

/** The session list's tab, as last chosen in this browser. */
export const sessionsTab = tab;

export function chooseSessionsTab(next: SessionsTab): void {
  setTab(next);
  saveSessionsTab(next);
}
