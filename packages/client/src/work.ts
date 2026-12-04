// Logic about GitHub work, kept apart from the screens that show it.
import type { MergeMethod } from "./gen/MergeMethod";

/** Merge commit first: the method a merge dialog preselects (GitHub work spec, section 3). */
export const MERGE_ORDER: readonly MergeMethod[] = ["merge", "squash", "rebase"];

/**
 * The method a merge dialog preselects: a merge commit, unless the repo is known not to allow
 * it; then the first it allows, with why. Unknown (empty) allows every method.
 */
export function preselectedMethod(allowed: readonly MergeMethod[] | undefined): {
  method: MergeMethod;
  why?: string;
} {
  if (!allowed || allowed.length === 0 || allowed.includes("merge")) return { method: "merge" };
  const method = MERGE_ORDER.find((one) => allowed.includes(one)) ?? "merge";
  return { method, why: "This repo does not allow merge commits." };
}
