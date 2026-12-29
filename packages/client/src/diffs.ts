import type { FileDiff } from "./gen/FileDiff";

/** What a diff has to show, decided once from the wire shape (proto/repo.go, `FileDiff`). */
export type DiffContent =
  | { kind: "binary" }
  | { kind: "too_large" }
  | { kind: "empty" }
  | { kind: "single"; side: "added" | "deleted"; text: string }
  | { kind: "both"; original: string; modified: string };

export function diffContent(diff: FileDiff): DiffContent {
  if (diff.binary) return { kind: "binary" };
  if (diff.too_large) return { kind: "too_large" };
  if (diff.old === null && diff.new === null) return { kind: "empty" };
  if (diff.old === null) return { kind: "single", side: "added", text: diff.new ?? "" };
  if (diff.new === null) return { kind: "single", side: "deleted", text: diff.old };
  return { kind: "both", original: diff.old, modified: diff.new };
}
