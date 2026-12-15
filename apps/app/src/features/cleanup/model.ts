// What a clean-up of merged work does, in words, and the request that carries out exactly what
// the dialog showed (workspace spec, section 2, "Cleaning up merged work"). Pure. Archiving a task
// and Settings, Worktrees share it.
import type { CleanupItem } from "@calin/client/gen/CleanupItem";
import type { CleanupMerged } from "@calin/client/gen/CleanupMerged";
import type { CleanupOutcome } from "@calin/client/gen/CleanupOutcome";
import type { CleanupPlan } from "@calin/client/gen/CleanupPlan";
import type { CleanupRequest } from "@calin/client/gen/CleanupRequest";
import type { CleanupResult } from "@calin/client/gen/CleanupResult";
import type { CleanupScope } from "@calin/client/gen/CleanupScope";
import type { Toast } from "../../app/toasts";

/** The item holds work that nothing else has: it goes only after the second confirmation. */
export const isUnsaved = (item: CleanupItem): boolean =>
  item.uncommitted > 0 || item.unsaved_commits > 0;

/** How many worktrees and branches the items remove. */
export function counts(items: readonly CleanupItem[]): { worktrees: number; branches: number } {
  return {
    worktrees: items.filter((item) => item.worktree).length,
    branches: items.filter((item) => item.merged !== undefined).length,
  };
}

const plural = (count: number, one: string, many: string) => `${count} ${count === 1 ? one : many}`;

/** "2 worktrees and 1 branch", "1 worktree", "3 branches". */
export function countWords(items: readonly CleanupItem[]): string {
  const { worktrees, branches } = counts(items);
  const parts = [];
  if (worktrees > 0) parts.push(plural(worktrees, "worktree", "worktrees"));
  if (branches > 0) parts.push(plural(branches, "branch", "branches"));
  return parts.length === 0 ? "nothing" : parts.join(" and ");
}

/** Why a branch may go. */
export function mergedWords(merged: CleanupMerged): string {
  switch (merged.kind) {
    case "pull_request":
      return `pull request #${merged.number} is merged`;
    case "target":
      return `merged into ${merged.target}`;
    case "parent":
      return "merged by its parent task";
    case "empty":
      return "empty: nothing was committed on it";
  }
}

/** Exactly what goes, as the dialog says it: the folder, the branch here, the branch on origin. */
export function deletesWords(item: CleanupItem): string[] {
  const lines: string[] = [];
  if (item.worktree) {
    lines.push(
      item.ignored > 0
        ? `Deletes the worktree folder on this machine, with ${plural(item.ignored, "ignored file or folder", "ignored files or folders")} (such as .env or build output).`
        : "Deletes the worktree folder on this machine.",
    );
  }
  if (item.merged !== undefined) {
    const where =
      item.remote_tip === undefined ? "on this machine" : "on this machine and on origin";
    const kept = item.remote_kept === undefined ? "" : ` Origin keeps it: ${item.remote_kept}.`;
    lines.push(`Deletes the branch ${item.branch} ${where} (${mergedWords(item.merged)}).${kept}`);
  } else if (item.branch_kept !== undefined) {
    lines.push(`Keeps the branch ${item.branch}: ${item.branch_kept}.`);
  }
  if (item.other_branch !== undefined) {
    lines.push(
      `Keeps the branch ${item.other_branch.branch}, which Calin did not create: ${item.other_branch.state}.`,
    );
  }
  return lines;
}

/** What would be lost, when anything would. */
export function unsavedWords(item: CleanupItem): string | undefined {
  const parts = [];
  if (item.uncommitted > 0)
    parts.push(plural(item.uncommitted, "uncommitted file", "uncommitted files"));
  if (item.unsaved_commits > 0)
    parts.push(plural(item.unsaved_commits, "commit no remote has", "commits no remote has"));
  return parts.length === 0 ? undefined : parts.join(" and ");
}

/**
 * The request for these items of the plan, each as shown: the confirmation the server checks is
 * bound to this, so a tip that moved, or unsaved work that grew, since is refused there.
 */
export function requestFor(
  scope: CleanupScope,
  items: readonly CleanupItem[],
  discardUnsaved: boolean,
): CleanupRequest {
  return {
    scope,
    discard_unsaved: discardUnsaved,
    items: items.map((item) => ({
      session_id: item.session_id,
      session_repo_id: item.session_repo_id,
      branch: item.branch,
      worktree: item.worktree,
      ...(item.local_tip === undefined ? {} : { local_tip: item.local_tip }),
      ...(item.remote_tip === undefined ? {} : { remote_tip: item.remote_tip }),
      // What this item showed: the server never discards more than that.
      uncommitted: item.uncommitted,
      unsaved_commits: item.unsaved_commits,
    })),
  };
}

/** What an archive with its clean-up came to, for the notice shown when it ends. */
export function archiveNotice(
  title: string,
  items: readonly CleanupItem[],
  result: CleanupResult,
): Omit<Toast, "id"> {
  const outcomeOf = (item: CleanupItem) =>
    result.items.find(
      (one) => one.session_id === item.session_id && one.session_repo_id === item.session_repo_id,
    );
  const cleaned = items.filter((item) => outcomeOf(item)?.refused === undefined);
  const lines = items.flatMap((item) => {
    const outcome = outcomeOf(item);
    return outcome?.refused === undefined
      ? []
      : [`${item.repo_name} ${outcome.branch}: ${outcomeWords(outcome)}`];
  });
  return {
    tone: lines.length === 0 ? "done" : "error",
    text:
      cleaned.length === 0
        ? `Archived “${title}”.`
        : `Archived “${title}”. Cleaned up ${countWords(cleaned)}.`,
    lines,
  };
}

/** The archive dialog shows only when every repo of the task is merged or empty. */
export const offersCleanup = (plan: CleanupPlan): boolean =>
  plan.all_merged && plan.items.length > 0;

/** What became of one item, in one line. */
export function outcomeWords(outcome: CleanupOutcome): string {
  const done = [];
  if (outcome.worktree_removed) done.push("worktree deleted");
  if (outcome.local_deleted)
    done.push(
      outcome.remote_deleted
        ? `branch ${outcome.branch} deleted here and on origin`
        : `branch ${outcome.branch} deleted here`,
    );
  const what = done.length === 0 ? "nothing done" : done.join(", ");
  return outcome.refused === undefined ? what : `${what}. Refused: ${outcome.refused}`;
}
