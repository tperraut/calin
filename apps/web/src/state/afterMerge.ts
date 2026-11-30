import { createSignal } from "solid-js";
import { loadAfterMergeDismissed, saveAfterMergeDismissed } from "../lib/prefs";

// The sessions whose after-merge offer the reader dismissed, in this browser: one set for
// every place the offer shows (GitHub work spec, section 3, "After a merge").
const [dismissed, setDismissed] = createSignal<ReadonlySet<string>>(
  new Set(loadAfterMergeDismissed()),
);

export const afterMergeDismissed = dismissed;

export function dismissAfterMerge(sessionId: string): void {
  const next = new Set(dismissed()).add(sessionId);
  setDismissed(next);
  saveAfterMergeDismissed([...next]);
}
