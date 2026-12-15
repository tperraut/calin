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

/** The `reviewer` that asks GitHub Copilot for a review (`calin_proto::COPILOT_REVIEWER`). */
export const COPILOT_REVIEWER = "@copilot";

// What GitHub calls Copilot as a reviewer: `gh` names its reviews' author with the first (read
// from a real pull request, 2026-12-15), the REST API names the account with the second.
const COPILOT_LOGINS: readonly string[] = ["copilot-pull-request-reviewer", "copilot"];

/** Whether a login, or a name in the reviewers asked, is Copilot: in any case, `[bot]` or `@` aside. */
export function isCopilot(login: string | null | undefined): boolean {
  if (login === null || login === undefined) return false;
  const name = login
    .trim()
    .replace(/^@/, "")
    .replace(/\[bot\]$/i, "")
    .toLowerCase();
  return COPILOT_LOGINS.includes(name);
}
