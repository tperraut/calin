import { createSignal } from "solid-js";
import { loadSessionSort, saveSessionSort } from "../lib/prefs";
import type { SessionSort } from "./sessionsList";

// One choice for the whole app: the list, the palette and the keys that step through it agree.
const [sort, setSort] = createSignal<SessionSort>(loadSessionSort());

/** How the session list is ordered, as last chosen in this browser. */
export const sessionSort = sort;

export function chooseSessionSort(next: SessionSort): void {
  setSort(next);
  saveSessionSort(next);
}
